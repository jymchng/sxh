package app

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// D345-02 (Claude Code 2.1.345): click where the selection starts,
// Shift-click where it ends.
func TestShiftClickExtendsSelection(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks, f.m.o.CopyOnSelect = true, true, true
	f.m.o.Term.Env = term.MapEnv(map[string]string{"WAYLAND_DISPLAY": "wayland-0"})
	copied := fakeClipboard(t, true)
	longToolTurn(f)
	y := rowOf(f, "Counted to nine")
	shift := func(x, y int) {
		f.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft, Mod: tea.ModShift})
		f.send(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft, Mod: tea.ModShift})
	}
	// A Shift-click with nothing to extend is a plain click.
	shift(2, y)
	if f.m.tr.HasSelection() {
		t.Fatalf("first Shift-click selected %q", f.m.tr.SelectedText())
	}
	// Click the start, Shift-click the end: the clicked cell is included.
	f.clock.Advance(time.Second) // not a double click
	click(f, 2, y)
	shift(8, y)
	if got := f.m.tr.SelectedText(); got != "Counted" {
		t.Fatalf("click then Shift-click: %q", got)
	}
	if len(*copied) != 1 || (*copied)[0] != "wl-copy:Counted" {
		t.Fatalf("copy on release: %q", *copied)
	}
	// Another Shift-click moves the end and keeps the start.
	shift(11, y)
	if got := f.m.tr.SelectedText(); got != "Counted to" {
		t.Fatalf("second Shift-click: %q", got)
	}
	// Before the start: from the clicked cell to the start.
	f.clock.Advance(time.Second)
	click(f, 10, y)
	shift(2, y)
	if got := f.m.tr.SelectedText(); got != "Counted" { // cells 2..9; the trailing blank is trimmed
		t.Fatalf("Shift-click before the start: %q", got)
	}
	// It extends a double-click's word, across rows too.
	f.m.tr.ClearSelection()
	p, _ := f.m.tr.PointAt(4, y)
	f.m.tr.SelectWord(p)
	shift(11, y)
	if got := f.m.tr.SelectedText(); got != "Counted to" {
		t.Fatalf("word then Shift-click: %q", got)
	}
	// A drag after the Shift-click keeps extending from the same start.
	f.send(tea.MouseClickMsg{X: 11, Y: y, Button: tea.MouseLeft, Mod: tea.ModShift})
	f.send(tea.MouseMotionMsg{X: 16, Y: y, Button: tea.MouseLeft, Mod: tea.ModShift})
	f.send(tea.MouseReleaseMsg{X: 16, Y: y, Button: tea.MouseLeft})
	if got := f.m.tr.SelectedText(); got != "Counted to nine" {
		t.Fatalf("Shift-drag: %q", got)
	}
	// From a row above: several rows.
	top := rowOf(f, "count to nine")
	f.clock.Advance(time.Second)
	click(f, 2, top)
	shift(8, y)
	if got := f.m.tr.SelectedText(); !strings.HasPrefix(got, "count to nine") || !strings.HasSuffix(got, "Counted") || !strings.Contains(got, "\n") {
		t.Fatalf("Shift-click across rows: %q", got)
	}
}

