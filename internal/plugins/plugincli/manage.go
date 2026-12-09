package plugincli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/mattn/go-isatty"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/plugins/market"
	"github.com/sxh-io/sxh/internal/settings"
)

// Claude Code's `claude plugin` commands (2.1.339), with its output
// lines. The marketplaces a user adds are the only places anything is
// fetched from: there is no built-in directory and nothing goes to
// Anthropic.

const manageUsage = `Usage: sxh plugin|plugins [options] [command]

Manage sxh plugins

Options:
  -h, --help                           Display help for command

Commands:
  details <name>                       Show a plugin's components and projected token cost
  disable [options] [plugin]           Disable an enabled plugin
  enable [options] <plugin>            Enable a disabled plugin
  eval [options] [target] [command]    Run eval cases against a plugin and report scored results (sxh plugin eval --help)
  help [command]                       display help for command
  init|new [options] <name>            Scaffold a new plugin at ~/.sxh/skills/<name>/ (auto-loads next session as <name>@skills-dir)
  install|i [options] <plugin>         Install a plugin from available marketplaces (use plugin@marketplace for specific marketplace)
  list [options]                       List installed plugins
  marketplace                          Manage sxh marketplaces
  prune|autoremove [options]           Remove auto-installed dependencies that are no longer needed
  tag [options] [path]                 Create a {name}--v{version} git tag for a plugin release, validating that plugin.json and any enclosing marketplace entry agree
  uninstall|remove [options] <plugin>  Uninstall an installed plugin
  update [options] <plugin>            Update a plugin to the latest version (restart required to apply)
  validate [options] <path>            Validate a plugin or marketplace manifest`

const marketplaceUsage = `Usage: sxh plugin marketplace [options] [command]

Manage sxh marketplaces

Options:
  -h, --help               Display help for command

Commands:
  add [options] <source>   Add a marketplace from a URL, path, or GitHub repo
  help [command]           display help for command
  list [options]           List all configured marketplaces
  remove|rm <name>         Remove a configured marketplace
  update [name]            Update marketplace(s) from their source - updates all if no name specified`

const (
	okMark   = "✔"
	failMark = "✘"
	pointer  = "❯"
)

// cli is one command run.
type cli struct {
	out, err io.Writer
	mk       *market.Market
	cwd      string
	userDir  string
}

// opts are the parsed arguments of a command: flags with a value,
// boolean flags and positionals.
type opts struct {
	vals  map[string]string
	multi map[string][]string
	bools map[string]bool
	pos   []string
}

// parse reads args. spec maps a flag ("-s", "--scope") to its name;
// a name ending in "=" takes a value, in "..." takes every following
// argument up to the next flag.
func parse(args []string, spec map[string]string) (opts, error) {
	o := opts{vals: map[string]string{}, multi: map[string][]string{}, bools: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			o.pos = append(o.pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			o.pos = append(o.pos, a)
			continue
		}
		flag, inline, hasInline := strings.Cut(a, "=")
		name, ok := spec[flag]
		if !ok {
			if flag == "-h" || flag == "--help" {
				o.bools["help"] = true
				continue
			}
			return o, fmt.Errorf("error: unknown option '%s'", a)
		}
		switch {
		case strings.HasSuffix(name, "..."):
			name = strings.TrimSuffix(name, "...")
			if hasInline {
				o.multi[name] = append(o.multi[name], inline)
			}
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				o.multi[name] = append(o.multi[name], args[i])
			}
		case strings.HasSuffix(name, "="):
			name = strings.TrimSuffix(name, "=")
			if hasInline {
				o.vals[name] = inline
			} else if i+1 < len(args) {
				i++
				o.vals[name] = args[i]
			} else {
				return o, fmt.Errorf("error: option '%s' argument missing", a)
			}
		default:
			o.bools[name] = true
		}
	}
	return o, nil
}

var scopeSpec = map[string]string{"-s": "scope=", "--scope": "scope="}

func with(base map[string]string, more ...string) map[string]string {
	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for i := 0; i+1 < len(more); i += 2 {
		out[more[i]] = more[i+1]
	}
	return out
}

