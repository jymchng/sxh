package composer

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// MenuItem is one slash command offered by the menu. Unavailable commands
// are listed dimmed with their reason and cannot run (design §5.4: the
// menu is complete and honest even when the daemon lacks a capability).
type MenuItem struct {
	Name        string
	Aliases     []string
	ArgHint     string
	Description string
	Unavailable string
	// Source labels commands that do not come from the client's own
	// registry ("project", "user", "skill", "MCP"); shown after the
	// description.
	Source string
	// Scope is where a custom command or skill is defined ("user",
	// "project", "local", "managed", "plugin", ...): the unfiltered menu
	// groups them as Claude Code does.
	Scope string
	// Prompt marks a registry command that is a prompt command in Claude
	// Code (/init, /statusline): listed with the prompt commands.
	Prompt bool
	// Builtin marks a command of the client's own registry (MenuItems
	// sets it). Picking its row runs the built-in even when a skill or
	// custom command has its name (Claude Code 2.1.346).
	Builtin bool
}

// menuKind is what the token at the caret completes.
type menuKind uint8

const (
	menuNone     menuKind = iota
	menuSlash             // "/cmd" as the first token of the draft (runs on Enter)
	menuSlashMid          // "/cmd" later in the input (COMP-15, midToken)
	menuMention           // "@path", "@agent-x", "@server:uri" (COMP-17/18)
	menuEmoji             // ":smi" shortcodes (COMP-21)
	menuArg               // the arguments of a slash command (argmenu.go)
)

// token is the completable word at the caret: buf[start:end) with the
// query after its sigil.
type token struct {
	kind       menuKind
	start, end int
	query      string
	quoted     bool // a mention written `@"..."`
}

// menuRow is one rendered menu entry.
type menuRow struct {
	label       string // "/clear", "+ src/a.go", "😄 :smile:"
	desc        string
	unavailable string
	insert      string // replaces the token on accept
	slash       *MenuItem
	arg         *ArgRow
	mkind       string // a mention row's kind (MentionFile, ...)
	mtext       string // a mention row's displayText
}

// AddMenuSource adds slash-menu items from another source (daemon custom
// commands, skills, MCP prompts). A source item comes before a registry
// command of the same name, as in Claude Code, where the user's and the
// project's skills and commands come before the built-in ones.
func (m *Model) AddMenuSource(fn func() []MenuItem) { m.sources = append(m.sources, fn) }

// MenuItems returns every slash-menu item in Claude Code's index order:
// the added sources (custom commands, skills, MCP prompts) first, then
// the registry. A skill and a built-in command of the same name are both
// listed, the skill first (Claude Code 2.1.346, live: captures
// cc-2.1.346/builtin-vs-skill): the typed name runs the skill, picking
// the built-in's row runs the built-in (D346-16).
func (m *Model) MenuItems() []MenuItem {
	if f := &m.frame; f.depth > 0 {
		if !f.itemsOK {
			f.items, f.itemsOK = m.menuItems(), true
		}
		return f.items
	}
	return m.menuItems()
}

func (m *Model) menuItems() []MenuItem {
	var out []MenuItem
	seen := map[string]bool{}
	for _, src := range m.sources {
		for _, it := range src() {
			n := strings.ToLower(it.Name)
			if seen[n] {
				continue
			}
			seen[n] = true
			out = append(out, it)
		}
	}
	if m.opts.Commands != nil {
		reg := map[string]bool{}
		for _, it := range m.opts.Commands() {
			n := strings.ToLower(it.Name)
			if reg[n] {
				continue
			}
			reg[n] = true
			it.Builtin = true
			out = append(out, it)
		}
	}
	return out
}

// activeToken finds the completable token at the caret (once per frame
// scope: a frame asks for it many times).
func (m *Model) activeToken() token {
	if f := &m.frame; f.depth > 0 {
		if !f.tokOK {
			f.tok, f.tokOK = m.findToken(), true
		}
		return f.tok
	}
	return m.findToken()
}

