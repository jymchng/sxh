package dialogs

import (
	"math"
	"sort"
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

// HelpIntro is the General tab's first paragraph (Claude Code 2.1.337,
// "Claude" → "sxh").
const HelpIntro = "sxh understands your codebase, makes edits with your permission, and runs commands \u2014 right from your terminal."

// ShortcutEntries returns the `?` panel entries ("<keys> <text>") from the
// keymap (so rebinding updates them). The hint of a feature the daemon
// does not offer stays listed, dimmed, with the missing capability named
// (ARCH-05: `<keys> <text> · needs <gate>`).
func ShortcutEntries(env Env) []string {
	if env.Keys == nil {
		return nil
	}
	var out []string
	for _, h := range env.Keys.Hints(nil) {
		h = newlineHint(env, h)
		if h.Feature != "" && !env.HasGate(h.Feature) {
			if strings.HasPrefix(h.Feature, "tui:") {
				continue // a state of this client (a pane open), not a daemon feature
			}
			e := h.Keys + " " + h.Text + " · needs " + h.Feature
			if env.Theme != nil {
				e = env.Theme.Render(theme.Subtle, e)
			}
			out = append(out, e)
			continue
		}
		out = append(out, h.Keys+" "+h.Text)
	}
	return out
}

// HelpDocs is the docs link at the foot of every tab (Claude Code:
// `For more help: https://code.claude.com/docs/en/overview`).
const HelpDocs = "https://github.com/jymchng/sxh/tree/main/docs"

// HelpCommandsDocs is the `Docs:` line of `/help <command>` for a
// built-in command (Claude Code: https://code.claude.com/docs/en/commands).
const HelpCommandsDocs = "https://github.com/jymchng/sxh/blob/main/docs/tui/README.md"

// Claude Code's row thresholds: with at least helpTallRows terminal rows
// the General tab shows the /powerup line and the footer the /feedback
// line; below it the General tab is compact, with no gap before
// Shortcuts under helpGapRows rows or 80 columns.
const (
	helpTallRows = 44
	helpGapRows  = 30
)

// Help is the /help pane: tabs General, Commands and Custom commands
// (Claude Code 2.1.341). A list tab opens with the focus on the tabs
// (typing does nothing, ↓ enters the search field); in the search field
// typing filters by name, ↑ returns to the tabs, ↓ moves into the list,
// Esc clears the query or goes back to the tabs; in the list ↑ on its
// first row returns to the search field.
type Help struct {
	tabs     Tabs
	commands []HelpCommand
	custom   []HelpCommand
	// Rows is the terminal height (Claude Code's thresholds read it);
	// 0 uses the pane height.
	Rows   func() int
	query  [3]string
	focus  [3]int // helpTabs, helpSearch or helpList
	cursor [3]int
	offset int
}

// NewHelp builds the help pane: the built-in commands, then the custom
// commands, skills and MCP prompts (Description carries the source).
// Both lists are sorted by name, as Claude Code sorts them.
func NewHelp(cmds, custom []HelpCommand) *Help {
	sortHelp(cmds)
	sortHelp(custom)
	return &Help{tabs: Tabs{Title: "Help", Labels: []string{"General", "Commands", "Custom commands"}}, commands: cmds, custom: custom}
}

func sortHelp(l []HelpCommand) {
	sort.SliceStable(l, func(i, j int) bool { return l[i].Name < l[j].Name })
}

// all is the entries of the current list tab (nil on General).
func (d *Help) all() []HelpCommand {
	switch d.tabs.Index {
	case 1:
		return d.commands
	case 2:
		return d.custom
	}
	return nil
}

// list is the current tab's entries whose `/name` contains the query.
func (d *Help) list() []HelpCommand {
	q := strings.ToLower(d.query[d.tabs.Index])
	var out []HelpCommand
	for _, c := range d.all() {
		if strings.Contains(strings.ToLower("/"+c.Name), q) {
			out = append(out, c)
		}
	}
	return out
}

// The focus of a list tab.
const (
	helpTabs = iota
	helpSearch
	helpList
)

// searching reports whether the search field has the focus.
func (d *Help) searching() bool {
	i := d.tabs.Index
	return i > 0 && len(d.all()) > 0 && d.focus[i] == helpSearch
}

// inList reports whether the list has the focus.
func (d *Help) inList() bool {
	i := d.tabs.Index
	return i > 0 && len(d.all()) > 0 && d.focus[i] == helpList
}

// SearchOwnsEsc: Esc clears a non-empty query instead of closing.
func (d *Help) searchOwnsEsc() bool { return d.searching() && d.query[d.tabs.Index] != "" }

func (d *Help) ID() string           { return "help" }
func (d *Help) Placement() Placement { return Pane }
func (d *Help) Modal() bool          { return true }
func (d *Help) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Help, keymap.Tabs, keymap.Select}
}

