package hub

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The "/" menu of the dispatch input, as Claude Code 2.1.341's agents
// view has it (live, captures cc-2.1.341/slash-a-l/hub-slash-*.txt):
// every command of a session, each row `/name  <kind> · <description>`.
// Enter runs what the view runs itself (/model, /effort and /fast for
// new sessions, /resume, /exit), completes a skill, custom command or
// workflow so that Enter again starts a new session that runs it, and
// answers `/<name> isn't available in agent view. Open a session and
// run it there` for any other command. A name the menu does not know is
// the task of a new session.

// MenuCommand is a conversation command as the "/" menu lists it.
type MenuCommand struct {
	Name    string
	Aliases []string
	// Scope is where a skill or custom command is defined (the menu
	// lists the user's and the project's first, as the session's does).
	Scope string
	// Kind is the menu's label: "command", "skill" or "workflow".
	Kind        string
	Description string
	// Dispatch: a skill, custom command or workflow, which a new session
	// runs (Enter completes it, Enter again starts the session).
	Dispatch bool
}

// viewCommands are the commands the agents view runs itself, with Claude
// Code 2.1.341's kind and description in its menu (the others keep the
// session's description).
var viewCommands = map[string]MenuCommand{
	"model":  {Kind: "model", Description: "Set model for new sessions from this window (not saved)"},
	"effort": {Kind: "command", Description: "Set effort for new sessions from this window (not saved)"},
	"fast":   {Kind: "command", Description: "Turn fast mode on or off for new sessions from this window (not saved)"},
	"resume": {Kind: "command"},
	"exit":   {Kind: "command"},
}

// viewDefaults are the descriptions of /exit and /resume when the
// session's menu does not list them.
var viewDefaults = map[string]string{"exit": "Exit the CLI", "resume": "Resume a past session"}

// menuCommands lists the menu's commands: the session's (Options.Commands)
// or, without them, the ones the view runs itself.
func (h *Hub) menuCommands() []MenuCommand {
	var list []MenuCommand
	if h.o.Commands != nil {
		list = h.o.Commands()
	}
	// The view's own commands are always there, whatever the session's
	// menu holds.
	have := map[string]bool{}
	for _, c := range list {
		have[strings.ToLower(c.Name)] = true
	}
	for _, n := range []string{"effort", "exit", "fast", "model", "resume"} {
		if !have[n] {
			list = append(list, MenuCommand{Name: n, Description: viewDefaults[n]})
		}
	}
	out := make([]MenuCommand, 0, len(list))
	for _, c := range list {
		if v, ok := viewCommands[c.Name]; ok {
			c.Kind, c.Dispatch = v.Kind, false
			if v.Description != "" {
				c.Description = v.Description
			}
		}
		if c.Kind == "" {
			c.Kind = "command"
		}
		out = append(out, c)
	}
	return out
}

// menuItems feeds the dispatch input's "/" menu.
func (h *Hub) menuItems() []composer.MenuItem {
	cmds := h.menuCommands()
	items := make([]composer.MenuItem, 0, len(cmds))
	for _, c := range cmds {
		// Claude Code lists the user's and the project's commands first,
		// then every other one by name, built-in or bundled alike (the
		// composer's order: scoped groups before the unscoped prompt
		// group).
		items = append(items, composer.MenuItem{Name: c.Name, Aliases: c.Aliases, Scope: c.Scope, Prompt: true,
			Description: c.Kind + " · " + firstLine(c.Description)})
	}
	return items
}

// menuCommand finds a command of the menu by name or alias.
func (h *Hub) menuCommand(name string) (MenuCommand, bool) {
	n := strings.ToLower(name)
	for _, c := range h.menuCommands() {
		if strings.ToLower(c.Name) == n {
			return c, true
		}
		for _, a := range c.Aliases {
			if strings.ToLower(a) == n {
				return c, true
			}
		}
	}
	return MenuCommand{}, false
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(l)
}

// Claude Code 2.1.341's "/" menu geometry in the agents view: the name
// column is 33 cells after the marker (a longer name keeps its end:
// `…long-skill-name-for-width-test`), a row is cut two columns short of
// the edge, and the menu shows half the screen's height less one rows,
// then `↓ N more`.
const menuNameW = 33

// menuRows is the number of commands the menu shows at height hgt.
func menuRows(hgt int) int { return max(hgt/2-1, 1) }

