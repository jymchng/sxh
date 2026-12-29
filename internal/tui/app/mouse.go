package app

import (
	"fmt"
	"runtime"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Mouse (TERM-05..07, design §1.4.5, capture claude-code/24): the wheel
// scrolls (update.go); a click on a collapsed item toggles it, on the pill
// jumps to the bottom, on the sticky header jumps to its prompt, in the
// composer places the cursor; a drag selects transcript text and copies
// it on release; double and triple clicks select a word and a line;
// ctrl+shift+c copies. A Shift-click extends the selection to the clicked
// cell, from the selection's start or from the last click (Claude Code
// 2.1.345: "click start, Shift-click end"). SXH_TUI_DISABLE_MOUSE turns reporting off,
// SXH_TUI_DISABLE_MOUSE_CLICKS keeps only the wheel.

// multiClick is the double/triple click window.
const multiClick = 400 * time.Millisecond

type dragState struct {
	active bool
	from   transcript.Point
	x, y   int
	moved  bool
	// multi-click tracking
	lastAt     time.Time
	lastX      int
	lastY      int
	clickCount int
	// extending: the drag follows a Shift-click, so the cell under the
	// pointer belongs to the selection.
	extending bool
	// anchor is the last plain click in the transcript: where a
	// Shift-click starts its selection when there is none.
	anchor    transcript.Point
	hasAnchor bool
	// auto-scroll while the pointer is held past an edge: direction
	// (-1 up, 1 down, 0 none), ticks so far and the timer's generation.
	autoDir   int
	autoTicks int
	autoSeq   int
}

// Dragging past the transcript's edge keeps scrolling while the pointer
// stays there, as Claude Code 2.1.337 (nK: r3e=2 rows every s3e=50 ms,
// at most Eso=200 steps, until the first or the last line).
const (
	dragScrollRows  = 2
	dragScrollEvery = 50 * time.Millisecond
	dragScrollMax   = 200
)

// dragScrollMsg is one step of the auto-scroll timer.
type dragScrollMsg struct{ seq int }

// copiedMsg reports a clipboard write.
type copiedMsg struct {
	text   string
	method term.CopyMethod
	err    error
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case tea.MouseClickMsg, tea.MouseMotionMsg, tea.MouseReleaseMsg, copiedMsg, dragScrollMsg:
			return handleMouseMsg
		}
		return nil
	})
	RegisterActionHandler(keymap.SelectionCopy, func(m *Model, _ string) tea.Cmd { return m.copySelection() })
	clientGates[gateMouseCapture] = func(m *Model) bool { return m.o.Term.Mouse }
}

const gateMouseCapture = "tui:mouse_capture"

func handleMouseMsg(m *Model, msg tea.Msg) tea.Cmd {
	if c, ok := msg.(copiedMsg); ok {
		return m.copied(c)
	}
	if !m.o.Term.MouseClicks || m.tooSmall() {
		return nil
	}
	if t, ok := msg.(dragScrollMsg); ok {
		if t.seq != m.ti.drag.autoSeq {
			return nil // an older timer
		}
		return m.dragScrollStep()
	}
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return nil
		}
		if l := m.ti.lay; l.dockW > 0 && msg.X >= l.dockX && msg.Y < l.dockH {
			_, cmd := m.dockClick(msg.X-l.dockX, msg.Y)
			return cmd
		}
		if d := m.dlg.Top(); d != nil && d.Modal() && m.ti.lay.paneTop > 0 && msg.Y >= m.ti.lay.paneTop {
			if c, ok := d.(interface{ Click(x, y int) tea.Cmd }); ok {
				return c.Click(msg.X, msg.Y-m.ti.lay.paneTop) // a row of the Ctrl+R picker
			}
		}
		if cmd, ok := m.modsClick(msg.X, msg.Y); ok {
			return cmd // mods: the band's [-] mark and Buttons
		}
		if msg.Mod == 0 {
			if cmd, ok := m.netClick(msg.X, msg.Y); ok {
				return cmd // a choice of the sandbox's question
			}
		}
		if msg.Mod&tea.ModCtrl != 0 && m.inTranscriptRows(msg.Y) {
			return m.ctrlClick(msg.X, msg.Y) // TERM-06 (opener.go)
		}
		if msg.Mod&tea.ModShift != 0 && m.inTranscriptRows(msg.Y) && m.shiftClick(msg.X, msg.Y) {
			return nil
		}
		return m.mouseDown(msg.X, msg.Y)
	case tea.MouseMotionMsg:
		if d := m.dlg.Top(); msg.Button == tea.MouseNone && d != nil && d.Modal() && m.ti.lay.paneTop > 0 && msg.Y >= m.ti.lay.paneTop {
			if h, ok := d.(interface{ Hover(x, y int) }); ok {
				h.Hover(msg.X, msg.Y-m.ti.lay.paneTop) // the Ctrl+R picker's preview
				return nil
			}
		}
		if msg.Button != tea.MouseLeft || !m.ti.drag.active {
			return nil
		}
		return m.mouseDrag(msg.X, msg.Y)
	case tea.MouseReleaseMsg:
		return m.mouseUp(msg.X, msg.Y)
	}
	return nil
}

