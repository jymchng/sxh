package anim

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

var t0 = time.Date(2026, 3, 4, 12, 58, 0, 0, time.UTC)

var frames = []string{"·", "✢", "*", "✶", "✻", "✽"}

func TestSpinnerGlyphPingPong(t *testing.T) {
	want := []string{"·", "✢", "*", "✶", "✻", "✽", "✽", "✻", "✶", "*", "✢", "·"}
	var got []string
	for k := 0; k < 12; k++ {
		e := time.Duration(k)*SpinnerStep + SpinnerStep/2
		got = append(got, SpinnerGlyph(frames, e, MotionFull))
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("sequence = %v, want %v", got, want)
	}
	// The loop repeats every SpinnerPeriod.
	for k := 0; k < 12; k++ {
		e := time.Duration(k) * SpinnerStep
		if a, b := SpinnerGlyph(frames, e, MotionFull), SpinnerGlyph(frames, e+3*SpinnerPeriod, MotionFull); a != b {
			t.Errorf("step %d: %q vs %q one period later", k, a, b)
		}
	}
	// Step boundaries are exact.
	if g := SpinnerGlyph(frames, SpinnerStep-1, MotionFull); g != "·" {
		t.Errorf("just before step 1 = %q", g)
	}
	if g := SpinnerGlyph(frames, SpinnerStep, MotionFull); g != "✢" {
		t.Errorf("at step 1 = %q", g)
	}
	if SpinnerPeriod != 2*time.Second || SpinnerStep != SpinnerPeriod/12 {
		t.Errorf("SpinnerStep=%v SpinnerPeriod=%v", SpinnerStep, SpinnerPeriod)
	}
	if g := SpinnerGlyph(frames, -time.Second, MotionFull); g != "·" {
		t.Errorf("negative elapsed = %q", g)
	}
	if g := SpinnerGlyph(nil, time.Second, MotionFull); g != "*" {
		t.Errorf("no frames = %q", g)
	}
	short := []string{"a", "b", "c"}
	for k := 0; k < 12; k++ {
		g := SpinnerGlyph(short, time.Duration(k)*SpinnerStep, MotionFull)
		if g != "a" && g != "b" && g != "c" {
			t.Fatalf("short frame set gave %q", g)
		}
	}
}

func TestSpinnerStaticUnderReducedMotion(t *testing.T) {
	for _, m := range []Motion{MotionReduced, MotionOff} {
		for _, e := range []time.Duration{0, SpinnerStep, 7 * SpinnerStep, time.Hour} {
			if g := SpinnerGlyph(frames, e, m); g != "✻" {
				t.Errorf("%s at %v = %q, want ✻", m, e, g)
			}
		}
		if g := SpinnerGlyph([]string{"x", "y"}, 0, m); g != "y" {
			t.Errorf("%s with 2 frames = %q, want last frame", m, g)
		}
	}
}

func TestSpinnerDeadline(t *testing.T) {
	now := t0.Add(10 * time.Millisecond)
	if got := SpinnerDeadline(t0, now, MotionFull); !got.Equal(t0.Add(SpinnerStep)) {
		t.Errorf("full = %v, want start+step", got.Sub(t0))
	}
	// At 990ms the next step (6 steps ≈ 1s) and the next second nearly
	// coincide. SpinnerStep is 2s/12 truncated to whole nanoseconds, so the
	// step boundary lands a few ns before the second; either is fine.
	now = t0.Add(990 * time.Millisecond)
	if got := SpinnerDeadline(t0, now, MotionFull); got.Sub(t0) < 6*SpinnerStep || got.Sub(t0) > time.Second {
		t.Errorf("full at 990ms = %v, want ≈1s", got.Sub(t0))
	}
	// Between steps the full-motion deadline is the next step boundary.
	now = t0.Add(1200 * time.Millisecond)
	if got := SpinnerDeadline(t0, now, MotionFull); !got.Equal(t0.Add(8 * SpinnerStep)) {
		t.Errorf("full at 1.2s = %v, want step 8", got.Sub(t0))
	}
	if got := SpinnerDeadline(t0, t0.Add(10*time.Millisecond), MotionReduced); !got.Equal(t0.Add(time.Second)) {
		t.Errorf("reduced = %v, want 1s", got.Sub(t0))
	}
	if got := SpinnerDeadline(t0, t0.Add(1500*time.Millisecond), MotionReduced); !got.Equal(t0.Add(2 * time.Second)) {
		t.Errorf("reduced at 1.5s = %v, want 2s", got.Sub(t0))
	}
	if got := SpinnerDeadline(t0, t0.Add(time.Second), MotionOff); !got.IsZero() {
		t.Errorf("off = %v, want zero", got)
	}
	// The deadline is always strictly in the future.
	for ms := 0; ms < 3000; ms += 37 {
		now := t0.Add(time.Duration(ms) * time.Millisecond)
		for _, m := range []Motion{MotionFull, MotionReduced} {
			if d := SpinnerDeadline(t0, now, m); !d.After(now) {
				t.Fatalf("%s deadline %v not after now %v", m, d.Sub(t0), now.Sub(t0))
			}
		}
	}
}

