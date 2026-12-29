// Package plugins is the /plugin dialog (requirements CMD-38, EXT-14,
// EXT-16) as Claude Code draws it: "Plugins" with the tabs Discover,
// Installed, Marketplaces and Errors (N) (market.go has the two
// marketplace tabs, captured from 2.1.339). Installed searches the plugins ("⌕ Search
// installed items…") grouped as "Needs attention", "Project" and "User",
// with the session's MCP servers and skills (installed.go);
// a plugin's view lists every component, what would run with the user's
// rights and the network hosts, with Enable/Disable plugin and Uninstall.
// Enabling goes through a trust prompt that shows all of that and sends
// the digest the user reviewed, so sxh-daemon refuses when the files
// changed since. Errors lists what failed to load, ending with "No plugin
// errors". Data: plugin.list, mcp.list, skills.list (docs/protocol/extensions.md).
package plugins

import (
	"time"

	"encoding/json"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "plugin"

// Component is one component of a plugin.
type Component struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Detail string `json:"detail"`
}

// Host is a network host a plugin reaches.
type Host struct {
	Host     string   `json:"host"`
	Declared bool     `json:"declared"`
	Where    []string `json:"where"`
}

// Texts is a list of messages. The protocol document does not fix the
// element shape of a plugin's problems, errors and warnings, so both
// plain strings and {path, message} objects are accepted.
type Texts []string

func (t *Texts) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*t = nil
	for _, r := range raw {
		var s string
		if json.Unmarshal(r, &s) == nil {
			*t = append(*t, s)
			continue
		}
		var o struct {
			Path    string `json:"path"`
			Message string `json:"message"`
		}
		if json.Unmarshal(r, &o) == nil && (o.Path != "" || o.Message != "") {
			*t = append(*t, strings.TrimPrefix(o.Path+": "+o.Message, ": "))
			continue
		}
		*t = append(*t, string(r))
	}
	return nil
}

// Contents is what a plugin directory holds (shared by PluginInfo and the
// plugin.validate result).
type Contents struct {
	Name            string         `json:"name"`
	Version         string         `json:"version"`
	Description     string         `json:"description"`
	Digest          string         `json:"digest"`
	Components      []Component    `json:"components"`
	Counts          map[string]int `json:"counts"`
	Executables     []string       `json:"executables"`
	Hosts           []Host         `json:"hosts"`
	UndeclaredHosts []string       `json:"undeclared_hosts"`
}

// Plugin is the protocol's PluginInfo.
type Plugin struct {
	Contents
	// ID is "<name>@<marketplace>" for a marketplace plugin.
	ID            string `json:"id"`
	Marketplace   string `json:"marketplace"`
	Scope         string `json:"scope"`
	Dir           string `json:"dir"`
	Status        string `json:"status"`
	EnabledDigest string `json:"enabled_digest"`
	Problems      Texts  `json:"problems"`
	// Policy is "allowed" or "blocked" under a managed plugin policy.
	Policy       string `json:"policy"`
	PolicyReason string `json:"policy_reason"`
	// UsageCount, LastUsedAt (unix ms) and LastUsedNumStartups are the
	// plugin's pluginUsage entry (feature plugin_usage).
	UsageCount          int   `json:"usage_count"`
	LastUsedAt          int64 `json:"last_used_at"`
	LastUsedNumStartups int   `json:"last_used_num_startups"`
	// Options: the plugin declares userConfig options; OptionServers are
	// its MCPB servers with options (feature plugin_options).
	Options       bool     `json:"options"`
	OptionServers []string `json:"option_servers"`
}

// HeaderTabs is a copy of the dialog's tab header (drawn above the
// options dialog).
func (d *Dialog) HeaderTabs() *dialogs.Tabs {
	if d.Tabs == nil {
		return nil
	}
	t := *d.Tabs
	t.Labels = append([]string(nil), d.Tabs.Labels...)
	return &t
}

// OptionID is how plugin.options.get names the plugin.
func (p Plugin) OptionID() string {
	if p.ID != "" {
		return p.ID
	}
	return p.Name
}

// Policy is the managed plugin policy of plugin.list (EXT-14).
type Policy struct {
	Source    string   `json:"source"`
	AllowList bool     `json:"allow_list"`
	Allowed   []string `json:"allowed"`
	Blocked   []string `json:"blocked"`
	Error     string   `json:"error"`
}

// summary words the policy for the list's notes.
func (p Policy) summary() string {
	src := kit.Clean(p.Source)
	switch {
	case p.Error != "":
		return "Managed plugin policy " + src + " cannot be read (" + kit.Clean(p.Error) + "): no plugin can be enabled until an administrator fixes it."
	case p.AllowList && len(p.Allowed) == 0:
		return "Managed plugin policy (" + src + "): no plugin may be enabled."
	case p.AllowList:
		return "Managed plugin policy (" + src + "): only " + kit.Clean(strings.Join(p.Allowed, ", ")) + " may be enabled."
	}
	return "Managed plugin policy (" + src + "): " + kit.Clean(strings.Join(p.Blocked, ", ")) + " may not be enabled."
}

