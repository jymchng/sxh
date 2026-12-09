package anim

import (
	"strconv"
	"strings"
	"time"
)

// The spinner row's decorative motion (design §4.3), as pure functions of
// time: the shimmer sweep over the verb, the grey pulse on the thinking
// phrase, the thinking escalation ramp and the stall recolouring. The
// renderer (statusline) maps the Frame to theme tokens; this package only
// decides what is lit when.

const (
	// ShimmerWidth is the highlight's width in cells.
	ShimmerWidth = 3
	// ShimmerStep is the time per cell of the slow right-to-left sweep.
	ShimmerStep = 200 * time.Millisecond
	// ShimmerEvery is the time between sweep starts.
	ShimmerEvery = 6 * time.Second
	// shimmerFast is the time per cell of the opening left-to-right sweep
	// (about 2 cells per 100 ms).
	shimmerFast = 50 * time.Millisecond

	// PulseStep is one step of the thinking phrase's triangle wave.
	PulseStep = 250 * time.Millisecond

	// RampStart is when continuous reasoning starts the colour ramp; it
	// reaches its last step at RampFull and stays there.
	RampStart = 10800 * time.Millisecond
	RampFull  = 18600 * time.Millisecond
	// RampSteps is the number of ramp colours.
	RampSteps = 5

	// StallAfter is the silence after which a receiving turn starts to
	// recolour; StallFade is how long the fade to the stall colour takes.
	StallAfter = 3 * time.Second
	StallFade  = 2 * time.Second
	// StallWords is the silence after which the row says so in words.
	StallWords = 10 * time.Second
	stallStep  = 500 * time.Millisecond
)

// Spinner holds the inputs of the spinner row's animation. Times are on
// one clock (the caller converts server times).
type Spinner struct {
	Start time.Time // turn start: elapsed counter, glyph phase, opening sweep
	// ThinkingFrom is the start of continuous reasoning (zero when the
	// model is not reasoning).
	ThinkingFrom time.Time
	// LastActivity is the last stream activity (delta, progress, output);
	// zero disables stall detection.
	LastActivity time.Time
	// Stallable is false while the turn waits on a person (approval,
	// question): a stall is never shown then.
	Stallable bool
	Motion    Motion
	// Colorful allows colour animation (false under NO_COLOR and ANSI-16):
	// the glyph still moves.
	Colorful bool
	// VerbCells is the width of "<Verb>…".
	VerbCells int
}

// Frame is what the spinner row shows at one instant.
type Frame struct {
	Elapsed time.Duration
	// ShimmerLo/ShimmerHi is the highlighted cell range of the verb
	// (empty when Lo == Hi).
	ShimmerLo, ShimmerHi int
	// PulseHigh lights the thinking phrase in the pulse's high colour.
	PulseHigh bool
	// Ramp is the escalation step, 0 (none) to RampSteps.
	Ramp int
	// Stall is the fade towards the stall colour, 0 to 1.
	Stall float64
	// StalledFor is the silence so far (0 when not stalled).
	StalledFor time.Duration
	// Thinking is how long the model has been reasoning (0 when not).
	Thinking time.Duration
}

// At computes the frame at now.
func (s Spinner) At(now time.Time) Frame {
	f := Frame{Elapsed: max(now.Sub(s.Start), 0)}
	if !s.ThinkingFrom.IsZero() {
		f.Thinking = max(now.Sub(s.ThinkingFrom), 0)
	}
	if s.Stallable && !s.LastActivity.IsZero() {
		if quiet := now.Sub(s.LastActivity); quiet >= StallAfter {
			f.StalledFor = quiet
		}
	}
	if s.Motion != MotionFull || !s.Colorful {
		return f
	}
	f.Ramp = RampStep(f.Thinking)
	if f.StalledFor > 0 {
		f.Stall = StallLevel(f.StalledFor)
	}
	if f.Ramp > 0 {
		return f // shimmer and pulse stop once the ramp starts
	}
	f.ShimmerLo, f.ShimmerHi = ShimmerCells(s.VerbCells, f.Elapsed)
	if f.Thinking > 0 {
		f.PulseHigh = PulseOn(f.Thinking)
	}
	return f
}

// Deadline is the next instant the frame (or the elapsed counter) changes;
// zero when nothing changes on its own (motion off).
func (s Spinner) Deadline(now time.Time) time.Time {
	switch s.Motion {
	case MotionOff:
		return time.Time{}
	case MotionReduced:
		return NextBoundary(s.Start, now, time.Second)
	}
	ds := []time.Time{SpinnerDeadline(s.Start, now, MotionFull)}
	if !s.Colorful {
		return Earliest(ds...)
	}
	f := s.At(now)
	if !s.ThinkingFrom.IsZero() && f.Ramp < RampSteps {
		ds = append(ds, rampDeadline(s.ThinkingFrom, now))
	}
	if f.Ramp == 0 {
		ds = append(ds, shimmerDeadline(s.VerbCells, s.Start, now))
		if !s.ThinkingFrom.IsZero() {
			ds = append(ds, NextBoundary(s.ThinkingFrom, now, PulseStep))
		}
	}
	if s.Stallable && !s.LastActivity.IsZero() {
		switch quiet := now.Sub(s.LastActivity); {
		case quiet < StallAfter:
			ds = append(ds, s.LastActivity.Add(StallAfter))
		case quiet < StallAfter+StallFade:
			ds = append(ds, NextBoundary(s.LastActivity.Add(StallAfter), now, stallStep))
		}
	}
	return Earliest(ds...)
}

