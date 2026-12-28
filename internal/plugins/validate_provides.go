package plugins

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/extensions"
)

// What `plugin validate` lists under "Provides:", "Runs:" and the
// "Hosts" lines, and its README advice, as Claude Code 2.1.353 prints
// them (captures/cc-2.1.353/plugin-validate-more) and its --json
// gives them ("provides", "runs", "hosts", "advice").

// ProvidedHook is one hook the plugin's hooks file declares.
type ProvidedHook struct {
	Event   string `json:"event"`
	Matcher string `json:"matcher,omitempty"`
	Type    string `json:"type"`
	Command string `json:"command,omitempty"`
	URL     string `json:"url,omitempty"`
	Prompt  string `json:"prompt,omitempty"`
}

// ProvidedServer is one MCP server.
type ProvidedServer struct {
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	Target string   `json:"target"`
	Args   []string `json:"args,omitempty"`
}

// ProvidedProcess is a language server or a monitor.
type ProvidedProcess struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

// ProvidedModule is a hooks module, by its path in the plugin
// ("hooks/register.js").
type ProvidedModule struct {
	Path string `json:"path"`
}

// Provides is what the plugin brings, by kind.
type Provides struct {
	Modules      []ProvidedModule  `json:"modules"`
	Hooks        []ProvidedHook    `json:"hooks"`
	MCPServers   []ProvidedServer  `json:"mcpServers"`
	LSPServers   []ProvidedProcess `json:"lspServers"`
	Monitors     []ProvidedProcess `json:"monitors"`
	Skills       []string          `json:"skills"`
	Commands     []string          `json:"commands"`
	Agents       []string          `json:"agents"`
	OutputStyles []string          `json:"outputStyles"`
	Themes       []string          `json:"themes"`
	Workflows    []string          `json:"workflows"`
	Bin          []string          `json:"bin"`
}

// NamedEnv is a server and the names of the environment it is given.
type NamedEnv struct {
	Name string   `json:"name"`
	Env  []string `json:"env"`
}

// NamedCommand is a component and a command it runs.
type NamedCommand struct {
	Name    string `json:"name"`
	Command string `json:"command"`
}

// SkillHook is a hook a skill's frontmatter declares.
type SkillHook struct {
	Name string       `json:"name"`
	Hook ProvidedHook `json:"hook"`
}

// OptionDefault is a server that reads an option with a default.
type OptionDefault struct {
	Name   string `json:"name"`
	Option string `json:"option"`
}

// Runs is what runs on the user's computer beyond the components.
type Runs struct {
	MCPServerEnv        []NamedEnv      `json:"mcpServerEnv"`
	MCPHeadersHelpers   []NamedCommand  `json:"mcpHeadersHelpers"`
	MCPBundlesNotListed []string        `json:"mcpBundlesNotListed"`
	LSPServerEnv        []NamedEnv      `json:"lspServerEnv"`
	SkillHooks          []SkillHook     `json:"skillHooks"`
	InlineShell         []NamedCommand  `json:"inlineShell"`
	SubagentStatusLine  []string        `json:"subagentStatusLine"`
	OptionDefaults      []OptionDefault `json:"optionDefaults"`
}

// HostSource says where a host was seen.
type HostSource struct {
	Type    string `json:"type"` // declared, hook, mcp
	Name    string `json:"name,omitempty"`
	Event   string `json:"event,omitempty"`
	Matcher string `json:"matcher,omitempty"`
}

// NamedHost is a host the plugin names.
type NamedHost struct {
	Host    string       `json:"host"`
	Sources []HostSource `json:"sources"`
}

// UnreadPart is a part whose hosts cannot be read: it runs a process.
type UnreadPart struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// HostsReport is the "hosts" member of Claude Code's report.
type HostsReport struct {
	Named    []NamedHost  `json:"named"`
	Unread   []UnreadPart `json:"unread"`
	Declared struct {
		Plugin  bool     `json:"plugin"`
		Servers []string `json:"servers"`
	} `json:"declared"`
}

// Advice is a remark that does not change the verdict.
type Advice struct {
	File        string `json:"file"`
	Message     string `json:"message"`
	InstallLine string `json:"installLine"`
}