// List is the plugin.list result.
type List struct {
	kit.State
	Plugins  []Plugin      `json:"plugins"`
	Problems []kit.Problem `json:"problems"`
	Policy   *Policy       `json:"policy"`
	// Marketplaces are the configured marketplaces (Discover and
	// Marketplaces tabs).
	Marketplaces []Marketplace `json:"marketplaces"`
	// NumStartups is the client's start count (feature plugin_usage).
	NumStartups int `json:"num_startups"`
	// TrustMessage is the administrator's text after the trust warning
	// (the managed setting pluginTrustMessage).
	TrustMessage string `json:"trust_message"`
}

// Validation is the plugin.validate result.
type Validation struct {
	Contents
	Path     string `json:"path"`
	Valid    bool   `json:"valid"`
	Errors   Texts  `json:"errors"`
	Warnings Texts  `json:"warnings"`
	// Text is the daemon's report in Claude Code's session layout
	// (`/plugin validate` in a session, 2.1.353), when it sends one.
	Text string `json:"text,omitempty"`
}

// Intents.
type (
	// Enable asks for plugin.enable with the digest the user reviewed.
	Enable struct{ Name, Scope, Digest string }
	// Disable asks for plugin.disable.
	Disable struct{ Name, Scope string }
	// Uninstall asks for plugin.uninstall.
	Uninstall struct{ Name, Scope string }
	// ConfigureOptions asks for the options dialog of a plugin (Servers
	// empty: its userConfig options; else its MCPB servers', one after
	// another).
	ConfigureOptions struct {
		Plugin  Plugin
		Servers []string
	}
	// Refresh asks the app to read plugin.list again.
	Refresh struct{}
	// Install asks for plugin.install of the marketplace plugins IDs
	// ("name@marketplace") in Scope.
	Install struct {
		IDs   []string
		Scope string
	}
	// AddMarketplace asks the app for the "Add marketplace" field.
	AddMarketplace struct{}
	// UpdateMarketplace and RemoveMarketplace ask for
	// plugin.marketplace.update and .remove.
	UpdateMarketplace struct{ Name string }
	RemoveMarketplace struct{ Name string }
	// SetAutoUpdate asks for plugin.marketplace.update with auto_update.
	SetAutoUpdate struct {
		Name string
		On   bool
	}
)

var kindNouns = []struct{ kind, noun string }{
	{"command", "command"}, {"skill", "skill"}, {"agent", "agent"}, {"hook", "hook"},
	{"mcp_server", "MCP server"}, {"output_style", "output style"}, {"theme", "theme"}, {"monitor", "monitor"},
}

func kindNoun(kind string) string {
	for _, k := range kindNouns {
		if k.kind == kind {
			return k.noun
		}
	}
	return strings.ReplaceAll(kit.Clean(kind), "_", " ")
}

// CountSummary words the non-zero component counts ("1 command · 1 hook").
func (c Contents) CountSummary() string {
	var parts []string
	seen := map[string]bool{}
	for _, k := range kindNouns {
		seen[k.kind] = true
		if n := c.Counts[k.kind]; n > 0 {
			parts = append(parts, kit.Plural(n, k.noun))
		}
	}
	var other []string
	for k, n := range c.Counts {
		if !seen[k] && n > 0 {
			other = append(other, k)
		}
	}
	sort.Strings(other)
	for _, k := range other {
		parts = append(parts, kit.Plural(c.Counts[k], kindNoun(k)))
	}
	return strings.Join(parts, " · ")
}

func (c Contents) title() string {
	return strings.TrimSpace(kit.Clean(c.Name) + " " + kit.Clean(c.Version))
}

// review lists everything a plugin contains: every component, what would
// run with the user's rights, and the network hosts.
func (c Contents) review(env dialogs.Env, w int) []string {
	th := env.Theme
	var out []string
	section := func(name string, n int) {
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, kit.Section(env, name, n))
	}
	section("Components", len(c.Components))
	for _, x := range c.Components {
		out = append(out, kit.Item(env, kindNoun(x.Kind)+" "+x.Name, x.Detail, w))
	}
	if len(c.Components) == 0 {
		out = append(out, "    "+kit.Dim(env, "none"))
	}
	section("Runs with your rights", len(c.Executables))
	for _, x := range c.Executables {
		out = append(out, kit.Item(env, x, "", w))
	}
	if len(c.Executables) == 0 {
		out = append(out, "    "+kit.Dim(env, "nothing"))
	}
	if len(c.Hosts) > 0 {
		section("Network hosts", len(c.Hosts))
		for _, h := range c.Hosts {
			state := "declared"
			if !h.Declared {
				state = "not declared"
			}
			out = append(out, kit.Item(env, h.Host, kit.Join(state, kit.Clean(strings.Join(h.Where, ", "))), w))
		}
	}
	if len(c.UndeclaredHosts) > 0 {
		section("Undeclared hosts", len(c.UndeclaredHosts))
		for _, h := range c.UndeclaredHosts {
			out = append(out, "    "+th.Render(theme.Error, term.Truncate(kit.Clean(h), max(w-4, 4))))
		}
	}
	return out
}

