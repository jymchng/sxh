package anim

import (
	"testing"
	"time"
)

var s0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

// TestShimmerSweeps: Claude Code 2.1.358's sweep (live, sampled every
// 40 ms): three cells, one cell to the left every 200 ms, a cycle 20
// cells longer than the verb.
func TestShimmerSweeps(t *testing.T) {
	const n = 10 // "Whittling…"
	cases := []struct {
		e      time.Duration
		lo, hi int
	}{
		{0, 0, 0},
		{ms(1900), 0, 0},
		{ms(2000), 9, 10},  // enters at the right edge
		{ms(2200), 8, 10},  // one cell per 200 ms
		{ms(2400), 7, 10},  // three cells wide
		{ms(3000), 4, 7},   // moving left
		{ms(4200), 0, 1},   // leaving on the left
		{ms(4400), 0, 0},   // off the verb
		{ms(6000), 0, 0},   // the cycle is (10+20) cells: 6 s
		{ms(8000), 9, 10},  // the next sweep
		{ms(14200), 8, 10}, // and the one after
	}
	for _, c := range cases {
		lo, hi := ShimmerCells(n, c.e)
		if lo != c.lo || hi != c.hi {
			t.Errorf("e=%v: [%d,%d), want [%d,%d)", c.e, lo, hi, c.lo, c.hi)
		}
		if hi-lo > ShimmerWidth {
			t.Errorf("e=%v: highlight %d cells wide", c.e, hi-lo)
		}
	}
	if lo, hi := ShimmerCells(0, time.Second); lo != hi {
		t.Error("empty verb lit")
	}
	// The measured periods: 4.8 s for 4 cells, 6.6 s for 13, 10.2 s for 31.
	for n, period := range map[int]time.Duration{4: ms(4800), 13: ms(6600), 31: ms(10200)} {
		first := -1
		var starts []time.Duration
		for e := time.Duration(0); e < 25*time.Second; e += ShimmerStep {
			if lo, hi := ShimmerCells(n, e); hi == n && hi-lo == 1 {
				starts = append(starts, e)
				if first < 0 {
					first = len(starts)
				}
			}
		}
		if len(starts) < 2 || starts[1]-starts[0] != period {
			t.Errorf("verb of %d cells: sweeps start at %v, want every %v", n, starts, period)
		}
	}
}

// TestShimmerDeadlineSkipsTheGap: no frame is armed for the steps where
// the highlight is off the verb, and none of its moves is missed.
func TestShimmerDeadlineSkipsTheGap(t *testing.T) {
	const n = 10
	if d := shimmerDeadline(n, s0, s0.Add(ms(4450))); !d.Equal(s0.Add(8 * time.Second)) {
		t.Fatalf("deadline in the gap = %v, want the next sweep at 8s", d.Sub(s0))
	}
	if d := shimmerDeadline(n, s0, s0.Add(ms(4250))); !d.Equal(s0.Add(ms(4400))) {
		t.Fatalf("deadline while leaving = %v, want 4.4s (the highlight goes out)", d.Sub(s0))
	}
	// Walking the deadlines sees every change of the lit range.
	type rng struct{ lo, hi int }
	var seen []rng
	for cur := s0; cur.Sub(s0) < 13*time.Second; cur = shimmerDeadline(n, s0, cur) {
		lo, hi := ShimmerCells(n, cur.Sub(s0))
		if len(seen) == 0 || seen[len(seen)-1] != (rng{lo, hi}) {
			seen = append(seen, rng{lo, hi})
		}
	}
	var all []rng
	for e := time.Duration(0); e < 13*time.Second; e += ms(50) {
		lo, hi := ShimmerCells(n, e)
		if len(all) == 0 || all[len(all)-1] != (rng{lo, hi}) {
			all = append(all, rng{lo, hi})
		}
	}
	if len(seen) != len(all) {
		t.Fatalf("deadlines saw %d ranges of %d", len(seen), len(all))
	}
}

