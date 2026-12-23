package transcript

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Navigation, hit testing, selection and the sticky prompt header
// (design §1.4.1–§1.4.3, TERM-06/07/09). All positions refer to the rows
// of the last View.

// HitKind says what a click landed on.
type HitKind uint8

const (
	HitNone   HitKind = iota // blank row
	HitBlock                 // a transcript block
	HitPill                  // the "Jump to bottom" / "N new messages" pill
	HitSticky                // the sticky prompt header
)

// Hit is the result of HitTest.
type Hit struct {
	Kind HitKind
	Key  string // block key (HitBlock)
	Line int    // line within the block (-1 on its blank gap rows)
	// Collapsible: a click toggles this block (a tool with hidden output,
	// a group, a reasoning row).
	Collapsible bool
	Expanded    bool
}

// HitTest maps viewport row y (0-based, as drawn by the last View) to
// what it shows.
func (m *Model) HitTest(y int) Hit {
	if y < 0 || y >= len(m.rows) {
		return Hit{}
	}
	r := m.rows[y]
	switch {
	case r.pill:
		return Hit{Kind: HitPill}
	case r.sticky:
		return Hit{Kind: HitSticky}
	case r.i < 0 || r.i >= len(m.blocks):
		return Hit{}
	}
	b := &m.blocks[r.i]
	h := Hit{Kind: HitBlock, Key: b.key, Line: r.off - m.gapBefore(r.i)}
	h.Collapsible = m.collapsible(r.i)
	h.Expanded = m.expanded[b.key]
	return h
}

// collapsible reports blocks whose collapsed form hides something.
func (m *Model) collapsible(i int) bool {
	b := &m.blocks[i]
	switch b.kind {
	case blockGroup, blockThought:
		return true
	case blockItem:
		switch b.item.Type {
		case state.ItemReasoning:
			return true
		case state.ItemToolCall:
			if m.expanded[b.key] {
				return true
			}
			for _, l := range m.lines(i) {
				if strings.Contains(ansi.Strip(l), "(ctrl+o to expand)") {
					return true
				}
			}
		}
	}
	return false
}

// Toggle expands or collapses one block (a click on a collapsed item,
// claude-code/24). It reports whether the block was collapsible.
func (m *Model) Toggle(key string) bool {
	i, ok := m.index[key]
	if !ok || !m.collapsible(i) {
		return false
	}
	if m.expanded[key] {
		delete(m.expanded, key)
	} else {
		m.expanded[key] = true
	}
	m.search.dirty = true
	return true
}

// ---- prompt jumps and the sticky header ----

func (m *Model) isPrompt(i int) bool {
	b := &m.blocks[i]
	return b.kind == blockItem && b.item.Type == state.ItemUser
}

// viewTop is the first visible line (the bottom-aligned top when following).
func (m *Model) viewTop() pos {
	if m.follow {
		return m.bottomTop()
	}
	return m.top()
}

// PrevPrompt scrolls so the previous user prompt is the first row
// (`{`, alt+{). It reports whether there was one.
func (m *Model) PrevPrompt() bool {
	if m.s == nil || m.h <= 0 {
		return false
	}
	top := m.viewTop()
	for i := min(top.i, len(m.blocks)-1); i >= 0; i-- {
		if !m.isPrompt(i) {
			continue
		}
		start := m.gapBefore(i)
		if i == top.i && top.off <= start {
			continue // already at this prompt
		}
		m.jumpTo(pos{i, start})
		return true
	}
	return false
}

// NextPrompt scrolls to the next user prompt (`}`, alt+}); past the last
// one it returns to the bottom.
func (m *Model) NextPrompt() bool {
	if m.s == nil || m.h <= 0 {
		return false
	}
	top := m.viewTop()
	for i := top.i + 1; i < len(m.blocks); i++ {
		if m.isPrompt(i) {
			m.jumpTo(pos{i, m.gapBefore(i)})
			return true
		}
	}
	if !m.follow {
		m.Bottom()
		return true
	}
	return false
}

// jumpTo makes p the first row (follow resumes when p is in the last
// screen).
func (m *Model) jumpTo(p pos) {
	if !p.before(m.bottomTop()) {
		m.Bottom()
		return
	}
	m.follow = false
	m.setAnchor(p)
}

// stickyPrompt is the prompt block whose answer is on screen while its
// own first line has scrolled away (-1 when none).
func (m *Model) stickyPrompt() int {
	if len(m.rows) == 0 || m.rows[0].i < 0 {
		return -1
	}
	top := pos{m.rows[0].i, m.rows[0].off}
	for i := min(top.i, len(m.blocks)-1); i >= 0; i-- {
		if !m.isPrompt(i) {
			continue
		}
		if i == top.i && top.off <= m.gapBefore(i) {
			return -1 // the prompt itself is the first row
		}
		return i
	}
	return -1
}