// 14:278: the selection-copied notice in Claude Code's words and times
// (2 s native, 4 s tmux buffer and OSC 52, 6 s with the VS Code warning).
func TestCopiedNoticeTextAndTime(t *testing.T) {
	env := func(kv map[string]string) term.Env { return term.MapEnv(kv) }
	for _, c := range []struct {
		name   string
		env    map[string]string
		text   string
		method term.CopyMethod
		want   string
		d      time.Duration
	}{
		{"native", nil, "hello", term.CopyNativeTool, "copied 5 chars to clipboard", 2 * time.Second},
		{"one char", nil, "h", term.CopyNativeTool, "copied 1 char to clipboard", 2 * time.Second},
		{"tmux", nil, "hello", term.CopyTmux, "copied 5 chars to tmux buffer · paste with prefix + ]", 4 * time.Second},
		{"osc52 iterm", map[string]string{"TERM_PROGRAM": "iTerm.app"}, "hello", term.CopyOSC52,
			"sent 5 chars via OSC 52 · if paste fails, hold Option while selecting for native copy", 4 * time.Second},
		{"osc52 terminal.app", map[string]string{"TERM_PROGRAM": "Apple_Terminal"}, "hello", term.CopyOSC52,
			"sent 5 chars via OSC 52 · if paste fails, hold Fn while selecting for native copy", 4 * time.Second},
		{"osc52 over ssh", map[string]string{"SSH_CONNECTION": "1 2 3 4"}, "hello", term.CopyOSC52,
			"sent 5 chars via OSC 52 · if paste fails, hold Shift (Option in iTerm2, Fn in Terminal.app) while selecting for native copy", 4 * time.Second},
		{"old vte", map[string]string{"VTE_VERSION": "5202", "TERM_PROGRAM": "gnome-terminal"}, "hello", term.CopyOSC52,
			"couldn't copy 5 chars · select with Shift held, then use your terminal's Copy", 4 * time.Second},
		{"vscode warning", map[string]string{"TERM_PROGRAM": "vscode", "TERM_PROGRAM_VERSION": "1.123.0"}, "héllo", term.CopyOSC52,
			"⚠ VS Code 1.123/1.124 will mojibake this paste — update to ≥1.125 · sent 5 chars via OSC 52", 6 * time.Second},
	} {
		got, d := copiedNotice(env(c.env), copiedMsg{text: c.text, method: c.method})
		if !strings.HasPrefix(got, c.want) || d != c.d {
			t.Errorf("%s: %q for %v, want %q for %v", c.name, got, d, c.want, c.d)
		}
	}
}

// manyLines adds a finished turn whose reply is n numbered list rows.
func manyLines(f *fixture, n int) {
	start := f.clock.Now()
	st := f.ev("turn.started", map[string]any{"turn_id": "turn-1"})
	st.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: "rows", Status: state.TurnRunning, StartedAt: &start, CreatedAt: start}
	u := f.ev("message.created", map[string]any{"item_id": "u-1", "turn_id": "turn-1", "type": state.ItemUser})
	u.Item = item("u-1", "turn-1", state.ItemUser, 1, map[string]any{"text": "rows"})
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "- row %03d\n", i)
	}
	a := f.ev("message.created", map[string]any{"item_id": "a-1", "turn_id": "turn-1", "type": state.ItemAssistant})
	a.Item = item("a-1", "turn-1", state.ItemAssistant, 2, map[string]any{"text": b.String()})
	end := start.Add(time.Second)
	done := f.ev("turn.completed", map[string]any{"turn_id": "turn-1", "status": state.TurnCompleted})
	done.Turn = &state.Turn{ID: "turn-1", Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &end}
	f.emit(st, u, a, done)
}

var rowNum = regexp.MustCompile(`row (\d{3})`)

// rowsIn returns the row numbers of copied text and whether they are
// consecutive (no row missing, none repeated).
func rowsIn(text string) (nums []int, ok bool) {
	for _, m := range rowNum.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.Atoi(m[1])
		nums = append(nums, n)
	}
	for i := 1; i < len(nums); i++ {
		if nums[i] != nums[i-1]+1 {
			return nums, false
		}
	}
	return nums, len(nums) > 0
}