// slashMenuView draws the open "/" menu (nil when none is open): it takes
// the place of the list's last rows, right above the input.
func (h *Hub) slashMenuView(env dialogs.Env, w, hgt int) []string {
	if !h.menuOpen() {
		return nil
	}
	rows, sel, ok := h.in.SlashMenuRows()
	if !ok || len(rows) == 0 {
		return nil
	}
	th, g := env.Theme, env.Glyphs
	n := menuRows(hgt)
	start := 0
	if sel >= n {
		start = sel - n + 1
	}
	end := min(start+n, len(rows))
	// Claude Code 2.1.341 (live): when every match fits, a long
	// description wraps under itself; otherwise rows are cut with "…".
	wrap := start == 0 && end == len(rows)
	var out []string
	for i := start; i < end; i++ {
		r := rows[i]
		name := r.Label
		if term.Width(name) > menuNameW-2 {
			name = g.Ellipsis + keepEnd(name, menuNameW-2-term.Width(g.Ellipsis))
		}
		mark, tok := "    ", theme.Subtle
		if i == sel {
			mark, tok = "  "+g.Prompt+" ", theme.Suggestion
		}
		lead := mark + term.PadRight(name, menuNameW)
		if dw := w - 2 - term.Width(lead); wrap && dw >= 10 && term.Width(r.Item.Description) > dw {
			for j, l := range wrapSpaces(r.Item.Description, dw) {
				if j > 0 {
					lead = strings.Repeat(" ", term.Width(lead))
				}
				out = append(out, th.Render(tok, clipEnd(lead+strings.TrimRight(l, " "), max(w-2, 1), g.Ellipsis)))
			}
			continue
		}
		line := lead + r.Item.Description
		out = append(out, th.Render(tok, clipEnd(line, max(w-2, 1), g.Ellipsis)))
	}
	if end < len(rows) {
		out = append(out, th.Render(theme.Subtle, "    "+arrows(g, "↓")+" "+itoa(len(rows)-end)+" more"))
	}
	return out
}

// slashEnter is Enter on a typed "/" line (done false: the line is the
// task of a new session, as an unknown name is in Claude Code).
func (h *Hub) slashEnter(text string) (bool, *slashRun) {
	name, args, _ := strings.Cut(strings.TrimPrefix(text, "/"), " ")
	fromMenu := false
	if rows, sel, ok := h.in.SlashMenuRows(); ok && sel >= 0 {
		name, fromMenu = rows[sel].Item.Name, true
	}
	c, known := h.menuCommand(name)
	switch {
	case known && c.Dispatch && fromMenu:
		// Claude Code: Enter completes the row and closes the menu;
		// Enter again starts a session that runs it.
		v := "/" + c.Name
		if a := strings.TrimSpace(args); a != "" {
			v += " " + a
		}
		h.in.SetValue(v)
		h.in.CloseMenu()
		return true, nil
	case known && !c.Dispatch:
		return true, &slashRun{name: c.Name, args: args}
	case !known && hubCommandNames[strings.ToLower(name)]:
		// sxh's own defaults commands (/mode, /isolate, /new): typed,
		// not listed (Claude Code's menu has none of them).
		return true, &slashRun{name: strings.ToLower(name), args: args}
	case !known && strings.EqualFold(name, "stop"):
		// Claude Code 2.1.345 (live 2.1.346, captures
		// cc-2.1.346/agents-view-stop): /stop is not in the menu, and
		// typed it starts no session: the draft stays and the hint row
		// says to run it in a session.
		return true, &slashRun{name: "stop", args: args}
	}
	return false, nil
}

// slashRun is a command the agents view runs itself.
type slashRun struct{ name, args string }

// keepEnd is the last w columns of s.
func keepEnd(s string, w int) string {
	r := []rune(s)
	for i := range r {
		if term.Width(string(r[i:])) <= w {
			return string(r[i:])
		}
	}
	return ""
}

// clipEnd cuts s to w columns with the ellipsis, dropping the spaces
// before it (`summarizing the conversation so…`).
func clipEnd(s string, w int, el string) string {
	if term.Width(s) <= w {
		return s
	}
	ew := term.Width(el)
	if w <= ew {
		return term.TruncateWith(s, w, "")
	}
	return strings.TrimRight(term.TruncateWith(s, w-ew, ""), " ") + el
}

// wrapSpaces wraps text at spaces only (Claude Code keeps
// `auto-summarizing` whole); a word wider than w is cut by the caller.
func wrapSpaces(text string, w int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(text) {
		switch {
		case line == "":
			line = word
		case term.Width(line)+1+term.Width(word) <= w:
			line += " " + word
		default:
			out = append(out, line)
			line = word
		}
	}
	return append(out, line)
}
