package composer

import (
	"fmt"
	"sort"
	"strings"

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
}

// menuQuery returns the command token being typed ("" + ok=false when the
// menu should be closed): the draft starts with "/", the caret is inside
// the first token, and that token has not been completed with a space.
func (m *Model) menuQuery() (string, bool) {
	if m.disabled != "" || len(m.buf) == 0 || m.buf[0] != '/' {
		return "", false
	}
	end := 0
	for end < len(m.buf) && m.buf[end] != ' ' && m.buf[end] != '\n' && m.buf[end] != '\t' {
		end++
	}
	if end < len(m.buf) || m.cur > end {
		return "", false
	}
	return strings.ToLower(string(m.buf[1:end])), true
}

// MenuOpen reports whether the slash menu is showing.
func (m *Model) MenuOpen() bool {
	if m.menuDismissed {
		return false
	}
	_, ok := m.menuQuery()
	return ok
}

// CloseMenu hides the menu and keeps the text. Editing the draft reopens
// it.
func (m *Model) CloseMenu() { m.menuDismissed = true }

// menuMatches ranks the command list for a query: prefix matches on the
// name or an alias first, then substring, then fuzzy subsequence; each
// group alphabetical.
func (m *Model) menuMatches(q string) []MenuItem {
	if m.opts.Commands == nil {
		return nil
	}
	items := m.opts.Commands()
	var prefix, sub, fuzzy []MenuItem
	for _, it := range items {
		names := append([]string{it.Name}, it.Aliases...)
		rank := 3
		for _, n := range names {
			n = strings.ToLower(n)
			switch {
			case strings.HasPrefix(n, q):
				rank = min(rank, 0)
			case strings.Contains(n, q):
				rank = min(rank, 1)
			case isSubsequence(q, n):
				rank = min(rank, 2)
			}
		}
		switch rank {
		case 0:
			prefix = append(prefix, it)
		case 1:
			sub = append(sub, it)
		case 2:
			fuzzy = append(fuzzy, it)
		}
	}
	byName := func(s []MenuItem) {
		sort.SliceStable(s, func(i, j int) bool { return s[i].Name < s[j].Name })
	}
	byName(prefix)
	byName(sub)
	byName(fuzzy)
	out := append(prefix, sub...)
	return append(out, fuzzy...)
}

func isSubsequence(q, s string) bool {
	if q == "" {
		return true
	}
	qr := []rune(q)
	i := 0
	for _, r := range s {
		if r == qr[i] {
			i++
			if i == len(qr) {
				return true
			}
		}
	}
	return false
}

// selectedItem returns the highlighted menu item.
func (m *Model) selectedItem() (MenuItem, bool) {
	q, ok := m.menuQuery()
	if !ok || m.menuDismissed {
		return MenuItem{}, false
	}
	matches := m.menuMatches(q)
	if len(matches) == 0 {
		return MenuItem{}, false
	}
	sel := m.menuSel
	if sel >= len(matches) {
		sel = len(matches) - 1
	}
	if sel < 0 {
		sel = 0
	}
	return matches[sel], true
}

func (m *Model) moveMenu(delta int) {
	q, _ := m.menuQuery()
	n := len(m.menuMatches(q))
	if n == 0 {
		return
	}
	m.menuSel = ((m.menuSel+delta)%n + n) % n
}

// acceptMenu replaces the first token with "/<name> " (Tab).
func (m *Model) acceptMenu() bool {
	it, ok := m.selectedItem()
	if !ok {
		return false
	}
	m.pushUndo(false)
	rest := m.buf[m.firstTokenEnd():]
	nb := []rune("/" + it.Name + " ")
	if len(rest) > 0 && rest[0] == ' ' {
		rest = rest[1:]
	}
	m.buf = append(nb, rest...)
	m.cur = len(nb)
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

// MenuView renders the slash menu for the panel below the footer: two
// columns (name, description), the selected row marked with the prompt
// glyph and its description allowed two lines, a final "↓ N more" row,
// or `No commands match "/x"`. It returns nil when the menu is closed.
func (m *Model) MenuView(w, maxRows int) []string {
	if !m.MenuOpen() || maxRows <= 0 || w <= 0 {
		return nil
	}
	q, _ := m.menuQuery()
	matches := m.menuMatches(q)
	th := m.theme()
	if len(matches) == 0 {
		return []string{th.Render(theme.Subtle, m.clip(fmt.Sprintf("  No commands match %q", "/"+q), w))}
	}
	sel := m.menuSel
	if sel >= len(matches) {
		sel = len(matches) - 1
	}
	nameW := w * 30 / 100
	if nameW < 18 {
		nameW = 18
	}
	if nameW > 35 {
		nameW = 35
	}
	const indent = 2
	descW := w - indent - nameW
	if descW < 8 { // very narrow: no description column
		descW = 0
		nameW = w - indent
	}
	rowsFor := func(i int) int {
		if i == sel && descW > 0 && term.Width(menuDesc(matches[i])) > descW {
			return 2
		}
		return 1
	}
	// Choose the window [start, end) containing sel that fits maxRows,
	// reserving one row for "↓ N more" when items remain below.
	start := 0
	fits := func(start int) int {
		used, end := 0, start
		for end < len(matches) {
			r := rowsFor(end)
			need := used + r
			if end+1 < len(matches) {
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
	end := fits(start)
	for sel >= end && start < sel {
		start++
		end = fits(start)
	}
	var out []string
	glyph := m.glyphs().Prompt
	for i := start; i < end; i++ {
		it := matches[i]
		name := "/" + it.Name
		nameCell := term.PadRight(m.clip(name, nameW-1), nameW)
		desc := menuDesc(it)
		prefix := strings.Repeat(" ", indent)
		if i == sel {
			prefix = term.PadRight(glyph+" ", indent)
		}
		if descW == 0 {
			row := prefix + m.clip(name, nameW)
			out = append(out, m.styleRow(row, i == sel, it))
			continue
		}
		if i == sel && term.Width(desc) > descW {
			lines := term.Wrap(desc, descW)
			first := lines[0]
			rest := strings.Join(lines[1:], " ")
			out = append(out, m.styleRow(prefix+nameCell+first, true, it))
			out = append(out, m.styleRow(strings.Repeat(" ", indent+nameW)+m.clip(rest, descW), true, it))
			continue
		}
		row := prefix + nameCell + m.clip(desc, descW)
		out = append(out, m.styleRow(row, i == sel, it))
	}
	if end < len(matches) {
		more := fmt.Sprintf("  %s %d more", m.glyphs().Down, len(matches)-end)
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
	if it.Unavailable == "" {
		return it.Description
	}
	if it.Description == "" {
		return it.Unavailable
	}
	return it.Description + " (" + it.Unavailable + ")"
}

func (m *Model) styleRow(row string, selected bool, it MenuItem) string {
	th := m.theme()
	switch {
	case it.Unavailable != "":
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