// rawHooks reads the plugin's hooks (hooks/hooks.json, the manifest's
// path or inline object) in the file's order.
func rawHooks(dir string, keys map[string]json.RawMessage) []ProvidedHook {
	var docs [][]byte
	add := func(rel string) {
		if abs, err := confine(dir, rel); err == nil {
			if b, err := os.ReadFile(abs); err == nil {
				docs = append(docs, b)
			}
		}
	}
	switch raw := keys["hooks"]; zodType(raw) {
	case "object":
		docs = append(docs, raw)
	case "string", "array":
		for _, rel := range listedStrings(raw) {
			add(rel)
		}
	default:
		add("hooks/hooks.json")
	}
	var out []ProvidedHook
	for _, b := range docs {
		var top map[string]json.RawMessage
		if json.Unmarshal(b, &top) != nil {
			continue
		}
		events := b
		if inner, ok := top["hooks"]; ok {
			events = inner
		}
		var byEvent map[string]json.RawMessage
		if json.Unmarshal(events, &byEvent) != nil {
			continue
		}
		for _, ev := range orderedKeys(events) {
			if !hookEvent(ev) {
				continue
			}
			var matchers []struct {
				Matcher string           `json:"matcher"`
				Hooks   []map[string]any `json:"hooks"`
			}
			if json.Unmarshal(byEvent[ev], &matchers) != nil {
				continue
			}
			for _, m := range matchers {
				for _, h := range m.Hooks {
					out = append(out, providedHook(ev, m.Matcher, h))
				}
			}
		}
	}
	return out
}

func providedHook(ev, matcher string, h map[string]any) ProvidedHook {
	ph := ProvidedHook{Event: ev, Matcher: matcher}
	ph.Type, _ = h["type"].(string)
	if ph.Type == "" {
		ph.Type = "command"
	}
	ph.Command, _ = h["command"].(string)
	ph.URL, _ = h["url"].(string)
	ph.Prompt, _ = h["prompt"].(string)
	return ph
}

// quoted is a value as Claude Code prints it: as a JSON string when it
// holds a space, a quote or a control character, else as it is.
func quoted(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\n\r\"\\") {
		b, _ := json.Marshal(s)
		return string(b)
	}
	return s
}

func compactJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Line is the hook as Claude Code lists it: event, matcher, type and
// what it runs or reaches.
func (h ProvidedHook) Line() string {
	parts := []string{h.Event}
	if h.Matcher != "" {
		parts = append(parts, h.Matcher)
	}
	parts = append(parts, h.Type)
	switch {
	case h.Command != "":
		parts = append(parts, quoted(h.Command))
	case h.URL != "":
		parts = append(parts, quoted(h.URL))
	case h.Prompt != "":
		parts = append(parts, quoted(h.Prompt))
	}
	return strings.Join(parts, " ")
}

// rawServer is an MCP server as declared, with its environment's names
// in the file's order.
type rawServer struct {
	name    string
	def     map[string]any
	envKeys []string
}

