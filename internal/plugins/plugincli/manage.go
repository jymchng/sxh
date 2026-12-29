package plugincli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mattn/go-isatty"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/plugins/market"
)

// Claude Code's `claude plugin` commands (2.1.339), with its output
// lines. The marketplaces a user adds are the only places anything is
// fetched from: there is no built-in directory and nothing goes to
// Anthropic.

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
	// last is the message of the last ok or fail line (for --json).
	last string
	// extra are more members of the --json line, after "message".
	extra []jsonField
	// pending: a progress text was written without its line end (Claude
	// Code 2.1.358 writes "Installing plugin …" and the like so; the
	// result follows on the same line, and a failure ends the line after
	// its message went to stderr).
	pending bool
	// said are the lines of a successful run, for the --json message.
	said []string
	// failure is the coded error of the failed run, if it has one.
	failure *market.Failure
	// plain: the run ended on a usage error that --json does not report.
	plain bool
	// res are the members of the --json line the command resolved.
	res struct {
		pluginID, scope, marketplace string
		keptData                     *bool
	}
}

// progress writes a text the result continues.
func (c *cli) progress(text string) {
	fmt.Fprint(c.out, text)
	c.pending = true
}

// line writes one line of a successful run.
func (c *cli) line(text string) {
	fmt.Fprintln(c.out, text)
	c.pending = false
	c.said = append(c.said, text)
}

// failErr reports a failed operation: "✘ <what>: <error>" on stderr,
// the error alone as the --json message.
func (c *cli) failErr(what string, err error) int {
	c.last = err.Error()
	c.failure, _ = market.AsFailure(err)
	if what != "" {
		what += ": "
	}
	fmt.Fprintf(c.err, "%s %s%s\n", failMark, what, c.last)
	c.endProgress()
	return 1
}

func (c *cli) endProgress() {
	if c.pending {
		fmt.Fprintln(c.out)
		c.pending = false
	}
}

// badScope is Claude Code's answer to a scope it does not know: one
// line on stderr, before anything else, and no --json line. tail is what
// follows the list (the commands differ: live 2.1.358).
func (c *cli) badScope(scope, tail string) int {
	fmt.Fprintf(c.err, "Unknown scope %q. Use one of: user, project, local%s\n", scope, tail)
	c.plain = true
	return 1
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
		case strings.HasSuffix(name, "?"):
			// An optional value: only as --flag=value.
			name = strings.TrimSuffix(name, "?")
			o.bools[name] = true
			if hasInline {
				o.vals[name] = inline
			}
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
	c.last = fmt.Sprintf(format, a...)
	fmt.Fprintf(c.out, okMark+" "+format+"\n", a...)
	c.pending = false
	c.said = append(c.said, c.last)
	return 0
}

func (c *cli) fail(format string, a ...any) int {
	c.last = fmt.Sprintf(format, a...)
	fmt.Fprintf(c.err, failMark+" "+format+"\n", a...)
	c.endProgress()
	return 1
}

func (c *cli) usage(text string) int {
	fmt.Fprintln(c.err, text)
	return 2
}