func (d *Help) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	i := d.tabs.Index
	// While the search field has the focus, printable keys bound to list
	// actions (j, k, digits) are typed.
	if d.searching() && len([]rune(key)) == 1 && a != keymap.SelectCancel && a != keymap.AppEscape {
		d.typeText(key)
		return true, nil
	}
	if (a == keymap.TabsPrev || a == keymap.TabsNext) && d.searching() && d.query[i] != "" {
		return true, nil // the cursor stays in the field
	}
	if d.tabs.Action(a) {
		d.offset = 0
		d.focus[d.tabs.Index] = helpTabs
		return true, nil
	}
	switch a {
	case keymap.SelectCancel, keymap.AppEscape:
		if d.searchOwnsEsc() {
			d.query[i], d.cursor[i] = "", 0
			return true, nil
		}
		if d.searching() {
			d.focus[i] = helpTabs // "esc to go back"
			return true, nil
		}
		return true, Close(d.ID(), "") // "Help dialog dismissed": dropped in fullscreen
	case keymap.SelectPrev:
		if i == 0 {
			return true, nil
		}
		switch d.focus[i] {
		case helpList:
			if d.cursor[i] == 0 {
				d.focus[i] = helpSearch
			} else {
				d.cursor[i]--
			}
		case helpSearch:
			d.focus[i] = helpTabs
		}
		return true, nil
	case keymap.SelectNext:
		if i == 0 {
			return true, nil
		}
		n := len(d.list())
		switch d.focus[i] {
		case helpTabs:
			if len(d.all()) > 0 {
				d.focus[i] = helpSearch
			}
		case helpSearch:
			if n > 0 {
				d.focus[i], d.cursor[i] = helpList, 0
			}
		default:
			if d.cursor[i] < n-1 {
				d.cursor[i]++
			}
		}
		return true, nil
	}
	return true, nil // modal: swallow everything else
}

func (d *Help) typeText(s string) {
	i := d.tabs.Index
	d.query[i] += term.Sanitize(s, term.Inline)
	d.cursor[i], d.offset = 0, 0
}

func (d *Help) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	i := d.tabs.Index
	switch {
	case msg.String() == "tab":
		d.tabs.Action(keymap.TabsNext)
		return true, nil
	case msg.String() == "shift+tab":
		d.tabs.Action(keymap.TabsPrev)
		return true, nil
	case i == 0 || len(d.all()) == 0:
		return true, nil
	case d.focus[i] == helpTabs:
		return true, nil // the tabs take no text
	case msg.Code == tea.KeyBackspace:
		if r := []rune(d.query[i]); len(r) > 0 {
			d.query[i] = string(r[:len(r)-1])
			d.cursor[i] = 0
		}
		d.focus[i] = helpSearch
		return true, nil
	case msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0:
		d.focus[i] = helpSearch
		d.typeText(msg.Text)
		return true, nil
	}
	return true, nil
}

// Paste types pasted text into the search field.
func (d *Help) Paste(text string) bool {
	if d.tabs.Index == 0 || len(d.all()) == 0 || d.focus[d.tabs.Index] == helpTabs {
		return false
	}
	d.focus[d.tabs.Index] = helpSearch
	d.typeText(strings.ReplaceAll(text, "\n", " "))
	return true
}

func (d *Help) Sync(env Env, ch state.Change) tea.Cmd { return nil }
func (d *Help) Height(env Env, w int) int             { return len(d.View(env, w, 1<<20)) }

func (d *Help) rows(h int) int {
	if d.Rows != nil {
		if r := d.Rows(); r > 0 {
			return r
		}
	}
	return h
}