// stickyHeader replaces the first row with a one-line `❯ <prompt…>` on the
// user band (subtle text, like a queued prompt) while the answer to that
// prompt is on screen and the prompt is not (TERM-09, REND-02).
func (m *Model) stickyHeader(rows []string) {
	if len(rows) < 3 {
		return
	}
	i := m.stickyPrompt()
	if i < 0 {
		return
	}
	txt := strings.Join(strings.Fields(term.Sanitize(m.blocks[i].item.Text(), term.Inline)), " ")
	rows[0] = UserPrompt(txt, m.w, m.o, UserPromptStyle{Glyph: true, Dim: true, MaxLines: 1})[0]
	m.rows[0].sticky = true
	m.rows[0].i, m.rows[0].off = i, m.gapBefore(i) // a click jumps there
}

// JumpToSticky scrolls to the prompt shown in the sticky header.
func (m *Model) JumpToSticky() bool {
	if len(m.rows) == 0 || !m.rows[0].sticky {
		return false
	}
	m.jumpTo(pos{m.rows[0].i, m.rows[0].off})
	return true
}

// ---- selection ----

// Point is a selection end: a block line and a cell column.
type Point struct {
	Key  string
	Line int // line in the block's slot (gap rows included)
	Col  int
}

// selection is kept by block key, so it survives re-renders and scrolling.
type selection struct {
	active   bool
	from, to Point
}

// PointAt maps viewport cell (x, y) to a selection point (false on rows
// that are not transcript text).
func (m *Model) PointAt(x, y int) (Point, bool) {
	if y < 0 || y >= len(m.rows) {
		return Point{}, false
	}
	r := m.rows[y]
	if r.i < 0 || r.i >= len(m.blocks) || r.pill || r.sticky {
		return Point{}, false
	}
	return Point{Key: m.blocks[r.i].key, Line: r.off, Col: max(x, 0)}, true
}

// Relayout works out the rows in view again after a scroll, so that
// PointAt and DragPointAt answer for the new position before the next
// frame is drawn (a selection that follows an auto-scroll).
func (m *Model) Relayout() {
	if m.s != nil && m.h > 0 && m.built {
		m.View(m.s, m.w, m.h, m.o)
	}
}

// DragPointAt is PointAt for the end of a drag: the pill is drawn over a
// content row, and a selection dragged onto that row ends in its text
// (a click there is the pill's, HitPill).
func (m *Model) DragPointAt(x, y int) (Point, bool) {
	if y < 0 || y >= len(m.rows) {
		return Point{}, false
	}
	r := m.rows[y]
	if r.i < 0 || r.i >= len(m.blocks) || r.sticky {
		return Point{}, false
	}
	return Point{Key: m.blocks[r.i].key, Line: r.off, Col: max(x, 0)}, true
}

// SetSelection selects from a to b (inclusive of a's cell, exclusive of
// b's).
func (m *Model) SetSelection(a, b Point) {
	m.sel = selection{active: true, from: a, to: b}
}

// SelectionAnchor is the point the selection started from (false with
// no selection, or when its block is gone).
func (m *Model) SelectionAnchor() (Point, bool) {
	if !m.HasSelection() {
		return Point{}, false
	}
	if _, ok := m.index[m.sel.from.Key]; !ok {
		return Point{}, false
	}
	return m.sel.from, true
}

// ExtendSelectionTo selects from the anchor a to the cell at b, that cell
// included (a Shift-click; SetSelection leaves the end cell out). When b
// is before a, the selection runs from b's cell to a.
func (m *Model) ExtendSelectionTo(a, b Point) {
	ia, oka := m.index[a.Key]
	ib, okb := m.index[b.Key]
	if !oka || !okb {
		return
	}
	pa, pb := pos{ia, a.Line}, pos{ib, b.Line}
	if !(pb.before(pa) || (pa == pb && b.Col < a.Col)) {
		b.Col++
	}
	m.SetSelection(a, b)
}

// ClearSelection drops the selection.
func (m *Model) ClearSelection() { m.sel = selection{} }

// HasSelection reports a non-empty selection.
func (m *Model) HasSelection() bool { return m.sel.active && m.sel.from != m.sel.to }

// ordered returns the selection ends in document order as positions.
func (m *Model) ordered() (pos, int, pos, int, bool) {
	ia, oka := m.index[m.sel.from.Key]
	ib, okb := m.index[m.sel.to.Key]
	if !m.sel.active || !oka || !okb {
		return pos{}, 0, pos{}, 0, false
	}
	a, ca := pos{ia, m.sel.from.Line}, m.sel.from.Col
	b, cb := pos{ib, m.sel.to.Line}, m.sel.to.Col
	if b.before(a) || (a == b && cb < ca) {
		a, ca, b, cb = b, cb, a, ca
	}
	return a, ca, b, cb, true
}

