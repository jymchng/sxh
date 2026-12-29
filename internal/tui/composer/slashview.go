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
	case menuSlash, menuSlashMid, menuArg:
		return true
	case menuMention:
		return m.ccMentions()
	}
	return false
}

// slashNameWidth is Claude Code's name column: the longest visible
// command name + 6, over every command (not only the matching ones), so
// the column stays put while typing.
func (m *Model) slashNameWidth() int {
	if f := &m.frame; f.depth > 0 {
		if !f.nameWOK {
			f.nameW, f.nameWOK = m.nameWidth(), true
		}
		return f.nameW
	}
	return m.nameWidth()
}

func (m *Model) nameWidth() int {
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
	if t.kind == menuMention {
		return m.mentionOverlay(w, t, rows)
	}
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
	query := t.query
	if t.kind == menuArg {
		F = argNameWidth(rows)
		query = trimArgQuery(m.argList().Query)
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
	if t.kind == menuArg && m.argList().AllRows {
		start, end = 0, len(rows)
	}
	out := []string{""}
	for i := start; i < end; i++ {
		out = append(out, m.slashRow(rows[i], i == sel, query, F, descW, w)...)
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
	if !strings.ContainsAny(s, "\r\n") {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(newlineSpaces.Replace(s))
}

// newlineSpaces turns line breaks into spaces (built once).
var newlineSpaces = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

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
	// Claude Code 2.1.358 (live, 256 colours): the matched letters of
	// the row under the cursor are bold in the row's colour (1 inside
	// 38;5;153); those of the other rows are bold in the text colour
	// (1;39 inside 38;5;248), not in the row's grey.
	bold := th.Spec(theme.Text).Merge(theme.Spec{Bold: true})
	if tok == theme.Suggestion {
		bold = th.Spec(tok).Merge(theme.Spec{Bold: true})
	}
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

// mentionOverlay draws Claude Code 2.1.339's "@" list in the same
// overlay as the slash menu (its Fe for file, MCP and agent rows): a
// blank row, then at most five rows "  ❯ + text", the selected one in the
// suggestion colour and the others dim, no bold query letters and no
// "more" row. A row with a description pads its text to the described
// name column (the widest described text, MCP ones cut to 30, at most
// 40% of the width) plus three columns. Path completion rows have no
// icon.
func (m *Model) mentionOverlay(w int, t token, rows []menuRow) []string {
	if len(rows) == 0 {
		return nil
	}
	sel := -1
	if !m.noSelection(t, rows) {
		sel = clamp(m.menuSel, 0, len(rows)-1)
	}
	described := 0
	maxText := 0
	for _, r := range rows {
		maxText = max(maxText, term.Width(r.mtext))
		if r.desc == "" || r.mkind == MentionPath || r.mkind == MentionPathDir || r.mkind == MentionNote {
			continue
		}
		tw := term.Width(r.mtext)
		if r.mkind == MentionMCP {
			tw = min(tw, 30)
		}
		described = max(described, tw)
	}
	heights := make([]int, len(rows))
	for i := range heights {
		heights[i] = 1
	}
	start, end := slashWindow(heights, sel)
	th := m.theme()
	out := []string{""}
	for i := start; i < end; i++ {
		r := rows[i]
		tok := theme.Subtle
		pointer := "  "
		if i == sel {
			tok, pointer = theme.Suggestion, m.glyphs().Prompt+" "
		}
		var line string
		switch r.mkind {
		case MentionPath, MentionPathDir, MentionNote:
			// Claude Code's generic row: the text in a column as wide as
			// the widest text + 5 (at most the width - 4).
			text := r.mtext
			if v := min(maxText+5, w-4) - 2; term.Width(text) > v {
				if strings.ContainsAny(text, "/\\") {
					text = m.clipLeft(text, v)
				} else {
					text = m.clip(text, v)
				}
			}
			line = pointer + text
		default:
			icon := "+"
			switch r.mkind {
			case MentionMCP:
				icon = "◇"
			case MentionAgent:
				icon = "*"
			}
			X := 0
			if r.desc != "" {
				X = 3
			}
			text := r.mtext
			switch r.mkind {
			case MentionMCP:
				text = m.clip(text, 30)
			case MentionAgent:
			default:
				R := 0
				if r.desc != "" {
					R = min(20, term.Width(r.desc))
				}
				text = m.clipPath(text, w-2-2-4-X-R)
			}
			line = pointer + icon + " " + text
			if r.desc != "" {
				C := term.Width(text)
				A := max(C, min(described, w*4/10))
				dw := max(0, w-2-2-A-X-4)
				line += strings.Repeat(" ", A-C+X) + m.clip(strings.Join(strings.Fields(r.desc), " "), dw)
			}
		}
		out = append(out, term.Truncate("  "+th.Render(tok, line), w))
	}
	return out
}

// clipLeft is Claude Code's SB: the end of s in w columns after "…".
func (m *Model) clipLeft(s string, w int) string {
	if term.Width(s) <= w {
		return s
	}
	el := m.glyphs().Ellipsis
	if w <= term.Width(el) {
		return el
	}
	rs := []rune(s)
	room := w - term.Width(el)
	i := len(rs)
	for i > 0 && term.Width(string(rs[i-1:])) <= room {
		i--
	}
	return el + string(rs[i:])
}

// clipPath is Claude Code's Tp: a path cut in its directory part,
// keeping "/base" whole ("src/…/main.go"), or from the left when the
// base name alone does not fit.
func (m *Model) clipPath(s string, w int) string {
	if term.Width(s) <= w {
		return s
	}
	el := m.glyphs().Ellipsis
	if w <= 0 {
		return el
	}
	if w < 5 {
		return m.clip(s, w)
	}
	i := strings.LastIndexAny(s, "/\\")
	base, dir := s, ""
	if i >= 0 {
		base, dir = s[i:], s[:i]
	}
	bw := term.Width(base)
	if bw >= w-1 {
		return m.clipLeft(s, w)
	}
	return term.TruncateWith(dir, w-1-bw, "") + el + base
}
