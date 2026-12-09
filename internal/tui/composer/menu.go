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
}

// menuKind is what the token at the caret completes.
type menuKind uint8

const (
	menuNone     menuKind = iota
	menuSlash             // "/cmd" as the first token of the draft (runs on Enter)
	menuSlashMid          // "/cmd" in the middle of a prompt (COMP-15)
	menuMention           // "@path", "@agent-x", "@server:uri" (COMP-17/18)
	menuEmoji             // ":smi" shortcodes (COMP-21)
	menuArgs              // "/cmd val": a command's first argument (CMD-53)
)

// ArgCompletion is one value offered for a slash command's argument.
type ArgCompletion struct {
	Value, Description string
}

// token is the completable word at the caret: buf[start:end) with the
// query after its sigil.
type token struct {
	kind       menuKind
	start, end int
	query      string
}

// menuRow is one rendered menu entry.
type menuRow struct {
	label       string // "/clear", "+ src/a.go", "😄 :smile:"
	desc        string
	unavailable string
	insert      string // replaces the token on accept
	slash       *MenuItem
}

// AddMenuSource adds slash-menu items from another source (daemon custom
// commands, skills, MCP prompts). A source item wins over a registry
// command of the same name, as in Claude Code 2.1.337, where the user's
// and the project's skills and commands come before the built-in ones.
func (m *Model) AddMenuSource(fn func() []MenuItem) { m.sources = append(m.sources, fn) }

// MenuItems returns every slash-menu item in Claude Code's index order:
// the added sources (custom commands, skills, MCP prompts) first, then
// the registry; a source item replaces a registry command of the same
// name (Claude Code: your own skill replaces a built-in command).
func (m *Model) MenuItems() []MenuItem {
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
		for _, it := range m.opts.Commands() {
			n := strings.ToLower(it.Name)
			if seen[n] {
				continue
			}
			seen[n] = true
			out = append(out, it)
		}
	}
	return out
}

// activeToken finds the completable token at the caret.
func (m *Model) activeToken() token {
	if m.disabled != "" || len(m.buf) == 0 || m.shell || (m.vim != nil && m.vim.mode != vimInsert) {
		return token{}
	}
	if q, ok := m.menuQuery(); ok {
		return token{kind: menuSlash, start: 0, end: m.firstTokenEnd(), query: q}
	}
	if t, ok := m.argToken(); ok {
		return t
	}
	// The word ending at the caret (the caret must end it).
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
	switch word[0] {
	case '@':
		return token{kind: menuMention, start: start, end: m.cur, query: q}
	case '/':
		if start == 0 || strings.ContainsAny(q, "/.") {
			return token{} // a path, not a command
		}
		if m.buf[0] == '/' {
			return token{} // an argument of a slash command ("/add-dir /tmp")
		}
		return token{kind: menuSlashMid, start: start, end: m.cur, query: strings.ToLower(q)}
	case ':':
		if m.noEmoji || len([]rune(q)) < 2 || !isShortcodeQuery(q) {
			return token{}
		}
		return token{kind: menuEmoji, start: start, end: m.cur, query: strings.ToLower(q)}
	}
	return token{}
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
	case menuSlash, menuMention:
		return true
	case menuSlashMid, menuEmoji, menuArgs:
		return len(m.rowsFor(t)) > 0
	}
	return false
}

// argToken is the argument word of a slash command being typed at the
// end of the draft ("/effort h", "/mcp enable gi"): Claude Code
// completes it when the command has argument completions.
func (m *Model) argToken() (token, bool) {
	if m.opts.ArgCompletions == nil || m.buf[0] != '/' || m.cur != len(m.buf) {
		return token{}, false
	}
	end := m.firstTokenEnd()
	if end < 2 || end >= len(m.buf) || m.buf[end] != ' ' || strings.ContainsAny(string(m.buf), "\t\n") {
		return token{}, false
	}
	start := len(m.buf)
	for start > end+1 && m.buf[start-1] != ' ' {
		start--
	}
	return token{kind: menuArgs, start: start, end: len(m.buf), query: string(m.buf[start:])}, true
}

// CloseMenu hides the menu and keeps the text. Editing the draft reopens
// it.
func (m *Model) CloseMenu() { m.menuDismissed = true }

// rowsFor lists the menu rows for a token.
func (m *Model) rowsFor(t token) []menuRow {
	switch t.kind {
	case menuSlash, menuSlashMid:
		matches := m.slashMatches(t)
		out := make([]menuRow, len(matches))
		for i := range matches {
			it, alias := matches[i].item, matches[i].alias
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
	case menuArgs:
		end := m.firstTokenEnd()
		var out []menuRow
		for _, c := range m.opts.ArgCompletions(strings.ToLower(string(m.buf[1:end])), string(m.buf[end+1:])) {
			out = append(out, menuRow{label: c.Value, desc: c.Description, insert: c.Value})
		}
		return out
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
		if t.kind == menuSlashMid {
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
		// Mid-prompt, only names the word starts are offered, and only
		// when one of them is longer than the word.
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
	if t.kind == menuArgs {
		return true // Claude Code: no argument selected until an arrow key
	}
	if t.kind == menuMention && !m.opts.MentionSelectFirst {
		// Claude Code's "@" list opens with no row selected
		// (selectedSuggestion -1): Enter sends the prompt, an arrow key
		// moves into the list, Tab completes.
		return true
	}
	if t.kind != menuSlash || t.query == "" || rows[0].slash == nil {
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
func (m *Model) acceptMenu(tab bool) bool {
	r, t, ok := m.selectedRow()
	if !ok && tab && !m.menuDismissed && (t.kind == menuMention || t.kind == menuArgs) {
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
	if tab && t.kind == menuMention {
		if p := m.mentionPrefix(t.query); p != "" {
			r.insert = "@" + p
		}
	}
	m.pushUndo(false)
	if t.kind == menuSlash {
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
	if len(ins) > 0 && ins[len(ins)-1] == ' ' && len(rest) > 0 && rest[0] == ' ' {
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

// ghost returns the dim completion shown after the caret for a mid-prompt
// "/cmd" token: the rest of the best prefix match (COMP-15).
func (m *Model) ghost() string {
	if m.menuDismissed {
		return ""
	}
	t := m.activeToken()
	if t.kind != menuSlashMid || t.query == "" {
		return ""
	}
	rows := m.rowsFor(t)
	if len(rows) == 0 || rows[0].slash == nil {
		return ""
	}
	name := strings.ToLower(rows[0].slash.Name)
	if !strings.HasPrefix(name, t.query) || name == t.query {
		return ""
	}
	return rows[0].slash.Name[len(t.query):]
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
