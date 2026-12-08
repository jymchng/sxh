// Package anim is sxh's single frame clock and its time-based
// animations (design §4). Every animation is a pure function of
// (now, start); the root model arms one tea.Tick for the earliest deadline
// of whatever is visible and disarms when nothing animates, so an idle
// screen produces zero output.
package anim

import (
	"fmt"
	"hash/fnv"
	"math"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Motion is the user's motion preference (design §4.7).
type Motion uint8

const (
	MotionFull    Motion = iota // everything animates
	MotionReduced               // static spinner glyph, no blink; elapsed still ticks at 1 Hz
	MotionOff                   // as reduced; counters refresh only when something else paints
)

// ParseMotion maps "full" | "reduced" | "off".
func ParseMotion(s string) (Motion, bool) {
	switch s {
	case "full", "":
		return MotionFull, true
	case "reduced":
		return MotionReduced, true
	case "off", "none":
		return MotionOff, true
	}
	return MotionFull, false
}

func (m Motion) String() string {
	switch m {
	case MotionReduced:
		return "reduced"
	case MotionOff:
		return "off"
	}
	return "full"
}

// Clock supplies the current time; tests use *FakeClock.
type Clock interface{ Now() time.Time }

// RealClock is the wall clock.
type RealClock struct{}

// Now returns time.Now().
func (RealClock) Now() time.Time { return time.Now() }

// FakeClock is a manually advanced clock for deterministic tests.
type FakeClock struct {
	mu sync.Mutex
	t  time.Time
}

// NewFakeClock pins the clock at t.
func NewFakeClock(t time.Time) *FakeClock { return &FakeClock{t: t} }

// Now returns the pinned time.
func (f *FakeClock) Now() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.t }

// Advance moves the clock forward.
func (f *FakeClock) Advance(d time.Duration) { f.mu.Lock(); f.t = f.t.Add(d); f.mu.Unlock() }

// Set pins the clock at t.
func (f *FakeClock) Set(t time.Time) { f.mu.Lock(); f.t = t; f.mu.Unlock() }

// FrameMsg is delivered by the frame clock. Gen identifies the arming; a
// FrameMsg whose Gen is stale is ignored.
type FrameMsg struct {
	Gen int
	At  time.Time
}

// Ticker arms at most one pending tick at a time.
type Ticker struct {
	// Schedule replaces tea.Tick (tests drive frames from a fake clock).
	Schedule func(time.Duration, func(time.Time) tea.Msg) tea.Cmd

	gen     int
	pending bool
	due     time.Time
}

// MinInterval clamps scheduling so a burst of deadlines never spins.
const MinInterval = 50 * time.Millisecond

// Arm schedules a frame at deadline (clamped to at least MinInterval from
// now). If a tick is already pending for an earlier or equal deadline it
// returns nil.
func (t *Ticker) Arm(now, deadline time.Time) tea.Cmd {
	if deadline.IsZero() {
		return nil
	}
	if d := deadline.Sub(now); d < MinInterval {
		deadline = now.Add(MinInterval)
	}
	if t.pending && !t.due.After(deadline) {
		return nil
	}
	t.gen++
	t.pending = true
	t.due = deadline
	gen := t.gen
	sched := t.Schedule
	if sched == nil {
		sched = tea.Tick
	}
	return sched(deadline.Sub(now), func(at time.Time) tea.Msg { return FrameMsg{Gen: gen, At: at} })
}

// Accept reports whether m is the current tick and clears the pending flag.
func (t *Ticker) Accept(m FrameMsg) bool {
	if m.Gen != t.gen {
		return false
	}
	t.pending = false
	return true
}

// Pending reports whether a tick is armed.
func (t *Ticker) Pending() bool { return t.pending }

// NextBoundary returns the next instant after now that is start + k*period.
func NextBoundary(start, now time.Time, period time.Duration) time.Time {
	if period <= 0 {
		return time.Time{}
	}
	if now.Before(start) {
		return start
	}
	k := now.Sub(start)/period + 1
	return start.Add(k * period)
}

// Earliest returns the earliest non-zero time.
func Earliest(ts ...time.Time) time.Time {
	var best time.Time
	for _, t := range ts {
		if t.IsZero() {
			continue
		}
		if best.IsZero() || t.Before(best) {
			best = t
		}
	}
	return best
}

// ---- spinner ----