func (m *Model) findToken() token {
	if m.disabled != "" || len(m.buf) == 0 || m.shell || (m.vim != nil && m.vim.mode != vimInsert) || m.histSuppressed() {
		return token{}
	}
	if q, ok := m.menuQuery(); ok {
		return token{kind: menuSlash, start: 0, end: m.firstTokenEnd(), query: q}
	}
	// A "/word" later in the input, as of the last edit (midToken). It
	// comes before the "@" list and the argument values, as in Claude
	// Code 2.1.341 ("/effort lo /us" and "/goal @file /us" list /usage);
	// with nothing to list, the others keep their turn.
	if t, ok := m.midToken(); ok && len(m.slashMatches(t)) > 0 {
		return t
	}
	// An "@" token at the caret opens the mention list also inside a slash
	// command's arguments ("/goal @fi"), as Claude Code does: it wins over
	// the argument list.
	if t, ok := m.mentionToken(); ok {
		return t
	}
	if in, ok := m.argDraft(); ok {
		return token{kind: menuArg, start: 0, end: len(m.buf), query: in}
	}
	// The ":shortcode" ending at the caret (the caret must end it).
	if m.cur < len(m.buf) && !unicode.IsSpace(m.buf[m.cur]) {
		return token{}
	}
	start := m.cur
	for start > 0 && !unicode.IsSpace(m.buf[start-1]) {
		start--
	}
	if start == m.cur {
		return token{}
	}
	word := m.buf[start:m.cur]
	q := string(word[1:])
	if word[0] != ':' || m.noEmoji || len([]rune(q)) < 2 || !isShortcodeQuery(q) {
		return token{}
	}
	return token{kind: menuEmoji, start: start, end: m.cur, query: strings.ToLower(q)}
}

// The mid-input "/" command menu, as Claude Code 2.1.341's fullscreen
// renderer shows it (COMP-15; live captures and notes in
// docs/cc-parity/captures/cc-2.1.341/midinput-slash/).
//
// Claude Code works the menu out when the text changes, from the word at
// the caret: the text before the caret ends with "/<word>" whose "/"
// starts a line or follows whitespace (its pattern `(?:^|\s)\/(\S*)$`),
// and the word runs on to the next whitespace after the caret. Moving
// the caret changes nothing: the menu of the last edit stays ("x /us"
// then Home still lists /usage; "x /us more" typed to its end lists
// nothing, also with the caret back after "/us"). The first token of
// the input is the leading menu's (menuSlash), never this one.
//
// A word with "/" or "." after its first character is a path. A command
// whose argument has its own completions (ArgList.Own: the directories
// of /add-dir and /cd, the session titles of /resume) keeps them: the
// command menu never opens in its arguments. A bare "/" lists nothing,
// unless the menu was open when the word was deleted down to it: then
// it lists every command, in the leading menu's order.
type midSlash struct {
	ok         bool
	start, end int
	word       string // buf[start:end] at the edit
	bare       bool   // a bare "/" that keeps the menu open
}

// midAt finds the "/word" at the caret.
func (m *Model) midAt() (start, end int, ok bool) {
	start = m.cur
	for start > 0 && !unicode.IsSpace(m.buf[start-1]) {
		start--
	}
	if start == 0 || start == m.cur || m.buf[start] != '/' {
		return 0, 0, false
	}
	end = m.cur
	for end < len(m.buf) && !unicode.IsSpace(m.buf[end]) {
		end++
	}
	if strings.ContainsAny(string(m.buf[start+1:end]), "/.") {
		return 0, 0, false // a path, not a command
	}
	return start, end, true
}

// noteMid records the mid-input token after an edit (changed). wasOpen
// says the mid-input menu was showing before the edit.
func (m *Model) noteMid(wasOpen bool) {
	old := m.mid
	m.mid = midSlash{}
	if m.disabled != "" || m.shell || (m.vim != nil && m.vim.mode != vimInsert) {
		return
	}
	start, end, ok := m.midAt()
	if !ok {
		return
	}
	m.mid = midSlash{ok: true, start: start, end: end, word: string(m.buf[start:end])}
	// The same word, deleted down to its "/".
	m.mid.bare = end == start+1 && wasOpen && old.ok && old.start == start
}