// rawServers reads the plugin's MCP servers as declared: the manifest's
// inline object, its listed files, else .mcp.json.
func rawServers(dir string, keys map[string]json.RawMessage) []rawServer {
	var docs [][]byte
	read := func(rel string) {
		if IsMCPBRef(rel) {
			return
		}
		if abs, err := confine(dir, rel); err == nil {
			if b, err := os.ReadFile(abs); err == nil {
				docs = append(docs, b)
			}
		}
	}
	raw := keys["mcpServers"]
	switch zodType(raw) {
	case "object":
		docs = append(docs, raw)
		read(".mcp.json")
	case "string":
		var s string
		_ = json.Unmarshal(raw, &s)
		read(s)
	case "array":
		var list []json.RawMessage
		_ = json.Unmarshal(raw, &list)
		for _, e := range list {
			var s string
			if json.Unmarshal(e, &s) == nil {
				read(s)
			} else if zodType(e) == "object" {
				docs = append(docs, e)
			}
		}
	default:
		read(".mcp.json")
	}
	seen := map[string]bool{}
	var out []rawServer
	for _, b := range docs {
		servers := json.RawMessage(b)
		var top map[string]json.RawMessage
		if json.Unmarshal(b, &top) != nil {
			continue
		}
		if inner, ok := top["mcpServers"]; ok {
			servers = inner
		}
		var byName map[string]json.RawMessage
		if json.Unmarshal(servers, &byName) != nil {
			continue
		}
		for _, name := range orderedKeys(servers) {
			var def map[string]any
			if seen[name] || json.Unmarshal(byName[name], &def) != nil {
				continue
			}
			seen[name] = true
			var env struct {
				Env json.RawMessage `json:"env"`
			}
			_ = json.Unmarshal(byName[name], &env)
			out = append(out, rawServer{name: name, def: def, envKeys: orderedKeys(env.Env)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func stringList(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// rawLSPServers reads the manifest's lspServers (inline or a file).
func rawLSPServers(dir string, keys map[string]json.RawMessage) []rawServer {
	raw := keys["lspServers"]
	var doc []byte
	switch zodType(raw) {
	case "object":
		doc = raw
	case "string":
		var s string
		_ = json.Unmarshal(raw, &s)
		if abs, err := confine(dir, s); err == nil {
			doc, _ = os.ReadFile(abs)
		}
	}
	var byName map[string]json.RawMessage
	if json.Unmarshal(doc, &byName) != nil {
		return nil
	}
	var out []rawServer
	for _, name := range orderedKeys(doc) {
		var def map[string]any
		if json.Unmarshal(byName[name], &def) != nil {
			continue
		}
		var env struct {
			Env json.RawMessage `json:"env"`
		}
		_ = json.Unmarshal(byName[name], &env)
		out = append(out, rawServer{name: name, def: def, envKeys: orderedKeys(env.Env)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

var userConfigRef = regexp.MustCompile(`\$\{user_config\.([A-Za-z0-9_]+)\}`)

// hostOfURL is the host of a URL a hook or server reaches.
func hostOfURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// buildProvides fills r.Provides, r.Runs and r.HostsReport for a plugin
// that loaded.
func buildProvides(r *Report, p *Plugin, keys map[string]json.RawMessage) {
	pv := &Provides{Modules: []ProvidedModule{}, Hooks: []ProvidedHook{}, MCPServers: []ProvidedServer{}, LSPServers: []ProvidedProcess{},
		Monitors: []ProvidedProcess{}, Skills: []string{}, Commands: []string{}, Agents: []string{}, OutputStyles: []string{},
		Themes: []string{}, Workflows: []string{}, Bin: append([]string{}, r.Bin...)}
	runs := &Runs{MCPServerEnv: []NamedEnv{}, MCPHeadersHelpers: []NamedCommand{}, MCPBundlesNotListed: []string{},
		LSPServerEnv: []NamedEnv{}, SkillHooks: []SkillHook{}, InlineShell: []NamedCommand{}, SubagentStatusLine: []string{},
		OptionDefaults: []OptionDefault{}}
	hr := &HostsReport{Named: []NamedHost{}, Unread: []UnreadPart{}}
	if mod, err := HooksModule(p); err == nil && mod != "" {
		if rel, err := filepath.Rel(p.Dir, mod); err == nil {
			pv.Modules = append(pv.Modules, ProvidedModule{Path: filepath.ToSlash(rel)})
		}
	}
	hr.Declared.Servers = []string{}
	named := map[string][]HostSource{}
	addHost := func(h string, src HostSource) {
		if h != "" {
			named[h] = append(named[h], src)
		}
	}
	unread := func(kind, name string) {
		hr.Unread = append(hr.Unread, UnreadPart{Kind: kind, Name: name, Reason: "process"})
	}

	var network struct {
		Hosts []string `json:"hosts"`
	}
	if json.Unmarshal(keys["network"], &network) == nil && network.Hosts != nil {
		hr.Declared.Plugin = true
		for _, h := range network.Hosts {
			addHost(strings.ToLower(h), HostSource{Type: "declared"})
		}
	}

	pv.Hooks = append(pv.Hooks, rawHooks(p.Dir, keys)...)
	lastEvent := ""
	for _, h := range pv.Hooks {
		if h.Type == "http" {
			addHost(hostOfURL(h.URL), HostSource{Type: "hook", Event: h.Event, Matcher: h.Matcher})
		}
		if h.Type == "command" && h.Event != lastEvent {
			unread("hooks", h.Event)
			lastEvent = h.Event
		}
	}

	var options map[string]struct {
		Default any `json:"default"`
	}
	_ = json.Unmarshal(keys["userConfig"], &options)
	for _, s := range rawServers(p.Dir, keys) {
		typ, _ := s.def["type"].(string)
		if typ == "" {
			typ = "stdio"
		}
		srv := ProvidedServer{Name: s.name, Type: typ}
		if typ == "stdio" {
			srv.Target, _ = s.def["command"].(string)
			srv.Args = stringList(s.def["args"])
			unread("mcpServers", s.name)
			if len(s.envKeys) > 0 {
				runs.MCPServerEnv = append(runs.MCPServerEnv, NamedEnv{Name: s.name, Env: s.envKeys})
			}
		} else {
			srv.Target, _ = s.def["url"].(string)
			addHost(hostOfURL(srv.Target), HostSource{Type: "mcp", Name: s.name})
		}
		if helper, ok := s.def["headersHelper"].(string); ok && helper != "" {
			runs.MCPHeadersHelpers = append(runs.MCPHeadersHelpers, NamedCommand{Name: s.name, Command: helper})
		}
		refs := map[string]bool{}
		b, _ := json.Marshal(s.def)
		for _, m := range userConfigRef.FindAllStringSubmatch(string(b), -1) {
			if o, ok := options[m[1]]; ok && o.Default != nil && !refs[m[1]] {
				refs[m[1]] = true
				runs.OptionDefaults = append(runs.OptionDefaults, OptionDefault{Name: s.name, Option: m[1]})
			}
		}
		pv.MCPServers = append(pv.MCPServers, srv)
	}
	for _, s := range rawLSPServers(p.Dir, keys) {
		cmd, _ := s.def["command"].(string)
		pv.LSPServers = append(pv.LSPServers, ProvidedProcess{Name: s.name, Command: cmd, Args: stringList(s.def["args"])})
		unread("lspServers", s.name)
		if len(s.envKeys) > 0 {
			runs.LSPServerEnv = append(runs.LSPServerEnv, NamedEnv{Name: s.name, Env: s.envKeys})
		}
	}
	for _, m := range p.Monitors {
		pv.Monitors = append(pv.Monitors, ProvidedProcess{Name: m.Name, Command: unsubstRoot(m.Command, p.Dir)})
		unread("monitors", m.Name)
	}
	var shells []NamedCommand
	addShell := func(name, body string) {
		for _, seg := range extensions.SplitShell(body) {
			if seg.Shell {
				shells = append(shells, NamedCommand{Name: name, Command: strings.TrimSpace(seg.Text)})
			}
		}
	}
	for _, s := range p.Skills {
		pv.Skills = append(pv.Skills, s.Name)
		unread("skills", s.Name)
		addShell(s.Name, s.Body)
		var byEvent map[string][]struct {
			Matcher string           `json:"matcher"`
			Hooks   []map[string]any `json:"hooks"`
		}
		if json.Unmarshal(s.Hooks, &byEvent) == nil {
			for _, ev := range orderedKeys(s.Hooks) {
				for _, m := range byEvent[ev] {
					for _, h := range m.Hooks {
						runs.SkillHooks = append(runs.SkillHooks, SkillHook{Name: s.Name, Hook: providedHook(ev, m.Matcher, h)})
					}
				}
			}
		}
	}
	for _, c := range p.Commands {
		pv.Commands = append(pv.Commands, c.Name)
		unread("commands", c.Name)
		addShell(c.Name, c.Body)
	}
	sort.SliceStable(shells, func(i, j int) bool { return shells[i].Name < shells[j].Name })
	runs.InlineShell = append(runs.InlineShell, shells...)
	for _, a := range p.Agents {
		pv.Agents = append(pv.Agents, a.Name)
	}
	for _, o := range p.OutputStyles {
		pv.OutputStyles = append(pv.OutputStyles, o.Name)
	}
	for _, t := range p.Themes {
		pv.Themes = append(pv.Themes, t.Name)
	}
	for _, w := range p.Workflows {
		pv.Workflows = append(pv.Workflows, w.Name)
	}
	for _, b := range pv.Bin {
		unread("bin", b)
	}
	hosts := make([]string, 0, len(named))
	for h := range named {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	for _, h := range hosts {
		hr.Named = append(hr.Named, NamedHost{Host: h, Sources: named[h]})
	}
	r.Provides, r.Runs, r.HostsReport = pv, runs, hr
}

// unsubstRoot puts the plugin-root placeholder back where the loader
// filled in the plugin's folder.
func unsubstRoot(s, dir string) string {
	return strings.ReplaceAll(s, dir, "${CLAUDE_PLUGIN_ROOT}")
}

// ProvidesLines are the "Provides:" rows, "<kind>: <item>".
func (pv *Provides) Lines() []string {
	if pv == nil {
		return nil
	}
	var out []string
	add := func(kind string, items ...string) {
		for _, it := range items {
			out = append(out, kind+": "+it)
		}
	}
	for _, m := range pv.Modules {
		add("modules", m.Path)
	}
	for _, h := range pv.Hooks {
		add("hooks", h.Line())
	}
	for _, s := range pv.MCPServers {
		line := s.Name + " " + s.Type + " " + quoted(s.Target)
		if len(s.Args) > 0 {
			line += " " + compactJSON(s.Args)
		}
		add("mcpServers", line)
	}
	for _, s := range pv.LSPServers {
		line := s.Name + " " + quoted(s.Command)
		if len(s.Args) > 0 {
			line += " " + compactJSON(s.Args)
		}
		add("lspServers", line)
	}
	for _, m := range pv.Monitors {
		add("monitors", m.Name+" "+quoted(m.Command))
	}
	add("skills", pv.Skills...)
	add("commands", pv.Commands...)
	add("agents", pv.Agents...)
	add("outputStyles", pv.OutputStyles...)
	add("themes", pv.Themes...)
	add("workflows", pv.Workflows...)
	add("bin", pv.Bin...)
	return out
}

// Lines are the "Runs:" rows.
func (r *Runs) Lines() []string {
	if r == nil {
		return nil
	}
	var out []string
	for _, e := range r.MCPServerEnv {
		out = append(out, "mcpServerEnv: "+e.Name+" "+compactJSON(e.Env))
	}
	for _, h := range r.MCPHeadersHelpers {
		out = append(out, "mcpHeadersHelpers: "+h.Name+" "+quoted(h.Command))
	}
	for _, b := range r.MCPBundlesNotListed {
		out = append(out, "mcpBundlesNotListed: "+b)
	}
	for _, e := range r.LSPServerEnv {
		out = append(out, "lspServerEnv: "+e.Name+" "+compactJSON(e.Env))
	}
	for _, h := range r.SkillHooks {
		out = append(out, "skillHooks: "+h.Name+" "+h.Hook.Line())
	}
	for _, s := range r.InlineShell {
		out = append(out, "inlineShell: "+s.Name+" "+quoted(s.Command))
	}
	for _, s := range r.SubagentStatusLine {
		out = append(out, "subagentStatusLine: "+s)
	}
	for _, o := range r.OptionDefaults {
		out = append(out, "optionDefaults: "+o.Name+" "+o.Option)
	}
	return out
}

// unreadKinds is the order of the "Hosts not read for" counts.
var unreadKinds = []string{"hooks", "mcpServers", "lspServers", "monitors", "skills", "commands", "agents", "bin"}

// Lines are the "Hosts: …", "Hosts not read for: …" and "Hosts not
// declared: …" lines.
func (h *HostsReport) Lines() []string {
	if h == nil {
		return nil
	}
	var out []string
	if len(h.Named) > 0 {
		names := make([]string, 0, len(h.Named))
		for _, n := range h.Named {
			declared := false
			for _, s := range n.Sources {
				declared = declared || s.Type == "declared"
			}
			if declared {
				names = append(names, n.Host+" (declared)")
			} else {
				names = append(names, n.Host)
			}
		}
		out = append(out, "Hosts: "+strings.Join(names, ", "))
	}
	if len(h.Unread) > 0 {
		count := map[string]int{}
		for _, u := range h.Unread {
			count[u.Kind]++
		}
		var parts []string
		for _, k := range unreadKinds {
			if count[k] > 0 {
				parts = append(parts, fmt.Sprintf("%s (%d)", k, count[k]))
			}
		}
		out = append(out, "Hosts not read for: "+strings.Join(parts, ", "))
	}
	if !h.Declared.Plugin && len(h.Named)+len(h.Unread) > 0 {
		out = append(out, `Hosts not declared: list what these parts reach under "network.hosts" in plugin.json`)
	}
	return out
}

// readmeAdvice is Claude Code's advice for a README in the plugin
// folder that has no line installing the plugin from a marketplace.
func readmeAdvice(p *Plugin) []Advice {
	name := findFile(p.Dir, func(n string) bool { return strings.EqualFold(n, "README.md") })
	if name == "" {
		return []Advice{}
	}
	file := filepath.Join(p.Dir, name)
	b, err := os.ReadFile(file)
	if err != nil {
		return []Advice{}
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		for i := 0; i+2 < len(f); i++ {
			if f[i] == "/plugin" || strings.HasSuffix(f[i], "plugin") {
				if f[i+1] == "install" && (f[i+2] == p.Name || strings.HasPrefix(f[i+2], p.Name+"@")) {
					return []Advice{}
				}
			}
		}
	}
	return []Advice{{
		File:        file,
		Message:     fmt.Sprintf(`This README has no line that installs %q from a marketplace. Add the install line, which works in one step on Claude Code 2.1.275 or later. Validate the folder that holds its marketplace.json to have <owner>/<repo> filled in, and the name its marketplace lists it under.`, p.Name),
		InstallLine: "/plugin install " + p.Name + " --marketplace <owner>/<repo>",
	}}
}
