package composer

import (
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// virt is the virtual text drawn before one rune of the draft (Mark
// Virtual): its lines, split at newlines, each a list of styled pieces.
// It is in no offset and never under the caret; it counts in the soft
// wrap, and a newline in it ends the visual row (Claude Code 2.1.341,
// captures 71-73).
type virt struct{ lines [][]vpiece }

type vpiece struct {
	s    string
	tok  theme.Token
	spec *theme.Spec
}

// add appends s in one style: a tab is four spaces, other control
// characters but a newline are dropped.
func (v *virt) add(s string, tok theme.Token, spec *theme.Spec) {
	s = strings.ReplaceAll(s, "\t", "    ")
	s = strings.Map(func(r rune) rune {
		if r != '\n' && (r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f)) {
			return -1
		}
		return r
	}, s)
	if s == "" {
		return
	}
	if len(v.lines) == 0 {
		v.lines = [][]vpiece{nil}
	}
	for k, part := range strings.Split(s, "\n") {
		if k > 0 {
			v.lines = append(v.lines, nil)
		}
		if part != "" {
			v.lines[len(v.lines)-1] = append(v.lines[len(v.lines)-1], vpiece{part, tok, spec})
		}
	}
}

// width is the display width of line k.
func (v *virt) width(k int) int {
	if v == nil || k < 0 || k >= len(v.lines) {
		return 0
	}
	n := 0
	for _, p := range v.lines[k] {
		n += term.Width(p.s)
	}
	return n
}

// virtuals gathers the markers' virtual texts by the rune they stand
// before; none in the empty box.
func (m *Model) virtuals() map[int]*virt {
	if len(m.buf) == 0 || len(m.markers) == 0 {
		return nil
	}
	var out map[int]*virt
	for _, fn := range m.markers {
		for _, mk := range fn(m.buf) {
			if mk.Virtual == "" || mk.Start < 0 || mk.Start > len(m.buf) {
				continue
			}
			if out == nil {
				out = map[int]*virt{}
			}
			v := out[mk.Start]
			if v == nil {
				v = &virt{}
			}
			v.add(mk.Virtual, mk.Tok, mk.Spec)
			if len(v.lines) > 0 {
				out[mk.Start] = v
			}
		}
	}
	return out
}

// layout lays the draft out at avail with its virtual texts.
//
// A frame asks for the layout several times (Height, View, the caret
// row) and a key changes the draft at most once, so the last layout of
// a draft without virtual texts is kept: it is reused while the draft,
// the width and the margin are the same (PERF-TUI-04; wrapping walks
// every grapheme of the draft).
func (m *Model) layout(avail int) ([]vrow, map[int]*virt) {
	vts := m.virtuals()
	if vts != nil {
		return layoutRows(m.buf, avail, m.margin, vts), vts
	}
	lm := &m.layoutMemo
	if lm.ok && lm.avail == avail && lm.margin == m.margin && slices.Equal(lm.buf, m.buf) {
		return lm.rows, nil
	}
	rows := layoutRows(m.buf, avail, m.margin, nil)
	*lm = layoutMemo{ok: true, buf: append(lm.buf[:0], m.buf...), avail: avail, margin: m.margin, rows: rows}
	return rows, nil
}

// layoutMemo is the last layout of a draft without virtual texts.
type layoutMemo struct {
	ok            bool
	buf           []rune
	avail, margin int
	rows          []vrow
}

// virtAt is the line of the virtual text at rune i that row r draws, or
// -1 when r draws none there.
func (r vrow) virtAt(vts map[int]*virt, i int) (*virt, int) {
	v := vts[i]
	if v == nil || i < r.start || i > r.end || (i == r.end && !r.cut && !r.tail) {
		return nil, -1
	}
	k := 0
	if i == r.start {
		k = r.from
	}
	return v, k
}

// virtWidth is the width of the virtual texts row r draws before rune
// upto.
func (r vrow) virtWidth(vts map[int]*virt, upto int) int {
	if len(vts) == 0 {
		return 0
	}
	n := 0
	for i := r.start; i < upto; i++ {
		if v, k := r.virtAt(vts, i); v != nil {
			n += v.width(k)
		}
	}
	return n
}

// spanWidth is the width of line[from:to] with the one-line virtual texts
// before its runes (ls is the line's offset in the draft).
func spanWidth(line []rune, ls, from, to int, vts map[int]*virt) int {
	n := term.Width(string(line[from:to]))
	for i := from; i < to; i++ {
		if v := vts[ls+i]; v != nil {
			n += v.width(len(v.lines) - 1)
		}
	}
	return n
}

// indexAtCol is the rune index in row r whose caret column is the
// largest not exceeding col, stepping by grapheme: the caret before a
// virtual text stands on its first cell, so the virtual texts the row
// draws count in the columns past it (visual Up/Down).
func (r vrow) indexAtCol(rs []rune, vts map[int]*virt, col int) int {
	if len(vts) == 0 {
		return indexAtCol(rs, r.start, r.end, col)
	}
	bounds := graphemeBounds(rs[r.start:r.end])
	best, c := r.start, 0
	for k := 0; k+1 < len(bounds); k++ {
		a, e := r.start+bounds[k], r.start+bounds[k+1]
		if v, n := r.virtAt(vts, a); v != nil {
			c += v.width(n)
		}
		c += term.Width(string(rs[a:e]))
		if c > col {
			break
		}
		best = e
	}
	return best
}