func TestNextBoundary(t *testing.T) {
	p := 100 * time.Millisecond
	cases := []struct {
		now  time.Duration
		want time.Duration
	}{
		{0, 100 * time.Millisecond},
		{1, 100 * time.Millisecond},
		{99 * time.Millisecond, 100 * time.Millisecond},
		{100 * time.Millisecond, 200 * time.Millisecond}, // exactly on a boundary: the next one
		{250 * time.Millisecond, 300 * time.Millisecond},
	}
	for _, c := range cases {
		if got := NextBoundary(t0, t0.Add(c.now), p); !got.Equal(t0.Add(c.want)) {
			t.Errorf("NextBoundary(now=%v) = %v, want %v", c.now, got.Sub(t0), c.want)
		}
	}
	if got := NextBoundary(t0, t0.Add(-time.Second), p); !got.Equal(t0) {
		t.Errorf("now before start = %v, want start", got.Sub(t0))
	}
	if got := NextBoundary(t0, t0, 0); !got.IsZero() {
		t.Errorf("zero period = %v", got)
	}
}

func TestEarliest(t *testing.T) {
	a, b := t0.Add(time.Second), t0.Add(2*time.Second)
	if got := Earliest(time.Time{}, b, a, time.Time{}); !got.Equal(a) {
		t.Errorf("Earliest = %v", got)
	}
	if got := Earliest(); !got.IsZero() {
		t.Errorf("Earliest() = %v", got)
	}
	if got := Earliest(time.Time{}, time.Time{}); !got.IsZero() {
		t.Errorf("Earliest(zeros) = %v", got)
	}
}

func TestBlinkOn(t *testing.T) {
	cases := []struct {
		e    time.Duration
		want bool
	}{
		{0, true}, {599 * time.Millisecond, true}, {600 * time.Millisecond, false},
		{1199 * time.Millisecond, false}, {1200 * time.Millisecond, true}, {-time.Second, true},
	}
	for _, c := range cases {
		if got := BlinkOn(c.e, MotionFull); got != c.want {
			t.Errorf("BlinkOn(%v, full) = %v", c.e, got)
		}
		for _, m := range []Motion{MotionReduced, MotionOff} {
			if !BlinkOn(c.e, m) {
				t.Errorf("BlinkOn(%v, %s) = false: reduced motion must not blink", c.e, m)
			}
		}
	}
}

func TestTickerArmAccept(t *testing.T) {
	var tk Ticker
	if tk.Pending() {
		t.Fatal("new ticker pending")
	}
	if cmd := tk.Arm(t0, time.Time{}); cmd != nil || tk.Pending() {
		t.Fatal("zero deadline armed a tick")
	}
	if cmd := tk.Arm(t0, t0.Add(time.Second)); cmd == nil || !tk.Pending() {
		t.Fatal("first Arm returned nil")
	}
	gen1 := tk.gen
	// A later (or equal) deadline while one is pending does not re-arm.
	if cmd := tk.Arm(t0, t0.Add(2*time.Second)); cmd != nil {
		t.Error("later deadline re-armed")
	}
	if cmd := tk.Arm(t0, t0.Add(time.Second)); cmd != nil {
		t.Error("equal deadline re-armed")
	}
	// An earlier deadline re-arms with a new generation.
	if cmd := tk.Arm(t0, t0.Add(300*time.Millisecond)); cmd == nil {
		t.Fatal("earlier deadline did not re-arm")
	}
	gen2 := tk.gen
	if gen2 == gen1 {
		t.Fatal("re-arm kept the generation")
	}
	// The superseded tick is stale and must be ignored.
	if tk.Accept(FrameMsg{Gen: gen1, At: t0.Add(time.Second)}) {
		t.Error("stale generation accepted")
	}
	if !tk.Pending() {
		t.Error("stale tick cleared the pending flag")
	}
	if !tk.Accept(FrameMsg{Gen: gen2, At: t0.Add(300 * time.Millisecond)}) {
		t.Error("current generation rejected")
	}
	if tk.Pending() {
		t.Error("Accept did not clear pending")
	}
	// After a tick fires, any deadline arms again (even a later one).
	if cmd := tk.Arm(t0, t0.Add(5*time.Second)); cmd == nil {
		t.Error("Arm after Accept returned nil")
	}
	if tk.Accept(FrameMsg{Gen: gen2}) {
		t.Error("old generation accepted after re-arm")
	}
}