func (c *cli) ok(format string, a ...any) int {
	fmt.Fprintf(c.out, okMark+" "+format+"\n", a...)
	return 0
}

func (c *cli) fail(format string, a ...any) int {
	fmt.Fprintf(c.err, failMark+" "+format+"\n", a...)
	return 1
}

func (c *cli) usage(text string) int {
	fmt.Fprintln(c.err, text)
	return 2
}

// runManage runs every command but validate.
func runManage(args []string, stdout, stderr io.Writer) int {
	c := &cli{out: stdout, err: stderr, userDir: settings.UserConfigDir()}
	if len(args) == 0 {
		fmt.Fprintln(stderr, manageUsage)
		return 2
	}
	switch args[0] {
	case "-h", "--help", "help":
		if len(args) > 1 && args[1] == "marketplace" {
			fmt.Fprintln(stdout, marketplaceUsage)
		} else {
			fmt.Fprintln(stdout, manageUsage)
		}
		return 0
	}
	cwd, err := os.Getwd()
	if err != nil {
		return c.fail("%v", err)
	}
	c.cwd = cwd
	if c.userDir == "" {
		return c.fail("The user directory is unknown: set SXH_CONFIG_DIR or HOME")
	}
	c.mk = &market.Market{Dir: plugins.UserPluginsDir(c.userDir), Settings: market.NewFileSettings(cwd), Project: cwd}
	rest := args[1:]
	switch args[0] {
	case "marketplace":
		return c.marketplace(rest)
	case "install", "i":
		return c.install(rest)
	case "uninstall", "remove":
		return c.uninstall(rest)
	case "enable":
		return c.setEnabled(rest, true)
	case "disable":
		return c.setEnabled(rest, false)
	case "update":
		return c.update(rest)
	case "list":
		return c.list(rest)
	case "details":
		return c.details(rest)
	case "prune", "autoremove":
		return c.prune(rest)
	case "init", "new":
		return c.init(rest)
	case "eval":
		return c.eval(rest)
	case "tag":
		return c.tag(rest)
	}
	fmt.Fprintf(stderr, "error: unknown command '%s'\n%s\n", args[0], manageUsage)
	return 2
}

