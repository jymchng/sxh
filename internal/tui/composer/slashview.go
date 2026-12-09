package composer

import (
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The "/" menu as Claude Code 2.1.337's fullscreen renderer draws it: an
// overlay right above the composer (not below the footer), one blank row
// on top, two columns of padding, at most five rows with no "more"
// marker. The name column is as wide as the longest command name plus
// six (the pointer, the slash and a three-column gap), capped at 40% of
// the width; every description may wrap once at a word, its second line
// under the description column and cut with "…". The selected row is in
// the suggestion colour, the others dim; the letters of the query are
// bold (fuzzy in the name, contiguous in the description).

const slashOverlayRows = 5 // Claude Code's Xt

// SlashMenuOpen reports whether the open menu is the slash-command
// overlay (drawn above the composer by SlashMenuView).
func (m *Model) SlashMenuOpen() bool {
	if !m.MenuOpen() {
		return false
	}
	switch m.activeToken().kind {
	case menuSlash, menuSlashMid, menuArgs:
		return true
	}
	return false
}

// slashNameWidth is Claude Code's name column: the longest visible
// command name + 6, over every command (not only the matching ones), so
// the column stays put while typing.
func (m *Model) slashNameWidth() int {
	w := 0
	for _, it := range m.MenuItems() {
		if it.Unavailable == "" {
			w = max(w, term.Width(it.Name))
		}
	}
	return w + 6
}

// SlashMenuView renders the overlay for a terminal w columns wide (nil
// when the slash menu is closed).
func (m *Model) SlashMenuView(w int) []string {
	if !m.SlashMenuOpen() || w <= 0 {
		return nil
	}
	t := m.activeToken()
	rows := m.rowsFor(t)
	th := m.theme()
	pad := "  "
	if len(rows) == 0 {
		if t.kind != menuSlash || len([]rune(t.query)) == 0 || !validCommandToken(t.query) {
			return nil
		}
		msg := fmt.Sprintf("No commands match %q", "/"+t.query)
		return []string{"", pad + th.Render(theme.Subtle, m.clip(msg, max(w-4, 1)))}
	}
	sel := -1
	if !m.noSelection(t, rows) {
		sel = clamp(m.menuSel, 0, len(rows)-1)
	}
	F := m.slashNameWidth()
	if t.kind == menuArgs {
		// The value column: the longest value shown + 5 (the pointer and
		// a three-column gap), as Claude Code draws /effort's levels.
		F = 0
		for _, r := range rows {
			F = max(F, term.Width(r.label)+5)
		}
	}
	if r := w * 4 / 10; F > r {
		F = r + min(2, max(w-r-4-1, 0))
	}
	descW := max(w-F-4, 0)
	heights := make([]int, len(rows))
	for i, r := range rows {
		heights[i] = 1
		if descW > 0 && term.Width(oneLine(r.desc)) > descW {
			heights[i] = 2
		}
	}
	start, end := slashWindow(heights, sel)
	out := []string{""}
	for i := start; i < end; i++ {
		out = append(out, m.slashRow(rows[i], i == sel, t.query, F, descW, w)...)
	}
	return out
}

// validCommandToken mirrors Claude Code's test for showing "No commands
// match": the token holds only letters, digits and . : - _.
func validCommandToken(q string) bool {
	for _, r := range q {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(".:-_", r)) {
			return false
		}
	}
	return true
}

func oneLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s))
}

// slashWindow picks the rows shown around the selection: up to two rows'
// height above it, then as many below as fit in five, then more above.
func slashWindow(h []int, sel int) (int, int) {
	n := slashOverlayRows
	D := max(0, min(sel, len(h)-1))
	I := max(0, D-n)
	last := min(len(h), D+n+1)
	k := h[I:last]
	j := D - I
	C, A := j, j+1
	K := k[j]
	ke, te := 0, n/2
	for C > 0 && K < n && ke+k[C-1] <= te {
		C--
		ke += k[C]
	}
	K += ke
	for A < len(k) && K+k[A] <= n {
		K += k[A]
		A++
	}
	for C > 0 && K+k[C-1] <= n {
		C--
		K += k[C]
	}
	return I + C, I + A
}

// slashRow renders one command row (one or two lines).
func (m *Model) slashRow(r menuRow, selected bool, query string, F, descW, w int) []string {
	th := m.theme()
	tok := theme.Subtle
	if selected {
		tok = theme.Suggestion
	}
	pointer := "  "
	if selected {
		pointer = m.glyphs().Prompt + " "
	}
	name := r.label
	if lim := F - 4; term.Width(name) > lim && lim > 0 {
		name = m.clip(name, lim)
	}
	gap := strings.Repeat(" ", max(0, F-term.Width(name)-2))
	desc := oneLine(r.desc)
	first, rest := desc, ""
	if descW <= 0 {
		first = ""
	} else if term.Width(desc) > descW {
		first, rest = splitAtWord(desc, descW)
	}
	line := "  " + th.Render(tok, pointer) + m.highlight(name, query, false, tok) + th.Render(tok, gap) + m.highlight(first, query, true, tok)
	out := []string{term.Truncate(line, w)}
	if rest != "" {
		rest = m.clip(rest, max(w-F-4, 1))
		out = append(out, term.Truncate("  "+strings.Repeat(" ", F)+m.highlight(rest, query, true, tok), w))
	}
	return out
}

// splitAtWord cuts s to width w at the last space (Claude Code's kt).
func splitAtWord(s string, w int) (string, string) {
	head := term.TruncateWith(s, w, "")
	tail := s[len(head):]
	if strings.HasPrefix(tail, " ") {
		return head, strings.TrimLeft(tail, " ")
	}
	if i := strings.LastIndex(head, " "); i > 0 {
		return head[:i], s[i+1:]
	}
	return head, tail
}

// highlight renders s in tok with the query's letters bold: the first
// contiguous occurrence, or (when not exactOnly) the letters of the query
// in order.
func (m *Model) highlight(s, query string, exactOnly bool, tok theme.Token) string {
	th := m.theme()
	spans := matchSpans(s, query, exactOnly)
	if len(spans) == 0 {
		return th.Render(tok, s)
	}
	bold := th.Spec(tok).Merge(theme.Spec{Bold: true})
	var b strings.Builder
	at := 0
	for _, sp := range spans {
		b.WriteString(th.Render(tok, s[at:sp[0]]))
		b.WriteString(bold.Render(s[sp[0]:sp[1]]))
		at = sp[1]
	}
	b.WriteString(th.Render(tok, s[at:]))
	return b.String()
}

// matchSpans is Claude Code's Ve: byte ranges of s matching the query.
func matchSpans(s, q string, exactOnly bool) [][2]int {
	if q == "" {
		return nil
	}
	low := strings.ToLower(s)
	if len(low) != len(s) {
		return nil
	}
	if i := strings.Index(low, q); i >= 0 {
		return [][2]int{{i, i + len(q)}}
	}
	if exactOnly {
		return nil
	}
	var out [][2]int
	a := 0
	for _, r := range q {
		c := strings.IndexRune(low[a:], r)
		if c < 0 {
			return nil
		}
		c += a
		f := c + len(string(r))
		if n := len(out); n > 0 && out[n-1][1] == c {
			out[n-1][1] = f
		} else {
			out = append(out, [2]int{c, f})
		}
		a = f
	}
	return out
}