// midToken returns the recorded mid-input token while the text is still
// the one it was found in.
func (m *Model) midToken() (token, bool) {
	s := m.mid
	if !s.ok || s.end > len(m.buf) || s.start >= s.end || string(m.buf[s.start:s.end]) != s.word ||
		!unicode.IsSpace(m.buf[s.start-1]) || (s.end < len(m.buf) && !unicode.IsSpace(m.buf[s.end])) {
		return token{}, false
	}
	if m.buf[0] == '/' && m.opts.CommandArgs != nil && m.opts.CommandArgs(string(m.buf)).Own {
		return token{}, false
	}
	return token{kind: menuSlashMid, start: s.start, end: s.end, query: strings.ToLower(s.word[1:])}, true
}

// midAtCaret reports whether the caret is still in the mid-input token
// t (after its "/"): Tab and Enter complete it only there. With the
// caret elsewhere Claude Code's Tab closes the menu and Enter sends the
// prompt as typed.
func (m *Model) midAtCaret(t token) bool {
	start, end, ok := m.midAt()
	return ok && start == t.start && end == t.end
}

func isShortcodeQuery(q string) bool {
	for _, r := range q {
		if !(r == '_' || r == '-' || r == '+' || unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return false
		}
	}
	return true
}

// menuQuery returns the command token being typed ("" + ok=false when the
// menu should be closed): the draft starts with "/", the caret is inside
// the first token, and that token has not been completed with a space.
func (m *Model) menuQuery() (string, bool) {
	if m.disabled != "" || len(m.buf) == 0 || m.buf[0] != '/' {
		return "", false
	}
	end := m.firstTokenEnd()
	if end < len(m.buf) || m.cur > end {
		return "", false
	}
	return strings.ToLower(string(m.buf[1:end])), true
}

// MenuOpen reports whether a completion menu is showing.
func (m *Model) MenuOpen() bool {
	if m.menuDismissed {
		return false
	}
	t := m.activeToken()
	switch t.kind {
	case menuSlash:
		return true
	case menuMention:
		// Claude Code shows no "@" list while nothing matches.
		return !m.ccMentions() || len(m.rowsFor(t)) > 0
	case menuSlashMid, menuEmoji, menuArg:
		return len(m.rowsFor(t)) > 0
	}
	return false
}

// MenuEntry is a row of the open "/" menu for a caller that draws the
// menu itself (the agents view): the label as typed ("/name" or
// "/name (alias)") and the command.
type MenuEntry struct {
	Label string
	Item  MenuItem
}

// SlashMenuRows returns the rows of the open "/" menu and the selected
// one (-1: none); ok is false when no "/" menu is open.
func (m *Model) SlashMenuRows() (rows []MenuEntry, sel int, ok bool) {
	if !m.MenuOpen() {
		return nil, -1, false
	}
	t := m.activeToken()
	if t.kind != menuSlash {
		return nil, -1, false
	}
	all := m.rowsFor(t)
	for _, r := range all {
		if r.slash != nil {
			rows = append(rows, MenuEntry{Label: r.label, Item: *r.slash})
		}
	}
	sel = -1
	if len(rows) > 0 && !m.noSelection(t, all) {
		sel = clamp(m.menuSel, 0, len(rows)-1)
	}
	return rows, sel, true
}

// CloseMenu hides the menu and keeps the text. Editing the draft reopens
// it.
func (m *Model) CloseMenu() { m.menuDismissed = true }

// rowsFor lists the menu rows for a token. Within a frame scope the
// slash rows of the token are built once.
func (m *Model) rowsFor(t token) []menuRow {
	if f := &m.frame; f.depth > 0 && (t.kind == menuSlash || t.kind == menuSlashMid) {
		if !f.rowsOK || f.rowsTok != t {
			f.rows, f.rowsTok, f.rowsOK = m.buildRows(t), t, true
		}
		return f.rows
	}
	return m.buildRows(t)
}

