package composer

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// vrow is one visual row: the rune range [start, end) of the draft.
type vrow struct{ start, end int }

// prefixWidth is the width of the "❯ " gutter; continuation rows are
// indented by the same amount.
func (m *Model) prefixWidth() int { return term.Width(m.glyphs().Prompt) + 1 }

// gutter returns the prompt gutter width and the text width at w; below
// pw+1 columns the gutter is dropped.
func (m *Model) gutter(w int) (pw, avail int) {
	pw = m.prefixWidth()
	if w < pw+1 {
		return 0, max(w, 1)
	}
	return pw, w - pw
}

// layoutRows soft-wraps the draft into visual rows of at most avail
// columns. Words wrap at spaces when possible, long words break at
// grapheme boundaries, and a space that would overflow hangs off the
// edge (it is not drawn). A logical line that exactly fills its last row
// gets an extra empty row so the caret after it has somewhere to be.
func layoutRows(rs []rune, avail int) []vrow {
	if avail < 1 {
		avail = 1
	}
	var rows []vrow
	ls := 0
	for {
		le := lineEnd(rs, ls)
		rows = append(rows, wrapLine(rs, ls, le, avail)...)
		if le >= len(rs) {
			break
		}
		ls = le + 1
	}
	return rows
}

func wrapLine(rs []rune, ls, le, avail int) []vrow {
	line := rs[ls:le]
	bounds := graphemeBounds(line)
	var rows []vrow
	start, width, lastSpace := 0, 0, -1
	for k := 0; k+1 < len(bounds); k++ {
		a, b := bounds[k], bounds[k+1]
		gw := term.Width(string(line[a:b]))
		if width+gw > avail && a > start {
			switch {
			case line[a] == ' ':
				rows = append(rows, vrow{ls + start, ls + b})
				start, width, lastSpace = b, 0, -1
				continue
			case lastSpace > start:
				rows = append(rows, vrow{ls + start, ls + lastSpace})
				width = term.Width(string(line[lastSpace:a]))
				start, lastSpace = lastSpace, -1
				if width+gw > avail {
					rows = append(rows, vrow{ls + start, ls + a})
					start, width = a, 0
				}
			default:
				rows = append(rows, vrow{ls + start, ls + a})
				start, width = a, 0
			}
		}
		width += gw
		if line[a] == ' ' {
			lastSpace = b
		}
	}
	rows = append(rows, vrow{ls + start, ls + len(line)})
	if width >= avail && len(line) > 0 {
		rows = append(rows, vrow{ls + len(line), ls + len(line)})
	}
	return rows
}

// caretRow locates the caret in rows: (row, display column within it).
func caretRow(rs []rune, rows []vrow, cur, avail int) (int, int) {
	for i, r := range rows {
		last := i+1 == len(rows) || rows[i+1].start != r.end || (r.end < len(rs) && rs[r.end] == '\n')
		if cur >= r.start && (cur < r.end || (cur == r.end && last)) {
			col := displayCol(rs, r.start, cur)
			if col >= avail && i+1 < len(rows) {
				return i + 1, 0
			}
			return i, col
		}
	}
	return len(rows) - 1, 0
}

// Height returns how many rows View needs at width w, bounded by maxH
// (the app passes max(3, rows/3), plan D16).
func (m *Model) Height(w, maxH int) int {
	if maxH < 1 {
		return 0
	}
	n := 1
	if m.disabled == "" && len(m.buf) > 0 {
		_, avail := m.gutter(w)
		n = len(layoutRows(m.buf, avail))
	}
	return min(n, maxH)
}

// View renders the draft at width w in at most maxH rows: "❯ " before
// the first row, continuation rows indented, soft-wrapped, scrolled so
// the caret stays visible. cursorX/cursorY are the caret cell relative to
// the returned lines, or -1/-1 when the caret is hidden (disabled).
// Every line is at most w cells wide.
func (m *Model) View(w, maxH int) (lines []string, cursorX, cursorY int) {
	if maxH < 1 || w < 1 {
		return nil, -1, -1
	}
	th := m.theme()
	pw, avail := m.gutter(w)
	prompt, indent := "", ""
	if pw > 0 {
		prompt = th.Render(theme.Subtle, m.glyphs().Prompt) + " "
		indent = strings.Repeat(" ", pw)
	}

	if m.disabled != "" {
		return []string{prompt + th.Render(theme.Subtle, term.Truncate(m.disabled, avail))}, -1, -1
	}
	if len(m.buf) == 0 {
		line := prompt
		if m.placeholder != "" {
			line += th.Render(theme.Subtle, term.Truncate(m.placeholder, avail))
		}
		return []string{line}, pw, 0
	}

	m.lastAvail = avail
	rows := layoutRows(m.buf, avail)
	crow, ccol := caretRow(m.buf, rows, m.cur, avail)
	if len(rows) <= maxH {
		m.scroll = 0
	} else {
		if crow < m.scroll {
			m.scroll = crow
		}
		if crow >= m.scroll+maxH {
			m.scroll = crow - maxH + 1
		}
		m.scroll = max(0, min(m.scroll, len(rows)-maxH))
	}
	end := min(len(rows), m.scroll+maxH)
	spans := placeholderSpans(m.buf, m.pastes)
	for i := m.scroll; i < end; i++ {
		r := rows[i]
		lead := indent
		if i == 0 {
			lead = prompt
		}
		line := m.renderRange(r.start, r.end, avail, spans)
		if i == crow {
			line += m.argHint(avail - term.Width(line))
		}
		lines = append(lines, lead+line)
	}
	return lines, pw + ccol, crow - m.scroll
}

// argHint returns the dimmed argument hint shown after "/name " while the
// caret sits at the end of exactly that, if it fits in room columns.
func (m *Model) argHint(room int) string {
	if m.opts.Commands == nil || m.cur != len(m.buf) || len(m.buf) < 3 || m.buf[0] != '/' || m.buf[len(m.buf)-1] != ' ' {
		return ""
	}
	name := string(m.buf[1 : len(m.buf)-1])
	if strings.ContainsAny(name, " \n") {
		return ""
	}
	for _, it := range m.opts.Commands() {
		if it.ArgHint == "" || !strings.EqualFold(it.Name, name) {
			continue
		}
		if term.Width(it.ArgHint) > room {
			return ""
		}
		return m.theme().Render(theme.Subtle, it.ArgHint)
	}
	return ""
}

// renderRange draws rs[from:to] clipped to avail columns, with paste
// placeholders highlighted.
func (m *Model) renderRange(from, to, avail int, spans []span) string {
	text := string(m.buf[from:to])
	if term.Width(text) > avail {
		text = string(m.buf[from:indexAtCol(m.buf, from, to, avail)])
		to = from + len([]rune(text))
	}
	if len(spans) == 0 {
		return text
	}
	th := m.theme()
	var b strings.Builder
	pos := from
	for _, sp := range spans {
		s, e := max(sp.start, from), min(sp.end, to)
		if s >= e {
			continue
		}
		b.WriteString(string(m.buf[pos:s]))
		b.WriteString(th.Render(theme.Suggestion, string(m.buf[s:e])))
		pos = e
	}
	b.WriteString(string(m.buf[pos:to]))
	return b.String()
}
