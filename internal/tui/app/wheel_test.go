package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// scrollEnv makes the wheel read env instead of the environment.
func scrollEnv(t *testing.T, env map[string]string) {
	t.Helper()
	og, ol := scrollGetenv, scrollLookup
	scrollGetenv = func(k string) string { return env[k] }
	scrollLookup = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	t.Cleanup(func() { scrollGetenv, scrollLookup = og, ol })
}

// CONF-176: wheelScrollAccelerationEnabled: fast wheel events ramp the
// step from the base up to 6 lines; a single reversal scrolls nothing;
// off, every event scrolls the base. The base is Claude Code's: the
// scroll speed (CLAUDE_CODE_SCROLL_SPEED), else 1 line in a native
// terminal.
func TestWheelAcceleration(t *testing.T) {
	scrollEnv(t, map[string]string{"CLAUDE_CODE_SCROLL_SPEED": "3"})
	f := newFixture(t, daemonlink.RoleApprover)
	var steps []int
	for range 15 {
		f.clock.Advance(10 * time.Millisecond)
		f.m.now = f.clock.Now()
		steps = append(steps, f.m.wheelStep(1))
	}
	if steps[0] != 3 || steps[len(steps)-1] != 6 {
		t.Fatalf("ramp %v", steps)
	}
	f.clock.Advance(10 * time.Millisecond)
	f.m.now = f.clock.Now()
	if n := f.m.wheelStep(-1); n != 0 {
		t.Fatalf("a stray reversal scrolled %d", n)
	}
	f.clock.Advance(2 * time.Second)
	f.m.now = f.clock.Now()
	f.m.prefs = f.m.prefs.With(prefs.WheelAcceleration, false)
	for range 10 {
		f.clock.Advance(10 * time.Millisecond)
		f.m.now = f.clock.Now()
		if n := f.m.wheelStep(1); n != 3 {
			t.Fatalf("acceleration off: %d", n)
		}
	}
}

func TestWheelAutoBase(t *testing.T) {
	scrollEnv(t, map[string]string{})
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.prefs = f.m.prefs.With(prefs.WheelAcceleration, false)
	if n := f.m.wheelStep(1); n != 1 {
		t.Fatalf("native auto base scrolled %d, want 1", n)
	}
	scrollEnv(t, map[string]string{"TERM_PROGRAM": "vscode"})
	f.clock.Advance(2 * time.Second)
	f.m.now = f.clock.Now()
	if n := f.m.wheelStep(1); n != 3 {
		t.Fatalf("xterm.js auto base scrolled %d, want 3", n)
	}
}

// The plain mouse wheel scrolls the conversation: up leaves the bottom
// (older rows come into view, the view stops following), down comes
// back to it. (The wheel was tested only for its step size and during
// a drag.)
func TestWheelScrollsConversation(t *testing.T) {
	scrollEnv(t, map[string]string{"CLAUDE_CODE_SCROLL_SPEED": "3"})
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Term.Mouse = true
	f.m.prefs = f.m.prefs.With(prefs.WheelAcceleration, false)
	manyLines(f, 120)
	if scr := f.screen(); !f.m.tr.Following() || !strings.Contains(scr, "row 120") {
		t.Fatalf("the view does not start at the bottom:\n%s", scr)
	}
	for range 4 {
		f.clock.Advance(time.Second)
		f.m.now = f.clock.Now()
		f.send(tea.MouseWheelMsg{X: 10, Y: 3, Button: tea.MouseWheelUp})
	}
	up := f.screen()
	if f.m.tr.Following() || strings.Contains(up, "row 120") {
		t.Fatalf("four wheel steps up left the view at the bottom:\n%s", up)
	}
	if nums, ok := rowsIn(up); !ok || len(nums) == 0 {
		t.Fatalf("the rows shown after scrolling are not a run: %v\n%s", nums, up)
	}
	for range 8 {
		f.clock.Advance(time.Second)
		f.m.now = f.clock.Now()
		f.send(tea.MouseWheelMsg{X: 10, Y: 3, Button: tea.MouseWheelDown})
	}
	if down := f.screen(); !strings.Contains(down, "row 120") {
		t.Fatalf("the wheel down did not come back to the last row:\n%s", down)
	}
}