func (m *Model) buildRows(t token) []menuRow {
	switch t.kind {
	case menuSlash, menuSlashMid:
		matches := m.slashMatches(t)
		out := make([]menuRow, len(matches))
		for i := range matches {
			it, alias := matches[i].item, matches[i].alias
			if t.kind == menuSlashMid {
				alias = "" // mid-input, only names match
			}
			label, insert := "/"+it.Name, "/"+it.Name+" "
			if alias != "" {
				// Claude Code shows the alias the query matched and
				// inserts it: "/exit (quit)" completes to "/quit ".
				label += " (" + alias + ")"
				insert = "/" + alias + " "
			}
			out[i] = menuRow{label: label, desc: menuDesc(it), unavailable: it.Unavailable, insert: insert, slash: &it}
		}
		return out
	case menuMention:
		return m.mentionRows(t.query)
	case menuEmoji:
		return emojiRows(t.query)
	case menuArg:
		return argRows(m.argList())
	}
	return nil
}

// slashMatches lists the menu's commands for the token, as Claude Code
// 2.1.337 orders them (cmdmatch.go). Commands this daemon cannot run are
// left out, as Claude Code leaves out the commands it has turned off.
func (m *Model) slashMatches(t token) []slashMatch {
	var items []MenuItem
	for _, it := range m.MenuItems() {
		if it.Unavailable == "" {
			items = append(items, it)
		}
	}
	if t.query == "" {
		if t.kind == menuSlashMid && !m.mid.bare {
			return nil
		}
		ordered := unfilteredOrder(items)
		out := make([]slashMatch, len(ordered))
		for i, it := range ordered {
			out[i] = slashMatch{item: it}
		}
		return out
	}
	if t.kind == menuSlashMid {
		// Mid-input, only the names the word starts are offered (no
		// alias, no fuzzy match), and only when one of them is longer
		// than the word: "x /usage" lists nothing, "x /status" lists
		// /status and /statusline.
		var pre []MenuItem
		longer := false
		for _, it := range items {
			n := strings.ToLower(it.Name)
			last := n[strings.LastIndex(n, ":")+1:]
			if strings.HasPrefix(n, t.query) || strings.HasPrefix(last, t.query) {
				pre = append(pre, it)
				longer = longer || len(n) > len(t.query)
			}
		}
		if !longer {
			return nil
		}
		items = pre
	}
	if m.opts.SlashByName {
		var pre, sub []slashMatch
		q := strings.ToLower(t.query)
		for _, it := range unfilteredOrder(items) {
			switch n := strings.ToLower(it.Name); {
			case strings.HasPrefix(n, q):
				pre = append(pre, slashMatch{item: it})
			case strings.Contains(n, q):
				sub = append(sub, slashMatch{item: it})
			}
		}
		return append(pre, sub...)
	}
	return rankSlash(t.query, items)
}

// selectedRow returns the highlighted menu row.
func (m *Model) selectedRow() (menuRow, token, bool) {
	if m.menuDismissed {
		return menuRow{}, token{}, false
	}
	t := m.activeToken()
	rows := m.rowsFor(t)
	if len(rows) == 0 {
		return menuRow{}, t, false
	}
	if m.noSelection(t, rows) {
		return menuRow{}, t, false
	}
	return rows[clamp(m.menuSel, 0, len(rows)-1)], t, true
}

// noSelection reports Claude Code's unselected state: for a typed query
// whose best row the query does not start (only a fuzzy or description
// match), no row is selected until an arrow key moves into the list.
func (m *Model) noSelection(t token, rows []menuRow) bool {
	if m.menuMoved || len(rows) == 0 {
		return false
	}
	if t.kind == menuSlashMid {
		// The mid-input menu opens with no row selected: Enter sends the
		// prompt as typed, Down selects the first row and Up the last.
		return true
	}
	if t.kind == menuArg {
		// Argument values open unselected; directory rows open with the
		// first one marked.
		return !m.argList().SelectFirst
	}
	if t.kind == menuMention && !m.opts.MentionSelectFirst {
		// Claude Code's "@" list opens with no row selected
		// (selectedSuggestion -1): Enter sends the prompt, an arrow key
		// moves into the list, Tab completes. Its path completion
		// selects the first row.
		return !m.mentions.selectFirst
	}
	if t.kind != menuSlash || t.query == "" || rows[0].slash == nil || m.opts.SlashByName {
		return false
	}
	return !selectsFirst(t.query, *rows[0].slash)
}

