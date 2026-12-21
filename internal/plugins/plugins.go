// Package plugins loads sxh plugins: directories with a plugin.json
// manifest bundling commands, skills, agents, hooks, MCP servers, output
// styles, themes and workflows. Plugins are local directories only; nothing here
// installs from the network.
//
// Supply-chain stance: a plugin is inert until enabled, enabling is
// bound to a digest of the plugin's content (a changed plugin must be
// enabled again), and Validate lists every component, every executable
// and every network host the plugin references.
package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/workflow"
)

// ManifestName is the manifest file at the plugin root (a manifest at
// .claude-plugin/plugin.json is accepted for compatibility).
const ManifestName = "plugin.json"

// Scopes.
const (
	ScopeUser    = "user"
	ScopeProject = "project"
)

// Component kinds.
const (
	KindCommand     = "command"
	KindSkill       = "skill"
	KindAgent       = "agent"
	KindHook        = "hook"
	KindMCPServer   = "mcp_server"
	KindOutputStyle = "output_style"
	KindTheme       = "theme"
)

// Kinds lists every component kind in display order.
var Kinds = []string{KindCommand, KindSkill, KindAgent, KindHook, KindMCPServer, KindOutputStyle, KindTheme, KindWorkflow, KindMonitor}

// Limits of a plugin directory.
const (
	maxFiles     = 5000
	maxFileBytes = 4 << 20
)

// PathList is a manifest path field: one string or a list of strings.
type PathList []string

// UnmarshalJSON accepts "dir" and ["a", "b"].
func (p *PathList) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*p = PathList{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return errors.New("must be a path or a list of paths")
	}
	*p = many
	return nil
}

