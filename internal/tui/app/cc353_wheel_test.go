package app

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// Claude Code 2.1.352 (D352-56): with wheelScrollAccelerationEnabled
// unset the wheel does not accelerate in Terminal.app, Ghostty and Rex;
// true turns it on there, false turns it off anywhere.
func TestWheelAccelerationDefaultByTerminal(t *testing.T) {
	ramps := func(t *testing.T, env map[string]string, set *bool) bool {
		t.Helper()
		scrollEnv(t, env)
		f := newFixture(t, daemonlink.RoleApprover)
		if set != nil {
			f.m.prefs = f.m.prefs.With(prefs.WheelAcceleration, *set)
		}
		last := 0
		for i := 0; i < 30; i++ {
			f.clock.Advance(10 * time.Millisecond)
			f.m.now = f.clock.Now()
			last = f.m.wheelStep(1)
		}
		return last > 1
	}
	on, off := true, false
	for _, c := range []struct {
		name string
		env  map[string]string
		set  *bool
		want bool
	}{
		{"other terminal", map[string]string{"TERM_PROGRAM": "iTerm.app"}, nil, true},
		{"no terminal named", map[string]string{}, nil, true},
		{"Terminal.app", map[string]string{"TERM_PROGRAM": "Apple_Terminal"}, nil, false},
		{"Ghostty by TERM_PROGRAM", map[string]string{"TERM_PROGRAM": "ghostty"}, nil, false},
		{"Ghostty by TERM", map[string]string{"TERM": "xterm-ghostty"}, nil, false},
		{"Ghostty by its resources folder", map[string]string{"GHOSTTY_RESOURCES_DIR": "/x"}, nil, false},
		{"Rex", map[string]string{"TERM_PROGRAM": "Rex"}, nil, false},
		{"Terminal.app, set true", map[string]string{"TERM_PROGRAM": "Apple_Terminal"}, &on, true},
		{"Ghostty, set true", map[string]string{"TERM_PROGRAM": "ghostty"}, &on, true},
		{"other terminal, set false", map[string]string{"TERM_PROGRAM": "iTerm.app"}, &off, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := ramps(t, c.env, c.set); got != c.want {
				t.Fatalf("accelerates: %v, want %v", got, c.want)
			}
		})
	}
}