// TestFlashLevel: while a tool runs the verb swells every 2 s, in
// eighths (Claude Code 2.1.358, live).
func TestFlashLevel(t *testing.T) {
	for e, want := range map[time.Duration]float64{0: 0.5, ms(500): 1, ms(1000): 0.5, ms(1500): 0, ms(2500): 1, ms(100): 0.625, ms(1400): 0} {
		if got := FlashLevel(e); got != want {
			t.Errorf("FlashLevel(%v) = %v, want %v", e, got, want)
		}
	}
	sp := Spinner{Start: s0, Motion: MotionFull, Colorful: true, VerbCells: 10, Stallable: true, LastActivity: s0, ToolRunning: true}
	f := sp.At(s0.Add(ms(2500)))
	if f.Flash != 1 || f.ShimmerHi != 0 {
		t.Fatalf("tool frame %+v: want the swell and no sweep", f)
	}
	// A running tool is no stall, however long it is silent.
	if f := sp.At(s0.Add(40 * time.Second)); f.Stall != 0 || f.StalledFor != 0 {
		t.Fatalf("stall while a tool runs: %+v", f)
	}
	if d := sp.Deadline(s0.Add(ms(2510))); d.Sub(s0) > ms(2550) {
		t.Fatalf("tool deadline %v: the swell needs a frame every 50 ms", d.Sub(s0))
	}
	sp.Motion = MotionReduced
	if f := sp.At(s0.Add(ms(2500))); f.Flash != 0 {
		t.Fatalf("reduced motion swells: %+v", f)
	}
}

func TestPulseAndRamp(t *testing.T) {
	var lit []bool
	for i := 0; i < 8; i++ {
		lit = append(lit, PulseOn(time.Duration(i)*PulseStep))
	}
	want := []bool{false, false, true, true, true, true, true, false}
	for i := range want {
		if lit[i] != want[i] {
			t.Fatalf("pulse steps = %v, want %v", lit, want)
		}
	}
	steps := map[time.Duration]int{
		0: 0, 10 * time.Second: 0, ms(10799): 0, ms(10800): 1, ms(12750): 2,
		ms(14700): 3, ms(16650): 4, ms(18599): 4, ms(18600): 5, time.Minute: 5,
	}
	for d, want := range steps {
		if got := RampStep(d); got != want {
			t.Errorf("RampStep(%v) = %d, want %d", d, got, want)
		}
	}
}

// TestStallLevel: Claude Code 2.1.358 (live, 24-bit colour): the verb
// keeps its colour for 11.25 s of silence, then moves an eighth towards
// the stall colour every 1.25 s and has it at 20 s.
func TestStallLevel(t *testing.T) {
	for q, want := range map[time.Duration]float64{
		ms(9999): 0, 10 * time.Second: 0, ms(11249): 0, ms(11250): 0.125, ms(12500): 0.25,
		15 * time.Second: 0.5, ms(18750): 0.875, ms(19999): 0.875, 20 * time.Second: 1, time.Minute: 1,
	} {
		if got := StallLevel(q); got != want {
			t.Errorf("StallLevel(%v) = %v, want %v", q, got, want)
		}
	}
}