func TestTickerMinInterval(t *testing.T) {
	var tk Ticker
	now := time.Now()
	cmd := tk.Arm(now, now.Add(time.Millisecond))
	if cmd == nil {
		t.Fatal("Arm returned nil")
	}
	// A deadline in the past or inside MinInterval clamps to now+MinInterval,
	// so it does not re-arm over the pending tick.
	if again := tk.Arm(now, now.Add(-time.Second)); again != nil {
		t.Error("past deadline re-armed over the clamped one")
	}
	if !tk.due.Equal(now.Add(MinInterval)) {
		t.Errorf("due = now+%v, want now+%v", tk.due.Sub(now), MinInterval)
	}
	start := time.Now()
	msg := cmd()
	if el := time.Since(start); el < MinInterval-5*time.Millisecond {
		t.Errorf("tick fired after %v, want ≥ %v", el, MinInterval)
	}
	fm, ok := msg.(FrameMsg)
	if !ok {
		t.Fatalf("cmd returned %T", msg)
	}
	if !tk.Accept(fm) {
		t.Error("tick from the current arming rejected")
	}
}

func TestTickerSchedule(t *testing.T) {
	var gotD []time.Duration
	tk := Ticker{Schedule: func(d time.Duration, fn func(time.Time) tea.Msg) tea.Cmd {
		gotD = append(gotD, d)
		return func() tea.Msg { return fn(t0.Add(d)) }
	}}
	cmd := tk.Arm(t0, t0.Add(time.Millisecond)) // clamped to MinInterval
	tk.Arm(t0, t0.Add(10*time.Second))          // later: not re-armed
	if len(gotD) != 1 || gotD[0] != MinInterval {
		t.Fatalf("scheduled durations = %v, want [%v]", gotD, MinInterval)
	}
	fm := cmd().(FrameMsg)
	if !fm.At.Equal(t0.Add(MinInterval)) || !tk.Accept(fm) {
		t.Errorf("frame = %+v", fm)
	}
	tk.Arm(t0, t0.Add(time.Second))
	if len(gotD) != 2 || gotD[1] != time.Second {
		t.Errorf("re-arm after accept scheduled %v", gotD)
	}
}

