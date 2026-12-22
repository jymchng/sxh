package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// rowOf returns the screen row containing s (-1 when absent).
func rowOf(f *fixture, s string) int {
	for i, l := range strings.Split(f.screen(), "\n") {
		if strings.Contains(l, s) {
			return i
		}
	}
	return -1
}

func click(f *fixture, x, y int) {
	f.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	f.send(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func longToolTurn(f *fixture) {
	start := f.clock.Now()
	st := f.ev("turn.started", map[string]any{"turn_id": "turn-1"})
	st.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: "count", Status: state.TurnRunning, StartedAt: &start, CreatedAt: start}
	u := f.ev("message.created", map[string]any{"item_id": "u-1", "turn_id": "turn-1", "type": state.ItemUser})
	u.Item = item("u-1", "turn-1", state.ItemUser, 1, map[string]any{"text": "count to nine"})
	call := f.ev("message.created", map[string]any{"item_id": "c-1", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("c-1", "turn-1", state.ItemToolCall, 2, map[string]any{"call_id": "k1", "name": "Bash", "arguments": map[string]any{"command": "seq 1 9"}})
	res := f.ev("message.created", map[string]any{"item_id": "r-1", "turn_id": "turn-1", "type": state.ItemToolResult})
	res.Item = item("r-1", "turn-1", state.ItemToolResult, 3, map[string]any{"call_id": "k1", "output": map[string]any{"output": "1\n2\n3\n4\n5\n6\n7\n8\n9\n", "is_error": false}})
	a := f.ev("message.created", map[string]any{"item_id": "a-1", "turn_id": "turn-1", "type": state.ItemAssistant})
	a.Item = item("a-1", "turn-1", state.ItemAssistant, 4, map[string]any{"text": "Counted to nine without trouble."})
	end := start.Add(3 * time.Second)
	done := f.ev("turn.completed", map[string]any{"turn_id": "turn-1", "status": state.TurnCompleted})
	done.Turn = &state.Turn{ID: "turn-1", Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &end}
	f.emit(st, u, call, res, a, done)
}

func TestClickExpandsAndCollapses(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks = true, true
	longToolTurn(f)
	// The shell command folds into a group (REND-24); a click expands it.
	const group = "Ran 1 shell command"
	y := rowOf(f, group)
	if y < 0 {
		t.Fatalf("collapsed group expected:\n%s", f.screen())
	}
	click(f, 4, y)
	if scr := f.screen(); strings.Contains(scr, group) || !strings.Contains(scr, "Bash(seq 1 9)") || !strings.Contains(scr, "     9") {
		t.Fatalf("a click expands the group (claude-code/24):\n%s", scr)
	}
	click(f, 4, rowOf(f, "Bash(seq 1 9)"))
	if !strings.Contains(f.screen(), group) {
		t.Fatal("a second click collapses it")
	}
	// Clicks off: only the wheel works.
	f.m.o.Term.MouseClicks = false
	click(f, 4, rowOf(f, group))
	if !strings.Contains(f.screen(), group) {
		t.Fatal("SXH_TUI_DISABLE_MOUSE_CLICKS ignores clicks")
	}
}

func TestClickPillAndComposer(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks = true, true
	conversation(f, 6)
	f.screen()
	f.m.tr.ScrollBy(-20)
	y := rowOf(f, "Jump to bottom (ctrl+End)")
	if y < 0 {
		t.Fatalf("pill missing:\n%s", f.screen())
	}
	click(f, 70, y)
	if !f.m.tr.Following() {
		t.Fatal("a click on the pill jumps to the bottom")
	}
	f.typeText("hello world")
	y = rowOf(f, "❯\u00a0hello world")
	click(f, 8, y) // between "hello" and " world"? x=8 is after "❯ hello"
	if got := f.m.comp.Cursor(); got != 6 {
		t.Fatalf("a click places the composer cursor: %d", got)
	}
	click(f, 70, y)
	if got := f.m.comp.Cursor(); got != len("hello world") {
		t.Fatalf("a click past the end goes to the end: %d", got)
	}
}

func fakeClipboard(t *testing.T, ok bool) *[]string {
	t.Helper()
	var got []string
	oldCmd, oldLook := term.CopyCommand, term.LookPath
	term.CopyCommand = func(_ context.Context, argv []string, s string) error {
		if !ok {
			return errors.New("no display")
		}
		if !strings.Contains(strings.Join(argv, " "), "primary") { // the clipboard's copy only
			got = append(got, argv[0]+":"+s)
		}
		return nil
	}
	term.LookPath = func(string) (string, error) { return "/bin/true", nil }
	t.Cleanup(func() { term.CopyCommand, term.LookPath = oldCmd, oldLook })
	return &got
}

func TestDragSelectCopiesOnRelease(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks, f.m.o.CopyOnSelect = true, true, true
	f.m.o.Term.Env = term.MapEnv(map[string]string{"WAYLAND_DISPLAY": "wayland-0"})
	copied := fakeClipboard(t, true)
	longToolTurn(f)
	y := rowOf(f, "Counted to nine")
	f.send(tea.MouseClickMsg{X: 2, Y: y, Button: tea.MouseLeft})
	f.send(tea.MouseMotionMsg{X: 9, Y: y, Button: tea.MouseLeft})
	f.send(tea.MouseMotionMsg{X: 15, Y: y, Button: tea.MouseLeft})
	f.send(tea.MouseReleaseMsg{X: 15, Y: y, Button: tea.MouseLeft})
	if len(*copied) != 1 || (*copied)[0] != "wl-copy:Counted to ni" {
		t.Fatalf("copy on release through the native tool: %q", *copied)
	}
	if !strings.Contains(f.screen(), "copied 13 chars to clipboard") {
		t.Fatalf("toast:\n%s", f.screen())
	}
	// ctrl+shift+c copies the selection again.
	f.key("ctrl+shift+c")
	if len(*copied) != 2 {
		t.Fatalf("ctrl+shift+c: %q", *copied)
	}
	// Double click selects a word.
	f.clock.Advance(time.Second)
	click(f, 4, y)
	click(f, 4, y)
	if got := f.m.tr.SelectedText(); got != "Counted" {
		t.Fatalf("double click: %q", got)
	}
}

func TestCopyFallsBackToOSC52(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Term.Env = term.MapEnv(map[string]string{"SSH_TTY": "/dev/pts/1"}) // no native tool over SSH
	fakeClipboard(t, true)
	longToolTurn(f)
	f.screen()
	p, _ := f.m.tr.PointAt(2, rowOf(f, "Counted to nine"))
	f.m.tr.SelectWord(p)
	_, cmd := f.m.Update(keyMsg("ctrl+shift+c"))
	msg := findMsg(cmd, "copied")
	c, ok := msg.(copiedMsg)
	if !ok || c.method != term.CopyOSC52 || c.text != "Counted" {
		t.Fatalf("copied = %#v", msg)
	}
	next := f.m.copied(c)
	if next == nil || !strings.Contains(strings.ToLower(typeName(next())), "clipboard") {
		t.Fatal("OSC 52 goes through tea.SetClipboard")
	}
	if !strings.Contains(f.screen(), "sent 7 chars via OSC 52 · if paste fails, hold Shift") {
		t.Fatal("toast names the OSC 52 fallback")
	}
	f.m.tr.ClearSelection()
	f.key("ctrl+shift+c")
	if !strings.Contains(f.screen(), "Nothing selected") {
		t.Fatal("nothing selected")
	}
}

func TestDragInTranscriptMode(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks = true, true
	longToolTurn(f)
	f.key("ctrl+o")
	y := rowOf(f, "Counted to nine")
	f.send(tea.MouseClickMsg{X: 2, Y: y, Button: tea.MouseLeft})
	f.send(tea.MouseMotionMsg{X: 9, Y: y, Button: tea.MouseLeft})
	f.send(tea.MouseReleaseMsg{X: 9, Y: y, Button: tea.MouseLeft})
	if got := f.m.tr.SelectedText(); got != "Counted" {
		t.Fatalf("selection in transcript mode: %q", got)
	}
}

// D347-41 (Claude Code 2.1.347): with the "/" menu open over the last
// transcript rows, a drag into the menu selects up to the last row still
// shown: the copy holds no line from behind the menu.
func TestDragIntoSlashMenuCopiesNothingBehindIt(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks, f.m.o.CopyOnSelect = true, true, true
	f.m.o.Term.Env = term.MapEnv(map[string]string{"WAYLAND_DISPLAY": "wayland-0"})
	copied := fakeClipboard(t, true)
	longToolTurn(f)
	var lines []string
	for i := 1; i <= 30; i++ {
		lines = append(lines, fmt.Sprintf("reply row %02d", i))
	}
	a := f.ev("message.created", map[string]any{"item_id": "a-2", "turn_id": "turn-1", "type": state.ItemAssistant})
	a.Item = item("a-2", "turn-1", state.ItemAssistant, 5, map[string]any{"text": strings.Join(lines, "\n\n")})
	f.emit(a)
	before := strings.Split(f.screen(), "\n")
	f.typeText("/")
	after := strings.Split(f.screen(), "\n")
	top, covered, hidden := -1, -1, ""
	for y := range after {
		if y >= len(before) {
			break
		}
		if top < 0 && strings.Contains(before[y], "reply row") && before[y] == after[y] {
			top = y
		}
		if strings.Contains(before[y], "reply row") && !strings.Contains(after[y], "reply row") {
			covered, hidden = y, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(before[y]), "●"))
		}
	}
	if top < 0 || covered < 0 {
		t.Fatalf("no reply row behind the menu:\n%s", f.screen())
	}
	f.send(tea.MouseClickMsg{X: 0, Y: top, Button: tea.MouseLeft})
	f.send(tea.MouseMotionMsg{X: 40, Y: covered, Button: tea.MouseLeft})
	f.send(tea.MouseReleaseMsg{X: 40, Y: covered, Button: tea.MouseLeft})
	if len(*copied) != 1 || strings.Contains((*copied)[0], hidden) {
		t.Fatalf("copied %q, the hidden row %q", *copied, hidden)
	}
}

// D347-41 (Claude Code 2.1.347): a drag that ends on the row under the
// "Jump to bottom" label copies that row's words, not the label.
func TestDragUnderJumpPillCopiesTheRow(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks, f.m.o.CopyOnSelect = true, true, true
	f.m.o.Term.Env = term.MapEnv(map[string]string{"WAYLAND_DISPLAY": "wayland-0"})
	copied := fakeClipboard(t, true)
	longToolTurn(f)
	var lines []string
	for i := 1; i <= 60; i++ {
		lines = append(lines, fmt.Sprintf("reply row %02d", i))
	}
	a := f.ev("message.created", map[string]any{"item_id": "a-2", "turn_id": "turn-1", "type": state.ItemAssistant})
	a.Item = item("a-2", "turn-1", state.ItemAssistant, 5, map[string]any{"text": strings.Join(lines, "\n")})
	f.emit(a)
	f.screen()
	f.m.tr.ScrollBy(-20)
	y := rowOf(f, "Jump to bottom (ctrl+End)")
	if y < 1 || !strings.Contains(strings.Split(f.screen(), "\n")[y-1], "reply row") {
		t.Fatalf("pill missing or not over the reply:\n%s", f.screen())
	}
	f.send(tea.MouseClickMsg{X: 0, Y: y - 1, Button: tea.MouseLeft})
	f.send(tea.MouseMotionMsg{X: 79, Y: y, Button: tea.MouseLeft})
	f.send(tea.MouseReleaseMsg{X: 79, Y: y, Button: tea.MouseLeft})
	if len(*copied) != 1 || strings.Count((*copied)[0], "reply row") != 2 || strings.Contains((*copied)[0], "Jump") {
		t.Fatalf("copied %q:\n%s", *copied, f.screen())
	}
}
