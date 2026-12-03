// Package hooks is the read-only /hooks dialog (requirements CMD-36,
// EXT-03; journal T-HOOK-02): `N hooks on M events`, rows grouped by
// event and labelled [User], [Project] or [Plugin] with the matcher and
// type, and a detail view with the source and the command. Hooks are
// edited in their file, never here. Data: hooks.list
// (docs/protocol/extensions.md).
package hooks

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "hooks"

// Hook is the protocol's HookInfo. Type is optional: sxh-daemon's hooks are
// commands, and the protocol sends no type today.
type Hook struct {
	Event     string `json:"event"`
	Matcher   string `json:"matcher"`
	Command   string `json:"command"`
	Type      string `json:"type"`
	TimeoutMS int64  `json:"timeout_ms"`
	Scope     string `json:"scope"`
	Source    string `json:"source"`
}

// List is the hooks.list result.
type List struct {
	kit.State
	Hooks    []Hook        `json:"hooks"`
	Events   []string      `json:"events"`
	Problems []kit.Problem `json:"problems"`
}

// Refresh asks the app to read hooks.list again.
type Refresh struct{}

func (h Hook) kind() string {
	if h.Type != "" {
		return kit.Clean(h.Type)
	}
	return "command"
}

func (h Hook) matcher() string {
	if h.Matcher == "" {
		return "(all)"
	}
	return kit.Clean(h.Matcher)
}

func (h Hook) label() string {
	switch h.Scope {
	case "user":
		return "[User]"
	case "project":
		return "[Project]"
	case "plugin":
		return "[Plugin]"
	case "":
		return "[?]"
	}
	return "[" + kit.Clean(h.Scope) + "]"
}

// where names the file to edit for a hook.
func (h Hook) where() string {
	switch h.Scope {
	case "user":
		return "the sxh-daemon configuration (hooks." + kit.Clean(h.Event) + ")"
	case "project":
		return ".sxh/settings.json in this workspace"
	case "plugin":
		return "the plugin that provides it (" + kit.Clean(h.Source) + ")"
	}
	return "its source (" + kit.Clean(h.Source) + ")"
}

// Dialog is the /hooks pane.
type Dialog struct {
	*kit.Browser
	list List
}

// New builds the dialog over a hooks.list result.
func New(l List) *Dialog {
	d := &Dialog{list: l}
	d.Browser = &kit.Browser{
		PaneID:  ID,
		Heading: func() string { return "Hooks" },
		Summary: func(env dialogs.Env, w int) []string {
			return []string{"  " + kit.Dim(env, kit.Plural(len(d.list.Hooks), "hook")+" on "+kit.Plural(len(d.events()), "event"))}
		},
		Rows:    d.rows,
		Notes:   d.notes,
		Detail:  d.detail,
		Watch:   kit.ExtRevKey,
		Changed: func() tea.Cmd { return func() tea.Msg { return Refresh{} } },
	}
	return d
}

// Set replaces the list.
func (d *Dialog) Set(l List) { d.list = l }

// events lists the events that have hooks: in the daemon's order of
// supported events, then any other.
func (d *Dialog) events() []string {
	has := map[string]bool{}
	for _, h := range d.list.Hooks {
		has[h.Event] = true
	}
	var out []string
	for _, e := range d.list.Events {
		if has[e] {
			out = append(out, e)
			delete(has, e)
		}
	}
	for _, h := range d.list.Hooks {
		if has[h.Event] {
			out = append(out, h.Event)
			delete(has, h.Event)
		}
	}
	return out
}

func (d *Dialog) rows(env dialogs.Env) []kit.Row {
	var out []kit.Row
	for _, e := range d.events() {
		out = append(out, kit.Row{Text: kit.Clean(e)})
		for i, h := range d.list.Hooks {
			if h.Event != e {
				continue
			}
			out = append(out, kit.Row{Key: strconv.Itoa(i), Text: h.label() + " " + kit.FirstLine(h.Command),
				Detail: h.matcher() + " · " + h.kind()})
		}
	}
	return append(out, kit.ProblemsRow(env, d.list.Problems)...)
}

func (d *Dialog) notes(env dialogs.Env, w int) []string {
	empty := ""
	if len(d.list.Hooks) == 0 {
		empty = "No hooks are configured."
		if len(d.list.Events) > 0 {
			empty += " Events: " + kit.Clean(strings.Join(d.list.Events, ", ")) + "."
		}
	}
	return kit.StateNotes(env, w, d.list.State, "project hooks (.sxh/settings.json)", empty)
}

func (d *Dialog) detail(env dialogs.Env, w int, key string) (kit.Doc, bool) {
	if key == kit.ProblemsKey {
		return kit.ProblemsDoc(env, w, d.list.Problems), len(d.list.Problems) > 0
	}
	i, err := strconv.Atoi(key)
	if err != nil || i < 0 || i >= len(d.list.Hooks) {
		return kit.Doc{}, false
	}
	h := d.list.Hooks[i]
	rows := [][2]string{
		{"Scope", h.label()[1 : len(h.label())-1]},
		{"Source", kit.Clean(h.Source)},
		{"Matcher", h.matcher()},
		{"Type", h.kind()},
	}
	if h.TimeoutMS > 0 {
		rows = append(rows, [2]string{"Timeout", kit.Duration(h.TimeoutMS)})
	}
	head := kit.Columns(env, rows, w, 2)
	head = append(head, "", "  "+env.Theme.Render(theme.TextStrong, "Command"))
	head = append(head, kit.Para(env, h.Command, w, 4, theme.Text)...)
	head = append(head, "")
	head = append(head, kit.Para(env, "Hooks are read-only here. To change or remove this hook, edit "+h.where()+".", w, 2, theme.Subtle)...)
	return kit.Doc{Title: kit.Clean(h.Event) + " hook", Head: head, Top: true,
		Actions: []dialogs.Option{kit.Back("Back to the hook list")}}, true
}