func (m *Model) inTranscriptRows(y int) bool { return y >= 0 && y < m.transRows() }

// transRows is how many transcript rows from the top can be pointed at:
// the rows the "/" or "@" menu covers are not.
func (m *Model) transRows() int { return max(m.ti.lay.transH-m.ti.lay.menuOver, 0) }

func (m *Model) mouseDown(x, y int) tea.Cmd {
	d := &m.ti.drag
	if m.now.Sub(d.lastAt) < multiClick && d.lastX == x && d.lastY == y {
		d.clickCount++
	} else {
		d.clickCount = 1
	}
	d.lastAt, d.lastX, d.lastY = m.now, x, y
	if !m.inTranscriptRows(y) {
		d.active = false
		if !m.ti.lay.screen && m.ti.lay.compTop >= 0 && y >= m.ti.lay.compTop && y < m.ti.lay.compTop+m.ti.lay.compH {
			m.composerClick(x, y-m.ti.lay.compTop)
		}
		return nil
	}
	p, ok := m.tr.PointAt(x, y)
	m.tr.ClearSelection()
	if !ok {
		// Overlays act on press: the pill and the sticky header.
		d.active = false
		switch m.tr.HitTest(y).Kind {
		case transcript.HitPill:
			m.tr.Bottom()
		case transcript.HitSticky:
			m.tr.JumpToSticky()
		}
		return nil
	}
	*d = dragState{active: true, from: p, x: x, y: y, lastAt: d.lastAt, lastX: x, lastY: y, clickCount: d.clickCount,
		anchor: p, hasAnchor: true}
	switch d.clickCount {
	case 2:
		m.tr.SelectWord(p)
		d.moved = true
	case 3:
		m.tr.SelectLine(p)
		d.moved = true
	}
	return nil
}

// shiftClick extends the selection to the clicked cell (D345-02). The
// start is the selection's own start, else the last plain click; with
// neither, or on a row that holds no text, the click is a plain one
// (false). The clicked cell is part of the selection, and a drag that
// follows keeps extending from the same start.
func (m *Model) shiftClick(x, y int) bool {
	d := &m.ti.drag
	p, ok := m.tr.PointAt(x, y)
	if !ok {
		return false
	}
	from, ok := m.tr.SelectionAnchor()
	if !ok {
		if !d.hasAnchor {
			return false
		}
		from = d.anchor
	}
	m.tr.ExtendSelectionTo(from, p)
	*d = dragState{active: true, from: from, x: x, y: y, moved: true, anchor: from, hasAnchor: true, extending: true}
	return true
}

func (m *Model) mouseDrag(x, y int) tea.Cmd {
	d := &m.ti.drag
	if x == d.x && y == d.y {
		return nil
	}
	d.x, d.y, d.moved = x, y, true
	// Past an edge: the view scrolls, and keeps scrolling while the
	// pointer stays there (no more motion reports arrive from a pointer
	// that rests outside).
	dir := 0
	switch {
	case y < 0:
		dir = -1
	case y >= m.transRows():
		dir = 1
	}
	if dir != d.autoDir {
		d.autoSeq++
		d.autoDir, d.autoTicks = dir, 0
		if dir != 0 {
			return m.dragScrollStep()
		}
	}
	if dir == 0 {
		m.dragSelectTo(x, y)
	}
	return nil
}

// dragSelectTo moves the selection's end to the cell at (x, y), clamped
// to the transcript's rows.
func (m *Model) dragSelectTo(x, y int) {
	d := &m.ti.drag
	y = min(max(y, 0), m.transRows()-1)
	if p, ok := m.tr.DragPointAt(x, y); ok {
		if d.extending {
			m.tr.ExtendSelectionTo(d.from, p)
			return
		}
		m.tr.SetSelection(d.from, p)
	}
}

// dragScrollStep scrolls one step toward the edge the pointer is past,
// moves the selection's end to that edge and arms the next step. It
// stops when the drag ends, at the first or the last line, and after
// dragScrollMax steps.
func (m *Model) dragScrollStep() tea.Cmd {
	d := &m.ti.drag
	stop := func() tea.Cmd {
		d.autoDir = 0
		d.autoSeq++
		return nil
	}
	if !d.active || d.autoDir == 0 {
		return stop()
	}
	if d.autoTicks++; d.autoTicks > dragScrollMax {
		return stop()
	}
	if (d.autoDir < 0 && m.tr.AtTop()) || (d.autoDir > 0 && m.tr.Following()) {
		m.tr.Relayout()
		m.dragSelectTo(d.x, d.y)
		return stop()
	}
	m.tr.ScrollBy(d.autoDir * dragScrollRows)
	m.tr.Relayout() // the rows under the pointer are the scrolled ones
	m.dragSelectTo(d.x, d.y)
	seq := d.autoSeq
	return tea.Tick(dragScrollEvery, func(time.Time) tea.Msg { return dragScrollMsg{seq} })
}

