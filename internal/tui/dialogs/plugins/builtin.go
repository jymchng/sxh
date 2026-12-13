package plugins

// The Built-in tab (owner decision for mods area 5), as Claude Code
// 2.1.339 draws it (docs/mods/live-captures.md §1.2, capture
// 29-plugin-menu-tab2), less Privacy (Anthropic's own):
//
//	  ⌕ Search built-in plugins…
//
//	    Interface
//	  ❯ ✔ Example prompts     The example in an empty prompt
//	    ✔ Spinner tips        The tip line under the spinner
//	    ...
//	    Skills and agents
//	    ✔ Plugin authoring    How to write and debug plugins
//	    ✔ └ plugin-authoring  MCP
//
// The features are sxh's own Go code; Space switches one off or on
// through the daemon (ToggleBuiltin → plugin.disable / plugin.enable
// with the id), which keeps the choice in the settings as Claude Code
// does (enabledPlugins "<id>@builtin": false; area 3,
// internal/plugins/builtins.go).
// Above every tab, "N mods active · names" names the loaded mods.

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Builtin is one built-in feature of the tab.
type Builtin struct {
	// ID is Claude Code's plugin id, the enabledPlugins key
	// ("cc-plugin-diff@builtin"); a sub-row (a part of a plugin) is
	// "<id>/<name>" and switches with its plugin.
	ID          string
	Group       string
	Name        string
	Description string
	// Sub: a component row under its plugin (`└ plugin-authoring  MCP`).
	Sub bool
}

// Builtins are the rows of the Built-in tab, in Claude Code's order.
var Builtins = []Builtin{
	{ID: "cc-plugin-example-prompts@builtin", Group: "Interface", Name: "Example prompts", Description: "The example in an empty prompt"},
	{ID: "cc-plugin-tips@builtin", Group: "Interface", Name: "Spinner tips", Description: "The tip line under the spinner"},
	{ID: "cc-plugin-verbs@builtin", Group: "Interface", Name: "Spinner verbs", Description: "The words beside the spinner"},
	{ID: "cc-plugin-title-mark@builtin", Group: "Interface", Name: "Tab title mark", Description: "The busy mark in the tab title"},
	{ID: "cc-plugin-terminal-progress@builtin", Group: "Interface", Name: "Terminal progress", Description: "The busy bar while Claude works"},
	{ID: "cc-plugin-diff@builtin", Group: "Commands", Name: "Diff", Description: "/diff, changed files and hunks"},
	{ID: "cc-plugin-promos@builtin", Group: "Commands", Name: "Extras", Description: "/stickers and other extras"},
	{ID: "cc-plugin-agents-md@builtin", Group: "What Claude sees", Name: "AGENTS.md", Description: "AGENTS.md as project instructions"},
	{ID: "cc-plugin-plugin-authoring@builtin", Group: "Skills and agents", Name: "Plugin authoring", Description: "How to write and debug plugins"},
}

// The built-in guard's row (Claude Code 2.1.346, live): listed under
// "Security" while the guard is seated, always on, with no switch.
const (
	GuardID          = "cc-plugin-sec-default@builtin"
	guardGroup       = "Security"
	guardName        = "Security default"
	guardDescription = "Guards your organization's policy"
	guardRequired    = "🔒 required by your organization"
	guardAbout       = "Security default: seated outermost on a machine with managed settings, for Team and Enterprise organizations and wherever the HIPAA mod is on unless managed prependPlugins is set, in which case the organization lists cc-plugin-sec-default@builtin there or not; keeps the organization's classic hooks, prompt content, settings and tool policy out of reach of the plugins a person installs, and keeps those plugins from running the model's call before it is allowed"
)

// SetGuard tells the dialog whether the built-in guard is seated.
func (d *Dialog) SetGuard(seated bool) { d.guard = seated }

// onGuard reports the cursor on the guard's row.
func (d *Dialog) onGuard(env dialogs.Env) bool {
	return d.Current(env) == builtinPrefix+GuardID
}

// ToggleBuiltin asks the app to switch a built-in feature on or off.
type ToggleBuiltin struct {
	ID string
	On bool
}

const (
	builtinPrefix = "builtin:"
	builtinSearch = "Search built-in plugins…"
)

// SetMods tells the dialog the session's loaded mods (the "N mods
// active" line) and which built-ins are off.
func (d *Dialog) SetMods(active []string, builtinOff map[string]bool) {
	d.mods = append([]string(nil), active...)
	d.builtinOff = builtinOff
}

// BuiltinOn reports a built-in switched on (a sub-row follows its own
// switch and its plugin's).
func (d *Dialog) BuiltinOn(id string) bool {
	if d.builtinOff[id] {
		return false
	}
	if parent, _, ok := strings.Cut(id, "/"); ok {
		return !d.builtinOff[parent]
	}
	return true
}