// selectedItem returns the highlighted slash command.
func (m *Model) selectedItem() (MenuItem, bool) {
	r, t, ok := m.selectedRow()
	if !ok || t.kind != menuSlash || r.slash == nil {
		return MenuItem{}, false
	}
	return *r.slash, true
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (m *Model) moveMenu(delta int) {
	n := len(m.rowsFor(m.activeToken()))
	if n == 0 {
		return
	}
	t := m.activeToken()
	if m.noSelection(t, m.rowsFor(t)) {
		m.menuMoved = true
		if delta > 0 {
			m.menuSel = 0
		} else {
			m.menuSel = n - 1
		}
		return
	}
	m.menuMoved = true
	m.menuSel = ((m.menuSel+delta)%n + n) % n
}

// acceptMenu replaces the token with the selected row's insertion (Tab,
// or Enter for a non-command row): "/<name> " for commands, "@path " for
// files and "@dir/ " for directories (the menu closes, as in Claude
// Code), the emoji for a shortcode. With tab, a mention token is first
// extended to the listed paths' common prefix when that is longer
// (mentionPrefix): "@docs/cc" → "@docs/cc-parity/", menu still open.
// It returns false when nothing was taken (Enter then sends the prompt).
func (m *Model) acceptMenu(tab bool) bool {
	r, t, ok := m.selectedRow()
	if t.kind == menuSlashMid && !m.menuDismissed {
		if !m.midAtCaret(t) {
			// The caret left the word: the menu closes, the text stays.
			m.CloseMenu()
			return tab
		}
		if !ok && tab {
			if rows := m.rowsFor(t); len(rows) > 0 {
				r, ok = rows[0], true // Tab with no row selected takes the first
			}
		}
	}
	if t.kind == menuArg {
		if !ok && tab && !m.menuDismissed {
			if rows := m.rowsFor(t); len(rows) > 0 {
				r, ok = rows[0], true // Tab with no row selected takes the first
			}
		}
		if !ok {
			return false
		}
		m.acceptArg(r)
		return true
	}
	if tab && !m.menuDismissed && t.kind == menuMention && m.ccMentions() {
		if p := m.ccTabPrefix(t, m.rowsFor(t)); p != "" {
			r, ok = menuRow{insert: p}, true
		}
	}
	if !ok && tab && !m.menuDismissed && t.kind == menuMention {
		// Tab with no row selected takes the first one.
		if rows := m.rowsFor(t); len(rows) > 0 {
			r, ok = rows[0], true
		}
	}
	if !ok {
		return false
	}
	if r.unavailable != "" && t.kind == menuMention {
		return true // an explanatory row: nothing to insert
	}
	if tab && t.kind == menuMention && !m.ccMentions() {
		if p := m.mentionPrefix(t.query); p != "" {
			r.insert = "@" + p
		}
	}
	m.pushUndo(false)
	if t.kind == menuSlash {
		// Tab on a built-in's row: the pick is remembered, so Enter runs
		// the built-in and not a skill of its name.
		m.pickedBuiltin = ""
		if r.slash != nil && r.slash.Builtin {
			m.pickedBuiltin = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.insert), "/"))
		}
		rest := m.buf[m.firstTokenEnd():]
		nb := []rune(r.insert)
		if len(rest) > 0 && rest[0] == ' ' {
			rest = rest[1:]
		}
		m.buf = append(nb, rest...)
		m.cur = len(nb)
		m.changed()
		return true
	}
	ins := []rune(r.insert)
	nb := make([]rune, 0, len(m.buf)+len(ins))
	nb = append(nb, m.buf[:t.start]...)
	nb = append(nb, ins...)
	rest := m.buf[t.end:]
	// The hub's box does not double a space. Claude Code's "@" list
	// inserts its row with a space even before one (2.1.351, D347-40:
	// "@alpha.txt  tail"), and keeps the text after the token.
	if len(ins) > 0 && ins[len(ins)-1] == ' ' && len(rest) > 0 && rest[0] == ' ' && !(t.kind == menuMention && m.ccMentions()) {
		rest = rest[1:]
	}
	nb = append(nb, rest...)
	m.buf = nb
	m.cur = t.start + len(ins)
	m.changed()
	return true
}