func TestFormatElapsed(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "0s"},
		{-5 * time.Second, "0s"},
		{999 * time.Millisecond, "0s"},
		{14 * time.Second, "14s"},
		{59*time.Second + 999*time.Millisecond, "59s"},
		{60 * time.Second, "1m 0s"},
		{87 * time.Second, "1m 27s"},
		{59*time.Minute + 59*time.Second, "59m 59s"},
		{time.Hour, "1h 0m 0s"},
		{3*time.Hour + 31*time.Minute + 17*time.Second, "3h 31m 17s"},
		{30 * time.Hour, "30h 0m 0s"},
	}
	for _, c := range cases {
		if got := FormatElapsed(c.d); got != c.want {
			t.Errorf("FormatElapsed(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

func TestFormatTokens(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{0, "0"},
		{172, "172"},
		{999, "999"},
		{1000, "1k"},
		{1800, "1.8k"},
		{1849, "1.8k"},
		{12_000, "12k"},
		{496_600, "496.6k"},
		{999_949, "999.9k"},
		{999_999, "1m"}, // rounds up into the next unit, never "1000k"
		{1_000_000, "1m"},
		{1_200_000, "1.2m"},
		{12_340_000, "12.3m"},
	}
	for _, c := range cases {
		if got := FormatTokens(c.n); got != c.want {
			t.Errorf("FormatTokens(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

func TestFormatClock(t *testing.T) {
	cases := []struct {
		t        time.Time
		h12, h24 string
	}{
		{time.Date(2026, 1, 1, 12, 58, 0, 0, time.UTC), "12:58 PM", "12:58"},
		{time.Date(2026, 1, 1, 0, 5, 0, 0, time.UTC), "12:05 AM", "00:05"},
		{time.Date(2026, 1, 1, 15, 4, 59, 0, time.UTC), "3:04 PM", "15:04"},
		{time.Date(2026, 1, 1, 9, 30, 0, 0, time.UTC), "9:30 AM", "09:30"},
	}
	for _, c := range cases {
		if got := FormatClock(c.t, TimeFormat{Loc: time.UTC}); got != c.h12 {
			t.Errorf("FormatClock(%v, 12h) = %q, want %q", c.t, got, c.h12)
		}
		if got := FormatClock(c.t, TimeFormat{H24: true, Loc: time.UTC}); got != c.h24 {
			t.Errorf("FormatClock(%v, 24h) = %q, want %q", c.t, got, c.h24)
		}
	}
}

func TestVerbFor(t *testing.T) {
	ids := []string{"turn_01J", "turn_01K", "0193f6a0-7c1e-7000-8000-000000000001", "x"}
	for _, id := range ids {
		a, b := VerbFor(id, false), VerbFor(id, false)
		if a != b {
			t.Errorf("VerbFor(%q) not deterministic: %v vs %v", id, a, b)
		}
		if VerbFor(id, true) != PlainVerb {
			t.Errorf("plain VerbFor(%q) = %v", id, VerbFor(id, true))
		}
	}
	if VerbFor("", false) != PlainVerb {
		t.Error("empty turn id should give the plain verb")
	}
	if PlainVerb != (Verb{"Working", "Worked"}) {
		t.Errorf("PlainVerb = %v", PlainVerb)
	}
	// The hash spreads ids over the list.
	seen := map[Verb]bool{}
	for i := 0; i < 500; i++ {
		seen[VerbFor("turn-"+string(rune('a'+i%26))+string(rune('a'+i/26)), false)] = true
	}
	if len(seen) < len(Verbs)/2 {
		t.Errorf("only %d distinct verbs over 500 ids", len(seen))
	}
}

func TestVerbList(t *testing.T) {
	// sxh's list is its own (plan A1): none of Claude Code's verbs.
	banned := []string{"Finagling", "Flibbertigibbeting", "Frolicking", "Tomfoolering", "Unfurling",
		"Slithering", "Scampering", "Sprouting", "Wandering", "Catapulting", "Burrowing", "Zigzagging", "Fluttering"}
	present := map[string]bool{}
	for _, v := range Verbs {
		if present[v.Present] {
			t.Errorf("duplicate verb %q", v.Present)
		}
		present[v.Present] = true
		if !strings.HasSuffix(v.Present, "ing") || v.Past == "" || v.Past == v.Present {
			t.Errorf("malformed verb %+v", v)
		}
		if strings.ContainsAny(v.Present+v.Past, " ….") {
			t.Errorf("verb %+v has spaces or punctuation", v)
		}
	}
	for _, b := range banned {
		if present[b] {
			t.Errorf("verb list contains Claude Code's %q", b)
		}
	}
	if len(Verbs) < 20 {
		t.Errorf("only %d verbs", len(Verbs))
	}
}

func TestParseMotion(t *testing.T) {
	cases := []struct {
		in   string
		want Motion
		ok   bool
	}{
		{"", MotionFull, true}, {"full", MotionFull, true}, {"reduced", MotionReduced, true},
		{"off", MotionOff, true}, {"none", MotionOff, true}, {"wobbly", MotionFull, false},
	}
	for _, c := range cases {
		got, ok := ParseMotion(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseMotion(%q) = %v %v", c.in, got, ok)
		}
	}
	for _, m := range []Motion{MotionFull, MotionReduced, MotionOff} {
		if back, ok := ParseMotion(m.String()); !ok || back != m {
			t.Errorf("round-trip %v -> %q -> %v", m, m.String(), back)
		}
	}
}

func TestClocks(t *testing.T) {
	fc := NewFakeClock(t0)
	if !fc.Now().Equal(t0) {
		t.Error("FakeClock start")
	}
	fc.Advance(1500 * time.Millisecond)
	if got := fc.Now().Sub(t0); got != 1500*time.Millisecond {
		t.Errorf("Advance: %v", got)
	}
	fc.Set(t0.Add(time.Hour))
	if got := fc.Now().Sub(t0); got != time.Hour {
		t.Errorf("Set: %v", got)
	}
	var c Clock = RealClock{}
	if d := time.Since(c.Now()); d < 0 || d > time.Minute {
		t.Errorf("RealClock off by %v", d)
	}
	// FakeClock is safe for concurrent use (run with -race).
	done := make(chan struct{})
	go func() { fc.Advance(time.Second); close(done) }()
	_ = fc.Now()
	<-done
}
