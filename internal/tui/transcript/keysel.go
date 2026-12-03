package transcript

import "github.com/charmbracelet/x/ansi"

// SelMove is a keyboard selection step (TERM-07): Shift+arrows and
// Shift+Home/End in transcript mode.
type SelMove uint8

const (
	SelUp SelMove = iota
	SelDown
	SelLeft
	SelRight
	SelHome
	SelEnd
)

// ExtendSelection moves the selection's head by one step. Without a
// selection it starts one at the beginning of the last text row in view
// (the anchor) and then moves. The head stays in view: the transcript
// scrolls when it leaves. It reports false when there is no text to
// select.
func (m *Model) ExtendSelection(d SelMove) bool {
	if !m.sel.active {
		anchor, ok := m.lastViewPoint()
		if !ok {
			return false
		}
		m.sel = selection{active: true, from: anchor, to: anchor}
	}
	i, ok := m.index[m.sel.to.Key]
	if !ok {
		m.sel = selection{}
		return false
	}
	head, col := pos{i, m.sel.to.Line}, m.sel.to.Col
	width := func(p pos) int {
		if p.i >= len(m.blocks) {
			return 0
		}
		return ansi.StringWidth(ansi.Strip(m.slotLine(p.i, p.off)))
	}
	last := m.move(pos{len(m.blocks), 0}, -1)
	switch d {
	case SelUp:
		if head != (pos{}) {
			head = m.move(head, -1)
		}
	case SelDown:
		if head.before(last) {
			head = m.move(head, 1)
		}
	case SelLeft:
		switch {
		case col > 0:
			col = min(col, width(head)) - 1
		case head != (pos{}):
			head = m.move(head, -1)
			col = width(head)
		}
	case SelRight:
		switch {
		case col < width(head):
			col++
		case head.before(last):
			head, col = m.move(head, 1), 0
		}
	case SelHome:
		col = 0
	case SelEnd:
		col = width(head)
	}
	if head.i >= len(m.blocks) {
		return false
	}
	m.sel.to = Point{Key: m.blocks[head.i].key, Line: head.off, Col: max(col, 0)}
	m.revealHead(head)
	return true
}

// lastViewPoint is the start of the last transcript row in view.
func (m *Model) lastViewPoint() (Point, bool) {
	for y := len(m.rows) - 1; y >= 0; y-- {
		if p, ok := m.PointAt(0, y); ok {
			return p, true
		}
	}
	return Point{}, false
}

// revealHead scrolls by a row while the head is above or below the view.
func (m *Model) revealHead(head pos) {
	first, lastRow := -1, -1
	for y, r := range m.rows {
		if r.pill || r.sticky || r.i < 0 {
			continue
		}
		if first < 0 {
			first = y
		}
		lastRow = y
		if r.i == head.i && r.off == head.off {
			return
		}
	}
	if first < 0 {
		return
	}
	top := m.rows[first]
	if head.before(pos{top.i, top.off}) {
		m.ScrollBy(-1)
	} else if lastRow >= 0 {
		m.ScrollBy(1)
	}
}

// RowText is the plain text of viewport row y (false for overlay rows and
// rows outside the transcript).
func (m *Model) RowText(y int) (string, bool) {
	if y < 0 || y >= len(m.rows) {
		return "", false
	}
	r := m.rows[y]
	if r.i < 0 || r.i >= len(m.blocks) || r.pill || r.sticky {
		return "", false
	}
	return ansi.Strip(m.slotLine(r.i, r.off)), true
}