// modsSummary is the dim line under the tabs: `6 mods active · guard,
// hello, …` (capture 29).
func (d *Dialog) modsSummary(env dialogs.Env, w int) []string {
	if len(d.mods) == 0 || d.Opened() != "" {
		return nil
	}
	word := "mods"
	if len(d.mods) == 1 {
		word = "mod"
	}
	line := itoa(len(d.mods)) + " " + word + " active " + env.Glyphs.Sep + " " + strings.Join(d.mods, ", ")
	return []string{"", "  " + kit.Dim(env, kit.Clean(line))}
}

func (d *Dialog) builtinRows(env dialogs.Env) []kit.Row {
	d.rowsEnv = &env
	q := strings.ToLower(d.Query())
	var out []kit.Row
	group := ""
	for _, b := range Builtins {
		if q != "" && !strings.Contains(strings.ToLower(b.Name+" "+b.Description), q) {
			continue
		}
		if b.Group != group {
			group = b.Group
			out = append(out, kit.Row{Text: group})
		}
		g, tok := env.Glyphs.Check, theme.Success
		if !d.BuiltinOn(b.ID) {
			g, tok = env.Glyphs.RadioOff, theme.Subtle
		}
		text := b.Name
		if b.Sub {
			text = kit.Dim(env, "└ ") + b.Name
		}
		out = append(out, kit.Row{Key: builtinPrefix + b.ID, Glyph: g, Tok: tok, Text: text, Detail: b.Description})
	}
	if d.guard && (q == "" || strings.Contains(strings.ToLower(guardName+" "+guardDescription), q)) {
		out = append(out, kit.Row{Text: guardGroup},
			kit.Row{Key: builtinPrefix + GuardID, Glyph: env.Glyphs.Check, Tok: theme.Success, Text: guardName,
				Detail: guardDescription + "  " + guardRequired})
	}
	return out
}

func (d *Dialog) builtinNotes(env dialogs.Env, w int) []string {
	if q := d.Query(); q != "" && len(d.builtinRows(env)) == 0 {
		return []string{"  " + kit.Dim(env, "No built-in plugins match \""+kit.Clean(q)+"\"")}
	}
	return nil
}

// builtinGuardHint is the hint on the guard's row: it has no switch.
const builtinGuardHint = "↑/↓ to navigate · ←/→ to switch · f to favorite · / to search · enter to select · esc to close"

const builtinHint = "↑/↓ to navigate · ←/→ to switch · space to toggle · f to favorite · / to search · enter to select · esc to close"

// builtinToggle is Space on a row (a part switches its plugin).
func (d *Dialog) builtinToggle(env dialogs.Env) ToggleBuiltin {
	id := strings.TrimPrefix(d.Current(env), builtinPrefix)
	id, _, _ = strings.Cut(id, "/")
	return ToggleBuiltin{ID: id, On: !d.BuiltinOn(id)}
}

// builtinDetail is Enter on a row: the feature, and a switch.
func (d *Dialog) builtinDetail(env dialogs.Env, w int, k string) (kit.Doc, bool, bool) {
	id, mine := strings.CutPrefix(k, builtinPrefix)
	if !mine {
		return kit.Doc{}, false, false
	}
	if id == GuardID {
		head := kit.Para(env, "Status: on · "+guardRequired, w, 2, theme.Text)
		head = append(head, kit.Para(env, guardAbout, w, 2, theme.Text)...)
		return kit.Doc{Title: guardName, Subtitle: "Built-in plugin", Head: head,
			Actions: []dialogs.Option{{Label: "Back", Value: kit.BackValue}}}, true, true
	}
	for _, b := range Builtins {
		if b.ID != id {
			continue
		}
		label := "Disable"
		if !d.BuiltinOn(id) {
			label = "Enable"
		}
		sub := "Built-in plugin"
		if b.Sub {
			sub = "MCP server"
		}
		return kit.Doc{Title: b.Name, Subtitle: sub, Head: kit.Para(env, b.Description, w, 2, theme.Text),
			Actions: []dialogs.Option{{Label: label, Value: "toggle"}, {Label: "Back", Value: kit.BackValue}}}, true, true
	}
	return kit.Doc{}, false, true
}

func (d *Dialog) builtinChoose(k string, o dialogs.Option) (tea.Cmd, bool) {
	id, mine := strings.CutPrefix(k, builtinPrefix)
	if !mine {
		return nil, false
	}
	if o.Value != "toggle" {
		return nil, true
	}
	id, _, _ = strings.Cut(id, "/")
	t := ToggleBuiltin{ID: id, On: !d.BuiltinOn(id)}
	return func() tea.Msg { return t }, true
}