func (c *cli) marketplace(args []string) int {
	if len(args) == 0 {
		return c.usage(marketplaceUsage)
	}
	ctx := context.Background()
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprintln(c.out, marketplaceUsage)
		return 0
	case "add":
		o, err := parse(args[1:], with(scopeSpec, "--sparse", "sparse..."))
		if err != nil || o.bools["help"] || len(o.pos) != 1 {
			return c.usage("Usage: sxh plugin marketplace add [options] <source>\n\nAdd a marketplace from a URL, path, or GitHub repo\n\nOptions:\n  -h, --help           Display help for command\n  --scope <scope>      Where to declare the marketplace: user (default), project, or local\n  --sparse <paths...>  Limit checkout to specific directories via git sparse-checkout (for monorepos). Example: --sparse .claude-plugin plugins")
		}
		fmt.Fprintln(c.out, "Adding marketplace…")
		src, err := market.ParseSource(o.pos[0], c.cwd)
		if err != nil {
			return c.fail("%v", err)
		}
		src.SparsePaths = o.multi["sparse"]
		added, err := c.mk.AddMarketplace(ctx, src, o.vals["scope"])
		if err != nil {
			return c.fail("Failed to add marketplace: %v", err)
		}
		return c.ok("%s", added.Message())
	case "list":
		o, err := parse(args[1:], map[string]string{"--json": "json"})
		if err != nil || o.bools["help"] {
			return c.usage("Usage: sxh plugin marketplace list [options]\n\nList all configured marketplaces\n\nOptions:\n  -h, --help  Display help for command\n  --json      Output as JSON")
		}
		known, err := c.mk.KnownMarketplaces()
		if err != nil {
			return c.fail("Couldn't load marketplaces: %v", err)
		}
		names := market.KnownNames(known)
		if o.bools["json"] {
			rows := []map[string]any{}
			for _, n := range names {
				k := known[n]
				row := map[string]any{"name": n, "source": k.Source.Source, "installLocation": k.InstallLocation}
				for key, v := range map[string]string{"repo": k.Source.Repo, "url": k.Source.URL, "path": k.Source.Path, "ref": k.Source.Ref} {
					if v != "" {
						row[key] = v
					}
				}
				rows = append(rows, row)
			}
			b, _ := json.MarshalIndent(rows, "", "  ")
			fmt.Fprintln(c.out, string(b))
			return 0
		}
		if len(names) == 0 {
			fmt.Fprintln(c.out, "No marketplaces configured")
			return 0
		}
		fmt.Fprint(c.out, "Configured marketplaces:\n\n")
		for _, n := range names {
			fmt.Fprintf(c.out, "  %s %s\n    Source: %s\n\n", pointer, n, known[n].Source.Label())
		}
		return 0
	case "remove", "rm":
		if len(args) != 2 || strings.HasPrefix(args[1], "-") {
			return c.usage("Usage: sxh plugin marketplace remove|rm [options] <name>\n\nRemove a configured marketplace\n\nOptions:\n  -h, --help  Display help for command")
		}
		rm, err := c.mk.RemoveMarketplace(args[1])
		if err != nil {
			return c.fail("Failed to remove marketplace: %v", err)
		}
		c.ok("%s", rm.Message())
		if len(rm.Uninstalled) > 0 {
			fmt.Fprintf(c.out, "Also uninstalled %d plugin%s from this marketplace:\n", len(rm.Uninstalled), plural(len(rm.Uninstalled)))
			for _, id := range rm.Uninstalled {
				fmt.Fprintf(c.out, "  %s\n", id)
			}
			fmt.Fprintln(c.out, "To use a plugin again, add the marketplace back and reinstall the plugin.")
		}
		return 0
	case "update":
		o, err := parse(args[1:], nil)
		if err != nil || o.bools["help"] || len(o.pos) > 1 {
			return c.usage("Usage: sxh plugin marketplace update [options] [name]\n\nUpdate marketplace(s) from their source - updates all if no name specified\n\nOptions:\n  -h, --help  Display help for command")
		}
		known, err := c.mk.KnownMarketplaces()
		if err != nil {
			return c.fail("Failed to update marketplace(s): %v", err)
		}
		if len(o.pos) == 1 {
			name := o.pos[0]
			fmt.Fprintf(c.out, "Updating marketplace: %s...\n", name)
			if k, ok := known[name]; ok && (k.Source.Source == market.SourceDirectory || k.Source.Source == market.SourceFile) {
				fmt.Fprintln(c.out, "Validating local marketplace")
			}
			if err := c.mk.UpdateMarketplace(ctx, name); err != nil {
				return c.fail("Failed to update marketplace(s): %v", err)
			}
			return c.ok("Successfully updated marketplace: %s", name)
		}
		names := market.KnownNames(known)
		if len(names) == 0 {
			fmt.Fprintln(c.out, "No marketplaces configured")
			return 0
		}
		fmt.Fprintln(c.out, "Updating marketplaces...")
		n := 0
		for _, name := range names {
			if err := c.mk.UpdateMarketplace(ctx, name); err != nil {
				fmt.Fprintf(c.err, "%s %s was not updated: %v\n", failMark, name, err)
				continue
			}
			n++
		}
		if n == 0 {
			return c.fail("Failed to update marketplace(s)")
		}
		return c.ok("%s", market.UpdatedMarketplaces(n))
	}
	fmt.Fprintf(c.err, "error: unknown command '%s'\n%s\n", args[0], marketplaceUsage)
	return 2
}

func (c *cli) install(args []string) int {
	o, err := parse(args, scopeSpec)
	if err != nil || o.bools["help"] || len(o.pos) != 1 {
		return c.usage("Usage: sxh plugin install|i [options] <plugin>\n\nInstall a plugin from available marketplaces (use plugin@marketplace for specific marketplace)\n\nOptions:\n  -h, --help           Display help for command\n  -s, --scope <scope>  Installation scope: user, project, or local (default: \"user\")")
	}
	name, _ := market.SplitID(o.pos[0])
	fmt.Fprintf(c.out, "Installing plugin %q...\n", name)
	res, err := c.mk.Install(context.Background(), o.pos[0], o.vals["scope"])
	if err != nil {
		return c.fail("Failed to install plugin %q: %v", name, err)
	}
	return c.ok("%s", res.Message())
}