func (m *Model) firstTokenEnd() int {
	end := 0
	for end < len(m.buf) && m.buf[end] != ' ' && m.buf[end] != '\n' && m.buf[end] != '\t' {
		end++
	}
	return end
}

// MenuView renders the open menu for the panel below the footer: two
// columns (name, description), the selected row marked with the prompt
// glyph and its description allowed two lines, a final "↓ N more" row,
// or `No commands match "/x"`. It returns nil when the menu is closed.
func (m *Model) MenuView(w, maxRows int) []string {
	if !m.MenuOpen() || maxRows <= 0 || w <= 0 {
		return nil
	}
	t := m.activeToken()
	rows := m.rowsFor(t)
	th := m.theme()
	if len(rows) == 0 {
		var msg string
		switch t.kind {
		case menuSlash:
			msg = fmt.Sprintf("  No commands match %q", "/"+t.query)
		case menuMention:
			msg = "  " + m.mentionEmptyText(t.query)
		}
		if msg == "" {
			return nil
		}
		return []string{th.Render(theme.Subtle, m.clip(msg, w))}
	}
	sel := clamp(m.menuSel, 0, len(rows)-1)
	mark := sel // the marked row; -1 while no row is selected
	if m.noSelection(t, rows) {
		mark = -1
	}
	const indent = 2
	var nameW int
	switch t.kind {
	case menuSlash, menuSlashMid:
		nameW = min(max(w*30/100, 18), 35)
	default:
		// Paths and shortcodes: as wide as the longest label (plus a gap)
		// up to 60% of the width.
		for _, r := range rows {
			nameW = max(nameW, term.Width(r.label)+2)
		}
		nameW = min(nameW, max(w*60/100, 18))
	}
	descW := w - indent - nameW
	hasDesc := false
	for _, r := range rows {
		if r.desc != "" {
			hasDesc = true
			break
		}
	}
	if descW < 8 || !hasDesc { // no description column
		descW = 0
		nameW = w - indent
	}
	rowsFor := func(i int) int {
		if i == mark && descW > 0 && term.Width(rows[i].desc) > descW {
			return 2
		}
		return 1
	}
	// Choose the window [start, end) containing sel that fits maxRows,
	// reserving one row for "↓ N more" when items remain below.
	fits := func(start int) int {
		used, end := 0, start
		for end < len(rows) {
			r := rowsFor(end)
			need := used + r
			if end+1 < len(rows) {
				need++ // room for the "↓ N more" row
			}
			if need > maxRows && end > start {
				break
			}
			used += r
			end++
			if need > maxRows {
				break
			}
		}
		return end
	}
	start := 0
	end := fits(start)
	for sel >= end && start < sel {
		start++
		end = fits(start)
	}
	var out []string
	glyph := m.glyphs().Prompt
	for i := start; i < end; i++ {
		r := rows[i]
		nameCell := term.PadRight(m.clip(r.label, nameW-1), nameW)
		prefix := strings.Repeat(" ", indent)
		if i == mark {
			prefix = term.PadRight(glyph+" ", indent)
		}
		if descW == 0 {
			out = append(out, m.styleRow(prefix+m.clip(r.label, nameW), i == mark, r))
			continue
		}
		if i == mark && term.Width(r.desc) > descW {
			lines := term.Wrap(r.desc, descW)
			first := lines[0]
			rest := strings.Join(lines[1:], " ")
			out = append(out, m.styleRow(prefix+nameCell+first, true, r))
			out = append(out, m.styleRow(strings.Repeat(" ", indent+nameW)+m.clip(rest, descW), true, r))
			continue
		}
		out = append(out, m.styleRow(prefix+nameCell+m.clip(r.desc, descW), i == mark, r))
	}
	if end < len(rows) || (t.kind == menuMention && m.mentions.more) {
		more := fmt.Sprintf("  %s %d more", m.glyphs().Down, len(rows)-end)
		if t.kind == menuMention && m.mentions.more {
			more = fmt.Sprintf("  %s more", m.glyphs().Down)
			if m.mentions.total > 0 {
				more = fmt.Sprintf("  %s %d more", m.glyphs().Down, max(m.mentions.total-end, 1))
			}
		}
		out = append(out, th.Render(theme.Subtle, m.clip(more, w)))
	}
	if len(out) > maxRows {
		out = out[:maxRows]
	}
	for i, l := range out {
		if term.Width(l) > w {
			out[i] = term.Truncate(l, w)
		}
	}
	return out
}