func texts(env dialogs.Env, w int, tok theme.Token, t Texts) []string {
	var out []string
	for _, x := range t {
		for i, l := range term.WrapIndent(term.Sanitize(x, term.Prose), max(w, 12), "  "+env.Glyphs.Prompt+" ", "    ") {
			if i == 0 {
				l = "  " + env.Theme.Render(tok, env.Glyphs.Prompt) + strings.TrimPrefix(l, "  "+env.Glyphs.Prompt)
			}
			out = append(out, l)
		}
	}
	return out
}

func shortDigest(d string) string {
	d = kit.Clean(d)
	if len(d) > 12 {
		return d[:12] + "…"
	}
	return d
}

// Dialog is the /plugin pane.
type Dialog struct {
	*kit.Browser
	list List
	// onMarket is the marketplace the Marketplaces cursor is on.
	onMarket string
	// picked are the Discover rows ticked with Space ("name@marketplace").
	picked map[string]bool
	// inst are the MCP servers and skills of the Installed tab.
	inst installed
	// mods are the session's loaded mods; builtinOff the built-ins
	// switched off (builtin.go).
	mods       []string
	builtinOff map[string]bool
	// modsOff are the plugins whose hooks module is not running, by
	// name; modNotes the guard's note of each loaded mod.
	modsOff  map[string]ModOff
	modNotes map[string]string
	// guard: the built-in guard is seated (its row in Built-in);
	// rowsEnv is the env of the last rows drawn, for the hint.
	guard   bool
	rowsEnv *dialogs.Env
	// enterAt is when the last Enter came (the one that ran /plugin, then
	// each one after it), zero after any other key (heldEnter).
	enterAt time.Time
}

// heldEnterWindow: Claude Code 2.1.353 (D353-48, captures/cc-2.1.353/
// plugin-held-enter) ignores an Enter that comes within about 0.7 s of
// the Enter before it in /plugin, counting the one that ran the
// command, so holding Enter after /plugin neither opens nor installs
// the first plugin; each ignored Enter starts the wait again, any other
// key ends it, and an Enter after the wait acts.
const heldEnterWindow = 680 * time.Millisecond

// OpenedBy records the time of the Enter that ran /plugin.
func (d *Dialog) OpenedBy(enter time.Time) { d.enterAt = enter }

// heldEnter reports an Enter to ignore, and records it.
func (d *Dialog) heldEnter(now time.Time) bool {
	// Keys read from a terminal come at distinct times; a clock that
	// did not move (a pinned test clock) has no time between keys to
	// measure, so it holds nothing back.
	held := !d.enterAt.IsZero() && now.After(d.enterAt) && now.Sub(d.enterAt) < heldEnterWindow
	d.enterAt = now
	return held
}

// New builds the dialog over a plugin.list result (Installed tab).
func New(l List) *Dialog {
	d := &Dialog{list: l}
	d.Browser = &kit.Browser{
		PaneID:  ID,
		Tabs:    &dialogs.Tabs{Title: "Plugins", Labels: []string{"Discover", "Installed", "Built-in", "Marketplaces", "Errors"}, Index: tabInstalled},
		Search:  searchHint,
		Rows:    d.rows,
		Summary: d.modsSummary,
		Notes:   d.notes,
		Detail:  d.detail,
		Choose:  d.choose,
		Parent:  d.parent,
		Hint:    d.hint,
		Watch:   kit.ExtRevKey,
		Changed: func() tea.Cmd { return func() tea.Msg { return Refresh{} } },
	}
	d.labels()
	if len(d.discoverable()) > 0 {
		// Claude Code opens on Discover.
		d.Tabs.Index = tabDiscover
	}
	d.Search = d.searchFor()
	return d
}

// Set replaces the list.
func (d *Dialog) Set(l List) {
	d.list = l
	d.labels()
	for id := range d.picked {
		if _, _, ok := d.findOffer(id); !ok {
			delete(d.picked, id)
		}
	}
}

// ShowErrors switches to the Errors tab.
func (d *Dialog) ShowErrors() { d.Tabs.Index = tabErrors }