func (c *cli) uninstall(args []string) int {
	o, err := parse(args, with(scopeSpec, "--keep-data", "keep", "-y", "yes", "--yes", "yes", "--prune", "prune"))
	if err != nil || o.bools["help"] || len(o.pos) != 1 {
		return c.usage("Usage: sxh plugin uninstall|remove [options] <plugin>\n\nUninstall an installed plugin\n\nOptions:\n  -h, --help           Display help for command\n  --keep-data          Preserve the plugin's persistent data directory (~/.sxh/plugins/data/{id}/)\n  --prune              Also remove auto-installed dependencies that are no longer needed (requires -y in non-interactive contexts)\n  -s, --scope <scope>  Uninstall from scope: user, project, or local (default: \"user\")\n  -y, --yes            Skip the --prune confirmation prompt (required when input or output is piped or redirected)")
	}
	scope := o.vals["scope"]
	if scope == "" {
		scope = market.ScopeUser
	}
	name, _ := market.SplitID(o.pos[0])
	if _, err := c.mk.Uninstall(o.pos[0], scope, o.bools["keep"]); err != nil {
		return c.fail("Failed to uninstall plugin %q: %v", name, err)
	}
	c.ok("Successfully uninstalled plugin: %s (scope: %s)", name, scope)
	if o.bools["prune"] {
		return c.pruneAt(scope, false, o.bools["yes"])
	}
	return 0
}

func (c *cli) setEnabled(args []string, on bool) int {
	verb, done := "disable", "disabled"
	spec := with(scopeSpec, "-a", "all", "--all", "all")
	if on {
		verb, done, spec = "enable", "enabled", scopeSpec
	}
	o, err := parse(args, spec)
	if err != nil || o.bools["help"] || len(o.pos) > 1 || (len(o.pos) == 0 && !o.bools["all"]) {
		if on {
			return c.usage("Usage: sxh plugin enable [options] <plugin>\n\nEnable a disabled plugin\n\nOptions:\n  -h, --help           Display help for command\n  -s, --scope <scope>  Installation scope: user, project, or local (default: auto-detect)")
		}
		return c.usage("Usage: sxh plugin disable [options] [plugin]\n\nDisable an enabled plugin\n\nOptions:\n  -a, --all            Disable all enabled plugins\n  -h, --help           Display help for command\n  -s, --scope <scope>  Installation scope: user, project, or local (default: auto-detect)")
	}
	if o.bools["all"] {
		n, err := c.mk.DisableAll(o.vals["scope"])
		if err != nil {
			return c.fail("Failed to disable plugins: %v", err)
		}
		if n == 0 {
			fmt.Fprintln(c.out, "No enabled plugins to disable")
			return 0
		}
		return c.ok("Disabled %d plugin%s", n, plural(n))
	}
	name, _ := market.SplitID(o.pos[0])
	t, err := c.mk.Toggle(o.pos[0], o.vals["scope"], on)
	if err != nil {
		return c.fail("Failed to %s plugin %q: %v", verb, name, err)
	}
	if len(t.Also) > 0 {
		return c.ok("Successfully %s plugin: %s (scope: %s)\nAlso enabled its dependencies: %s", done, name, t.Scope, strings.Join(t.Also, ", "))
	}
	return c.ok("Successfully %s plugin: %s (scope: %s)", done, name, t.Scope)
}