// SpinnerPeriod is one loop of the conversation spinner: Claude Code
// 2.1.337's (bundle: `zB=2000`, `tF(t)=round((1-cos(2πt/2000))/2 ·
// (frames-1))`), so the glyph eases out from · to ✽ and back in 2.0 s,
// dwelling at both ends (measured 2.0 s, docs/cc-parity/animation-research.md §4.1).
const SpinnerPeriod = 2 * time.Second

// spinnerIndex is Claude Code's frame index at elapsed e for n frames.
func spinnerIndex(e time.Duration, n int) int {
	ph := float64(e%SpinnerPeriod) / float64(SpinnerPeriod)
	return int(math.Round((1 - math.Cos(2*math.Pi*ph)) / 2 * float64(n-1)))
}

// spinnerChanges are the instants within one period where the frame
// index of 6 frames changes (the half-way points between frames).
var spinnerChanges = func() []time.Duration {
	const n = 6
	var out []time.Duration
	for k := 0; k < n-1; k++ {
		y := (float64(k) + 0.5) / float64(n-1)
		th := math.Acos(1 - 2*y)
		out = append(out, time.Duration(th/(2*math.Pi)*float64(SpinnerPeriod)))
	}
	for k := n - 2; k >= 0; k-- {
		out = append(out, SpinnerPeriod-out[k])
	}
	return out
}()

// ReducedGlyph is the spinner glyph under reduced or off motion:
// Claude Code 2.1.337's "●" (qxr), which breathes (ReducedPulse).
const ReducedGlyph = "\u25cf"

// ReducedPulse is the brightness of the reduced-motion glyph at elapsed
// time e: 1 - (1-cos(2πe/2s))/2, from 1 (full colour) to 0 (half
// towards black, dim when below 0.5) and back every 2 seconds (Wkt).
func ReducedPulse(e time.Duration) float64 {
	return 1 - (1-math.Cos(2*math.Pi*e.Seconds()/2))/2
}

// SpinnerGlyph returns the glyph for elapsed time e. frames is the glyph
// set's 6 base frames. Under reduced or off motion the glyph is
// ReducedGlyph (an ASCII glyph set keeps its own static frames[4]).
func SpinnerGlyph(frames []string, e time.Duration, m Motion) string {
	if len(frames) == 0 {
		return "*"
	}
	if m != MotionFull {
		if len(frames) > 4 && frames[4] == "\u273b" {
			return ReducedGlyph
		}
		if len(frames) > 4 {
			return frames[4]
		}
		return frames[len(frames)-1]
	}
	if e < 0 {
		e = 0
	}
	idx := spinnerIndex(e, min(len(frames), 6))
	if idx >= len(frames) {
		idx = len(frames) - 1
	}
	return frames[idx]
}

// nextSpinnerChange is the first frame change after now.
func nextSpinnerChange(start, now time.Time) time.Time {
	e := now.Sub(start)
	if e < 0 {
		return start
	}
	base := e - e%SpinnerPeriod
	for _, c := range spinnerChanges {
		if base+c > e {
			return start.Add(base + c)
		}
	}
	return start.Add(base + SpinnerPeriod + spinnerChanges[0])
}

// SpinnerDeadline is the next instant the spinner glyph changes; under
// reduced motion it is the next whole second (the elapsed counter).
func SpinnerDeadline(start, now time.Time, m Motion) time.Time {
	switch m {
	case MotionFull:
		return Earliest(nextSpinnerChange(start, now), NextBoundary(start, now, time.Second))
	case MotionReduced:
		return NextBoundary(start, now, time.Second)
	}
	return time.Time{}
}

// BlinkPeriod is the half-period of a blinking tool bullet (600 on / 600 off).
const BlinkPeriod = 600 * time.Millisecond

// BlinkOn reports whether a blinking element is visible at elapsed e.
// Reduced and off motion never blink.
func BlinkOn(e time.Duration, m Motion) bool {
	if m != MotionFull || e < 0 {
		return true
	}
	return (e/BlinkPeriod)%2 == 0
}

// FlashDuration is how long a finished tool's bullet flashes (REND-18,
// an sxh addition): bright for one short beat, then its status colour.
const FlashDuration = 450 * time.Millisecond

// Flashing reports whether an element that finished e ago still flashes.
// Reduced and off motion never flash (the static equivalent is the
// status colour itself); a replayed end, long past, never flashes.
func Flashing(e time.Duration, m Motion) bool {
	return m == MotionFull && e >= 0 && e < FlashDuration
}

// ---- verbs ----

// Verb is a present/past pair for the spinner and the turn summary.
type Verb struct{ Present, Past string }