func (d *Dialog) labels() {
	n := len(d.errors())
	d.Tabs.Labels[tabErrors] = "Errors"
	if n > 0 {
		d.Tabs.Labels[tabErrors] = "Errors (" + itoa(n) + ")"
	}
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

const (
	enablePrefix    = "enable:"
	uninstallPrefix = "uninstall:"
	errorPrefix     = "error:"
)

func key(p Plugin) string { return p.Scope + "/" + p.Name }

// Find returns the first plugin called name (project scope first when
// scope is empty).
func (l List) Find(name, scope string) (Plugin, bool) {
	for _, want := range []string{"project", "user", ""} {
		for _, p := range l.Plugins {
			if p.Name == name && (scope == "" || p.Scope == scope) && (want == "" || p.Scope == want) {
				return p, true
			}
		}
	}
	return Plugin{}, false
}

// Review opens the trust prompt of a plugin (`/plugin enable <name>`).
func (d *Dialog) Review(p Plugin) { d.Open(enablePrefix + key(p)) }

// Show opens the view of a plugin (`/plugin manage <name>`).
func (d *Dialog) Show(name, scope string) { d.Open(scope + "/" + name) }

// AskUninstall opens "Uninstall <name>?" (`/plugin uninstall <name>`).
func (d *Dialog) AskUninstall(p Plugin) { d.Open(uninstallPrefix + key(p)) }

func (d *Dialog) find(k string) (Plugin, bool) {
	for _, p := range d.list.Plugins {
		if key(p) == k {
			return p, true
		}
	}
	return Plugin{}, false
}

// attention says a plugin is not (fully) loaded: Claude Code's "Needs
// attention" group.
func attention(p Plugin) bool {
	return p.Policy == "blocked" || p.Status == "changed" || p.Status == "blocked" || len(p.Problems) > 0
}

func status(env dialogs.Env, p Plugin) (string, theme.Token, string) {
	g := env.Glyphs
	if p.Policy == "blocked" {
		return g.Cross, theme.Error, "blocked by managed policy"
	}
	switch p.Status {
	case "enabled":
		if len(p.Problems) > 0 {
			return g.Warning, theme.Warning, "partly loaded"
		}
		return g.Check, theme.Success, "enabled"
	case "disabled":
		return g.RadioOff, theme.Subtle, "disabled"
	case "changed":
		return g.Warning, theme.Warning, "changed since enabled · not loaded"
	}
	return g.RadioOff, theme.Subtle, kit.Clean(p.Status)
}

// ListStatus is a plugin's state in `/plugin list`, as Claude Code words
// it ("✓ on", "○ off", "⚠ not loaded", "⚠ partly loaded").
func ListStatus(p Plugin) string {
	switch {
	case p.Policy == "blocked" || p.Status == "changed" || p.Status == "blocked":
		return "⚠ not loaded"
	case p.Status == "enabled" && len(p.Problems) > 0:
		return "⚠ partly loaded"
	case p.Status == "enabled":
		return "✓ on"
	}
	return "○ off"
}

func scopeLabel(scope string) string {
	if scope == "" {
		return "Other"
	}
	return strings.ToUpper(scope[:1]) + kit.Clean(scope[1:])
}

func (d *Dialog) rows(env dialogs.Env) []kit.Row {
	d.labels()
	// The Built-in tab indents its headings and keeps the focused
	// row's description bright (capture 29-plugin-menu-tab2).
	d.GroupIndent, d.FocusDetail, d.GroupBold = 0, false, false
	// A list longer than the pane is a window of lines between "↑ N
	// more" and "↓ N more" (Claude Code 2.1.358, live). The names of
	// the Installed tab fill at least the name column of the Built-in
	// tab: 20 cells there, the length of its longest built-in name,
	// "Plugin feature flags"; 17 in sxh, which has no such plugin.
	d.Viewport, d.MinText = true, 0
	if d.Tabs.Index == tabInstalled {
		for _, b := range Builtins {
			d.MinText = max(d.MinText, term.Width(b.Name)+2)
		}
	}
	// Discover and Marketplaces put the detail three cells after the
	// longest name, the other tabs two (Claude Code 2.1.358, live).
	d.DetailGap = 0
	if d.Tabs.Index == tabDiscover || d.Tabs.Index == tabMarkets {
		d.DetailGap = 3
	}
	if d.Tabs.Index == tabInstalled {
		// Its headings sit at four columns, bold (capture 29-tab1).
		d.GroupIndent, d.GroupBold = 2, true
	}
	switch d.Tabs.Index {
	case tabBuiltin:
		d.GroupIndent, d.FocusDetail, d.GroupBold = 2, true, true
		return d.builtinRows(env)
	case tabErrors:
		return d.errorRows(env)
	case tabDiscover:
		return d.discoverRows()
	case tabMarkets:
		return d.marketRows(env)
	}
	return d.installedRows(env)
}

// pluginRow is a plugin's row in the Installed tab, as Claude Code's:
// its state when it is not simply on, the marketplace it came from (the
// scope for a plugin of a plugins directory), and "not used in N days".
func (d *Dialog) pluginRow(env dialogs.Env, p Plugin) kit.Row {
	g, tok, word := status(env, p)
	var meta []string
	if p.Status != "enabled" || attention(p) {
		meta = append(meta, word)
	} else if _, off := d.modsOff[p.Name]; off {
		// Claude Code: `⚠ gp  Plugin  mod off · inline`.
		g, tok = env.Glyphs.Warning, theme.Warning
		meta = append(meta, "mod off")
	}
	if p.Marketplace != "" {
		meta = append(meta, kit.Clean(p.Marketplace))
	} else {
		meta = append(meta, kit.Clean(p.Scope))
	}
	if days, ok := d.unusedDays(env, p); ok {
		meta = append(meta, "not used in "+kit.Plural(days, "day"))
	}
	return kit.Row{Key: key(p), Glyph: g, Tok: tok, Text: kit.Clean(p.Name), Detail: kindPlugin + kit.Join(meta...)}
}

func slicesContains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// pluginError is one row of the Errors tab.
type pluginError struct {
	key, label, scope, message, guidance string
	advisory                             bool
	// modOff: the row of a plugin whose hooks module is not running.
	modOff bool
}

// ModOff is a plugin whose hooks module is not running (mods.list
// state "failed"): its id and the reason.
type ModOff struct {
	Name, Provenance, Reason string
}

// SetModsOff gives the dialog the plugins whose hooks module is not
// running and the guard's notes of the loaded mods.
func (d *Dialog) SetModsOff(off []ModOff, notes map[string]string) {
	d.modsOff = map[string]ModOff{}
	for _, m := range off {
		d.modsOff[m.Name] = m
	}
	d.modNotes = notes
}

// modOffErrors are the Errors rows of those plugins, as Claude Code's:
// `⚠ gp @ inline` over `⚠ Its hooks module is not running: <reason>`.
func (d *Dialog) modOffErrors() []pluginError {
	var names []string
	for n := range d.modsOff {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []pluginError
	for _, n := range names {
		m := d.modsOff[n]
		label := m.Name
		if _, from, ok := strings.Cut(m.Provenance, "@"); ok && from != "" {
			label += " @ " + from
		}
		k := ""
		for _, p := range d.list.Plugins {
			if p.Name == m.Name {
				k = key(p)
				break
			}
		}
		out = append(out, pluginError{key: k, label: label, advisory: true, modOff: true,
			message: "Its hooks module is not running: " + m.Reason})
	}
	return out
}

func (d *Dialog) errors() []pluginError {
	var out []pluginError
	for _, p := range d.list.Plugins {
		k := key(p)
		switch {
		case p.Policy == "blocked":
			out = append(out, pluginError{key: k, label: p.Name, scope: p.Scope,
				message:  "Blocked by your administrator: " + p.PolicyReason + ".",
				guidance: "sxh-daemon does not load it and refuses to enable it."})
		case p.Status == "changed":
			out = append(out, pluginError{key: k, label: p.Name, scope: p.Scope, advisory: true,
				message:  "The files changed since this plugin was enabled, so sxh-daemon does not load it.",
				guidance: "Review it and enable it again."})
		}
		for _, x := range p.Problems {
			out = append(out, pluginError{key: k, label: p.Name, scope: p.Scope, message: x})
		}
	}
	for _, pr := range d.list.Problems {
		out = append(out, pluginError{key: kit.ProblemsKey, label: pr.Path, message: pr.Message})
	}
	return append(out, d.modOffErrors()...)
}

func (d *Dialog) errorRows(env dialogs.Env) []kit.Row {
	var out []kit.Row
	for i, e := range d.errors() {
		g, tok := env.Glyphs.Cross, theme.Error
		if e.advisory {
			g, tok = env.Glyphs.Warning, theme.Warning
		}
		out = append(out, kit.Row{Key: errorPrefix + itoa(i), Glyph: g, Tok: tok, Text: kit.Clean(e.label), Detail: kit.Clean(e.scope)})
	}
	return out
}

func (d *Dialog) focusedError(env dialogs.Env) (pluginError, bool) {
	k := d.Current(env)
	errs := d.errors()
	for i, e := range errs {
		if errorPrefix+itoa(i) == k {
			return e, true
		}
	}
	return pluginError{}, false
}

func (d *Dialog) notes(env dialogs.Env, w int) []string {
	// The hint, drawn next, offers "f to favorite" on an item.
	d.inst.focused = ""
	if d.Tabs.Index == tabInstalled && d.Opened() == "" {
		d.inst.focused = d.Current(env)
	}
	switch d.Tabs.Index {
	case tabDiscover:
		return d.discoverNotes(env, w)
	case tabMarkets:
		return nil
	case tabBuiltin:
		return d.builtinNotes(env, w)
	}
	if d.Tabs.Index == tabErrors {
		e, ok := d.focusedError(env)
		if !ok {
			return []string{"  " + kit.Dim(env, "No plugin errors")}
		}
		tok := theme.Error
		if e.advisory {
			tok = theme.Warning
		}
		msg := e.message
		if e.modOff {
			msg = env.Glyphs.Warning + " " + msg
		}
		out := kit.Para(env, msg, w, 2, tok)
		if e.guidance != "" {
			out = append(out, "")
			out = append(out, kit.Para(env, e.guidance, w, 2, theme.Text)...)
		}
		return out
	}
	empty := ""
	if len(d.list.Plugins) == 0 && len(d.inst.servers) == 0 && len(d.listedSkills()) == 0 {
		empty = "No plugins installed yet. Put a plugin directory under plugins/ in ~/.sxh or under .sxh/plugins/ in the workspace; check one with /plugin validate <path>. Marketplace plugins are in the Discover tab."
	} else if q := strings.ToLower(d.Query()); q != "" && !d.matches(q) {
		empty = "No installed items match \"" + kit.Clean(d.Query()) + "\""
	}
	notes := kit.StateNotes(env, w, d.list.State, "project plugins", empty)
	if d.list.Policy != nil {
		notes = append(notes, kit.Para(env, d.list.Policy.summary(), w, 2, theme.Warning)...)
	}
	return notes
}

func (d *Dialog) matches(q string) bool {
	for _, p := range d.list.Plugins {
		if strings.Contains(strings.ToLower(p.Name), q) {
			return true
		}
	}
	return d.installedMatches(q)
}

// Parts of the hints that give way in a narrow pane, in this order.
const (
	hintNavigate = "↑/↓ to navigate"
	hintSwitch   = "←/→ to switch"
	hintSelect   = "enter to select"
)

// fitHint shortens a hint that is wider than the pane as Claude Code
// 2.1.358 does (live, 80 and 100 columns): "↑/↓ to navigate" goes first,
// then "←/→ to switch", then "enter to select", until the rest fits in
// the width less four.
func fitHint(hint string, w int) string {
	parts := strings.Split(hint, " · ")
	for _, drop := range []string{hintNavigate, hintSwitch, hintSelect} {
		if term.Width(strings.Join(parts, " · ")) <= w-4 {
			break
		}
		for i, p := range parts {
			if p == drop {
				parts = append(parts[:i], parts[i+1:]...)
				break
			}
		}
	}
	return strings.Join(parts, " · ")
}

func (d *Dialog) hint(w int, detail bool) string {
	if detail {
		return ""
	}
	return fitHint(d.fullHint(), w)
}

func (d *Dialog) fullHint() string {
	switch d.Tabs.Index {
	case tabBuiltin:
		if d.rowsEnv != nil && d.onGuard(*d.rowsEnv) {
			return builtinGuardHint
		}
		return builtinHint
	case tabErrors:
		if len(d.errors()) == 0 {
			return "←/→ to switch · esc to close"
		}
		return "↑/↓ to navigate · ←/→ to switch · enter to select · esc to close"
	case tabDiscover:
		if n := len(d.picked); n > 0 {
			return "←/→ to switch · space to toggle · i to install " + itoa(n) + " · / to search · enter to select · esc to close"
		}
		if len(d.discoverable()) == 0 {
			return "←/→ to switch · esc to close"
		}
		return "↑/↓ to navigate · ←/→ to switch · space to toggle · / to search · enter to select · esc to close"
	case tabMarkets:
		if d.onMarket != "" {
			return "↑/↓ to navigate · ←/→ to switch · u to update · d to remove · enter to select · esc to close"
		}
		return "↑/↓ to navigate · ←/→ to switch · enter to select · esc to close"
	}
	if d.inst.focused == allBuiltinKey {
		return "↑/↓ to navigate · ←/→ to switch · / to search · enter to select · esc to close"
	}
	if d.favoriteOf(d.inst.focused) != "" {
		return "↑/↓ to navigate · ←/→ to switch · space to toggle · f to favorite · / to search · enter to select · esc to close"
	}
	return "↑/↓ to navigate · ←/→ to switch · space to toggle · / to search · enter to select · esc to close"
}

const searchHint = "Search installed items…"

// HandleAction: switching tabs clears the search (the Errors tab has
// none).
func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, k string) (bool, tea.Cmd) {
	if a == keymap.SelectAccept {
		if d.heldEnter(env.Now) {
			return true, nil
		}
	} else {
		d.enterAt = time.Time{}
	}
	if a == keymap.SelectAccept && d.Tabs.Index == tabMarkets && d.Opened() == "" && d.Current(env) == addMarketKey {
		return true, func() tea.Msg { return AddMarketplace{} }
	}
	if a == keymap.SelectAccept && d.Tabs.Index == tabInstalled && d.Opened() == "" && d.Current(env) == disabledKey {
		d.inst.showDisabled = !d.inst.showDisabled
		return true, nil
	}
	if a == keymap.SelectAccept && d.Tabs.Index == tabInstalled && d.Opened() == "" && d.Current(env) == allBuiltinKey {
		// Enter on "All N built-in plugins →" is the Built-in tab.
		d.Tabs.Index = tabBuiltin
		d.SetQuery("")
		d.Search = d.searchFor()
		d.track(env)
		return true, nil
	}
	if (k == "j" || k == "k") && d.Search != "" && d.Opened() == "" {
		// j and k are letters of the search, not moves (Claude Code
		// 2.1.339 types them in the /plugin search box).
		return d.HandleKey(env, tea.KeyPressMsg{Code: rune(k[0]), Text: k})
	}
	tab := d.Tabs.Index
	ok, cmd := d.Browser.HandleAction(env, a, k)
	defer d.track(env)
	if d.Tabs.Index != tab {
		d.SetQuery("")
	}
	d.Search = d.searchFor()
	return ok, cmd
}

// HandleKey: Space turns the focused plugin on (through the trust
// prompt) or off; other keys search.
func (d *Dialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	defer d.track(env)
	d.enterAt = time.Time{}
	if d.Opened() == "" && d.Tabs.Index != tabInstalled && d.Tabs.Index != tabBuiltin {
		if handled, cmd := d.marketKey(env, msg); handled {
			return true, cmd
		}
	}
	if msg.String() == "space" && d.Opened() == "" && d.Tabs.Index == tabBuiltin {
		if d.Current(env) == "" || d.onGuard(env) {
			return true, nil // the guard has no switch
		}
		t := d.builtinToggle(env)
		return true, func() tea.Msg { return t }
	}
	if msg.String() == "f" && d.Opened() == "" && d.Tabs.Index == tabInstalled && d.Query() == "" {
		if id := d.favoriteOf(d.Current(env)); id != "" {
			return true, d.toggleFavorite(id)
		}
	}
	if msg.String() == "space" && d.Opened() == "" && d.Tabs.Index == tabInstalled {
		if cmd, mine := d.installedSpace(env); mine {
			return true, cmd
		}
		p, ok := d.find(d.Current(env))
		if !ok {
			return true, nil
		}
		if p.Status == "enabled" || p.Status == "changed" || p.Status == "blocked" {
			return true, func() tea.Msg { return Disable{Name: p.Name, Scope: p.Scope} }
		}
		if p.Policy != "blocked" {
			d.Review(p)
		}
		return true, nil
	}
	return d.Browser.HandleKey(env, msg)
}

// parent: the trust prompt and the uninstall question return to the
// plugin's view.
func (d *Dialog) parent(k string) string {
	if p, mine := d.installedParent(k); mine {
		return p
	}
	for _, pre := range []string{enablePrefix, uninstallPrefix} {
		if rest, ok := strings.CutPrefix(k, pre); ok {
			return rest
		}
	}
	if rest, ok := strings.CutPrefix(k, removePrefix); ok {
		return marketPrefix + rest
	}
	return ""
}

func (d *Dialog) detail(env dialogs.Env, w int, k string) (kit.Doc, bool) {
	if doc, ok, mine := d.builtinDetail(env, w, k); mine {
		return doc, ok
	}
	if doc, ok, mine := d.marketDetail(env, w, k); mine {
		return doc, ok
	}
	if doc, ok, mine := d.installedDetail(env, w, k); mine {
		return doc, ok
	}
	if k == kit.ProblemsKey {
		return kit.ProblemsDoc(env, w, d.list.Problems), len(d.list.Problems) > 0
	}
	if rest, ok := strings.CutPrefix(k, errorPrefix); ok {
		for i, e := range d.errors() {
			if itoa(i) == rest {
				if e.key == kit.ProblemsKey {
					return kit.ProblemsDoc(env, w, d.list.Problems), true
				}
				if _, found := d.find(e.key); found {
					d.Open(e.key)
					return d.detail(env, w, e.key)
				}
			}
		}
		return kit.Doc{}, false
	}
	if rest, ok := strings.CutPrefix(k, enablePrefix); ok {
		p, found := d.find(rest)
		if !found {
			return kit.Doc{}, false
		}
		return d.trustPrompt(env, w, p), true
	}
	if rest, ok := strings.CutPrefix(k, uninstallPrefix); ok {
		p, found := d.find(rest)
		if !found {
			return kit.Doc{}, false
		}
		head := kit.Para(env, "sxh-daemon deletes "+kit.Clean(p.Dir)+" and everything in it.", w, 2, theme.Text)
		if attention(p) {
			head = append(kit.Para(env, "Uninstalling this plugin clears its error.", w, 2, theme.Text), head...)
		}
		return kit.Doc{Title: "Uninstall " + kit.Clean(p.Name) + "?", Head: head, Default: 1, HideIndexes: true,
			Actions: []dialogs.Option{{Label: "Yes, uninstall", Value: "uninstall"}, {Label: "No, cancel", Value: "cancel"}}}, true
	}
	p, ok := d.find(k)
	if !ok {
		return kit.Doc{}, false
	}
	th := env.Theme
	g, tok, word := status(env, p)
	rows := [][2]string{
		{"Status", th.Render(tok, g+" "+word)},
		{"Scope", kit.Clean(p.Scope)},
	}
	if p.Version != "" {
		rows = append(rows, [2]string{"Version", kit.Clean(p.Version)})
	}
	if p.Dir != "" {
		rows = append(rows, [2]string{"Directory", term.ElidePath(kit.Clean(p.Dir), max(w-13, 10))})
	}
	if p.Digest != "" {
		rows = append(rows, [2]string{"Digest", shortDigest(p.Digest)})
	}
	head := kit.Columns(env, rows, w, 2)
	if strings.TrimSpace(p.Description) != "" {
		head = append(head, "")
		head = append(head, kit.Para(env, p.Description, w, 2, theme.Text)...)
	}
	if m, off := d.modsOff[p.Name]; off && p.Status == "enabled" {
		head = append(head, "")
		head = append(head, kit.Para(env, env.Glyphs.Warning+" Its hooks module is not running: "+kit.Clean(m.Reason), w, 2, theme.Warning)...)
	} else if note := d.modNotes[p.Name]; note != "" && p.Status == "enabled" {
		// The organization's guard: the events that pass over this mod.
		head = append(head, "")
		head = append(head, kit.Para(env, kit.Clean(note), w, 2, theme.Subtle)...)
	}
	if p.Status == "changed" {
		head = append(head, kit.Para(env, "The files changed since this plugin was enabled, so sxh-daemon does not load it. Review it and enable it again.", w, 2, theme.Warning)...)
	}
	if p.Policy == "blocked" {
		head = append(head, kit.Para(env, "Blocked by your administrator: "+p.PolicyReason+". sxh-daemon does not load it and refuses to enable it.", w, 2, theme.Error)...)
	}
	doc := kit.Doc{Title: p.title(), Subtitle: "Plugin", Head: head}
	switch {
	case p.Policy == "blocked" && (p.Status == "blocked" || p.Status == "changed" || p.Status == "enabled"):
		doc.Actions = []dialogs.Option{{Label: "Disable plugin", Value: "disable"}}
	case p.Policy == "blocked":
	case p.Status == "enabled":
		doc.Actions = []dialogs.Option{{Label: "Disable plugin", Value: "disable"}}
	case p.Status == "changed":
		doc.Actions = []dialogs.Option{{Label: "Review and enable again", Value: "review"}, {Label: "Disable plugin", Value: "disable"}}
	default:
		doc.Actions = []dialogs.Option{{Label: "Enable plugin", Value: "review"}}
	}
	fav := dialogs.Option{Label: "Add to favorites", Value: "favorite"}
	if d.IsFavorite(PluginFavorite(p)) {
		fav.Label = "Remove from favorites"
	}
	// Claude Code 2.1.351 (captures cc-2.1.351/r2-plugopts/tui-plugin-
	// optp-detail, tui-mbp-detail): "Configure" for the MCPB servers'
	// options before Uninstall, "Configure options" for the plugin's
	// own after it.
	doc.Actions = append(doc.Actions, fav)
	if len(p.OptionServers) > 0 {
		doc.Actions = append(doc.Actions, dialogs.Option{Label: "Configure", Value: "configure-servers"})
	}
	doc.Actions = append(doc.Actions, dialogs.Option{Label: "Uninstall", Value: "ask-uninstall"})
	if p.Options {
		doc.Actions = append(doc.Actions, dialogs.Option{Label: "Configure options", Value: "configure"})
	}
	doc.Actions = append(doc.Actions, kit.Back("Back to the plugin list"))
	doc.Tail = p.review(env, w)
	if len(p.Problems) > 0 {
		doc.Tail = append(doc.Tail, "", kit.Section(env, "Problems", len(p.Problems)))
		doc.Tail = append(doc.Tail, texts(env, w, theme.Warning, p.Problems)...)
	}
	return doc, true
}

// trustPrompt is the review before enabling (EXT-14): everything the
// plugin contains, then the choice. It opens at the top so the list is
// read first; Cancel is the default.
func (d *Dialog) trustPrompt(env dialogs.Env, w int, p Plugin) kit.Doc {
	head := kit.Para(env, "A plugin runs code with your rights: its hooks, MCP servers and executable files run as the user sxh-daemon runs as. sxh-daemon never lets a plugin approve tools or change permissions. Enable it only if you trust everything listed here.", w, 2, theme.Warning)
	head = append(head, "")
	head = append(head, p.review(env, w)...)
	head = append(head, "")
	head = append(head, kit.Para(env, "Digest "+shortDigest(p.Digest)+" ("+kit.Clean(p.Scope)+" scope). sxh-daemon refuses to enable it if the files changed after this review.", w, 2, theme.Subtle)...)
	return kit.Doc{
		Title: "Enable plugin " + p.title() + "?", Head: head, Top: true, Default: 1,
		Actions: []dialogs.Option{{Label: "Enable " + kit.Clean(p.Name), Value: "enable"}, {Label: "Cancel", Value: "cancel"}},
	}
}

func (d *Dialog) choose(k string, o dialogs.Option) tea.Cmd {
	if cmd, mine := d.builtinChoose(k, o); mine {
		return cmd
	}
	if cmd, mine := d.marketChoose(k, o); mine {
		return cmd
	}
	if cmd, mine := d.installedChoose(k, o); mine {
		return cmd
	}
	if rest := d.parent(k); rest != "" {
		k = rest
	}
	p, ok := d.find(k)
	if !ok {
		return nil
	}
	switch o.Value {
	case "review":
		if p.Policy == "blocked" {
			return nil
		}
		d.Review(p)
	case "cancel":
		d.Open(k)
	case "enable":
		d.Open(k)
		return func() tea.Msg { return Enable{Name: p.Name, Scope: p.Scope, Digest: p.Digest} }
	case "disable":
		return func() tea.Msg { return Disable{Name: p.Name, Scope: p.Scope} }
	case "favorite":
		return d.toggleFavorite(PluginFavorite(p))
	case "configure":
		return func() tea.Msg { return ConfigureOptions{Plugin: p} }
	case "configure-servers":
		return func() tea.Msg { return ConfigureOptions{Plugin: p, Servers: append([]string(nil), p.OptionServers...)} }
	case "ask-uninstall":
		d.AskUninstall(p)
	case "uninstall":
		d.Open("")
		return func() tea.Msg { return Uninstall{Name: p.Name, Scope: p.Scope} }
	}
	return nil
}