// ShimmerCells returns the lit cell range [lo, hi) of an n-cell verb at
// elapsed e: one fast left-to-right sweep at the start, then a slow
// right-to-left sweep every ShimmerEvery. Empty between sweeps.
func ShimmerCells(n int, e time.Duration) (lo, hi int) {
	if n <= 0 || e < 0 {
		return 0, 0
	}
	span := n + ShimmerWidth
	if open := time.Duration(span) * shimmerFast; e < open {
		head := int(e/shimmerFast) - ShimmerWidth + 1
		return clampRange(head, head+ShimmerWidth, n)
	}
	since := e % ShimmerEvery
	if e < ShimmerEvery {
		return 0, 0 // the first slow sweep starts at ShimmerEvery
	}
	if sweep := time.Duration(span) * ShimmerStep; since >= sweep {
		return 0, 0
	}
	head := n - int(since/ShimmerStep)
	return clampRange(head, head+ShimmerWidth, n)
}

func clampRange(lo, hi, n int) (int, int) {
	lo, hi = max(lo, 0), min(hi, n)
	if lo >= hi {
		return 0, 0
	}
	return lo, hi
}

// shimmerDeadline is the next instant the lit range can change.
func shimmerDeadline(n int, start, now time.Time) time.Time {
	e := now.Sub(start)
	span := n + ShimmerWidth
	if open := time.Duration(span) * shimmerFast; e < open {
		return NextBoundary(start, now, shimmerFast)
	}
	if e < ShimmerEvery {
		return start.Add(ShimmerEvery)
	}
	sweepStart := start.Add(e / ShimmerEvery * ShimmerEvery)
	if now.Sub(sweepStart) < time.Duration(span)*ShimmerStep {
		return NextBoundary(sweepStart, now, ShimmerStep)
	}
	return sweepStart.Add(ShimmerEvery)
}

// PulseOn reports whether the thinking phrase is at the high end of its
// triangle wave (246 → 250 → 246 over 2 s in 250 ms steps).
func PulseOn(thinking time.Duration) bool {
	if thinking < 0 {
		return false
	}
	level := []int{0, 1, 2, 3, 4, 3, 2, 1}[int(thinking/PulseStep)%8]
	return level >= 2
}

// RampStep is the escalation step for continuous reasoning d: 0 before
// RampStart, then 1…RampSteps, reaching RampSteps at RampFull.
func RampStep(d time.Duration) int {
	if d < RampStart {
		return 0
	}
	if d >= RampFull {
		return RampSteps
	}
	step := (RampFull - RampStart) / (RampSteps - 1)
	return 1 + int((d-RampStart)/step)
}

func rampDeadline(from, now time.Time) time.Time {
	d := now.Sub(from)
	if d < RampStart {
		return from.Add(RampStart)
	}
	step := (RampFull - RampStart) / (RampSteps - 1)
	return NextBoundary(from.Add(RampStart), now, step)
}

// StallLevel is the fade towards the stall colour after a silence of
// quiet: 0 before StallAfter, then in 500 ms steps up to 1.
func StallLevel(quiet time.Duration) float64 {
	if quiet < StallAfter {
		return 0
	}
	if quiet >= StallAfter+StallFade {
		return 1
	}
	steps := int((quiet - StallAfter) / stallStep)
	return float64(steps+1) / float64(StallFade/stallStep+1)
}

// ThinkingPhrase is the escalating wording for reasoning that has lasted
// d, as Claude Code 2.1.339 words it (its nF): thinking, still thinking
// (10 s), thinking more (20 s), thinking some more (30 s) and deep in
// thought (45 s).
func ThinkingPhrase(d time.Duration) string {
	switch {
	case d >= 45*time.Second:
		return "deep in thought"
	case d >= 30*time.Second:
		return "thinking some more"
	case d >= 20*time.Second:
		return "thinking more"
	case d >= 10*time.Second:
		return "still thinking"
	}
	return "thinking"
}

// RecoveryPhrase is the spinner's wording while a response that hit the
// output limit is being continued (Claude Code's rF): "picking the
// thought back up", with "(n of m)" from the second attempt.
func RecoveryPhrase(attempt, limit int) string {
	if attempt > 1 {
		return "picking the thought back up (" + strconv.Itoa(attempt) + " of " + strconv.Itoa(limit) + ")"
	}
	return "picking the thought back up"
}

// ResolveMotion applies the motion settings in precedence order: the
// --reduced-motion flag, then SXH_TUI_MOTION, then SXH_TUI_REDUCED_MOTION,
// then the sxhTui.motion setting. Unknown values are ignored.
func ResolveMotion(flagReduced bool, getenv func(string) string, config string) Motion {
	if flagReduced {
		return MotionReduced
	}
	if getenv != nil {
		if m, ok := ParseMotion(strings.ToLower(strings.TrimSpace(getenv("SXH_TUI_MOTION")))); ok && getenv("SXH_TUI_MOTION") != "" {
			return m
		}
		switch strings.ToLower(strings.TrimSpace(getenv("SXH_TUI_REDUCED_MOTION"))) {
		case "1", "true", "yes", "on":
			return MotionReduced
		}
	}
	if m, ok := ParseMotion(strings.ToLower(strings.TrimSpace(config))); ok {
		return m
	}
	return MotionFull
}