func (c *cli) marketplace(args []string) int {
	ctx := context.Background()
	switch args[0] {
	case "add":
		o, err := parse(args[1:], with(scopeSpec, "--sparse", "sparse...", "--json", "json", "--claudeai", "claudeai"))
		if err != nil {
			fmt.Fprintln(c.err, err)
			return 1
		}
		if o.bools["claudeai"] {
			return c.fail("Failed to add marketplace: sxh has no claude.ai marketplaces")
		}
		// A source that cannot be read is refused before the progress
		// text (Claude Code 2.1.358, live).
		src, err := market.ParseSource(o.pos[0], c.cwd)
		if err != nil {
			return c.failErr("", err)
		}
		c.progress("Adding marketplace…")
		src.SparsePaths = o.multi["sparse"]
		added, err := c.mk.AddMarketplace(ctx, src, o.vals["scope"])
		if err != nil {
			return c.failErr("Failed to add marketplace", err)
		}
		c.res.marketplace = added.Name
		return c.ok("%s", added.Message())
	case "list":
		o, err := parse(args[1:], map[string]string{"--json": "json"})
		if err != nil {
			fmt.Fprintln(c.err, err)
			return 1
		}
		known, err := c.mk.KnownMarketplaces()
		if err != nil {
			return c.fail("Couldn't load marketplaces: %v", err)
		}
		names := market.KnownNames(known)
		if o.bools["json"] {
			// The members in Claude Code's order (2.1.358, live: name,
			// source, path, installLocation).
			rows := []obj{}
			for _, n := range names {
				k := known[n]
				row := obj{{"name", n}, {"source", k.Source.Source}}
				for _, f := range []jsonField{{"repo", k.Source.Repo}, {"url", k.Source.URL}, {"path", k.Source.Path}, {"ref", k.Source.Ref}} {
					if f.value != "" {
						row = append(row, f)
					}
				}
				rows = append(rows, append(row, jsonField{"installLocation", k.InstallLocation}))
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
		o, err := parse(args[1:], with(scopeSpec, "--json", "json"))
		if err != nil {
			fmt.Fprintln(c.err, err)
			return 1
		}
		c.res.marketplace = o.pos[0]
		rm, err := c.mk.RemoveMarketplace(o.pos[0])
		if err != nil {
			return c.failErr("Failed to remove marketplace", err)
		}
		c.ok("%s", rm.Message())
		if len(rm.Uninstalled) > 0 {
			c.line(fmt.Sprintf("Also uninstalled %d plugin%s from this marketplace:", len(rm.Uninstalled), plural(len(rm.Uninstalled))))
			for _, id := range rm.Uninstalled {
				c.line("  " + id)
			}
			// Claude Code 2.1.347+ (D347-09; capture
			// cc-2.1.351/r2-gaps-b/marketplace-remove-data-kept.txt).
			c.line("The removal also deletes their saved options, secrets and data where it can.")
			c.line("To use a plugin again, add the marketplace back and reinstall the plugin.")
		}
		return 0
	case "update":
		o, err := parse(args[1:], map[string]string{"--json": "json"})
		if err != nil {
			fmt.Fprintln(c.err, err)
			return 1
		}
		if o.bools["json"] && len(o.pos) == 0 {
			// Claude Code 2.1.358 (live).
			c.plain = true
			fmt.Fprintf(c.err, "%s --json needs a marketplace name, for example: sxh plugin marketplace update <name> --json\n", failMark)
			return 1
		}
		known, err := c.mk.KnownMarketplaces()
		if err != nil {
			return c.fail("Failed to update marketplace(s): %v", err)
		}
		if len(o.pos) == 1 {
			name := o.pos[0]
			c.res.marketplace = name
			c.progress(fmt.Sprintf("Updating marketplace: %s...", name))
			if k, ok := known[name]; ok && (k.Source.Source == market.SourceDirectory || k.Source.Source == market.SourceFile) {
				c.line("Validating local marketplace")
			}
			if err := c.mk.UpdateMarketplace(ctx, name); err != nil {
				return c.failErr("Failed to update marketplace(s)", err)
			}
			return c.ok("Successfully updated marketplace: %s", name)
		}
		names := market.KnownNames(known)
		if len(names) == 0 {
			fmt.Fprintln(c.out, "No marketplaces configured")
			return 0
		}
		c.progress("Updating marketplaces...")
		n := 0
		for _, name := range names {
			if err := c.mk.UpdateMarketplace(ctx, name); err != nil {
				c.endProgress()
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
	return c.fail("unknown command %q", args[0])
}

// acceptSpec are the options of a marketplace-declared command's
// confirmation. sxh installs no plugin by running a command and fetches
// no archive through a headersHelper, so there is never a command to
// accept: they are read and change nothing.
var acceptSpec = []string{"--accept-command", "accept=", "-y", "yes", "--yes", "yes", "--json", "json"}

func (c *cli) install(args []string) int {
	o, err := parse(args, with(scopeSpec, append(acceptSpec, "--config", "config...", "--marketplace", "marketplace=")...))
	if err != nil {
		fmt.Fprintln(c.err, err)
		return 1
	}
	spec := o.pos[0]
	typed := spec
	name, _ := market.SplitID(spec)
	if sc := o.vals["scope"]; sc != "" && !market.ValidScope(sc) {
		return c.badScope(sc, ".")
	}
	c.res.scope = orDefault(o.vals["scope"], market.ScopeUser)
	if src := o.vals["marketplace"]; src != "" {
		// Claude Code: the marketplace at this source, added first (in
		// user settings) when it is not known yet.
		source, err := market.ParseSource(src, c.cwd)
		if err != nil {
			return c.fail("Failed to install plugin %q: %v", name, err)
		}
		added, err := c.mk.AddMarketplace(context.Background(), source, market.ScopeUser)
		if err != nil {
			return c.fail("Failed to install plugin %q: %v", name, err)
		}
		spec = name + "@" + added.Name
	}
	// Claude Code 2.1.358 (live) names the plugin as it was typed.
	c.progress(fmt.Sprintf("Installing plugin %q...", typed))
	res, err := c.mk.Install(context.Background(), spec, o.vals["scope"])
	if err != nil {
		return c.failErr(fmt.Sprintf("Failed to install plugin %q", typed), err)
	}
	c.res.pluginID = res.ID
	if res.Already {
		c.extra = []jsonField{{"installedVersion", res.Version}, {"availableVersion", res.Version}}
	}
	status := c.ok("%s", res.Message())
	c.applyInstallConfig(res.ID, o.multi["config"]) // options.go
	return status
}

func (c *cli) uninstall(args []string) int {
	o, err := parse(args, with(scopeSpec, "--keep-data", "keep", "-y", "yes", "--yes", "yes", "--prune", "prune", "--json", "json"))
	if err != nil {
		fmt.Fprintln(c.err, err)
		return 1
	}
	if o.bools["json"] && o.bools["prune"] {
		fmt.Fprintln(c.err, "--json cannot be used with --prune")
		return 1
	}
	scope := o.vals["scope"]
	if scope == "" {
		scope = market.ScopeUser
	}
	if !market.ValidScope(scope) {
		return c.badScope(scope, ".")
	}
	c.res.scope = scope
	name, _ := market.SplitID(o.pos[0])
	needed := c.mk.NeededBy(o.pos[0])
	id, dataLeft, optionsLeft, err := c.mk.UninstallLeft(o.pos[0], scope, o.bools["keep"])
	if err != nil {
		return c.failErr(fmt.Sprintf("Failed to uninstall plugin %q", o.pos[0]), err)
	}
	kept := o.bools["keep"]
	c.res.pluginID, c.res.keptData = id, &kept
	// Claude Code 2.1.358 (live): the enabled plugins that needed it are
	// named on the line (not in the --json message).
	warn := ""
	if len(needed) > 0 && !o.bools["json"] {
		warn = " — warning: required by " + strings.Join(needed, ", ")
	}
	c.ok("Successfully uninstalled plugin: %s (scope: %s)%s", name, scope, warn)
	if dataLeft != "" && !o.bools["json"] {
		fmt.Fprintln(c.out, market.DataLeftMessage(dataLeft))
	}
	if optionsLeft && !o.bools["json"] {
		fmt.Fprintln(c.out, market.OptionsLeftMessage)
	}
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
	o, err := parse(args, with(spec, "--json", "json"))
	if err != nil {
		fmt.Fprintln(c.err, err)
		return 1
	}
	if len(o.pos) == 0 && !o.bools["all"] {
		fmt.Fprintln(c.err, "Please specify a plugin name or use --all to disable all plugins")
		return 1
	}
	if o.bools["all"] {
		n, err := c.mk.DisableAll(o.vals["scope"])
		if err != nil {
			return c.fail("Failed to disable plugins: %v", err)
		}
		// Built-ins that are on by default stay on (Claude Code 2.1.353):
		// the message counts them and --json names them.
		left := builtinsLeftOn(c.mk.Enabled)
		suffix := ""
		if k := len(left); k == 1 {
			suffix = " (1 default built-in plugin stays on)"
		} else if k > 1 {
			suffix = fmt.Sprintf(" (%d default built-in plugins stay on)", k)
		}
		if len(left) > 0 {
			c.extra = []jsonField{{"builtinsLeftOn", left}}
		}
		if n == 0 {
			return c.ok("No enabled plugins to disable%s", suffix)
		}
		return c.ok("Disabled %d plugin%s%s", n, plural(n), suffix)
	}
	name, _ := market.SplitID(o.pos[0])
	if sc := o.vals["scope"]; sc != "" && !market.ValidScope(sc) {
		return c.badScope(sc, "")
	}
	t, err := c.mk.Toggle(o.pos[0], o.vals["scope"], on)
	if err != nil {
		return c.failErr(fmt.Sprintf("Failed to %s plugin %q", verb, o.pos[0]), err)
	}
	c.res.pluginID, c.res.scope = t.ID, t.Scope
	return c.ok("Successfully %s plugin: %s (scope: %s)%s", done, name, t.Scope, t.AlsoEnabled())
}

func (c *cli) update(args []string) int {
	o, err := parse(args, with(scopeSpec, acceptSpec...))
	if err != nil {
		fmt.Fprintln(c.err, err)
		return 1
	}
	typed := o.pos[0]
	// Claude Code 2.1.358 (live): the plugin as typed; the scope is named
	// only when one was given; "managed" is a scope here.
	scope := o.vals["scope"]
	if scope != "" && !market.ValidScope(scope) && scope != market.ScopeManaged {
		return c.badScope(scope, ", managed")
	}
	at := ""
	if scope != "" {
		at = " at " + scope + " scope"
	}
	fmt.Fprintf(c.out, "Checking for updates for plugin %q%s…\n", typed, at)
	res, err := c.mk.Update(context.Background(), typed, scope)
	if err != nil {
		if f, ok := market.AsFailure(err); ok {
			c.res.pluginID, c.res.scope = f.PluginID, f.Scope
		}
		return c.failErr(fmt.Sprintf("Failed to update plugin %q", typed), err)
	}
	c.res.pluginID, c.res.scope = res.ID, res.Scope
	outcome := "updated"
	if res.Current {
		outcome = "up_to_date"
	}
	c.extra = []jsonField{{"updateOutcome", outcome}, {"oldVersion", res.Old}, {"newVersion", res.New}}
	if note := res.InPlaceNote(); note != "" {
		fmt.Fprintln(c.out, note)
	}
	return c.ok("%s", res.Message())
}

// folderVersion is the version in a plugin folder's manifest, "" when
// it has none.
func folderVersion(dir string) string {
	var m struct {
		Version string `json:"version"`
	}
	for _, f := range []string{filepath.Join(dir, ".claude-plugin", "plugin.json"), filepath.Join(dir, "plugin.json")} {
		if b, err := os.ReadFile(f); err == nil {
			if json.Unmarshal(b, &m) == nil {
				return m.Version
			}
			return ""
		}
	}
	return ""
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
	o, err := parse(args, map[string]string{"--json": "json", "--available": "available", "--data-size": "datasize?"})
	if err != nil {
		fmt.Fprintln(c.err, err)
		return 1
	}
	if o.bools["available"] && !o.bools["json"] {
		return c.fail("--available requires --json")
	}
	list, err := c.mk.List()
	if err != nil {
		return c.fail("%v", err)
	}
	// --data-size [plugin] (Claude Code 2.1.337, Qvc): every installed
	// plugin's data directory is measured, or only the named one's. The
	// value may follow the flag as its own argument (list takes no
	// other). Without --json the flag does nothing.
	measure, measureID := o.bools["datasize"], o.vals["datasize"]
	if measure && measureID == "" && len(o.pos) > 0 {
		measureID = o.pos[0]
	}
	if o.bools["json"] && measureID != "" {
		installed := false
		for _, p := range list {
			installed = installed || p.ID == measureID
		}
		if !installed {
			return c.fail("--data-size names a plugin that is not installed")
		}
	}
	sd := c.skillsDirPlugins()
	states := c.mk.DependencyStates()
	if o.bools["json"] {
		// The members in Claude Code's order (2.1.358, live).
		rows := []obj{}
		for _, p := range list {
			row := obj{{"id", p.ID}, {"version", p.Version}, {"scope", p.Scope}, {"enabled", p.Enabled}, {"installPath", p.InstallPath}}
			if p.ReadFrom != p.InstallPath {
				row = append(row, jsonField{"readFromFolder", p.ReadFrom})
				// The version the folder's plugin.json gives now
				// (Claude Code 2.1.353, measured: it follows the folder,
				// "version" stays the installed one).
				if v := folderVersion(p.ReadFrom); v != "" {
					row = append(row, jsonField{"folderVersion", v})
				}
			}
			row = append(row, jsonField{"installedAt", p.InstalledAt}, jsonField{"lastUpdated", p.LastUpdated})
			if p.ProjectPath != "" {
				row = append(row, jsonField{"projectPath", p.ProjectPath})
			}
			if errs := c.mk.DependencyErrors(p, states); len(errs) > 0 {
				var msgs []string
				var details []obj
				for _, e := range errs {
					msgs = append(msgs, e.Message)
					// Claude Code 2.1.358 (live): the plugin by name, then
					// the cause or the range.
					d := obj{{"type", e.Type}, {"plugin", p.Name}, {"dependency", e.Dependency}}
					if e.Cause != "" {
						d = append(d, jsonField{"cause", e.Cause})
					}
					if e.Required != "" {
						d = append(d, jsonField{"required", e.Required})
					}
					details = append(details, d)
				}
				row = append(row, jsonField{"errors", msgs}, jsonField{"errorDetails", details})
			} else if p.Enabled {
				// A plugin that loads in part, and what was ignored
				// (2.1.358, live).
				les, notes := plugins.LoadIssues(p.ReadFrom)
				for _, group := range []struct {
					key, details string
					list         []plugins.ListIssue
				}{{"errors", "errorDetails", les}, {"notes", "noteDetails", notes}} {
					if len(group.list) == 0 {
						continue
					}
					var msgs []string
					var details []obj
					for _, e := range group.list {
						msgs = append(msgs, e.Message)
						d := obj{{"type", e.Type}, {"plugin", p.Name}}
						if e.Path != "" {
							d = append(d, jsonField{"path", e.Path})
						}
						details = append(details, d)
					}
					row = append(row, jsonField{group.key, msgs}, jsonField{group.details, details})
				}
			}
			row = append(row, listServers(p.ReadFrom)...)
			if measure && (measureID == "" || measureID == p.ID) {
				switch n, err := dirSize(c.mk.DataDir(p.ID)); {
				case err != nil:
					row = append(row, jsonField{"dataDirUnreadable", true})
				case n > 0:
					row = append(row, jsonField{"dataDirSize", obj{{"bytes", n}, {"human", humanSize(n)}}})
				}
			}
			rows = append(rows, append(row, jsonField{"projectEnabled", c.mk.ProjectEnabled(p.ID)}))
		}
		for _, p := range sd {
			rows = append(rows, obj{{"id", p.ID()}, {"version", orDefault(p.Version, "unknown")}, {"scope", "user"}, {"enabled", c.mk.Enabled(p.ID())}, {"installPath", p.Dir}})
		}
		for _, b := range cliBuiltins() {
			row := obj{{"id", b.ID}, {"version", "unknown"}, {"scope", "user"}, {"enabled", c.mk.Enabled(b.ID)}}
			if b.HasUserConfig {
				row = append(row, jsonField{"hasUserConfig", true})
			}
			rows = append(rows, append(row, jsonField{"displayName", b.Title}, jsonField{"summary", b.Description}, jsonField{"category", b.Category}, jsonField{"defaultEnabled", true}))
		}
		var v any = rows
		if o.bools["available"] {
			avail := []obj{}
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
						row := obj{{"pluginId", id}, {"name", e.Name}}
						if e.Description != "" {
							row = append(row, jsonField{"description", e.Description})
						}
						row = append(row, jsonField{"marketplaceName", n})
						if e.Version != "" {
							row = append(row, jsonField{"version", e.Version})
						}
						// The entry's source as the catalog writes it
						// (Claude Code 2.1.358, live).
						if len(e.Source) > 0 {
							row = append(row, jsonField{"source", e.Source})
						}
						avail = append(avail, row)
					}
				}
			}
			v = obj{{"installed", rows}, {"available", avail}}
		}
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Fprintln(c.out, string(b))
		return 0
	}
	if len(list) == 0 && len(sd) == 0 && len(cliBuiltins()) == 0 {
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
			// Claude Code 2.1.358 (live): a plugin whose dependency is not
			// met "failed to load".
			errs := c.mk.DependencyErrors(p, states)
			st := status(p.Enabled)
			if len(errs) > 0 {
				st = failMark + " failed to load"
			}
			// One that loads in part (2.1.358, live: a hooks file that
			// is not JSON), and what was ignored (a malformed author).
			var les, notes []plugins.ListIssue
			if len(errs) == 0 && p.Enabled {
				if les, notes = plugins.LoadIssues(p.ReadFrom); len(les) > 0 {
					st = "⚠ partly loaded"
				}
			}
			fmt.Fprintf(c.out, "    Scope: %s\n    Status: %s\n", p.Scope, st)
			for _, e := range errs {
				fmt.Fprintf(c.out, "    Error: %s\n", e.Message)
			}
			for _, e := range les {
				fmt.Fprintf(c.out, "    Error: %s\n", e.Message)
			}
			for _, n := range notes {
				fmt.Fprintf(c.out, "    Note: %s\n", n.Message)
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
	// Claude Code 2.1.341 ends the list with the built-ins it shows on
	// the CLI, also when nothing is installed.
	if bs := cliBuiltins(); len(bs) > 0 {
		fmt.Fprint(c.out, "Built-in plugins:\n\n")
		for _, b := range bs {
			fmt.Fprintf(c.out, "  %s %s\n    Status: %s\n\n", pointer, b.ID, status(c.mk.Enabled(b.ID)))
		}
	}
	return 0
}

// listServers are the members of a plugin's `plugin list --json` row
// for its MCP servers, as the plugin declares them: the plugin root and
// ${user_config.KEY} stay placeholders, for an MCPB (.mcpb, .dxt) server
// too (Claude Code 2.1.352, D352-59: up to 2.1.351 the saved values,
// secrets included, were printed for those), with "mcpServerNamespace"
// and "hasUserConfig".
func listServers(dir string) []jsonField {
	p, err := plugins.Load(dir, plugins.ScopeUser)
	if err != nil {
		return nil
	}
	hasConfig := !plugins.PluginOptionSchema(p).Empty()
	servers := obj{}
	prefix := plugins.MCPServerName(p.Name, "")
	for _, s := range p.MCPServers {
		if b := s.Bundle; b != nil {
			hasConfig = hasConfig || len(b.Fields) > 0
			here := func(v string) string { return strings.ReplaceAll(v, "${__dirname}", b.Dir) }
			def := obj{{"command", here(b.Command)}}
			if b.Args != nil {
				args := make([]string, len(b.Args))
				for i, a := range b.Args {
					args[i] = here(a)
				}
				def = append(def, jsonField{"args", args})
			}
			if len(b.Env) > 0 {
				env := map[string]string{}
				for k, v := range b.Env {
					env[k] = here(v)
				}
				def = append(def, jsonField{"env", env})
			}
			servers = append(servers, jsonField{b.Server, append(def, jsonField{"pluginEndpointTemplated", true})})
			continue
		}
		servers = append(servers, jsonField{strings.TrimPrefix(s.Name, prefix), rootPlaceholder(s.Unexpanded, p.Dir)})
	}
	var out []jsonField
	if len(servers) > 0 {
		out = append(out, jsonField{"mcpServers", servers}, jsonField{"mcpServerNamespace", p.Name})
	}
	if hasConfig {
		out = append(out, jsonField{"hasUserConfig", true})
	}
	return out
}

// rootPlaceholder writes a server definition with the plugin's folder
// as ${CLAUDE_PLUGIN_ROOT} again (Claude Code 2.1.358 lists the
// definition as the plugin wrote it; the loader has replaced the
// placeholder by then, so a folder path the plugin spelt out is shown as
// the placeholder too).
func rootPlaceholder(def any, dir string) any {
	b := plainJSON(def)
	esc := plainJSON(dir)
	return json.RawMessage(bytes.ReplaceAll(b, esc[1:len(esc)-1], []byte("${CLAUDE_PLUGIN_ROOT}")))
}

// builtinsLeftOn are the built-ins `plugin disable --all` leaves alone:
// those that are on, in Claude Code's order (agents-md,
// plugin-authoring, verbs of the ones sxh has).
func builtinsLeftOn(enabled func(string) bool) []string {
	var out []string
	for _, id := range []string{plugins.BuiltinAgentsMD, plugins.BuiltinPluginAuthoring, plugins.BuiltinVerbs} {
		if enabled(id) {
			out = append(out, id)
		}
	}
	return out
}

// cliBuiltins are the built-ins `plugin list` shows.
func cliBuiltins() []plugins.Builtin {
	var out []plugins.Builtin
	for _, b := range plugins.Builtins() {
		if b.CLI {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID }) // by id, as Claude Code lists them
	return out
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
	if err != nil {
		fmt.Fprintln(c.err, err)
		return 1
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
		// Claude Code 2.1.358 (live): on stdout, without a mark.
		fmt.Fprintf(c.out, "Plugin %q not found. Run `sxh plugin list` to see installed plugins, or pass --plugin-dir <path> to load one from disk.\n", spec)
		return 1
	}
	w := c.out
	// Claude Code 2.1.358 (live): the name alone when the manifest gives
	// no version.
	if p.Version == "" || p.Version == "unknown" {
		fmt.Fprintln(w, p.Name)
	} else {
		fmt.Fprintf(w, "%s %s\n", p.Name, p.Version)
	}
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
	for _, a := range p.Agents {
		short := a.Name[strings.LastIndex(a.Name, ":")+1:]
		agentNames = append(agentNames, short)
		body := 0
		if b, err := os.ReadFile(a.Path); err == nil {
			body = tokens(string(b))
		}
		comps = append(comps, comp{short, tokens(a.Name + ": " + a.Detail), body})
	}
	// The table lists skills, then agents, then commands.
	for _, s := range p.Commands {
		// Claude Code 2.1.358 (live) lists the commands of the commands
		// folder itself, not those of its sub-folders.
		if strings.Count(s.Name, ":") > 1 {
			continue
		}
		short := s.Name[strings.LastIndex(s.Name, ":")+1:]
		skillNames = append(skillNames, short)
		comps = append(comps, comp{short, tokens(s.Name + ": " + s.Description), tokens(s.Body)})
	}
	for _, s := range p.MCPServers {
		serverNames = append(serverNames, strings.TrimPrefix(s.Name, plugins.MCPServerName(p.Name, "")))
	}
	// Claude Code lists the hook events (the keys of the hooks file),
	// not the hooks.
	var hookEvents []string
	for _, h := range p.Hooks {
		if !slices.Contains(hookEvents, h.Event) {
			hookEvents = append(hookEvents, h.Event)
		}
	}
	sort.Strings(skillNames)
	// Claude Code 2.1.346 (live, captures/cc-2.1.346/plugin-details):
	// "  <label> (<n>)", then the names and the kind's note when it has
	// some.
	line := func(label string, names []string, note string) {
		if len(names) > 0 {
			fmt.Fprintf(w, "  %s (%d)  %s%s\n", label, len(names), strings.Join(names, ", "), note)
		} else {
			fmt.Fprintf(w, "  %s (0)\n", label)
		}
	}
	line("Skills", skillNames, "")
	line("Agents", agentNames, "")
	line("Hooks", hookEvents, "  (harness-only — no model context cost)")
	line("MCP servers", serverNames, "  (tool schemas resolved at runtime; not counted)")
	line("LSP servers", nil, "  (no model context cost)")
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
	// Without components the report ends at the always-on line
	// (Claude Code 2.1.358, live).
	if len(comps) > 0 {
		fmt.Fprint(w, "\n  On-invoke cost is paid each time a skill or agent fires.\n  Token counts are estimates and may differ from actual usage.\n")
	}
	return 0
}

// orphanRetentionMs is how long an orphaned cached version is kept
// before prune removes it (Claude Code: seven days).
const orphanRetentionMs = 7 * 24 * 60 * 60 * 1000

func (c *cli) prune(args []string) int {
	o, err := parse(args, with(scopeSpec, "--dry-run", "dry", "-y", "yes", "--yes", "yes"))
	if err != nil {
		fmt.Fprintln(c.err, err)
		return 1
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
		_, dataLeft, optionsLeft, err := c.mk.UninstallLeft(id, scope, false)
		if err != nil {
			status = c.fail("Failed to uninstall plugin %q: %v", id, err)
			continue
		}
		c.ok("Successfully uninstalled plugin: %s (scope: %s)", id, scope)
		if dataLeft != "" {
			fmt.Fprintln(c.out, market.DataLeftMessage(dataLeft))
		}
		if optionsLeft {
			fmt.Fprintln(c.out, market.OptionsLeftMessage)
		}
	}
	c.mk.Prune(orphanRetentionMs)
	return status
}

// dirSize adds up the sizes of the files under dir, as Claude Code's
// CSr: a missing directory is 0, a file that cannot be read counts for
// nothing, a directory that cannot be listed is the error.
func dirSize(dir string) (int64, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	var total int64
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.IsDir() {
			n, err := dirSize(p)
			if err != nil {
				return 0, err
			}
			total += n
			continue
		}
		if st, err := os.Stat(p); err == nil {
			total += st.Size()
		}
	}
	return total, nil
}

// humanSize is Claude Code's size text ("512 bytes", "3KB", "1.2MB"):
// one decimal, dropped when zero.
func humanSize(n int64) string {
	if n < 1024 {
		return strconv.FormatInt(n, 10) + " bytes"
	}
	units := []string{"KB", "MB", "GB"}
	v := float64(n) / 1024
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0") + units[i]
}

// restoreSetAside is `sxh plugin restore-set-aside <plugin>`. Claude
// Code sets a plugin id's options and secrets aside in one case only:
// a marketplace the organization declares (managed
// extraKnownMarketplaces) replaced a registered marketplace of the same
// name from another source, so the plugin under that id is another
// one. sxh never makes that replacement: its marketplaces are those of
// known_marketplaces.json, a settings declaration does not re-register
// one, and adding a same-named marketplace from another source is
// refused (Market.Add). So nothing is ever set aside, and the command
// gives Claude Code 2.1.337's answer for that case, with or without
// --discard, exit 0.
func (c *cli) restoreSetAside(args []string) int {
	o, err := parse(args, map[string]string{"--discard": "discard"})
	if err != nil {
		fmt.Fprintln(c.err, err)
		return 1
	}
	fmt.Fprintf(c.out, "No options or secrets are set aside for %s.\n", o.pos[0])
	return 0
}

// jsonResult runs a command given --json the way Claude Code 2.1.358
// reports it (live, docs/cc-parity/captures/cc-2.1.358/extensions-cli):
// one line on stdout in place of the human output, then, for a failure,
// the human message on stderr as without --json. The members are
// "command", "outcome", what the command resolved (the plugin as typed,
// "pluginId", "scope", the marketplace's name), "message" (the lines of a
// success joined, or the error without its "Failed to …" lead),
// "failureCode" and what goes with it. A usage error (an unknown scope)
// prints no line.
func (c *cli) jsonResult(command string, args []string, _ bool, run func([]string) int) int {
	asJSON := false
	pos := []string{}
	for i, a := range args {
		if a == "--" {
			pos = args[i+1:]
			break
		}
		if a == "--json" {
			asJSON = true
		}
	}
	if !asJSON {
		return run(args)
	}
	out, errOut := c.out, c.err
	var held bytes.Buffer
	c.out, c.err = io.Discard, &held
	code := run(args)
	c.out, c.err = out, errOut
	defer func() { _, _ = errOut.Write(held.Bytes()) }()
	if c.plain {
		return code
	}
	target := ""
	if len(pos) > 0 {
		target = pos[0]
	}
	fields := []jsonField{{"command", command}}
	add := func(k string, v any) { fields = append(fields, jsonField{k, v}) }
	failed := code != 0
	outcome := "ok"
	if failed {
		outcome = "failed"
	}
	if strings.HasPrefix(command, "marketplace-") {
		// A failure names the marketplace it was given (never for add,
		// whose argument is a source) before the outcome.
		switch {
		case failed && command != "marketplace-add" && target != "":
			add("marketplace", target)
			add("outcome", outcome)
		case failed:
			add("outcome", outcome)
		default:
			add("outcome", outcome)
			add("marketplace", c.res.marketplace)
		}
	} else {
		add("outcome", outcome)
		if target != "" {
			add("plugin", target)
		} else if command == "disable" {
			add("all", true)
		}
		if c.res.pluginID != "" {
			add("pluginId", c.res.pluginID)
		}
		scope := c.res.scope
		if failed && c.failure != nil && c.failure.Scope != "" {
			scope = c.failure.Scope
		}
		if scope != "" {
			add("scope", scope)
		}
		if c.res.keptData != nil && !failed {
			add("keptData", *c.res.keptData)
		}
	}
	msg := c.last
	if !failed && len(c.said) > 0 {
		msg = strings.Join(c.said, "\n")
	}
	add("message", msg)
	if failed && c.failure != nil {
		if c.failure.Code != "" {
			add("failureCode", c.failure.Code)
		}
		for _, f := range c.failure.More {
			add(f.Key, f.Value)
		}
	}
	fields = append(fields, c.extra...)
	fmt.Fprintln(c.out, encodeFields(fields))
	return code
}

type jsonField struct {
	key   string
	value any
}

// obj is a JSON object with its members in order.
type obj []jsonField

func (o obj) MarshalJSON() ([]byte, error) { return []byte(encodeFields(o)), nil }

// encodeFields writes an object with its members in order, as
// JSON.stringify does (no HTML escapes).
func encodeFields(fields []jsonField) string {
	var b strings.Builder
	b.WriteString("{")
	for i, f := range fields {
		if i > 0 {
			b.WriteString(",")
		}
		b.Write(plainJSON(f.key))
		b.WriteString(":")
		b.Write(plainJSON(f.value))
	}
	b.WriteString("}")
	return b.String()
}

func plainJSON(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimRight(buf.Bytes(), "\n")
}
