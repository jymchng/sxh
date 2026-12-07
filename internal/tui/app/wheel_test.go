package app

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// CONF-176: wheelScrollAccelerationEnabled: fast wheel events ramp the
// step from 3 lines up to 6; a single reversal scrolls nothing; off,
// every event scrolls 3 lines.
func TestWheelAcceleration(t *testing.T) {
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