func (m *Model) mouseUp(x, y int) tea.Cmd {
	d := &m.ti.drag
	if !d.active {
		return nil
	}
	d.active = false
	d.autoDir = 0
	d.autoSeq++
	if d.moved {
		if m.tr.HasSelection() && m.o.CopyOnSelect {
			return m.copySelection()
		}
		return nil
	}
	// A plain click.
	if _, _, ok := m.netRowAt(y); ok {
		return nil // beside the choices of the sandbox's question
	}
	if m.thumbClick(x, y) {
		return nil
	}
	if h := m.tr.HitTest(y); h.Kind == transcript.HitBlock && h.Collapsible {
		m.tr.Toggle(h.Key)
	}
	return nil
}

// composerClick places the caret at row/col of the composer (the click
// cell, or the end of a shorter row). Only when the draft fits its rows:
// a scrolled composer keeps the keyboard caret.
func (m *Model) composerClick(x, row int) {
	if m.comp.Disabled() != "" || m.comp.Empty() {
		return
	}
	n := len([]rune(m.comp.Value()))
	if n > 4000 || m.comp.Height(m.w, 1<<20) > m.ti.lay.compMax {
		return
	}
	best := -1
	for i := 0; i <= n; i++ {
		m.comp.SetCursor(i)
		_, cx, cy := m.comp.View(m.w, m.ti.lay.compMax)
		if cy > row {
			break
		}
		if cy == row && (cx <= x || best < 0) {
			best = i
		}
	}
	if best < 0 {
		best = n
	}
	m.comp.SetCursor(best)
}

// copySelection copies the transcript selection (ctrl+shift+c, `y` in
// transcript mode, release with copy-on-select). The clipboard tool runs
// in a command; OSC 52 is the fallback.
func (m *Model) copySelection() tea.Cmd {
	text := m.tr.SelectedText()
	if text == "" {
		m.toasts.Show("Nothing selected · drag to select", m.now, 2*time.Second)
		return nil
	}
	env := m.getenv
	return func() tea.Msg {
		method, err := term.Copy(env, text)
		return copiedMsg{text: text, method: method, err: err}
	}
}

// selectionModifier names the key that makes the terminal select text
// itself while the program tracks the mouse (Claude Code 2.1.337 _Rt).
func selectionModifier(env term.Env) string {
	get := func(k string) string {
		if env == nil {
			return ""
		}
		v, _ := env(k)
		return v
	}
	prog := get("TERM_PROGRAM")
	switch prog {
	case "Apple_Terminal":
		return "Fn"
	case "iTerm.app":
		return "Option"
	}
	mac := runtime.GOOS == "darwin"
	switch prog {
	case "vscode", "cursor", "windsurf":
		if mac {
			return "Option"
		}
		return "Shift"
	case "ghostty", "kitty", "WezTerm", "alacritty", "xterm", "gnome-terminal", "konsole", "mintty":
		return "Shift"
	}
	if get("LC_TERMINAL") == "iTerm2" {
		return "Option"
	}
	if mac || get("SSH_CONNECTION") != "" || get("TMUX") != "" || get("STY") != "" || get("ZELLIJ") != "" {
		return "Shift (Option in iTerm2, Fn in Terminal.app)"
	}
	return "Shift"
}

// copiedNotice is Claude Code 2.1.337's `selection-copied` notice (hRr):
// its words per copy path and how long it stays: 2 s after a native
// clipboard tool, 4 s after a tmux buffer or OSC 52, 6 s with the VS
// Code paste warning.
func copiedNotice(env term.Env, c copiedMsg) (string, time.Duration) {
	n := uniseg.GraphemeClusterCount(c.text)
	unit := "chars"
	if n == 1 {
		unit = "char"
	}
	what := fmt.Sprintf("%d %s", n, unit)
	var text string
	d := 4 * time.Second
	switch c.method {
	case term.CopyNativeTool:
		text, d = "copied "+what+" to clipboard", 2*time.Second
	case term.CopyTmux:
		text = "copied " + what + " to tmux buffer · paste with prefix + ]"
	default:
		if osc52Suppressed(env) {
			return "couldn't copy " + what + " · select with " + selectionModifier(env) + " held, then use your terminal's Copy", d
		}
		text = "sent " + what + " via OSC 52 · if paste fails, hold " + selectionModifier(env) + " while selecting for native copy"
	}
	if warn := osc52Mojibake(env, c.text); warn != "" {
		return "⚠ " + warn + " · " + text, 6 * time.Second
	}
	return text, d
}

func (m *Model) copied(c copiedMsg) tea.Cmd {
	// A clipboard that answers after the keyboard cursor was started again
	// does not take the row its keys are shown in: nothing would bring
	// them back.
	if !m.kcursorOn() {
		text, d := copiedNotice(m.o.Term.Env, c)
		m.toasts.Show(text, m.now, d)
	}
	if c.method == term.CopyOSC52 && !osc52Suppressed(m.o.Term.Env) {
		return tea.SetClipboard(c.text)
	}
	return nil
}