// clip truncates s to w columns with the glyph set's ellipsis, dropping
// the spaces before it ("conversation…", not "conversation …").
func (m *Model) clip(s string, w int) string {
	if term.Width(s) <= w {
		return s
	}
	el := m.glyphs().Ellipsis
	ew := term.Width(el)
	if w <= ew {
		return term.TruncateWith(s, w, "")
	}
	return strings.TrimRight(term.TruncateWith(s, w-ew, ""), " ") + el
}

func menuDesc(it MenuItem) string {
	d := it.Description
	if it.Source != "" {
		if d != "" {
			d += " "
		}
		d += "(" + it.Source + ")"
	}
	if it.Unavailable == "" {
		return d
	}
	if d == "" {
		return it.Unavailable
	}
	return d + " (" + it.Unavailable + ")"
}

func (m *Model) styleRow(row string, selected bool, r menuRow) string {
	th := m.theme()
	switch {
	case r.unavailable != "":
		return th.Render(theme.Subtle, row)
	case selected:
		return th.Render(theme.Suggestion, row)
	}
	return row
}

// Suggest returns the closest command name for an unknown one (for "did
// you mean /x?"): a unique-ish prefix match first, then the smallest edit
// distance <= 2 over names and aliases; "" when nothing is close.
func Suggest(name string, items []MenuItem) string {
	name = strings.ToLower(strings.TrimPrefix(name, "/"))
	if name == "" {
		return ""
	}
	var prefix []string
	for _, it := range items {
		if strings.HasPrefix(strings.ToLower(it.Name), name) {
			prefix = append(prefix, it.Name)
		}
	}
	if len(prefix) > 0 {
		sort.Strings(prefix)
		return prefix[0]
	}
	best, bestD := "", 3
	for _, it := range items {
		for _, n := range append([]string{it.Name}, it.Aliases...) {
			d := editDistance(name, strings.ToLower(n))
			if d < bestD || (d == bestD && best != "" && it.Name < best) {
				best, bestD = it.Name, d
			}
		}
	}
	if bestD <= 2 {
		return best
	}
	return ""
}

func editDistance(a, b string) int {
	ar, br := []rune(a), []rune(b)
	prev := make([]int, len(br)+1)
	cur := make([]int, len(br)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ar); i++ {
		cur[0] = i
		for j := 1; j <= len(br); j++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(br)]
}

// frameMemo holds what the composer works out from its state and its
// menu sources for one frame (PERF-TUI-04): the menu items, the token at
// the caret, the slash rows and the name column. It is valid only inside
// a Frame scope, in which nothing changes the composer or the sources
// (the app opens one around its pure Render), so it never outlives the
// state it was computed from.
type frameMemo struct {
	depth   int
	items   []MenuItem
	itemsOK bool
	tok     token
	tokOK   bool
	rows    []menuRow
	rowsTok token
	rowsOK  bool
	nameW   int
	nameWOK bool
}

// Frame opens a frame scope (scopes nest); the returned func closes it.
// Callers open it where the composer and its menu sources stay as they
// are until it closes, such as a pure view.
func (m *Model) Frame() func() {
	f := &m.frame
	if f.depth == 0 {
		*f = frameMemo{}
	}
	f.depth++
	return func() {
		if f.depth--; f.depth == 0 {
			*f = frameMemo{}
		}
	}
}
