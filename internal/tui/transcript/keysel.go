package transcript

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/theme"
)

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
	head, col := m.step(pos{i, m.sel.to.Line}, m.sel.to.Col, d)
	if head.i >= len(m.blocks) {
		return false
	}
	m.sel.to = Point{Key: m.blocks[head.i].key, Line: head.off, Col: max(col, 0)}
	m.revealHead(head)
	return true
}

// step moves (head, col) by one keyboard step.
func (m *Model) step(head pos, col int, d SelMove) (pos, int) {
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
	return head, col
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

// kcursor is the keyboard cursor of Claude Code 2.1.348's fullscreen
// selection (Shift+Left at an empty prompt): a cell of the transcript,
// drawn in reverse video, that arrows move and Shift+arrows select from.
type kcursor struct {
	on     bool
	at     Point
	anchor Point // where the selection started (selecting)
	// selecting: Shift+arrows made a selection from anchor to at.
	selecting bool
}

// StartKeyCursor puts the keyboard cursor on the last character of the
// last text row in view (Claude Code 2.1.351, live: the "M" of "… done
// 1:22 PM"). It reports false when no text is in view.
func (m *Model) StartKeyCursor() bool {
	m.Relayout()
	for y := len(m.rows) - 1; y >= 0; y-- {
		txt, ok := m.RowText(y)
		if !ok {
			continue
		}
		txt = strings.TrimRight(txt, " ")
		if txt == "" {
			continue
		}
		p, ok := m.PointAt(0, y)
		if !ok {
			continue
		}
		p.Col = max(ansi.StringWidth(txt)-1, 0)
		m.sel = selection{}
		m.kc = kcursor{on: true, at: p}
		return true
	}
	return false
}

// KeyCursorOn reports the keyboard cursor.
func (m *Model) KeyCursorOn() bool {
	if !m.kc.on {
		return false
	}
	if _, ok := m.index[m.kc.at.Key]; !ok {
		m.kc = kcursor{}
		return false
	}
	return true
}

// StopKeyCursor drops the keyboard cursor and its selection.
func (m *Model) StopKeyCursor() {
	if m.kc.selecting {
		m.sel = selection{}
	}
	m.kc = kcursor{}
}

// KeySelecting reports a selection made with Shift+arrows from the
// keyboard cursor.
func (m *Model) KeySelecting() bool { return m.kc.on && m.kc.selecting && m.HasSelection() }

// MoveKeyCursor moves the cursor a step; a selection made from it goes.
// Up and down keep the column, also past the end of a shorter row (the
// cursor is drawn there on a blank cell, as Claude Code does).
func (m *Model) MoveKeyCursor(d SelMove) {
	if !m.KeyCursorOn() {
		return
	}
	if m.kc.selecting {
		m.sel, m.kc.selecting = selection{}, false
	}
	i := m.index[m.kc.at.Key]
	head, col := pos{i, m.kc.at.Line}, m.kc.at.Col
	switch d {
	case SelUp, SelDown:
		head, _ = m.step(head, col, d)
	case SelLeft:
		if col > 0 {
			col--
		} else {
			head, col = m.step(head, col, d)
			col = max(col-1, 0)
		}
	case SelRight:
		w := ansi.StringWidth(strings.TrimRight(ansi.Strip(m.slotLine(head.i, head.off)), " "))
		if col+1 < w {
			col++
		} else {
			last := m.move(pos{len(m.blocks), 0}, -1)
			if head.before(last) {
				head, col = m.move(head, 1), 0
			}
		}
	default:
		head, col = m.step(head, col, d)
	}
	if head.i >= len(m.blocks) {
		return
	}
	m.kc.at = Point{Key: m.blocks[head.i].key, Line: head.off, Col: max(col, 0)}
	m.revealHead(head)
}

// ExtendKeyCursor moves the cursor a step and selects from where the
// selection started to the cursor, both cells included (live 2.1.351:
// Shift+Left from the cursor selects two cells).
func (m *Model) ExtendKeyCursor(d SelMove) {
	if !m.KeyCursorOn() {
		return
	}
	if !m.kc.selecting {
		m.kc.anchor, m.kc.selecting = m.kc.at, true
	}
	i := m.index[m.kc.at.Key]
	head, col := m.step(pos{i, m.kc.at.Line}, m.kc.at.Col, d)
	if head.i >= len(m.blocks) {
		return
	}
	m.kc.at = Point{Key: m.blocks[head.i].key, Line: head.off, Col: max(col, 0)}
	m.revealHead(head)
	a, b := m.kc.anchor, m.kc.at
	ia, ib := m.index[a.Key], m.index[b.Key]
	if (pos{ib, b.Line}).before(pos{ia, a.Line}) || (ia == ib && a.Line == b.Line && b.Col < a.Col) {
		a, b = b, a
	}
	b.Col++
	m.SetSelection(a, b)
}

// KeyCursorText is the plain text of the cursor's row and the cursor's
// column in it (false without a cursor).
func (m *Model) KeyCursorText() (string, int, bool) {
	if !m.KeyCursorOn() {
		return "", 0, false
	}
	i := m.index[m.kc.at.Key]
	return ansi.Strip(m.slotLine(i, m.kc.at.Line)), m.kc.at.Col, true
}

// paintKeyCursor draws the cursor cell of a viewport row in reverse
// video (a blank cell past the row's end).
func (m *Model) paintKeyCursor(row string, r rowRef) string {
	if !m.kc.on || m.HasSelection() || r.i < 0 || r.i >= len(m.blocks) || r.pill || r.sticky {
		return row
	}
	if m.blocks[r.i].key != m.kc.at.Key || r.off != m.kc.at.Line {
		return row
	}
	col := m.kc.at.Col
	if w := ansi.StringWidth(row); w <= col {
		row += strings.Repeat(" ", col+1-w)
	}
	return paintCells(row, col, col+1, theme.Spec{Reverse: true})
}
