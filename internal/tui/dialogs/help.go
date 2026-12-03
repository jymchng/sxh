package dialogs

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// HelpCommand is one row of the /help Commands tab.
type HelpCommand struct {
	Name, ArgHint, Description, Unavailable string
}

// HelpIntro is the General tab's first paragraph.
const HelpIntro = "sxh runs coding sessions in the sxh-daemon daemon. Sessions keep running after you quit; any number of clients can attach."

// ShortcutEntries returns the `?` panel entries ("<keys> <text>") from the
// keymap (so rebinding updates them) filtered by daemon gates.
func ShortcutEntries(env Env) []string {
	if env.Keys == nil {
		return nil
	}
	var out []string
	for _, h := range env.Keys.Hints(func(f string) bool { return f == "" || env.HasGate(f) }) {
		out = append(out, h.Keys+" "+h.Text)
	}
	return out
}

// HelpDocs is the docs link at the foot of every tab (Claude Code:
// `For more help: https://code.claude.com/docs/en/overview`).
const HelpDocs = "https://github.com/jymchng/sxh/tree/main/docs"

// Help is the /help pane: tabs General, Commands and Custom commands
// (design §2.4.6; Claude Code tui/23).
type Help struct {
	tabs     Tabs
	commands []HelpCommand
	custom   []HelpCommand
	offset   int // list tab scroll (entries)
	lastRows int
}

// NewHelp builds the help pane: the built-in commands, then the custom
// commands, skills and MCP prompts (Description carries the source).
func NewHelp(cmds, custom []HelpCommand) *Help {
	return &Help{tabs: Tabs{Title: "Help", Labels: []string{"General", "Commands", "Custom commands"}}, commands: cmds, custom: custom}
}

// list is the entries of the current list tab (nil on General).
func (d *Help) list() []HelpCommand {
	switch d.tabs.Index {
	case 1:
		return d.commands
	case 2:
		return d.custom
	}
	return nil
}

func (d *Help) ID() string           { return "help" }
func (d *Help) Placement() Placement { return Pane }
func (d *Help) Modal() bool          { return true }
func (d *Help) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Help, keymap.Tabs, keymap.Select}
}

func (d *Help) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.tabs.Action(a) {
		d.offset = 0
		return true, nil
	}
	switch a {
	case keymap.SelectCancel, keymap.AppEscape:
		return true, Close(d.ID(), "")
	case keymap.SelectPrev:
		if d.offset > 0 {
			d.offset--
		}
		return true, nil
	case keymap.SelectNext:
		if d.offset+max(d.lastRows, 1) < len(d.list()) {
			d.offset++
		}
		return true, nil
	}
	return true, nil // modal: swallow everything else
}

func (d *Help) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) { return true, nil }
func (d *Help) Sync(env Env, ch state.Change) tea.Cmd                  { return nil }
func (d *Help) Height(env Env, w int) int                              { return len(d.View(env, w, 1<<20)) }