func TestThinkingPhrase(t *testing.T) {
	cases := map[time.Duration]string{
		0: "thinking", 9 * time.Second: "thinking", 10 * time.Second: "still thinking",
		25 * time.Second: "thinking more", 31 * time.Second: "thinking some more",
		ms(47500): "deep in thought",
	}
	for d, want := range cases {
		if got := ThinkingPhrase(d); got != want {
			t.Errorf("ThinkingPhrase(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestSpinnerFrame(t *testing.T) {
	sp := Spinner{Start: s0, Motion: MotionFull, Colorful: true, VerbCells: 10, Stallable: true, LastActivity: s0}
	f := sp.At(s0.Add(ms(2400)))
	if f.ShimmerLo != 7 || f.ShimmerHi != 10 || f.Ramp != 0 || f.Stall != 0 {
		t.Fatalf("sweep frame %+v", f)
	}
	// Stalled after 10 s of silence: no sweep from then on, the colour
	// from 11.25 s; never while waiting.
	f = sp.At(s0.Add(ms(10200)))
	if f.Stall != 0 || f.StalledFor != ms(10200) || f.ShimmerHi != 0 {
		t.Fatalf("frame at 10.2 s %+v: stalled, no sweep, no colour yet", f)
	}
	f = sp.At(s0.Add(15 * time.Second))
	if f.Stall != 0.5 || f.StalledFor != 15*time.Second {
		t.Fatalf("stall frame %+v", f)
	}
	// Reduced motion: the stall colour at once, nothing else.
	r := sp
	r.Motion = MotionReduced
	if f := r.At(s0.Add(ms(10200))); f.Stall != 1 || f.ShimmerHi != 0 {
		t.Fatalf("reduced stall frame %+v", f)
	}
	w := sp
	w.Stallable = false
	if f := w.At(s0.Add(20 * time.Second)); f.Stall != 0 || f.StalledFor != 0 {
		t.Fatalf("stall while waiting on a person: %+v", f)
	}
	// Thinking: pulse until the ramp, then no shimmer/pulse.
	th := sp
	th.ThinkingFrom = s0
	th.LastActivity = s0.Add(12 * time.Second)
	f = th.At(s0.Add(12 * time.Second))
	if f.Ramp != 1 || f.ShimmerHi != 0 || f.PulseHigh || f.Thinking != 12*time.Second {
		t.Fatalf("ramp frame %+v", f)
	}
	th.LastActivity = s0
	f = th.At(s0.Add(ms(750)))
	if !f.PulseHigh || f.Ramp != 0 {
		t.Fatalf("pulse frame %+v", f)
	}
	// Reduced motion and no colour: nothing decorative, counters still run.
	for _, v := range []Spinner{{Start: s0, Motion: MotionReduced, Colorful: true, ThinkingFrom: s0, VerbCells: 9},
		{Start: s0, Motion: MotionFull, Colorful: false, ThinkingFrom: s0, VerbCells: 9}} {
		f := v.At(s0.Add(15 * time.Second))
		if f.Ramp != 0 || f.ShimmerHi != 0 || f.PulseHigh || f.Stall != 0 || f.Elapsed != 15*time.Second || f.Thinking != 15*time.Second {
			t.Fatalf("%v/%v frame %+v", v.Motion, v.Colorful, f)
		}
	}
}

func TestSpinnerDeadlines(t *testing.T) {
	now := s0.Add(7 * time.Second)
	if d := (Spinner{Start: s0, Motion: MotionOff}).Deadline(now); !d.IsZero() {
		t.Fatalf("motion off armed %v", d)
	}
	if d := (Spinner{Start: s0, Motion: MotionReduced}).Deadline(now); !d.Equal(s0.Add(8 * time.Second)) {
		t.Fatalf("reduced deadline %v, want the next second", d)
	}
	full := Spinner{Start: s0, Motion: MotionFull, Colorful: true, VerbCells: 10}
	d := full.Deadline(now)
	if !d.After(now) || d.Sub(now) > SpinnerPeriod/2 {
		t.Fatalf("full deadline %v after %v", d.Sub(now), now)
	}
	// Every deadline is in the future and the frame changes at most then.
	cur := s0
	for i := 0; i < 400; i++ {
		next := full.Deadline(cur)
		if !next.After(cur) {
			t.Fatalf("deadline %v not after %v", next, cur)
		}
		cur = next
	}
}

func TestResolveMotion(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	cases := []struct {
		flag bool
		env  map[string]string
		cfg  string
		want Motion
	}{
		{false, nil, "", MotionFull},
		{false, nil, "reduced", MotionReduced},
		{false, nil, "OFF", MotionOff},
		{false, map[string]string{"SXH_TUI_MOTION": "off"}, "full", MotionOff},
		{false, map[string]string{"SXH_TUI_REDUCED_MOTION": "1"}, "full", MotionReduced},
		{false, map[string]string{"SXH_TUI_MOTION": "bogus"}, "reduced", MotionReduced},
		{true, map[string]string{"SXH_TUI_MOTION": "full"}, "full", MotionReduced},
	}
	for _, c := range cases {
		if got := ResolveMotion(c.flag, env(c.env), c.cfg); got != c.want {
			t.Errorf("ResolveMotion(%v, %v, %q) = %v, want %v", c.flag, c.env, c.cfg, got, c.want)
		}
	}
	if got := ResolveMotion(false, nil, ""); got != MotionFull {
		t.Error("nil env")
	}

}