// Manifest is plugin.json.
type Manifest struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`

	// Component locations relative to the plugin directory. Defaults:
	// commands/, skills/, agents/, output-styles/, themes/, workflows/,
	// hooks/hooks.json and .mcp.json. An entry of commands, outputStyles
	// or workflows is a folder or one file (.md, .md, .js).
	Commands     PathList `json:"commands,omitempty"`
	Skills       PathList `json:"skills,omitempty"`
	Agents       PathList `json:"agents,omitempty"`
	OutputStyles PathList `json:"outputStyles,omitempty"`
	Themes       PathList `json:"themes,omitempty"`
	Workflows    PathList `json:"workflows,omitempty"`
	// Hooks and MCPServers are a path or an inline object.
	Hooks      json.RawMessage `json:"hooks,omitempty"`
	MCPServers json.RawMessage `json:"mcpServers,omitempty"`
	// Monitors is a path or an inline array (default
	// monitors/monitors.json; see monitors.go).
	Monitors json.RawMessage `json:"monitors,omitempty"`
	// Experimental holds the experimental components (Claude Code
	// 2.1.129+): themes and monitors belong here; at the top level they
	// still load, and validation warns.
	Experimental struct {
		Themes   PathList        `json:"themes,omitempty"`
		Monitors json.RawMessage `json:"monitors,omitempty"`
		// Evals is the directory of eval cases of `sxh plugin eval`,
		// relative to the plugin root (default evals/); with a list,
		// its first entry.
		Evals PathList `json:"evals,omitempty"`
	} `json:"experimental,omitempty"`

	// Hosts declares the network hosts the plugin contacts ("*.x.com"
	// wildcards allowed). Validate flags every other host it finds.
	Hosts []string `json:"hosts,omitempty"`
	// Network is Claude Code's declaration of the hosts the plugin
	// reaches: {"hosts": [...]} (NetworkHosts).
	Network json.RawMessage `json:"network,omitempty"`

	// Dependencies are the plugins this one needs (deps.go).
	Dependencies []Dependency `json:"dependencies,omitempty"`

	// Informational fields (accepted, not interpreted).
	Author     json.RawMessage `json:"author,omitempty"`
	Homepage   string          `json:"homepage,omitempty"`
	Repository json.RawMessage `json:"repository,omitempty"`
	License    string          `json:"license,omitempty"`
	Keywords   []string        `json:"keywords,omitempty"`
}

// NetworkHosts are the hosts of the manifest's "network" member.
func (m Manifest) NetworkHosts() []string {
	var n struct {
		Hosts []string `json:"hosts"`
	}
	_ = json.Unmarshal(m.Network, &n)
	return n.Hosts
}

// Component is one thing a plugin provides.
type Component struct {
	Kind string `json:"kind"`
	// Name is the namespaced name ("<plugin>:<name>"; MCP servers use
	// "plugin_<plugin>_<server>", the name used in tool names).
	Name string `json:"name"`
	// Path is the defining file.
	Path string `json:"path,omitempty"`
	// Detail is the hook command, the server command line or URL, or a
	// description.
	Detail string `json:"detail,omitempty"`
}

// Plugin is a loaded plugin directory.
type Plugin struct {
	Name         string
	Version      string
	Description  string
	Dir          string
	Scope        string
	ManifestPath string
	Manifest     Manifest
	// Digest identifies the plugin's content (every file's path and
	// SHA-256). Enabling is bound to it.
	Digest string

	Commands     []extensions.Command
	Skills       []extensions.Skill
	Agents       []Component
	OutputStyles []Component
	Themes       []Component
	Hooks        []hooks.Hook
	// HoldsTools are the hook entries that set "holdsTools": true
	// (holdstools.go); the key counts for one official plugin only.
	HoldsTools []HeldHook
	MCPServers []mcp.ServerConfig
	Monitors   []MonitorDecl
	// Workflows are the plugin's named workflows, each
	// "<plugin>:<meta name>" (workflows.go).
	Workflows []workflow.Named

	// Problems are non-fatal findings (unreadable or invalid components).
	Problems []string

	// Marketplace is the marketplace the plugin was installed from (""
	// for a plugin directory placed by hand or given with --plugin-dir).
	Marketplace string
}

// SkillsDirMarketplace is the marketplace name of a plugin loaded from
// a skills directory ("<name>@skills-dir").
const SkillsDirMarketplace = "skills-dir"

// ID is Claude Code's plugin id: "<name>@<marketplace>", or the name
// alone for a plugin without a marketplace.
func (p *Plugin) ID() string {
	if p.Marketplace == "" {
		return p.Name
	}
	return p.Name + "@" + p.Marketplace
}

// DataDirName is the folder of a plugin's ${CLAUDE_PLUGIN_DATA} under
// plugins/data: the id with every character outside [A-Za-z0-9_-] as
// "-" (Claude Code's rule).
func DataDirName(id string) string {
	b := []byte(id)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			b[i] = '-'
		}
	}
	return string(b)
}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ValidName reports whether s is a valid plugin name: lowercase
// letters, digits, "-" and "_".
func ValidName(s string) bool { return nameRE.MatchString(s) && !strings.Contains(s, "__") }

// loadNameRE is the plugin names the loader takes: Claude Code 2.1.353
// loads a name that is not kebab-case ("Kebab_X"; `plugin validate`
// only warns), as each part of a plugin id may use the letters a-z and
// A-Z, digits, ".", "_" and "-", and must start with a letter or digit.
var loadNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func loadableName(s string) bool { return loadNameRE.MatchString(s) && !strings.Contains(s, "__") }

// MCPServerName is the pooled name of a plugin's MCP server.
func MCPServerName(plugin, server string) string {
	return "plugin_" + plugin + "_" + server
}

func findManifest(dir string) (string, error) {
	for _, p := range []string{filepath.Join(dir, ManifestName), filepath.Join(dir, ".claude-plugin", ManifestName)} {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p, nil
		}
	}
	return "", fmt.Errorf("no %s in %s", ManifestName, dir)
}

// confine resolves rel inside dir and rejects paths that leave it
// (absolute paths, "..", symlinks pointing outside).
func confine(dir, rel string) (string, error) {
	if rel == "./" || rel == "." {
		return dir, nil // the plugin directory itself ("skills": ["./"])
	}
	rel = strings.TrimPrefix(rel, "./")
	if rel == "" || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q must be relative to the plugin directory", rel)
	}
	p := filepath.Join(dir, filepath.FromSlash(rel))
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(p)
	if errors.Is(err, os.ErrNotExist) {
		real = filepath.Clean(filepath.Join(root, filepath.FromSlash(rel)))
	} else if err != nil {
		return "", err
	}
	if real != root && !strings.HasPrefix(real, root+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q leaves the plugin directory", rel)
	}
	return p, nil
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// substRoot replaces the plugin-root placeholders in a string.
func substRoot(s, dir string) string {
	for _, v := range []string{"${SXH_PLUGIN_ROOT}", "${CLAUDE_PLUGIN_ROOT}", "$SXH_PLUGIN_ROOT", "$CLAUDE_PLUGIN_ROOT"} {
		s = strings.ReplaceAll(s, v, dir)
	}
	return s
}

// Load reads a plugin directory. An error means the directory is not a
// usable plugin (no or invalid manifest); problems with individual
// components are collected in Plugin.Problems.
func Load(dir, scope string) (*Plugin, error) {
	dir = filepath.Clean(dir)
	mp, err := findManifest(dir)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(mp)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%s: invalid manifest: %w", mp, err)
	}
	// The experimental block wins over the same key at the top level.
	if len(m.Experimental.Themes) > 0 {
		m.Themes = m.Experimental.Themes
	}
	if len(m.Experimental.Monitors) > 0 {
		m.Monitors = m.Experimental.Monitors
	}
	if !loadableName(m.Name) {
		return nil, fmt.Errorf("%s: plugin name %q is invalid (letters, digits, '.', '-' and '_')", mp, m.Name)
	}
	p := &Plugin{
		Name: m.Name, Version: m.Version, Description: m.Description,
		Dir: dir, Scope: scope, ManifestPath: mp, Manifest: m,
	}
	source := "plugin:" + m.Name
	extScope := extensions.ScopeUser
	if scope == ScopeProject {
		extScope = extensions.ScopeProject
	}
	problem := func(format string, a ...any) { p.Problems = append(p.Problems, fmt.Sprintf(format, a...)) }

	// dirs resolves a path list (or its default) to existing, confined
	// directories.
	paths := func(field string, list PathList, def string) []string {
		explicit := len(list) > 0
		if !explicit {
			list = PathList{def}
		}
		var out []string
		for _, rel := range list {
			abs, err := confine(dir, rel)
			if err != nil {
				problem("%s: %v", field, err)
				continue
			}
			if !exists(abs) {
				if explicit {
					problem("%s: %s does not exist", field, rel)
				}
				continue
			}
			out = append(out, abs)
		}
		return out
	}

	var cmdRoots, skillRoots []extensions.Root
	// Claude Code 2.1.353: an entry of commands is a folder, or one
	// command file that ends in lowercase .md, named after the file
	// ("./x/one.md" is "<plugin>:one"); a listed file with another
	// ending never loads (`plugin validate`: "Entry is ignored; …").
	// The entries are read in the manifest's order, and the first one
	// to give a name keeps it. The listed paths replace the default
	// commands/ folder.
	for _, d := range paths("commands", m.Commands, "commands") {
		root := extensions.Root{Dir: d, Scope: extScope, Source: source, Namespace: m.Name}
		if st, err := os.Stat(d); err == nil && !st.IsDir() {
			if !strings.HasSuffix(d, ".md") {
				continue
			}
			root.Dir, root.File = "", d
		}
		cmdRoots = append(cmdRoots, root)
	}
	// Claude Code: the listed skills paths come with the default skills
	// folder, and a listed folder that holds SKILL.md is one skill (the
	// plugin's own folder, "./", is the skill named after the plugin).
	skillPaths := paths("skills", m.Skills, "skills")
	if def := filepath.Join(dir, "skills"); len(m.Skills) > 0 && exists(def) && !slices.Contains(skillPaths, def) {
		skillPaths = append(skillPaths, def)
	}
	for _, d := range skillPaths {
		root := extensions.Root{Dir: d, Scope: extScope, Source: source, Namespace: m.Name}
		if exists(filepath.Join(d, "SKILL.md")) {
			root.Single = filepath.Base(d)
			if filepath.Clean(d) == filepath.Clean(dir) {
				root.Single = m.Name
			}
		}
		skillRoots = append(skillRoots, root)
	}
	var probs []extensions.Problem
	p.Commands, probs = extensions.DiscoverCommands(cmdRoots)
	for _, pr := range probs {
		problem("commands: %s: %s", pr.Path, pr.Message)
	}
	p.Skills, probs = extensions.DiscoverSkills(skillRoots)
	for _, pr := range probs {
		problem("skills: %s: %s", pr.Path, pr.Message)
	}

	// Markdown/JSON file components: one file per component.
	files := func(kind, field string, list PathList, def, ext string) []Component {
		var out []Component
		for _, root := range paths(field, list, def) {
			st, err := os.Stat(root)
			if err != nil {
				continue
			}
			var found []string
			switch {
			case st.IsDir() && kind == KindAgent:
				// Agent folders are read recursively, and the
				// subfolders become part of the ID, as Claude Code's
				// `[plugin, ...namespace, name].join(":")`.
				_ = filepath.WalkDir(root, func(f string, d fs.DirEntry, err error) error {
					if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), ext) {
						found = append(found, f)
					}
					return nil
				})
			case st.IsDir():
				entries, _ := os.ReadDir(root)
				for _, e := range entries {
					if !e.IsDir() && strings.HasSuffix(e.Name(), ext) {
						found = append(found, filepath.Join(root, e.Name()))
					}
				}
			case kind == KindOutputStyle && !strings.HasSuffix(root, ext):
				// Claude Code 2.1.353: a listed file loads only with
				// the lowercase extension (`plugin validate` warns
				// "Entry is ignored; …").
			default:
				found = []string{root}
			}
			sort.Strings(found)
			for _, f := range found {
				name := strings.TrimSuffix(filepath.Base(f), ext)
				ns := ""
				if rel, err := filepath.Rel(root, filepath.Dir(f)); err == nil && rel != "." && st.IsDir() {
					ns = strings.ReplaceAll(filepath.ToSlash(rel), "/", ":") + ":"
				}
				detail := ""
				if b, err := os.ReadFile(f); err == nil && len(b) <= maxFileBytes {
					if ext == ".md" {
						fm, _ := extensions.ParseFrontmatter(string(b))
						if n := fm.Get("name"); n != "" {
							name = n
						}
						detail = fm.Get("description")
					} else {
						var doc struct {
							Name        string `json:"name"`
							Description string `json:"description"`
						}
						if json.Unmarshal(b, &doc) != nil {
							problem("%s: %s is not valid JSON", field, f)
							continue
						}
						detail = doc.Description
					}
				}
				out = append(out, Component{Kind: kind, Name: m.Name + ":" + ns + name, Path: f, Detail: detail})
			}
		}
		return out
	}
	p.Agents = files(KindAgent, "agents", m.Agents, "agents", ".md")
	p.OutputStyles = files(KindOutputStyle, "outputStyles", m.OutputStyles, "output-styles", ".md")
	p.Themes = files(KindTheme, "themes", m.Themes, "themes", ".json")
	p.Workflows = loadWorkflows(m.Name, paths("workflows", m.Workflows, "workflows"))

	// inlineOrFile returns the JSON of a "path or inline object" field
	// and the file it came from.
	inlineOrFile := func(field string, raw json.RawMessage, def string) ([]byte, string) {
		rel := def
		if len(raw) > 0 && string(raw) != "null" {
			var s string
			if json.Unmarshal(raw, &s) != nil {
				return raw, mp // inline object
			}
			rel = s
		}
		abs, err := confine(dir, rel)
		if err != nil {
			problem("%s: %v", field, err)
			return nil, ""
		}
		b, err := os.ReadFile(abs)
		if err != nil {
			if len(raw) > 0 || !errors.Is(err, os.ErrNotExist) {
				problem("%s: %v", field, err)
			}
			return nil, ""
		}
		return b, abs
	}

	if b, src := inlineOrFile("hooks", m.Hooks, "hooks/hooks.json"); b != nil {
		b = withoutModules(b) // the hooks module: modules.go
		key := ""
		var probe map[string]json.RawMessage
		if json.Unmarshal(b, &probe) == nil {
			if _, wrapped := probe["hooks"]; wrapped {
				key = "hooks"
			}
		}
		byEvent, warnings, err := hooks.ParseHooksJSON(b, key)
		for _, w := range warnings {
			problem("hooks: %s: %s", src, w)
		}
		if err != nil {
			problem("hooks: %s: %v", src, err)
		} else {
			p.Hooks = hooks.FromConfig(byEvent, "plugin", source)
			p.HoldsTools = heldHooks(b, key)
			for i := range p.HoldsTools {
				p.HoldsTools[i].Command = substRoot(p.HoldsTools[i].Command, dir)
			}
			for i := range p.Hooks {
				h := &p.Hooks[i]
				if raw := h.Command; substRoot(raw, dir) != raw {
					h.RawCommand = raw
				}
				h.Command = substRoot(h.Command, dir)
				for j := range h.Args {
					h.Args[j] = substRoot(h.Args[j], dir)
				}
				h.Plugin, h.PluginRoot = m.Name, dir
			}
		}
	}

	readFiles := map[string]bool{}
	addServers := func(b []byte, src string) {
		readFiles[src] = true
		// The plugin-root placeholders must be resolved before the
		// generic ${VAR} expansion of server files; the directory is
		// JSON-escaped because it is substituted into raw JSON.
		if esc, err := json.Marshal(dir); err == nil {
			b = []byte(substRoot(string(b), string(esc[1:len(esc)-1])))
		}
		servers, errs := mcp.ParseServers(b, mcp.ScopePlugin, src)
		for _, e := range errs {
			problem("mcpServers: %v", e)
		}
		for _, s := range servers {
			s.Plugin = m.Name
			s.Name = MCPServerName(m.Name, s.Name)
			if !config.ValidMCPServerName(s.Name) {
				problem("mcpServers: server name %q is too long or invalid", s.Name)
				continue
			}
			s.Command = substRoot(s.Command, dir)
			s.URL = substRoot(s.URL, dir)
			for i := range s.Args {
				s.Args[i] = substRoot(s.Args[i], dir)
			}
			for k, v := range s.Env {
				s.Env[k] = substRoot(v, dir)
			}
			if s.Cwd == "" && !s.IsHTTP() {
				s.Cwd = dir
			} else {
				s.Cwd = substRoot(s.Cwd, dir)
			}
			p.MCPServers = append(p.MCPServers, s)
		}
	}
	// addBundle loads an MCPB (.mcpb, .dxt) archive's server (mcpb.go).
	addBundle := func(ref string) {
		b, err := loadMCPB(dir, m.Name, ref)
		if err != nil {
			problem("mcpServers: %v", err)
			return
		}
		name := MCPServerName(m.Name, b.Server)
		if !config.ValidMCPServerName(name) {
			problem("mcpServers: server name %q is too long or invalid", name)
			return
		}
		srv, _ := b.Config(nil)
		p.MCPServers = append(p.MCPServers, mcp.ServerConfig{
			Name: name, Scope: mcp.ScopePlugin, Source: filepath.Join(b.Dir, "manifest.json"), Plugin: m.Name,
			MCPServer: srv, Unexpanded: srv, Bundle: b,
		})
	}
	// mcpServers: a path (a server file or an MCPB archive), an inline
	// object, or an array of those; .mcp.json when absent.
	var list []json.RawMessage
	if json.Unmarshal(m.MCPServers, &list) == nil && len(m.MCPServers) > 0 && m.MCPServers[0] == '[' {
		for i, e := range list {
			var ref string
			switch {
			case json.Unmarshal(e, &ref) == nil && IsMCPBRef(ref):
				addBundle(ref)
			case json.Unmarshal(e, &ref) == nil:
				if b, src := inlineOrFile("mcpServers", e, ".mcp.json"); b != nil {
					addServers(b, src)
				}
			case len(e) > 0 && e[0] == '{':
				addServers(e, mp)
			default:
				problem("mcpServers[%d]: must be a path, an MCPB file or an object", i)
			}
		}
	} else if ref := ""; json.Unmarshal(m.MCPServers, &ref) == nil && IsMCPBRef(ref) {
		addBundle(ref)
	} else if b, src := inlineOrFile("mcpServers", m.MCPServers, ".mcp.json"); b != nil {
		addServers(b, src)
	}

	// plugin.json mcpServers is read in addition to .mcp.json (Claude
	// Code 2.1.351, capture cc-2.1.351/r2-plugopts/mcp-list-optp-*.txt):
	// a server of .mcp.json whose name plugin.json also declares is left
	// out (plugin.json wins).
	if len(m.MCPServers) > 0 && string(m.MCPServers) != "null" {
		if abs, err := confine(dir, ".mcp.json"); err == nil && !readFiles[abs] {
			if b, err := os.ReadFile(abs); err == nil {
				n := len(p.MCPServers)
				have := map[string]bool{}
				for _, s := range p.MCPServers {
					have[s.Name] = true
				}
				addServers(b, abs)
				kept := p.MCPServers[:n]
				for _, s := range p.MCPServers[n:] {
					if !have[s.Name] {
						kept = append(kept, s)
					}
				}
				p.MCPServers = kept
			}
		}
	}

	if b, src := inlineOrFile("monitors", m.Monitors, "monitors/monitors.json"); b != nil {
		decls, probs := parseMonitors(b, dir)
		for _, pr := range probs {
			problem("monitors: %s: %s", src, pr)
		}
		// Claude Code 2.1.351 (capture cc-2.1.351/r2-plugopts/hooks-
		// skills.txt) does not start a monitor that names an option.
		kept := decls[:0]
		for _, d := range decls {
			if strings.Contains(d.Command, "${user_config.") {
				problem("monitors: %s: failed to resolve monitor %q: Monitor %q from plugin %s references ${user_config.*} in its command. The substituted value would be passed to a shell. Monitor commands cannot safely reference ${user_config.*}; have the monitor script read the value from a config file or prompt instead.", src, d.Name, d.Name, m.Name)
				continue
			}
			kept = append(kept, d)
		}
		p.Monitors = kept
	}

	digest, err := digestDir(dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	p.Digest = digest
	return p, nil
}

// walkFiles visits every regular file of a plugin directory (skipping
// VCS and dependency directories) in a stable order.
func walkFiles(dir string, visit func(rel, abs string, info fs.FileInfo) error) error {
	n := 0
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != dir && (d.Name() == ".git" || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		if n++; n > maxFiles {
			return fmt.Errorf("plugin has more than %d files", maxFiles)
		}
		rel, _ := filepath.Rel(dir, p)
		return visit(filepath.ToSlash(rel), p, info)
	})
}

func digestDir(dir string) (string, error) {
	h := sha256.New()
	err := walkFiles(dir, func(rel, abs string, info fs.FileInfo) error {
		f, err := os.Open(abs)
		if err != nil {
			return err
		}
		defer f.Close()
		fh := sha256.New()
		if _, err := io.Copy(fh, f); err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%o\x00%x\n", rel, info.Mode().Perm()&0o111, fh.Sum(nil))
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)[:16]), nil
}

// Components lists everything the plugin provides, every kind included,
// sorted by kind (display order) then name.
func (p *Plugin) Components() []Component {
	var out []Component
	for _, c := range p.Commands {
		out = append(out, Component{Kind: KindCommand, Name: c.Name, Path: c.Path, Detail: c.Description})
	}
	for _, s := range p.Skills {
		out = append(out, Component{Kind: KindSkill, Name: s.Name, Path: s.Path, Detail: s.Description})
	}
	out = append(out, p.Agents...)
	for _, h := range p.Hooks {
		name := p.Name + ":" + h.Event
		if h.Matcher != "" {
			name += "(" + h.Matcher + ")"
		}
		out = append(out, Component{Kind: KindHook, Name: name, Path: p.hookSource(), Detail: h.Command})
	}
	for _, s := range p.MCPServers {
		out = append(out, Component{Kind: KindMCPServer, Name: s.Name, Path: s.Source, Detail: s.Summary()})
	}
	out = append(out, p.OutputStyles...)
	out = append(out, p.Themes...)
	for _, w := range p.Workflows {
		out = append(out, Component{Kind: KindWorkflow, Name: w.Name, Path: w.FilePath, Detail: w.Description})
	}
	for _, d := range p.Monitors {
		out = append(out, Component{Kind: KindMonitor, Name: p.Name + ":" + d.Name, Path: p.monitorSource(), Detail: d.Description})
	}
	order := map[string]int{}
	for i, k := range Kinds {
		order[k] = i
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return order[out[i].Kind] < order[out[j].Kind]
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (p *Plugin) hookSource() string {
	var s string
	if json.Unmarshal(p.Manifest.Hooks, &s) == nil && s != "" {
		return filepath.Join(p.Dir, filepath.FromSlash(s))
	}
	if len(p.Manifest.Hooks) > 0 {
		return p.ManifestPath
	}
	return filepath.Join(p.Dir, "hooks", "hooks.json")
}

func (p *Plugin) monitorSource() string {
	var s string
	if json.Unmarshal(p.Manifest.Monitors, &s) == nil && s != "" {
		return filepath.Join(p.Dir, filepath.FromSlash(s))
	}
	if len(p.Manifest.Monitors) > 0 {
		return p.ManifestPath
	}
	return filepath.Join(p.Dir, "monitors", "monitors.json")
}

// Counts returns the number of components per kind (every kind present,
// zero included).
func (p *Plugin) Counts() map[string]int {
	out := map[string]int{}
	for _, k := range Kinds {
		out[k] = 0
	}
	for _, c := range p.Components() {
		out[c.Kind]++
	}
	return out
}

// Problem is a plugin directory that could not be loaded.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ReservedDirs are the folders of a plugins directory that are not
// plugins: Claude Code's marketplace clones, install cache and plugin
// data live there (internal/plugins/market).
var ReservedDirs = map[string]bool{"cache": true, "data": true, "marketplaces": true, "store": true, "synced": true, "repos": true}

// Discover loads every plugin directory directly under parent
// (".../plugins/<name>/"). A directory whose manifest name differs from
// its directory name is rejected so a plugin cannot take another's
// name. Missing parents are not an error.
func Discover(parent, scope string) ([]*Plugin, []Problem) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil, nil
	}
	var out []*Plugin
	var problems []Problem
	for _, e := range entries {
		dir := filepath.Join(parent, e.Name())
		if st, err := os.Stat(dir); err != nil || !st.IsDir() || strings.HasPrefix(e.Name(), ".") || ReservedDirs[e.Name()] {
			continue
		}
		p, err := Load(dir, scope)
		if err != nil {
			problems = append(problems, Problem{Path: dir, Message: err.Error()})
			continue
		}
		if p.Name != e.Name() {
			problems = append(problems, Problem{Path: dir, Message: fmt.Sprintf("manifest name %q does not match the directory name %q", p.Name, e.Name())})
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, problems
}