func (d *Help) View(env Env, w, h int) []string {
	th := env.Theme
	rows := d.rows(h)
	tall := rows >= helpTallRows
	// The tabs are drawn blurred while the search field or the list has
	// the focus.
	d.tabs.Blurred = d.searching() || d.inList()
	body := []string{d.tabs.View(th, w), ""}
	footer := []string{"", "  For more help: " + HelpDocs}
	if tall {
		footer = append(footer, "", "  "+th.Render(theme.Subtle, "Something else? Use /feedback to report bugs or request features."))
	}
	i := d.tabs.Index
	hint := "←/→ to switch · esc to close"
	switch {
	case i == 0 || len(d.all()) == 0:
	case d.searchOwnsEsc():
		hint = "esc to clear"
	case d.searching():
		hint = "↓ to navigate · ←/→ to switch · esc to go back"
	case d.inList():
		hint = "↑/↓ to navigate · ←/→ to switch · esc to close"
	default:
		hint = "↓ to navigate · ←/→ to switch · esc to close"
	}
	switch {
	case i == 0:
		body = append(body, Indent(HelpIntro, w-2, 2)...)
		if tall {
			body = append(body, "", "  "+th.Render(theme.Subtle, "New here? Run ")+th.Render(theme.Suggestion, "/powerup")+th.Render(theme.Subtle, " to learn the features most people miss."))
		}
		if tall || (rows >= helpGapRows && w >= 80) {
			body = append(body, "")
		}
		body = append(body, "  "+th.Render(theme.TextStrong, "Shortcuts"))
		// Claude Code's three columns, as the ? panel.
		if cols := shortcutColumns(env, w); cols != nil {
			body = append(body, cols...)
		} else {
			body = append(body, Columns(ShortcutEntries(env), w, 2)...)
		}
	case len(d.all()) == 0:
		body = append(body, "  No custom commands yet")
		body = append(body, "  "+th.Render(theme.Subtle, "Add a command as a SKILL.md file in .sxh/skills/<name>/"))
	default:
		body = append(body, d.searchView(env, w)...)
		body = append(body, "")
		list := d.list()
		if len(list) == 0 {
			body = append(body, "  "+th.Render(theme.Subtle, "No commands match \""+d.query[i]+"\""))
			break
		}
		nameW := 0
		for _, c := range list {
			nameW = max(nameW, term.Width("/"+c.Name))
		}
		// The longest name and three cells (Claude Code 2.1.341).
		nameW = min(nameW+3, max(w/2, 12))
		room := max(h-1-len(body)-len(footer)-2, 1)
		if len(list) > room && room > 1 {
			room-- // the "↓ N more" row
		}
		cur := d.cursor[i]
		if cur < d.offset {
			d.offset = cur
		}
		if cur >= d.offset+room {
			d.offset = cur - room + 1
		}
		if d.offset > max(len(list)-room, 0) {
			d.offset = max(len(list)-room, 0)
		}
		end := min(d.offset+room, len(list))
		for k, c := range list[d.offset:end] {
			// The list's row is marked: dim while the focus is above it,
			// in the suggestion colour (with the name) once in the list.
			at := d.offset+k == cur
			mark := "  "
			name := term.PadRight("/"+c.Name, nameW)
			pad := strings.Repeat(" ", nameW-term.Width("/"+c.Name))
			label := "/" + c.Name
			switch {
			case at && d.inList():
				mark = th.Render(theme.Suggestion, env.Glyphs.Prompt) + " "
				name = th.Render(theme.Suggestion, label) + pad
			case at:
				mark = th.Render(theme.Subtle, env.Glyphs.Prompt) + " "
			}
			desc := term.Truncate(kitClean(c.Description), max(w-8-nameW, 1))
			body = append(body, "  "+mark+name+th.Render(theme.Subtle, desc))
		}
		if rest := len(list) - end; rest > 0 {
			body = append(body, "  "+th.Render(theme.Subtle, env.Glyphs.Down+" "+itoa(rest)+" more"))
		}
	}
	body = append(body, footer...)
	return Frame{RuleTok: theme.Rule, Margin: 2, Hint: hint}.Render(env, body, w, h)
}

// searchView is the search field of the list tabs.
func (d *Help) searchView(env Env, w int) []string {
	// Claude Code 2.1.341: "⌕ type to search", dim; focused, the glyph
	// in the suggestion colour and a reverse-video caret.
	th := env.Theme
	q := d.query[d.tabs.Index]
	const placeholder = "type to search"
	var text string
	switch {
	case !d.searching() && q == "":
		text = th.Render(theme.Subtle, env.Glyphs.Search+" "+placeholder)
	case !d.searching():
		text = th.Render(theme.Subtle, env.Glyphs.Search) + " " + q
	case q == "":
		text = th.Render(theme.Suggestion, env.Glyphs.Search) + " " + theme.Spec{Reverse: true}.Render(placeholder[:1]) + th.Render(theme.Subtle, placeholder[1:])
	default:
		text = th.Render(theme.Suggestion, env.Glyphs.Search) + " " + q + theme.Spec{Reverse: true}.Render(" ")
	}
	return []string{"  " + term.Truncate(text, w-2)}
}

func kitClean(s string) string { return term.Sanitize(s, term.Inline) }