// D346-30: copied text misses and repeats no line when the selection is
// dragged past the edge (the view keeps scrolling while the pointer
// rests there, 2 rows every 50 ms as Claude Code), when the wheel
// scrolls during the drag, and when the window shrinks.
func TestDragPastEdgeScrollsAndCopiesEveryLine(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks, f.m.o.CopyOnSelect = true, true, true
	f.m.o.Term.Env = term.MapEnv(map[string]string{"WAYLAND_DISPLAY": "wayland-0"})
	copied := fakeClipboard(t, true)
	manyLines(f, 120)
	f.screen()
	f.m.tr.Top()
	f.screen()
	h := f.m.ti.lay.transH
	y := rowOf(f, "row 003")
	f.send(tea.MouseClickMsg{X: 4, Y: y, Button: tea.MouseLeft})
	// Into the rows below the transcript: one step at once, then the timer.
	_, cmd := f.m.Update(tea.MouseMotionMsg{X: 30, Y: h + 1, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatal("dragging past the bottom edge arms no scroll timer")
	}
	seq := f.m.ti.drag.autoSeq
	for i := 0; i < 20; i++ { // the pointer rests: only the timer fires
		if _, c := f.m.Update(dragScrollMsg{seq}); c == nil {
			t.Fatalf("the timer stopped after %d steps", i)
		}
		f.screen()
	}
	if strings.Contains(f.screen(), "row 003") || f.m.tr.Following() {
		t.Fatalf("21 steps of 2 rows: the view is not %d rows down:\n%s", 42, f.screen())
	}
	// A stale timer does nothing; the wheel scrolls during the drag.
	if _, c := f.m.Update(dragScrollMsg{seq - 1}); c != nil {
		t.Fatal("an older timer scrolled")
	}
	f.send(tea.MouseWheelMsg{X: 30, Y: 5, Button: tea.MouseWheelDown})
	f.screen()
	// Back inside: the timer stops; then the window shrinks mid-drag.
	f.send(tea.MouseMotionMsg{X: 30, Y: h - 2, Button: tea.MouseLeft})
	if f.m.ti.drag.autoDir != 0 {
		t.Fatal("the timer runs with the pointer inside")
	}
	if _, c := f.m.Update(dragScrollMsg{seq}); c != nil {
		t.Fatal("the stopped timer scrolled")
	}
	f.send(tea.WindowSizeMsg{Width: 60, Height: 16})
	f.screen()
	h = f.m.ti.lay.transH
	f.send(tea.MouseMotionMsg{X: 30, Y: h - 1, Button: tea.MouseLeft})
	last := rowNum.FindAllStringSubmatch(f.screen(), -1)
	f.send(tea.MouseReleaseMsg{X: 30, Y: h - 1, Button: tea.MouseLeft})
	if len(*copied) != 1 {
		t.Fatalf("copied %d times", len(*copied))
	}
	nums, ok := rowsIn((*copied)[0])
	if !ok || nums[0] != 3 {
		t.Fatalf("copied rows %v: a row is missing or repeated", nums)
	}
	want, _ := strconv.Atoi(last[len(last)-1][1])
	if nums[len(nums)-1] != want || len(nums) < 40 {
		t.Fatalf("copied rows %d..%d (%d), the last row under the pointer is %d", nums[0], nums[len(nums)-1], len(nums), want)
	}

	// To the last line: the timer stops by itself there.
	f.clock.Advance(time.Second)
	f.m.tr.ClearSelection()
	want-- // the row above the last one, which lies under the pill
	y = rowOf(f, fmt.Sprintf("row %03d", want))
	f.send(tea.MouseClickMsg{X: 4, Y: y, Button: tea.MouseLeft})
	_, cmd = f.m.Update(tea.MouseMotionMsg{X: 30, Y: h + 1, Button: tea.MouseLeft})
	seq = f.m.ti.drag.autoSeq
	steps := 0
	for ; cmd != nil && steps < 300; steps++ {
		_, cmd = f.m.Update(dragScrollMsg{seq})
	}
	if !f.m.tr.Following() || steps >= dragScrollMax {
		t.Fatalf("the timer did not stop at the last line (%d steps)", steps)
	}
	f.send(tea.MouseReleaseMsg{X: 30, Y: h + 1, Button: tea.MouseLeft})
	nums, ok = rowsIn((*copied)[len(*copied)-1])
	if !ok || nums[0] != want || nums[len(nums)-1] != 120 {
		t.Fatalf("to the end: rows %v", nums)
	}
}