func (d *Help) View(env Env, w, h int) []string {
	th := env.Theme
	body := []string{d.tabs.View(th, w), ""}
	footer := []string{"", "  " + th.Render(theme.Subtle, "For more help: "+HelpDocs)}
	hint := "←/→ to switch · Esc to close"
	list := d.list()
	switch {
	case d.tabs.Index == 0:
		body = append(body, Indent(HelpIntro, w-2, 2)...)
		body = append(body, "", "  "+th.Render(theme.TextStrong, "Shortcuts"))
		body = append(body, Columns(ShortcutEntries(env), w, 2)...)
	case len(list) == 0:
		body = append(body, "    "+th.Render(theme.Subtle, "No custom commands or skills in this workspace"))
	default:
		hint = "↑/↓ to navigate · " + hint
		room := h - 1 - len(body) - len(footer) - 2
		if room > 2*len(list) {
			room = 2 * len(list)
		}
		rows := max(room/2, 1)
		d.lastRows = rows
		if d.offset > len(list)-rows {
			d.offset = max(len(list)-rows, 0)
		}
		if d.offset > 0 {
			body = append(body, "    "+th.Render(theme.Subtle, "↑ "+strconv.Itoa(d.offset)+" more"))
		}
		end := min(d.offset+rows, len(list))
		for _, c := range list[d.offset:end] {
			name := "/" + c.Name
			if c.ArgHint != "" {
				name += " " + c.ArgHint
			}
			desc := c.Description
			if c.Unavailable != "" {
				body = append(body, "    "+th.Render(theme.Subtle, term.Truncate(name, w-4)))
				desc = c.Unavailable
				body = append(body, "    "+th.Render(theme.Subtle, term.Truncate(desc, w-4)))
				continue
			}
			body = append(body, "    "+term.Truncate(name, w-4))
			body = append(body, "    "+th.Render(theme.Subtle, term.Truncate(desc, w-4)))
		}
		if rest := len(list) - end; rest > 0 {
			body = append(body, "    "+th.Render(theme.Subtle, "↓ "+strconv.Itoa(rest)+" more"))
		}
	}
	body = append(body, footer...)
	return Frame{RuleTok: theme.Rule, Margin: 2, Hint: hint}.Render(env, body, w, h)
}

// Shortcuts is the `?` panel under the footer (Below, non-modal). The app
// closes it on the next key that is not `?`.
type Shortcuts struct{}

func (Shortcuts) ID() string                 { return "shortcuts" }
func (Shortcuts) Placement() Placement       { return Below }
func (Shortcuts) Modal() bool                { return false }
func (Shortcuts) Contexts() []keymap.Context { return nil }
func (Shortcuts) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	return false, nil
}
func (Shortcuts) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) { return false, nil }
func (Shortcuts) Sync(env Env, ch state.Change) tea.Cmd                  { return nil }
func (s Shortcuts) Height(env Env, w int) int                            { return len(s.View(env, w, 1<<20)) }
func (Shortcuts) View(env Env, w, h int) []string {
	rows := Columns(ShortcutEntries(env), w, 2)
	if len(rows) > h {
		rows = rows[:h]
	}
	return rows
}

// Info is a read-only key/value pane (/status).
type Info struct {
	id, title string
	rows      [][2]string
}

// NewInfo builds a key/value pane.
func NewInfo(id, title string, rows [][2]string) *Info {
	return &Info{id: id, title: title, rows: rows}
}

func (d *Info) ID() string                 { return d.id }
func (d *Info) Placement() Placement       { return Pane }
func (d *Info) Modal() bool                { return true }
func (d *Info) Contexts() []keymap.Context { return []keymap.Context{keymap.Select} }
func (d *Info) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if a == keymap.SelectCancel || a == keymap.SelectAccept || a == keymap.AppEscape {
		return true, Close(d.id, "")
	}
	return true, nil
}
func (d *Info) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) { return true, nil }
func (d *Info) Sync(env Env, ch state.Change) tea.Cmd                  { return nil }
func (d *Info) Height(env Env, w int) int                              { return len(d.View(env, w, 1<<20)) }
func (d *Info) View(env Env, w, h int) []string {
	th := env.Theme
	body := []string{"  " + th.Render(theme.Accent, d.title), ""}
	labelW := 0
	for _, r := range d.rows {
		labelW = max(labelW, term.Width(r[0])+2)
	}
	labelW = min(labelW, max(w/3, 12))
	for _, r := range d.rows {
		if r[0] == "" && r[1] == "" {
			body = append(body, "")
			continue
		}
		label := term.PadRight(r[0]+":", labelW)
		pad := strings.Repeat(" ", 2+labelW)
		val := term.Sanitize(r[1], term.Prose)
		lines := term.WrapIndent(val, w, "", "")
		if avail := w - 2 - labelW; avail > 4 {
			lines = term.Wrap(val, avail)
		}
		for i, l := range lines {
			if i == 0 {
				body = append(body, "  "+label+l)
			} else {
				body = append(body, pad+l)
			}
		}
	}
	return Frame{RuleTok: theme.Rule, Margin: 2, Hint: "Esc to close"}.Render(env, body, w, h)
}