// HelpUsage is `/help <command>`'s output (Claude Code commandUsage):
// "/name <hint>", the description, "Also: /alias, …" and, for a
// built-in command, "Docs: <url>"; empty lines dropped, spaces folded.
func HelpUsage(name, argHint, description string, aliases []string, builtin bool) string {
	var al []string
	for _, a := range aliases {
		al = append(al, "/"+a)
	}
	lines := []string{"/" + name + " " + argHint, description}
	if len(al) > 0 {
		lines = append(lines, "Also: "+strings.Join(al, ", "))
	}
	if builtin {
		lines = append(lines, "Docs: "+HelpCommandsDocs)
	}
	var out []string
	for _, l := range lines {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// newlineHint names Shift+Enter for a new line in a terminal that sends
// it by itself. Claude Code 2.1.358 (live, OWN-122): `shift+enter to add
// a line` with TERM=xterm-ghostty, TERM=xterm-kitty and TERM_PROGRAM
// iTerm.app, WezTerm and WarpTerminal; `backslash (\) then enter to add
// a line` with xterm-256color, tmux, alacritty, Apple_Terminal, vscode
// and WT_SESSION.
func newlineHint(env Env, h keymap.Hint) keymap.Hint {
	if env.ShiftEnter && h.Keys == keymap.BackslashNewlineKeys {
		h.Keys = "shift+enter"
	}
	return h
}

// Claude Code's `?` panel has three columns: the first as wide as its
// entries plus two cells, the second 35 cells, the third the rest;
// an entry wider than its column wraps in it (2.1.339 at 160 columns:
// `backslash (\) then enter to add a` / `line`).
// Since 2.1.348 the first column is at most 24 cells (live 2.1.351 at
// 120 columns, captures cc-2.1.351/tui/shortcuts-help: `ctrl+] to open
// the` / `link at the cursor`).
const (
	shortcutsFirstMaxW = 24
	shortcutsSecondW   = 35
	shortcutsThirdW    = 27
)

// shortcutColumns lays the ? panel out in Claude Code's three columns
// (nil when the terminal is too narrow for them).
func shortcutColumns(env Env, w int) []string {
	if env.Keys == nil {
		return nil
	}
	var cols [3][]string
	for _, h := range env.Keys.Hints(func(f string) bool { return f == "" || env.HasGate(f) }) {
		h = newlineHint(env, h)
		c := keymap.HintColumn(h.Order) - 1
		cols[c] = append(cols[c], h.Keys+" "+h.Text)
	}
	firstW := 0
	for _, e := range cols[0] {
		firstW = max(firstW, min(term.Width(e)+2, shortcutsFirstMaxW))
	}
	widths := [3]int{firstW, shortcutsSecondW, w - 2 - firstW - shortcutsSecondW}
	// Narrower than the three columns and a two-cell margin on each
	// side: Claude Code 2.1.358 keeps the columns and shrinks them in
	// proportion (live at 60 to 88 columns, OWN-122: 22/31/23 at 80,
	// 19/27/20 at 70, 16/23/17 at 60). The third column counts as wide
	// as its longest entry; a column's edge is rounded on the screen.
	thirdW := 0
	for _, e := range cols[2] {
		thirdW = max(thirdW, term.Width(e))
	}
	if total, avail := firstW+shortcutsSecondW+thirdW, w-4; avail < total {
		if avail < 30 || total == 0 {
			return nil
		}
		keep := float64(avail) / float64(total)
		edge := func(cells int) int { return int(math.Floor(2 + float64(cells)*keep + 0.5)) }
		e1, e2 := edge(firstW), edge(firstW+shortcutsSecondW)
		widths = [3]int{e1 - 2, e2 - e1, w - 2 - e2 + 2}
	}
	var cells [3][]string
	n := 0
	for c := range cols {
		for _, e := range cols[c] {
			cells[c] = append(cells[c], term.Wrap(e, max(widths[c]-2, 1))...)
		}
		n = max(n, len(cells[c]))
	}
	out := make([]string, n)
	for r := 0; r < n; r++ {
		var b strings.Builder
		b.WriteString("  ")
		for c := range cells {
			cell := ""
			if r < len(cells[c]) {
				cell = cells[c][r]
			}
			if c < 2 {
				cell = term.PadRight(cell, widths[c])
			}
			b.WriteString(cell)
		}
		out[r] = strings.TrimRight(b.String(), " ")
	}
	return out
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
	rows := shortcutColumns(env, w)
	if rows == nil {
		rows = Columns(ShortcutEntries(env), w, 2)
	}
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
	return Frame{RuleTok: theme.Rule, Margin: 2, Hint: "esc to close"}.Render(env, body, w, h)
}
