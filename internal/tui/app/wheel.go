package app

import (
	"math"
	"time"

	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// Mouse-wheel acceleration (wheelScrollAccelerationEnabled, default on),
// Claude Code 2.1.337's native "window" curve: wheel events less than
// 40 ms apart ramp the step from the base (scrollBase: the scroll speed
// of /scroll-speed, CLAUDE_CODE_SCROLL_SPEED, else 1 line, 3 in an
// xterm.js terminal or Windows Terminal, 2 in JetBrains') up to six
// lines (twice the base when that is more); a
// terminal that sends one event per notch in bursts (wheel mode) gets a
// decaying multiplier of up to 15 base steps. A reversal waits for a
// second event in the new direction (a stray flip scrolls nothing).
// Off, every event scrolls the base step.

const (
	wheelWindow    = 40 * time.Millisecond
	wheelRamp      = 0.3
	wheelRampCap   = 6.0
	wheelFlipGap   = 200 * time.Millisecond
	wheelIdle      = 1500 * time.Millisecond
	wheelHalfLife  = 150.0 // ms
	wheelBurst     = 5 * time.Millisecond
	wheelModeBoost = 15.0
	wheelModeStep  = 3.0
)

type wheelAccel struct {
	time        time.Time
	mult        float64
	dir         int
	pendingFlip bool
	wheelMode   bool
	burst       int
}

// wheelStep is the number of lines one wheel event scrolls (0 = none).
func (m *Model) wheelStep(dir int) int {
	w := feature[wheelAccel](m, "wheel_accel")
	accel := m.prefs.Bool(prefs.WheelAcceleration, true)
	wheelBase := m.scrollBase()
	now := m.now
	if w.mult == 0 {
		w.mult = wheelBase
	}
	floor := func() int { return max(1, int(math.Floor(w.mult))) }
	if now.Sub(w.time) > wheelIdle {
		w.wheelMode, w.burst, w.mult, w.dir = false, 0, wheelBase, 0
	}
	if w.pendingFlip {
		w.pendingFlip = false
		if dir != w.dir || now.Sub(w.time) > wheelFlipGap {
			w.dir, w.time, w.mult = dir, now, wheelBase
			return floor()
		}
		w.wheelMode = true
	}
	gap := now.Sub(w.time)
	if dir != w.dir && w.dir != 0 {
		w.pendingFlip, w.time = true, now
		return 0
	}
	w.dir, w.time = dir, now
	if w.wheelMode {
		if gap < wheelBurst {
			if w.burst++; w.burst >= 5 {
				w.wheelMode, w.burst, w.mult = false, 0, wheelBase
			} else {
				return 1
			}
		} else {
			w.burst = 0
		}
	}
	if w.wheelMode && accel {
		decay := math.Pow(0.5, float64(gap.Milliseconds())/wheelHalfLife)
		limit := math.Max(wheelModeBoost*math.Min(wheelBase, 1), wheelBase*2)
		next := 1 + (w.mult-1)*decay + wheelModeBoost*decay
		w.mult = math.Min(limit, math.Min(next, w.mult+wheelModeStep))
		return floor()
	}
	if gap > wheelWindow || !accel {
		w.mult = wheelBase
	} else {
		limit := math.Max(wheelRampCap*math.Min(wheelBase, 1), wheelBase*2)
		w.mult = math.Min(limit, w.mult+wheelRamp)
	}
	return floor()
}
