package anim

import (
	"testing"
	"time"
)

var s0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func TestShimmerSweeps(t *testing.T) {
	const n = 10 // "Whittling…"
	// Opening sweep: left to right, 2 cells per 100 ms.
	cases := []struct {
		e      time.Duration
		lo, hi int
	}{
		{0, 0, 1},
		{ms(100), 0, 3},
		{ms(250), 3, 6},
		{ms(600), 0, 0}, // head at cell 10: past the end
		{ms(700), 0, 0},
		{5 * time.Second, 0, 0},
		{6 * time.Second, 0, 0},           // the slow sweep starts off the right edge
		{6*time.Second + ms(200), 9, 10},  // enters from the right
		{6*time.Second + ms(1000), 5, 8},  // moving left at 200 ms per cell
		{6*time.Second + ms(2400), 0, 1},  // leaving on the left
		{6*time.Second + ms(2600), 0, 0},  // sweep over (13 cells * 200 ms)
		{12*time.Second + ms(200), 9, 10}, // next sweep, 6 s later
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

func TestStallLevel(t *testing.T) {
	if StallLevel(ms(2999)) != 0 || StallLevel(5*time.Second) != 1 || StallLevel(time.Minute) != 1 {
		t.Fatal("stall bounds")
	}
	prev := 0.0
	for q := StallAfter; q < StallAfter+StallFade; q += ms(500) {
		l := StallLevel(q)
		if l <= prev || l >= 1 {
			t.Fatalf("stall level at %v = %v (prev %v): must rise towards 1", q, l, prev)
		}
		prev = l
	}
}

func TestThinkingPhrase(t *testing.T) {
	cases := map[time.Duration]string{
		0: "thinking", 9 * time.Second: "thinking", 10 * time.Second: "still thinking",
		25 * time.Second: "thinking hard", 31 * time.Second: "thinking very hard",
		ms(47500): "thinking very hard (47s)",
	}
	for d, want := range cases {
		if got := ThinkingPhrase(d); got != want {
			t.Errorf("ThinkingPhrase(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestSpinnerFrame(t *testing.T) {
	sp := Spinner{Start: s0, Motion: MotionFull, Colorful: true, VerbCells: 10, Stallable: true, LastActivity: s0}
	f := sp.At(s0.Add(ms(100)))
	if f.ShimmerLo != 0 || f.ShimmerHi != 3 || f.Ramp != 0 || f.Stall != 0 {
		t.Fatalf("opening frame %+v", f)
	}
	// Stall after 3 s of silence, words after 10 s; never while waiting.
	f = sp.At(s0.Add(4 * time.Second))
	if f.Stall <= 0 || f.StalledFor != 4*time.Second {
		t.Fatalf("stall frame %+v", f)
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