func (c *cli) update(args []string) int {
	o, err := parse(args, scopeSpec)
	if err != nil || o.bools["help"] || len(o.pos) != 1 {
		return c.usage("Usage: sxh plugin update [options] <plugin>\n\nUpdate a plugin to the latest version (restart required to apply)\n\nOptions:\n  -h, --help           Display help for command\n  -s, --scope <scope>  Installation scope: user, project, local, managed (default: \"user\")")
	}
	name, _ := market.SplitID(o.pos[0])
	fmt.Fprintf(c.out, "Checking for updates for plugin %q at %s scope…\n", name, orDefault(o.vals["scope"], market.ScopeUser))
	res, err := c.mk.Update(context.Background(), o.pos[0], o.vals["scope"])
	if err != nil {
		return c.fail("Failed to update plugin %q: %v", name, err)
	}
	return c.ok("%s", res.Message())
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// skillsDirPlugins loads the plugins of the user's and the project's
// skills directories.
func (c *cli) skillsDirPlugins() []*plugins.Plugin {
	roots := append(extensions.UserSkillRoots(c.userDir), extensions.ProjectSkillRoots(c.cwd)...)
	var out []*plugins.Plugin
	for _, dir := range extensions.SkillsDirPlugins(roots) {
		p, err := plugins.Load(dir, plugins.ScopeUser)
		if err != nil {
			continue
		}
		p.Marketplace = plugins.SkillsDirMarketplace
		out = append(out, p)
	}
	return out
}

func (c *cli) list(args []string) int {
	o, err := parse(args, map[string]string{"--json": "json", "--available": "available"})
	if err != nil || o.bools["help"] || len(o.pos) > 0 {
		return c.usage("Usage: sxh plugin list [options]\n\nList installed plugins\n\nOptions:\n  --available  Include available plugins from marketplaces (requires --json)\n  -h, --help   Display help for command\n  --json       Output as JSON")
	}
	if o.bools["available"] && !o.bools["json"] {
		return c.fail("--available requires --json")
	}
	list, err := c.mk.List()
	if err != nil {
		return c.fail("%v", err)
	}
	sd := c.skillsDirPlugins()
	states := c.mk.DependencyStates()
	if o.bools["json"] {
		rows := []map[string]any{}
		for _, p := range list {
			row := map[string]any{
				"id": p.ID, "version": p.Version, "scope": p.Scope, "enabled": p.Enabled, "installPath": p.InstallPath,
				"installedAt": p.InstalledAt, "lastUpdated": p.LastUpdated,
			}
			if p.ReadFrom != p.InstallPath {
				row["readFromFolder"] = p.ReadFrom
			}
			if p.ProjectPath != "" {
				row["projectPath"] = p.ProjectPath
			}
			if errs := c.mk.DependencyErrors(p, states); len(errs) > 0 {
				var msgs []string
				var details []map[string]any
				for _, e := range errs {
					msgs = append(msgs, e.Message)
					details = append(details, map[string]any{"type": e.Type, "message": e.Message, "dependency": e.Dependency})
				}
				row["errors"], row["errorDetails"] = msgs, details
			}
			rows = append(rows, row)
		}
		for _, p := range sd {
			rows = append(rows, map[string]any{"id": p.ID(), "version": orDefault(p.Version, "unknown"), "scope": "user", "enabled": c.mk.Enabled(p.ID()), "installPath": p.Dir})
		}
		var v any = rows
		if o.bools["available"] {
			avail := []map[string]any{}
			known, _ := c.mk.KnownMarketplaces()
			installed := map[string]bool{}
			for _, p := range list {
				installed[p.ID] = true
			}
			for _, n := range market.KnownNames(known) {
				man, _, err := c.mk.Catalog(n)
				if err != nil {
					continue
				}
				for _, e := range man.Plugins {
					if id := e.Name + "@" + n; !installed[id] {
						row := map[string]any{"pluginId": id, "name": e.Name, "marketplaceName": n}
						if e.Description != "" {
							row["description"] = e.Description
						}
						if e.Version != "" {
							row["version"] = e.Version
						}
						avail = append(avail, row)
					}
				}
			}
			v = map[string]any{"installed": rows, "available": avail}
		}
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Fprintln(c.out, string(b))
		return 0
	}
	if len(list) == 0 && len(sd) == 0 {
		fmt.Fprintln(c.out, "No plugins installed. Use `sxh plugin install` to install a plugin.")
		return 0
	}
	status := func(on bool) string {
		if on {
			return okMark + " enabled"
		}
		return failMark + " disabled"
	}
	if len(list) > 0 {
		fmt.Fprint(c.out, "Installed plugins:\n\n")
		for _, p := range list {
			fmt.Fprintf(c.out, "  %s %s\n    Version: %s\n", pointer, p.ID, p.Version)
			if p.ReadFrom != p.InstallPath {
				fmt.Fprintf(c.out, "    Read from: %s\n", p.ReadFrom)
			}
			fmt.Fprintf(c.out, "    Scope: %s\n    Status: %s\n", p.Scope, status(p.Enabled))
			for _, e := range c.mk.DependencyErrors(p, states) {
				fmt.Fprintf(c.out, "    Error: %s\n", e.Message)
			}
			fmt.Fprintln(c.out)
		}
	}
	if len(sd) > 0 {
		fmt.Fprint(c.out, "Skills-directory plugins (.claude/skills/*):\n\n")
		for _, p := range sd {
			fmt.Fprintf(c.out, "  %s %s\n    Version: %s\n    Path: %s\n    Status: %s\n\n", pointer, p.ID(), orDefault(p.Version, "unknown"), p.Dir, status(c.mk.Enabled(p.ID())))
		}
	}
	return 0
}

// tokens estimates the tokens of a text (about four characters each).
func tokens(s string) int { return (len(s) + 3) / 4 }

func cost(n int) string {
	if n < 20 {
		return "< 20"
	}
	return fmt.Sprintf("~%d", n)
}

func (c *cli) details(args []string) int {
	o, err := parse(args, nil)
	if err != nil || o.bools["help"] || len(o.pos) != 1 {
		return c.usage("Usage: sxh plugin details [options] <name>\n\nShow a plugin's components and projected token cost\n\nOptions:\n  -h, --help  Display help for command")
	}
	spec := o.pos[0]
	var p *plugins.Plugin
	source := ""
	if list, err := c.mk.List(); err == nil {
		for _, l := range list {
			if l.ID == spec || l.Name == spec {
				if lp, err := plugins.Load(l.ReadFrom, plugins.ScopeUser); err == nil {
					p, source = lp, l.ID
					if p.Version == "" {
						p.Version = l.Version
					}
				}
				break
			}
		}
	}
	if p == nil {
		for _, sp := range c.skillsDirPlugins() {
			if sp.ID() == spec || sp.Name == spec {
				p, source = sp, sp.ID()
			}
		}
	}
	if p == nil {
		return c.fail("Plugin %q not found. Run `sxh plugin list` to see installed plugins, or pass --plugin-dir <path> to load one from disk.", spec)
	}
	w := c.out
	fmt.Fprintf(w, "%s %s\n", p.Name, p.Version)
	if p.Description != "" {
		fmt.Fprintf(w, "  Description: %s\n", p.Description)
	}
	fmt.Fprintf(w, "  Source: %s\n\nComponent inventory\n", source)
	type comp struct {
		name          string
		always, onUse int
	}
	var comps []comp
	var skillNames, agentNames, serverNames []string
	for _, s := range p.Skills {
		short := s.Name[strings.LastIndex(s.Name, ":")+1:]
		skillNames = append(skillNames, short)
		comps = append(comps, comp{short, tokens(s.Name + ": " + s.Description), tokens(s.Body)})
	}
	for _, s := range p.Commands {
		short := s.Name[strings.LastIndex(s.Name, ":")+1:]
		skillNames = append(skillNames, short)
		comps = append(comps, comp{short, tokens(s.Name + ": " + s.Description), tokens(s.Body)})
	}
	for _, a := range p.Agents {
		short := a.Name[strings.LastIndex(a.Name, ":")+1:]
		agentNames = append(agentNames, short)
		body := 0
		if b, err := os.ReadFile(a.Path); err == nil {
			body = tokens(string(b))
		}
		comps = append(comps, comp{short, tokens(a.Name + ": " + a.Detail), body})
	}
	for _, s := range p.MCPServers {
		serverNames = append(serverNames, s.Name)
	}
	sort.Strings(skillNames)
	line := func(label string, names []string, n int) {
		if len(names) > 0 {
			fmt.Fprintf(w, "  %s (%d)  %s\n", label, n, strings.Join(names, ", "))
		} else {
			fmt.Fprintf(w, "  %s (%d)\n", label, n)
		}
	}
	line("Skills", skillNames, len(skillNames))
	line("Agents", agentNames, len(agentNames))
	line("Hooks", nil, len(p.Hooks))
	line("MCP servers", serverNames, len(serverNames))
	line("LSP servers", nil, 0)
	always := 0
	width := len("component")
	for _, cp := range comps {
		always += cp.always
		width = max(width, len(cp.name))
	}
	fmt.Fprintf(w, "\nProjected token cost\n  Always-on:   ~%d tok   added to every session\n", always)
	if len(comps) > 0 {
		fmt.Fprintf(w, "\nPer-component (rounded)\n  %-*s  always-on  on-invoke\n", width, "component")
		for _, cp := range comps {
			fmt.Fprintf(w, "  %-*s  %9s  %9s\n", width, cp.name, cost(cp.always), cost(cp.onUse))
		}
	}
	fmt.Fprint(w, "\n  On-invoke cost is paid each time a skill or agent fires.\n  Token counts are estimates and may differ from actual usage.\n")
	return 0
}

// orphanRetentionMs is how long an orphaned cached version is kept
// before prune removes it (Claude Code: seven days).
const orphanRetentionMs = 7 * 24 * 60 * 60 * 1000

func (c *cli) prune(args []string) int {
	o, err := parse(args, with(scopeSpec, "--dry-run", "dry", "-y", "yes", "--yes", "yes"))
	if err != nil || o.bools["help"] || len(o.pos) > 0 {
		return c.usage("Usage: sxh plugin prune|autoremove [options]\n\nRemove auto-installed dependencies that are no longer needed\n\nOptions:\n  --dry-run            List what would be removed without removing\n  -h, --help           Display help for command\n  -s, --scope <scope>  Prune at scope: user, project, or local (default: \"user\")\n  -y, --yes            Skip the confirmation prompt (required when input or output is piped or redirected)")
	}
	scope := orDefault(o.vals["scope"], market.ScopeUser)
	if !market.ValidScope(scope) {
		return c.fail("Unknown scope %q. Use one of: user, project, local", scope)
	}
	return c.pruneAt(scope, o.bools["dry"], o.bools["yes"])
}

// interactive reports whether a confirmation can be asked.
var interactive = func() bool {
	return isatty.IsTerminal(os.Stdin.Fd()) && isatty.IsTerminal(os.Stdout.Fd())
}

// confirmIn is where a confirmation answer is read.
var confirmIn io.Reader = os.Stdin

// pruneAt removes the auto-installed dependencies at scope that nothing
// needs any more (Claude Code's `plugin prune`), then the cached
// versions orphaned long ago. The list is shown first; without -y a
// terminal is asked, and piped input or output removes nothing.
func (c *cli) pruneAt(scope string, dry, yes bool) int {
	list, err := c.mk.Prunable(scope)
	if err != nil {
		return c.fail("%v", err)
	}
	if len(list) == 0 {
		if !dry {
			c.mk.Prune(orphanRetentionMs)
		}
		fmt.Fprintf(c.out, "Nothing to prune (no auto-installed plugins at %s scope).\n", scope)
		return 0
	}
	ids := make([]string, 0, len(list))
	for _, p := range list {
		ids = append(ids, p.ID)
	}
	fmt.Fprintf(c.out, "%d auto-installed plugin%s no longer needed: %s\n", len(ids), plural(len(ids)), strings.Join(ids, ", "))
	if dry {
		return 0
	}
	if !yes {
		if !interactive() {
			return c.fail("Not removed: input or output is not a terminal. Run `sxh plugin prune --scope %s -y` to remove.", scope)
		}
		fmt.Fprint(c.out, "Remove them? (y/N) ")
		var answer string
		_, _ = fmt.Fscanln(confirmIn, &answer)
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Fprintln(c.out, "Nothing was removed.")
			return 0
		}
	}
	status := 0
	for _, id := range ids {
		if _, err := c.mk.Uninstall(id, scope, false); err != nil {
			status = c.fail("Failed to uninstall plugin %q: %v", id, err)
			continue
		}
		c.ok("Successfully uninstalled plugin: %s (scope: %s)", id, scope)
	}
	c.mk.Prune(orphanRetentionMs)
	return status
}
