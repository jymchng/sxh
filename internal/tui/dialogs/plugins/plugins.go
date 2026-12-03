// Package plugins is the /plugin dialog (requirements CMD-38, EXT-14,
// EXT-16; capture claude-code/21 and /08): plugins by scope, a detail
// view that lists every component of every kind, what would run with the
// user's rights and the network hosts, and enable/disable. Enabling goes
// through a trust prompt that shows all of that and sends the digest the
// user reviewed, so sxh-daemon refuses when the files changed since. There is
// no marketplace: sxh-daemon installs nothing from the network. Data:
// plugin.list and plugin.validate (docs/protocol/extensions.md).
package plugins

import (
	"encoding/json"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Dialog ids.
const (
	ID           = "plugin"
	ValidationID = "plugin-validate"
)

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
	Scope         string `json:"scope"`
	Dir           string `json:"dir"`
	Status        string `json:"status"`
	EnabledDigest string `json:"enabled_digest"`
	Problems      Texts  `json:"problems"`
	// Policy is "allowed" or "blocked" under a managed plugin policy.
	Policy       string `json:"policy"`
	PolicyReason string `json:"policy_reason"`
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
}

// Validation is the plugin.validate result.
type Validation struct {
	Contents
	Path     string `json:"path"`
	Valid    bool   `json:"valid"`
	Errors   Texts  `json:"errors"`
	Warnings Texts  `json:"warnings"`
}

// Intents.
type (
	// Enable asks for plugin.enable with the digest the user reviewed.
	Enable struct{ Name, Scope, Digest string }
	// Disable asks for plugin.disable.
	Disable struct{ Name, Scope string }
	// Refresh asks the app to read plugin.list again.
	Refresh struct{}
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
}

// New builds the dialog over a plugin.list result.
func New(l List) *Dialog {
	d := &Dialog{list: l}
	d.Browser = &kit.Browser{
		PaneID: ID,
		Heading: func() string {
			return "Plugins · " + kit.Plural(len(d.list.Plugins), "plugin")
		},
		Rows:    d.rows,
		Notes:   d.notes,
		Detail:  d.detail,
		Choose:  d.choose,
		Watch:   kit.ExtRevKey,
		Changed: func() tea.Cmd { return func() tea.Msg { return Refresh{} } },
	}
	return d
}

// Set replaces the list.
func (d *Dialog) Set(l List) { d.list = l }

const enablePrefix = "enable:"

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

// Show opens the detail view of a plugin.
func (d *Dialog) Show(name, scope string) { d.Open(scope + "/" + name) }

func (d *Dialog) find(k string) (Plugin, bool) {
	for _, p := range d.list.Plugins {
		if key(p) == k {
			return p, true
		}
	}
	return Plugin{}, false
}

func status(env dialogs.Env, p Plugin) (string, theme.Token, string) {
	g := env.Glyphs
	if p.Policy == "blocked" {
		return g.Cross, theme.Error, "blocked by managed policy"
	}
	switch p.Status {
	case "enabled":
		return g.Check, theme.Success, "enabled"
	case "disabled":
		return g.RadioOff, theme.Subtle, "disabled"
	case "changed":
		return g.Warning, theme.Warning, "changed since enabled · not loaded"
	}
	return g.RadioOff, theme.Subtle, kit.Clean(p.Status)
}

func (d *Dialog) rows(env dialogs.Env) []kit.Row {
	var out []kit.Row
	scopes := []string{"project", "user"}
	for _, p := range d.list.Plugins {
		if p.Scope != "project" && p.Scope != "user" {
			scopes = append(scopes, p.Scope)
		}
	}
	done := map[string]bool{}
	for _, scope := range scopes {
		if done[scope] {
			continue
		}
		done[scope] = true
		first := true
		for _, p := range d.list.Plugins {
			if p.Scope != scope {
				continue
			}
			if first {
				label := "Other"
				if scope != "" {
					label = strings.ToUpper(scope[:1]) + kit.Clean(scope[1:])
				}
				out = append(out, kit.Row{Text: label + " plugins"})
				first = false
			}
			g, tok, word := status(env, p)
			out = append(out, kit.Row{Key: key(p), Glyph: g, Tok: tok, Text: p.title(), Detail: kit.Join(word, p.CountSummary())})
		}
	}
	return append(out, kit.ProblemsRow(env, d.list.Problems)...)
}

func (d *Dialog) notes(env dialogs.Env, w int) []string {
	empty := ""
	if len(d.list.Plugins) == 0 {
		empty = "No plugins found. Put a plugin directory under plugins/ in the user extension directory or under .sxh/plugins/ in the workspace; check one with /plugin validate <path>. sxh-daemon installs nothing from the network."
	}
	notes := kit.StateNotes(env, w, d.list.State, "project plugins", empty)
	if d.list.Policy != nil {
		notes = append(notes, kit.Para(env, d.list.Policy.summary(), w, 2, theme.Warning)...)
	}
	return notes
}

