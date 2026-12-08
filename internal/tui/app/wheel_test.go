package app

import (
	"testing"
	"time"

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
