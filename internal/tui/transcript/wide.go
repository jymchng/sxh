package transcript

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Sideways scrolling (Options.Sideways, D354-22): a table or code block
// wider than the transcript keeps its lines whole and shows a part of
// them; the mouse's sideways wheel over it moves the part. Claude Code
// 2.1.354 announces this for its first-party API and could not be made to
// show it, so everything but the switch and the rule for when it is on is
// sxh's own: the ellipsis at a cut edge, the step, and that a copy takes
// the whole line.

// wideStep is the columns one wheel event moves.
const wideStep = 4

// wideSites counts the wide tables and code blocks of one block of the
// transcript while it is rendered, and holds how far each is scrolled.
// Without mark (streaming text) they stand at their start and take no
// wheel.
type wideSites struct {
	offs []int // by site
	n    int
	mark bool
	rows []wideRow
}

// wideRow is a drawn row of a wide table or code block.
type wideRow struct {
	site, max int
	text      string // the whole line
	at        int    // the first cell of text the row shows
	lead      int    // the indent in front of the block
}

// wideMark is the zero-width mark that carries a row's index in
// wideSites.rows through the block's renderers (renderCached takes it
// out again).
const (
	wideMark    = "\x1b_sxh-wide:"
	wideMarkEnd = "\x1b\\"
)

// clip cuts the lines of a table or code block to w cells, all at the
// same place. Lines that fit stay as they are.
func (s *wideSites) clip(ls []sline, w int, g *term.GlyphSet, th *theme.Theme) []sline {
	widest := 0
	for _, l := range ls {
		widest = max(widest, l.width())
	}
	if widest <= w {
		return ls
	}
	off := 0
	if s.mark {
		if s.n < len(s.offs) {
			off = min(max(s.offs[s.n], 0), widest-w)
		}
		s.n++
	}
	out := make([]sline, len(ls))
	for i, l := range ls {
		c := clipLine(l, off, w, g, th)
		if s.mark {
			c = c.prefixed(span{text: wideMark + strconv.Itoa(len(s.rows)) + wideMarkEnd, raw: true})
			s.rows = append(s.rows, wideRow{site: s.n - 1, max: widest - w, text: l.plain(), at: off})
		}
		out[i] = c
	}
	return out
}

// clipLine is the part of l from cell off, w cells wide, with an
// ellipsis in place of the cell at an edge that hides text.
func clipLine(l sline, off, w int, g *term.GlyphSet, th *theme.Theme) sline {
	lw := l.width()
	if off == 0 && lw <= w {
		return l
	}
	dots := g.Ellipsis
	dw := term.Width(dots)
	var out sline
	if off > 0 && lw > 0 {
		out = append(out, tokSpan(th, theme.Subtle, dots))
		off, w = off+dw, w-dw
	}
	cut := lw > off+w
	if cut {
		w -= dw
	}
	if w > 0 {
		out = append(out, cellsOf(l, off, w)...)
	}
	if cut {
		out = append(out, tokSpan(th, theme.Subtle, dots))
	}
	return out
}

// cellsOf is the cells [off, off+w) of l; the half of a wide character
// cut at an edge is a space.
func cellsOf(l sline, off, w int) sline {
	var out sline
	at := 0 // the cell the next span starts at
	for _, s := range l {
		if at >= off+w {
			break
		}
		t := s.text
		if at < off {
			n, cells, all := fitPrefix(t, off-at)
			at += cells
			if all {
				continue
			}
			t = t[n:]
			if at < off { // the first half of a wide character is hidden
				cl, cw := ansi.FirstGraphemeCluster(t, ansi.GraphemeWidth)
				t = t[max(len(cl), 1):]
				at += cw
				out = append(out, plainSpan(strings.Repeat(" ", min(at-off, w))))
			}
		}
		n, cells, all := fitPrefix(t, off+w-at)
		s.text = t[:n]
		out = append(out, s)
		at += cells
		if !all {
			out = append(out, plainSpan(strings.Repeat(" ", max(off+w-at, 0))))
			break
		}
	}
	return out
}

// takeWide takes the marks out of a block's lines and returns what they
// stood for, by line.
func (s *wideSites) takeWide(ls []string) map[int]wideRow {
	if s == nil || len(s.rows) == 0 {
		return nil
	}
	out := map[int]wideRow{}
	for i, l := range ls {
		a := strings.Index(l, wideMark)
		if a < 0 {
			continue
		}
		e := strings.Index(l[a:], wideMarkEnd)
		if e < 0 {
			continue
		}
		n, err := strconv.Atoi(l[a+len(wideMark) : a+e])
		ls[i] = l[:a] + l[a+e+len(wideMarkEnd):]
		if err == nil && n < len(s.rows) {
			r := s.rows[n]
			r.lead = term.Width(l[:a])
			out[i] = r
		}
	}
	return out
}

// wideAt is the wide row drawn at slot line off of block i.
func (m *Model) wideAt(i, off int) (wideRow, bool) {
	if i < 0 || i >= len(m.blocks) {
		return wideRow{}, false
	}
	m.lines(i)
	e := m.cache[m.blocks[i].key]
	if e == nil || e.wide == nil {
		return wideRow{}, false
	}
	r, ok := e.wide[off-m.gapBefore(i)]
	return r, ok
}

// ScrollSideways moves the wide table or code block at viewport row y by
// n wheel events to the right (negative: left). It reports whether there
// is one; at an end it stays.
func (m *Model) ScrollSideways(y, n int) bool {
	if y < 0 || y >= len(m.rows) || m.rows[y].pill || m.rows[y].sticky {
		return false
	}
	r := m.rows[y]
	w, ok := m.wideAt(r.i, r.off)
	if !ok {
		return false
	}
	key := m.blocks[r.i].key
	offs := append([]int(nil), m.wideOffs[key]...)
	for len(offs) <= w.site {
		offs = append(offs, 0)
	}
	to := min(max(w.at+n*wideStep, 0), w.max)
	if to == w.at {
		return true
	}
	offs[w.site] = to
	if m.wideOffs == nil {
		m.wideOffs = map[string][]int{}
	}
	m.wideOffs[key] = offs
	m.wideGen++
	return true
}

// copied is the text a selection of the cells [lo, hi) of the drawn row
// takes: the cells selected, and what is hidden past an edge the
// selection runs over (from the row above, or on to the row below).
func (w wideRow) copied(lo, hi int, first, last bool) string {
	from, to := w.at+max(lo-w.lead, 0), w.at+max(hi-w.lead, 0)
	if !first || lo <= w.lead {
		from = 0
	}
	if !last {
		to = term.Width(w.text)
	}
	if to <= from {
		return ""
	}
	return ansi.Cut(w.text, from, to)
}

// Width is the width the transcript was last drawn at.
func (m *Model) Width() int { return m.w }