func (d *Dialog) detail(env dialogs.Env, w int, k string) (kit.Doc, bool) {
	if k == kit.ProblemsKey {
		return kit.ProblemsDoc(env, w, d.list.Problems), len(d.list.Problems) > 0
	}
	if rest, ok := strings.CutPrefix(k, enablePrefix); ok {
		p, found := d.find(rest)
		if !found {
			return kit.Doc{}, false
		}
		return d.trustPrompt(env, w, p), true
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
	if p.Status == "changed" {
		head = append(head, kit.Para(env, "The files changed since this plugin was enabled, so sxh-daemon does not load it. Review it and enable it again.", w, 2, theme.Warning)...)
	}
	if p.Policy == "blocked" {
		head = append(head, kit.Para(env, "Blocked by your administrator: "+p.PolicyReason+". sxh-daemon does not load it and refuses to enable it.", w, 2, theme.Error)...)
	}
	doc := kit.Doc{Title: p.title(), Head: head}
	switch {
	case p.Policy == "blocked" && (p.Status == "blocked" || p.Status == "changed"):
		doc.Actions = []dialogs.Option{{Label: "Disable plugin", Value: "disable"}}
	case p.Policy == "blocked":
	default:
		doc.Actions = statusActions(p.Status)
	}
	doc.Actions = append(doc.Actions, kit.Back("Back to the plugin list"))
	doc.Tail = p.review(env, w)
	if len(p.Problems) > 0 {
		doc.Tail = append(doc.Tail, "", kit.Section(env, "Problems", len(p.Problems)))
		doc.Tail = append(doc.Tail, texts(env, w, theme.Warning, p.Problems)...)
	}
	return doc, true
}

func statusActions(status string) []dialogs.Option {
	doc := kit.Doc{}
	switch status {
	case "enabled":
		doc.Actions = []dialogs.Option{{Label: "Disable plugin", Value: "disable"}}
	case "changed":
		doc.Actions = []dialogs.Option{{Label: "Review and enable again", Value: "review"}, {Label: "Disable plugin", Value: "disable"}}
	default:
		doc.Actions = []dialogs.Option{{Label: "Review and enable", Value: "review"}}
	}
	return doc.Actions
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
	rest, prompting := strings.CutPrefix(k, enablePrefix)
	if prompting {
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
	}
	return nil
}

// NewValidation builds the result pane of `/plugin validate <path>`.
func NewValidation(v Validation) *kit.Browser {
	b := &kit.Browser{PaneID: ValidationID, DocOnly: true}
	b.Detail = func(env dialogs.Env, w int, _ string) (kit.Doc, bool) {
		th, g := env.Theme, env.Glyphs
		var head []string
		verdict := th.Render(theme.Success, g.Check+" Valid plugin")
		switch {
		case !v.Valid:
			verdict = th.Render(theme.Error, g.Cross+" Not a valid plugin")
		case len(v.Warnings) > 0:
			verdict = th.Render(theme.Success, g.Check+" Valid plugin") + " " + th.Render(theme.Warning, "with "+kit.Plural(len(v.Warnings), "warning"))
		}
		head = append(head, "  "+verdict)
		var rows [][2]string
		if t := v.title(); t != "" {
			rows = append(rows, [2]string{"Plugin", t})
		}
		rows = append(rows, [2]string{"Path", term.ElidePath(kit.Clean(v.Path), max(w-10, 10))})
		if v.Digest != "" {
			rows = append(rows, [2]string{"Digest", shortDigest(v.Digest)})
		}
		head = append(head, kit.Columns(env, rows, w, 2)...)
		if strings.TrimSpace(v.Description) != "" {
			head = append(head, kit.Para(env, v.Description, w, 2, theme.Subtle)...)
		}
		if len(v.Errors) > 0 {
			head = append(head, "", kit.Section(env, "Errors", len(v.Errors)))
			head = append(head, texts(env, w, theme.Error, v.Errors)...)
		}
		if len(v.Warnings) > 0 {
			head = append(head, "", kit.Section(env, "Warnings", len(v.Warnings)))
			head = append(head, texts(env, w, theme.Warning, v.Warnings)...)
		}
		return kit.Doc{Title: "Plugin validation", Head: head, Top: true,
			Actions: []dialogs.Option{kit.Back("Close")}, Tail: v.review(env, w)}, true
	}
	b.Open("validation")
	return b
}
