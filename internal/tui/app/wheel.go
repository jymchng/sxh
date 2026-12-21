package app

import (
	"math"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// Mouse-wheel acceleration (wheelScrollAccelerationEnabled; unset, it is
// on, except in Terminal.app, Ghostty and Rex, where Claude Code 2.1.352
// turned it off: wheelAccelDefault), Claude Code 2.1.337's native
// "window" curve: wheel events less than
// 40 ms apart ramp the step from the base (scrollBase: the scroll speed
// of /scroll-speed, CLAUDE_CODE_SCROLL_SPEED, else 1 line, 3 in an
// xterm.js terminal or Windows Terminal, 2 in JetBrains') up to six
// lines (twice the base when that is more); a
// terminal that sends one event per notch in bursts (wheel mode) gets a
// decaying multiplier of up to 15 base steps. A reversal waits for a
// second event in the new direction (a stray flip scrolls nothing).
// Off, every event scrolls the base step.
//
// Two more curves, by terminal (wheelProfile, cmd_scroll_speed.go):
//   - a terminal that floods wheel events (Cursor, VS Code 1.92 to
//     1.104, an xterm.js XTVERSION reply) gets no ramp: an event after a
//     pause of more than 40 ms scrolls three base steps, the events of
//     the flood one base step each;
//   - an xterm.js terminal that does not flood, and Windows Terminal,
//     get the decay curve: the multiplier decays with a 150 ms half-life
//     and each event adds up to 7, capped at 36 (3 when the events are
//     80 ms or more apart); the fraction carries over to the next
//     event; events less than 5 ms apart scroll one line.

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
	// The flood curve.
	wheelFloodBoost = 3.0
	// The decay curve (Claude Code's Wso, jso, qso, $so, Vso).
	wheelDecayKick    = 7.0
	wheelDecaySlowGap = 80 * time.Millisecond
	wheelDecaySlowCap = 3.0
	wheelDecayCap     = 36.0
	wheelDecayReset   = 500 * time.Millisecond
)

type wheelAccel struct {
	time        time.Time
	mult        float64
	dir         int
	pendingFlip bool
	wheelMode   bool
	burst       int
	frac        float64 // the decay curve's carried fraction
}

// wheelAccelDefault is the acceleration with
// wheelScrollAccelerationEnabled unset: off in Terminal.app, Ghostty and
// Rex, whose own wheel handling already speeds up a fast scroll, on
// elsewhere (Claude Code 2.1.352, D352-56: "Changed fullscreen scroll
// acceleration to be off by default in Terminal.app, Ghostty and Rex;
// set `wheelScrollAccelerationEnabled` to `true` to turn it back on").
//
// The terminals are told as the rest of sxh tells them: Terminal.app by
// TERM_PROGRAM=Apple_Terminal; Ghostty by TERM_PROGRAM=ghostty,
// TERM=xterm-ghostty or GHOSTTY_RESOURCES_DIR. INFERRED, NOT CAPTURED:
// Rex's mark is not readable in the 2.1.353 bundle; TERM_PROGRAM "rex"
// in any case is taken for it.
func wheelAccelDefault() bool {
	prog := scrollGetenv("TERM_PROGRAM")
	switch {
	case prog == "Apple_Terminal",
		prog == "ghostty", scrollGetenv("TERM") == "xterm-ghostty", scrollGetenv("GHOSTTY_RESOURCES_DIR") != "",
		strings.EqualFold(prog, "rex"):
		return false
	}
	return true
}

// wheelStep is the number of lines one wheel event scrolls (0 = none).
func (m *Model) wheelStep(dir int) int {
	w := feature[wheelAccel](m, "wheel_accel")
	accel := m.prefs.Bool(prefs.WheelAcceleration, wheelAccelDefault())
	wheelBase := m.scrollBase()
	now := m.now
	if w.mult == 0 {
		w.mult = wheelBase
	}
	floor := func() int { return max(1, int(math.Floor(w.mult))) }
	prof := m.wheel()
	if prof.decay {
		gap, same := now.Sub(w.time), dir == w.dir
		w.time, w.dir = now, dir
		if same && gap < wheelBurst {
			return 1
		}
		if !accel {
			return max(1, int(math.Floor(wheelBase)))
		}
		if !same || gap > wheelDecayReset {
			w.mult, w.frac = math.Max(2, wheelBase), 0
		} else {
			decay := math.Pow(0.5, float64(gap.Milliseconds())/wheelHalfLife)
			limit := wheelDecayCap
			if gap >= wheelDecaySlowGap {
				limit = wheelDecaySlowCap
			}
			w.mult = math.Min(limit, 1+(w.mult-1)*decay+wheelDecayKick*decay)
		}
		total := w.mult + w.frac
		n := math.Floor(total)
		w.frac = total - n
		return int(n)
	}
	if prof.flood {
		gap := now.Sub(w.time)
		w.time, w.dir = now, dir
		w.mult = wheelBase
		if gap > wheelWindow {
			w.mult = wheelBase * wheelFloodBoost
		}
		return floor()
	}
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