// SelectedText is the selection as plain text: sanitised display text,
// no styles, trailing spaces trimmed, one line per row.
func (m *Model) SelectedText() string {
	a, ca, b, cb, ok := m.ordered()
	if !ok {
		return ""
	}
	var out []string
	for p := a; !b.before(p); {
		if p.i >= len(m.blocks) {
			break
		}
		l := ansi.Strip(m.slotLine(p.i, p.off))
		lo, hi := 0, term.Width(l)
		if p == a {
			lo = min(ca, hi)
		}
		if g := m.copyGutter(p.i, l); lo < g {
			lo = min(g, hi)
		}
		if p == b {
			hi = min(cb, hi)
		}
		seg := ""
		if hi > lo {
			seg = ansi.Cut(l, lo, hi)
		}
		if w, ok := m.wideAt(p.i, p.off); ok {
			seg = w.copied(lo, hi, p == a, p == b)
		}
		if strings.ContainsRune(seg, thumbCell) {
			seg = strings.Map(dropThumbCell, seg)
		}
		out = append(out, strings.TrimRight(seg, " "))
		if p == b {
			break
		}
		p = m.move(p, 1)
	}
	return strings.Trim(strings.Join(out, "\n"), "\n")
}

// copyGutter is how many cells at the start of line l of block i a copy
// leaves out: Claude Code 2.1.351 (live, probe-tui captures) copies a
// reply without its "● " mark and the two-cell indent of its other
// lines ("❯ hi there" / "" / "OK."; "reply row 34", not "  reply row 34").
func (m *Model) copyGutter(i int, l string) int {
	b := m.blocks[i]
	reply := b.kind == blockStream || (b.kind == blockItem && b.item != nil && b.item.Type == state.ItemAssistant)
	if !reply {
		return 0
	}
	if strings.HasPrefix(l, "  ") || strings.HasPrefix(l, m.o.Glyphs.Bullet+" ") {
		return 2
	}
	return 0
}

// selectedCells returns the selected cell range of a viewport row.
func (m *Model) selectedCells(r rowRef) (int, int, bool) {
	a, ca, b, cb, ok := m.ordered()
	if !ok || r.i < 0 {
		return 0, 0, false
	}
	p := pos{r.i, r.off}
	if p.before(a) || b.before(p) {
		return 0, 0, false
	}
	lo, hi := 0, m.w
	if p == a {
		lo = ca
	}
	if p == b {
		hi = cb
	}
	return lo, hi, hi > lo
}

// overlay paints search matches and the selection over visible rows.
func (m *Model) overlay(rows []string) {
	m.refreshSearch()
	th := m.o.Theme
	for y, r := range m.rows {
		if r.i < 0 {
			continue
		}
		for _, mt := range m.search.matchesAt(r.i, r.off) {
			tok := theme.SelectionBg
			if mt.current {
				tok = theme.SearchCurrent
			}
			rows[y] = paintCells(rows[y], mt.lo, mt.hi, th.Spec(tok).Merge(theme.Spec{Bold: mt.current}))
		}
		if lo, hi, ok := m.selectedCells(r); ok {
			rows[y] = paintCells(rows[y], lo, hi, th.Spec(theme.SelectionBg))
		}
		rows[y] = m.paintKeyCursor(rows[y], r)
	}
}

// paintCells restyles cells [lo, hi) of a rendered row with sp (the
// covered text loses its own style; the rest keeps it).
func paintCells(row string, lo, hi int, sp theme.Spec) string {
	w := term.Width(row)
	hi = min(hi, w)
	if lo >= hi {
		return row
	}
	plain := ansi.Strip(row)
	pre := ansi.Truncate(row, lo, "")
	mid := ansi.Cut(plain, lo, hi)
	post := ansi.TruncateLeft(row, hi, "")
	return pre + "\x1b[m" + sp.Render(mid) + post
}

// WantFullOutputs lists the tool calls drawn expanded by the last View
// (the detailed view or transcript mode, or a block the user expanded) whose result holds
// only an excerpt of the output and whose full output was not asked for
// yet (REND-07). The app fetches each with artifact.get and stores it
// with Session.SetToolFull. Outputs nobody looks at are never fetched.
func (m *Model) WantFullOutputs(s *state.Session) []FullOutputRequest {
	if s == nil || s != m.s {
		return nil
	}
	var out []FullOutputRequest
	add := func(it *state.Item) {
		if it == nil || it.Type != state.ItemToolCall || it.Missing {
			return
		}
		callID, _, _ := toolCall(it)
		res := s.ToolResult(callID)
		if callID == "" || res == nil {
			return
		}
		d := resultOf(res)
		if !d.Truncated || d.ArtifactID == "" {
			return
		}
		if ts := s.Tool(callID); ts != nil && ts.FullState != state.FullNone {
			return
		}
		out = append(out, FullOutputRequest{CallID: callID, ArtifactID: d.ArtifactID, Size: d.FullSize})
	}
	for _, k := range m.visible {
		i, ok := m.index[k]
		if !ok {
			continue
		}
		b := &m.blocks[i]
		if !m.o.Detailed && !m.expanded[b.key] {
			continue
		}
		switch b.kind {
		case blockItem:
			add(b.item)
		case blockGroup:
			for j := range b.members {
				add(b.members[j].item)
			}
		}
	}
	return out
}
