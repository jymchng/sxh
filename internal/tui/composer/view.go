package composer

import (
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// vrow is one visual row: the rune range [start, end) of the draft.
// With virtual texts (Mark Virtual): from is the line of the one at start
// the row begins with, cut ends the row inside the one at end (a newline
// in it), and tail draws the one at end (the logical line's last row).
type vrow struct {
	start, end int
	from       int
	cut, tail  bool
}

// prefixWidth is the width of the "❯ " gutter; continuation rows are
// indented by the same amount.
// promptGap is the no-break space between the prompt glyph and the draft.
const promptGap = "\u00a0"

func (m *Model) prefixWidth() int { return term.Width(m.glyphs().Prompt) + 1 }

// gutter returns the prompt gutter width and the text width at w; below
// pw+1 columns the gutter is dropped. Claude Code 2.1.341 wraps the text
// two columns short of the right edge: w-4 after the "❯ " gutter (96 at
// 100 columns, 56 at 60; captures 74, 76, 77).
func (m *Model) gutter(w int) (pw, avail int) {
	pw = m.prefixWidth()
	if w < pw+1 {
		m.margin = 0
		return 0, max(w, 1)
	}
	// The margin narrows where the text would have no column left.
	m.margin = max(0, min(promptRightMargin, w-pw-1))
	return pw, w - pw - m.margin
}

// pillWidth is the width the leading pill takes before the draft (0
// without one, and in shell mode).
func (m *Model) pillWidth() int {
	if m.pill == "" || m.shell {
		return 0
	}
	return term.Width(m.pill)
}

// promptRightMargin are the columns Claude Code leaves right of the
// prompt's text.
const promptRightMargin = 2

// layoutRows soft-wraps the draft into visual rows of at most avail
// columns. Words wrap at spaces when possible, long words break at
// grapheme boundaries, and a space that would overflow hangs off the
// edge (it is not drawn). A logical line that fills its last row up to the right margin
// gets an extra empty row so the caret after it has somewhere to be.
// Virtual texts count in the width, and a newline in one ends the row.
func layoutRows(rs []rune, avail, margin int, vts map[int]*virt) []vrow {
	if avail < 1 {
		avail = 1
	}
	var rows []vrow
	ls := 0
	for {
		le := lineEnd(rs, ls)
		rows = append(rows, wrapLine(rs, ls, le, avail, margin, vts)...)
		if le >= len(rs) {
			break
		}
		ls = le + 1
	}
	return rows
}

func wrapLine(rs []rune, ls, le, avail, margin int, vts map[int]*virt) []vrow {
	line := rs[ls:le]
	bounds := graphemeBounds(line)
	var rows []vrow
	start, width, lastSpace, from := 0, 0, -1, 0
	// cut ends a row at each newline of the virtual text before line[a]
	// and returns the width of its last line.
	cut := func(a int) int {
		v := vts[ls+a]
		if v == nil {
			return 0
		}
		k := 0
		if a == start {
			k = from
		}
		for ; k+1 < len(v.lines); k++ {
			rows = append(rows, vrow{start: ls + start, end: ls + a, from: from, cut: true})
			start, width, lastSpace, from = a, 0, -1, k+1
		}
		return v.width(len(v.lines) - 1)
	}
	for k := 0; k+1 < len(bounds); k++ {
		a, b := bounds[k], bounds[k+1]
		vw := cut(a)
		var gw int
		if b == a+1 && line[a] >= 0x20 && line[a] < 0x7f {
			gw = 1 // printable ASCII: no string to build and measure
		} else {
			gw = term.Width(string(line[a:b]))
		}
		if width+vw+gw > avail && a > start {
			switch {
			case line[a] == ' ':
				rows = append(rows, vrow{start: ls + start, end: ls + b, from: from})
				start, width, lastSpace, from = b, 0, -1, 0
				continue
			case lastSpace > start:
				rows = append(rows, vrow{start: ls + start, end: ls + lastSpace, from: from})
				width = spanWidth(line, ls, lastSpace, a, vts)
				start, lastSpace, from = lastSpace, -1, 0
				if width+vw+gw > avail {
					rows = append(rows, vrow{start: ls + start, end: ls + a})
					start, width = a, 0
				}
			default:
				rows = append(rows, vrow{start: ls + start, end: ls + a, from: from})
				start, width, from = a, 0, 0
			}
		}
		width += vw + gw
		if line[a] == ' ' {
			lastSpace = b
		}
	}
	width += cut(len(line))
	rows = append(rows, vrow{start: ls + start, end: ls + len(line), from: from, tail: true})
	// The caret after a full row stands in the right margin (Claude Code
	// 2.1.341: 96 columns at 100, the caret at column 98); with no margin
	// the row gets an extra empty row for it.
	if width >= avail+margin && len(line) > 0 {
		rows = append(rows, vrow{start: ls + len(line), end: ls + len(line)})
	}
	return rows
}

// caretRow locates the caret in rows: (row, display column within it).
// The caret before a virtual text stands on its first cell.
func caretRow(rs []rune, rows []vrow, cur, avail int, vts map[int]*virt) (int, int) {
	for i, r := range rows {
		last := i+1 == len(rows) || rows[i+1].start != r.end || (r.end < len(rs) && rs[r.end] == '\n')
		if cur >= r.start && (cur < r.end || (cur == r.end && (last || r.cut))) {
			col := displayCol(rs, r.start, cur) + r.virtWidth(vts, cur)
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
		rows, _ := m.layout(max(1, avail-m.pillWidth()))
		n = len(rows)
	}
	return min(n, maxH)
}

// View renders the draft at width w in at most maxH rows: "❯ " before
// the first row ("! " in shell mode), continuation rows indented,
// soft-wrapped, scrolled so the caret stays visible. cursorX/cursorY are
// the caret cell relative to the returned lines, or -1/-1 when the caret
// is hidden (disabled). Every line is at most w cells wide.
func (m *Model) View(w, maxH int) (lines []string, cursorX, cursorY int) {
	if maxH < 1 || w < 1 {
		return nil, -1, -1
	}
	th := m.theme()
	pw, avail := m.gutter(w)
	prompt, indent := "", ""
	if pw > 0 {
		if m.shell {
			prompt = th.Render(theme.ShellBorder, term.PadRight("!", pw-1)) + " "
		} else {
			tok := theme.Subtle
			if m.promptLit && m.disabled == "" {
				// Claude Code 2.1.341: the terminal's default colour while
				// no turn runs, dim (246) while one does (live,
				// cc-2.1.341/slash-a-l/prompt-glyph.txt).
				tok = theme.Text
			}
			// Claude Code 2.1.351 writes a no-break space after the
			// glyph (live, captures/cc-2.1.351: "❯\u00a0" at every
			// prompt row, typed text or placeholder).
			gap := promptGap
			if m.glyphs().ASCII || m.opts.PlainPromptGap {
				gap = " "
			}
			prompt = th.Render(tok, m.glyphs().Prompt) + gap
		}
		indent = strings.Repeat(" ", pw)
	}
	if pillW := m.pillWidth(); pillW > 0 && m.disabled == "" && avail > pillW {
		// Claude Code's leading pill: the editor selection in the ide
		// colour, then a plain space; the draft follows it.
		pill := strings.TrimSuffix(m.pill, " ")
		prompt += th.Render(theme.IDE, pill) + strings.Repeat(" ", pillW-term.Width(pill))
		indent += strings.Repeat(" ", pillW)
		pw += pillW
		avail -= pillW
	}

	// A one-line text (the disabled reason, the placeholder) is cut at
	// the row's end, not at the wrap margin.
	line1 := avail + m.margin
	if m.disabled != "" {
		return []string{prompt + th.Render(theme.Subtle, term.Truncate(m.disabled, line1))}, -1, -1
	}
	if len(m.buf) == 0 {
		line := prompt
		ph := ""
		if m.placeholder != "" && !m.shell {
			ph = term.Truncate(m.placeholder, line1)
		}
		switch {
		case m.caretOn():
			// The caret on the placeholder's first cell, or a reverse
			// space in the empty box (capture 81).
			line += m.caretFirst(ph, th.Spec(theme.Subtle))
		case ph != "":
			line += th.Render(theme.Subtle, ph)
		}
		return []string{line}, pw, 0
	}

	m.lastAvail = avail
	rows, vts := m.layout(avail)
	crow, ccol := caretRow(m.buf, rows, m.cur, avail, vts)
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
	marks := m.marks()
	for i := m.scroll; i < end; i++ {
		r := rows[i]
		lead := indent
		if i == 0 {
			lead = prompt
		}
		caret := -1
		if i == crow && m.caretOn() && m.cur < r.end {
			caret = max(m.cur, r.start)
		}
		line := m.renderRow(r, avail, marks, vts, caret)
		if i == crow && m.cur >= r.end {
			room := avail - term.Width(line)
			g := m.shellGhost()
			switch {
			case g != "" && term.Width(g) <= room:
				if m.caretOn() {
					line += m.caretFirst(g, th.Spec(theme.Subtle))
				} else {
					line += th.Render(theme.Subtle, g)
				}
			case m.caretOn():
				// A reverse space after the text, in the right margin
				// when the row is full.
				if term.Width(line)+caretCellWidth() <= avail+m.margin {
					line += m.caretFirst("", theme.Spec{})
					line += m.argHint(room - caretCellWidth())
				}
			default:
				line += m.argHint(room)
			}
		}
		lines = append(lines, lead+line)
	}
	return lines, pw + ccol, crow - m.scroll
}

// argHint returns the dimmed argument hint shown after "/name " while the
// caret sits at the end of exactly that, if it fits in room columns
// (COMP-16). An alias shows its command's hint, as Claude Code 2.1.341
// ("/name " → "[name]", "/continue " → "[session ID or search term]").
func (m *Model) argHint(room int) string {
	if m.shell || m.cur != len(m.buf) || len(m.buf) < 3 || m.buf[0] != '/' || m.buf[len(m.buf)-1] != ' ' || m.histSuppressed() {
		return ""
	}
	name := string(m.buf[1 : len(m.buf)-1])
	if strings.ContainsAny(name, " \n") {
		return ""
	}
	if m.opts.CommandArgs != nil {
		if h := m.opts.CommandArgs(string(m.buf)).Hint; h != "" {
			if term.Width(h) > room {
				return ""
			}
			return m.theme().Render(theme.Subtle, h)
		}
	}
	for _, it := range m.MenuItems() {
		// An alias shows its command's hint (Claude Code 2.1.341:
		// "/bg  [prompt]", "/settings  [key=value]").
		if it.ArgHint == "" || !(strings.EqualFold(it.Name, name) || slices.ContainsFunc(it.Aliases, func(a string) bool { return strings.EqualFold(a, name) })) {
			continue
		}
		if term.Width(it.ArgHint) > room {
			return ""
		}
		return m.theme().Render(theme.Subtle, it.ArgHint)
	}
	return ""
}

// mark styles buf[start:end) in the view.
type mark struct {
	start, end int
	tok        theme.Token
	spec       *theme.Spec
}

// marks lists the highlighted ranges: the AddMarker marks, paste
// placeholders, the Ctrl+R match and the vim VISUAL selection (later
// marks win).
func (m *Model) marks() []mark {
	var out []mark
	for _, fn := range m.markers {
		for _, mk := range fn(m.buf) {
			if mk.Virtual == "" && mk.Start >= 0 && mk.End <= len(m.buf) && mk.Start < mk.End {
				out = append(out, mark{mk.Start, mk.End, mk.Tok, mk.Spec})
			}
		}
	}
	for _, sp := range m.chipSpans() {
		out = append(out, mark{sp.start, sp.end, theme.Suggestion, nil})
	}
	if v := m.vim; v != nil && (v.mode == vimVisual || v.mode == vimVisualLine) {
		from, to := min(v.anchor, m.cur), max(v.anchor, m.cur)
		if v.mode == vimVisualLine {
			from, to = lineStart(m.buf, from), lineEnd(m.buf, to)
		} else if to < len(m.buf) {
			to = nextBound(graphemeBounds(m.buf), to)
		}
		out = append(out, mark{from, to, theme.SelectionBg, nil})
	}
	return out
}

// renderRow draws row r clipped to avail columns, with the marks
// applied and the virtual texts it holds.
// caret, when not -1, is the rune the drawn caret stands on (the first
// cell of a virtual text before it).
func (m *Model) renderRow(r vrow, avail int, marks []mark, vts map[int]*virt, caret int) string {
	if len(vts) == 0 && caret < 0 {
		return m.renderRange(r.start, r.end, avail, marks)
	}
	th := m.theme()
	var b strings.Builder
	width := 0
	full := false
	// put writes s (styled by draw) as far as it fits.
	put := func(s string, draw func(string) string) {
		if full || s == "" {
			return
		}
		if w := term.Width(s); width+w > avail {
			rs := []rune(s)
			s = string(rs[:indexAtCol(rs, 0, len(rs), avail-width)])
			full = true
		}
		width += term.Width(s)
		if s != "" {
			b.WriteString(draw(s))
		}
	}
	// virtual draws the virtual text at i; atCaret puts the caret on its
	// first cell (reports whether it did).
	virtual := func(i int, atCaret bool) bool {
		v, k := r.virtAt(vts, i)
		if v == nil {
			return false
		}
		drew := false
		for _, p := range v.lines[k] {
			sp := theme.Spec{}
			switch {
			case p.spec != nil:
				sp = *p.spec
			case th != nil:
				sp = th.Spec(p.tok)
			}
			text := p.s
			if atCaret && !drew {
				rs := []rune(text)
				b := graphemeBounds(rs)
				cs := caretSpec(th, sp)
				put(string(rs[:b[1]]), cs.Render)
				text, drew = string(rs[b[1]:]), true
			}
			put(text, sp.Render)
		}
		return drew
	}
	// A run of graphemes under one mark is drawn at once (the last mark
	// over a grapheme's first rune wins, as in renderRange).
	run, runMark := "", -1
	flush := func() {
		mi := runMark
		put(run, func(s string) string {
			switch {
			case mi < 0:
				return s
			case marks[mi].spec != nil:
				return marks[mi].spec.Render(s)
			default:
				return th.Render(marks[mi].tok, s)
			}
		})
		run = ""
	}
	bounds := graphemeBounds(m.buf[r.start:r.end])
	for k := 0; k+1 < len(bounds); k++ {
		a, e := r.start+bounds[k], r.start+bounds[k+1]
		mi := -1
		for j, mk := range marks {
			if a >= mk.start && a < mk.end {
				mi = j
			}
		}
		if vts[a] != nil || mi != runMark || a == caret {
			flush()
			runMark = mi
		}
		if virtual(a, a == caret) || a != caret {
			run += string(m.buf[a:e])
			continue
		}
		// The caret's cell: the grapheme reversed in its run's style.
		put(string(m.buf[a:e]), caretSpec(th, m.markSpec(marks, mi)).Render)
	}
	flush()
	virtual(r.end, false)
	return b.String()
}

// renderRange draws rs[from:to] clipped to avail columns, with the marks
// applied.
func (m *Model) renderRange(from, to, avail int, marks []mark) string {
	text := string(m.buf[from:to])
	if term.Width(text) > avail {
		text = string(m.buf[from:indexAtCol(m.buf, from, to, avail)])
		to = from + len([]rune(text))
	}
	if len(marks) == 0 {
		return text
	}
	toks := make([]int, to-from) // 0 = plain, else mark index+1
	any := false
	for mi, mk := range marks {
		for i := max(mk.start, from); i < min(mk.end, to); i++ {
			toks[i-from] = mi + 1
			any = true
		}
	}
	if !any {
		return text
	}
	th := m.theme()
	var b strings.Builder
	for i := 0; i < len(toks); {
		j := i
		for j < len(toks) && toks[j] == toks[i] {
			j++
		}
		seg := string(m.buf[from+i : from+j])
		switch {
		case toks[i] == 0:
			b.WriteString(seg)
		case marks[toks[i]-1].spec != nil:
			b.WriteString(marks[toks[i]-1].spec.Render(seg))
		default:
			b.WriteString(th.Render(marks[toks[i]-1].tok, seg))
		}
		i = j
	}
	return b.String()
}