// Verbs is sxh's own whimsical list (plan A1: not Claude Code's list):
// shell, workshop and shoreline flavoured.
var Verbs = []Verb{
	{"Whittling", "Whittled"}, {"Tumbling", "Tumbled"}, {"Juggling", "Juggled"},
	{"Rummaging", "Rummaged"}, {"Sleuthing", "Sleuthed"}, {"Untangling", "Untangled"},
	{"Weaving", "Wove"}, {"Knitting", "Knitted"}, {"Sifting", "Sifted"},
	{"Polishing", "Polished"}, {"Burnishing", "Burnished"}, {"Scribbling", "Scribbled"},
	{"Fiddling", "Fiddled"}, {"Calibrating", "Calibrated"}, {"Charting", "Charted"},
	{"Navigating", "Navigated"}, {"Foraging", "Foraged"}, {"Pruning", "Pruned"},
	{"Splicing", "Spliced"}, {"Soldering", "Soldered"}, {"Stitching", "Stitched"},
	{"Sculpting", "Sculpted"}, {"Chiselling", "Chiselled"}, {"Tidying", "Tidied"},
	{"Combing", "Combed"}, {"Distilling", "Distilled"}, {"Rigging", "Rigged"},
	{"Hoisting", "Hoisted"}, {"Trawling", "Trawled"}, {"Dowsing", "Dowsed"},
	{"Snorkeling", "Snorkeled"}, {"Beachcombing", "Beachcombed"}, {"Tidepooling", "Tidepooled"},
	{"Periscoping", "Periscoped"}, {"Spooling", "Spooled"}, {"Piping", "Piped"},
	{"Grepping", "Grepped"}, {"Globbing", "Globbed"}, {"Tailing", "Tailed"},
	{"Lassoing", "Lassoed"}, {"Bushwhacking", "Bushwhacked"}, {"Rustling", "Rustled"},
}

// PlainVerb is used when ui.spinnerVerbs is "plain".
var PlainVerb = Verb{"Working", "Worked"}

// VerbFor picks a verb deterministically from the turn id, so every client
// attached to the session shows the same verb (design §4.3).
func VerbFor(turnID string, plain bool) Verb {
	if plain || turnID == "" {
		return PlainVerb
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(turnID))
	return Verbs[int(h.Sum32()%uint32(len(Verbs)))]
}

// VerbSet is Claude Code's spinnerVerbs setting: {mode, verbs}. "replace"
// with verbs uses only them; "append" (or replace with none) adds them to
// the built-in list.
type VerbSet struct {
	Mode  string   `json:"mode"`
	Verbs []string `json:"verbs"`
}

// Set reports whether the setting names any verb.
func (v VerbSet) Set() bool { return len(v.Verbs) > 0 }

// SpinnerVerb is the spinner's present verb of a turn under set: a
// custom verb picked deterministically from the turn id, the built-in
// one otherwise.
func SpinnerVerb(turnID string, plain bool, set VerbSet) string {
	if !set.Set() || turnID == "" {
		return VerbFor(turnID, plain).Present
	}
	var list []string
	if set.Mode != "replace" {
		for _, v := range Verbs {
			list = append(list, v.Present)
		}
	}
	list = append(list, set.Verbs...)
	h := fnv.New32a()
	_, _ = h.Write([]byte(turnID))
	return list[int(h.Sum32()%uint32(len(list)))]
}

// ---- formats ----

// FormatElapsed renders 14s, 1m 27s, 3h 31m 17s (design §4.4).
func FormatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int64(d / time.Second)
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm %ds", s/60, s%60)
	default:
		return fmt.Sprintf("%dh %dm %ds", s/3600, (s%3600)/60, s%60)
	}
}

// FormatTokens renders 172, 1.8k, 496.6k, 1.2m (".0" trimmed).
func FormatTokens(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	// 999_950.. rounds to "1000.0": show it as 1m, not 1000k.
	if k := fmt.Sprintf("%.1f", float64(n)/1000); n < 1_000_000 && k != "1000.0" {
		return trimZero(k) + "k"
	}
	return trimZero(fmt.Sprintf("%.1f", float64(n)/1_000_000)) + "m"
}

func trimZero(s string) string {
	if len(s) > 2 && s[len(s)-2:] == ".0" {
		return s[:len(s)-2]
	}
	return s
}

// FormatClock renders a wall-clock time with c: "12:58 PM", "12:58",
// "12:58Z" or c's strftime pattern.
func FormatClock(t time.Time, c TimeFormat) string { return c.Format(t) }
