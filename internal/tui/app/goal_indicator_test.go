package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

const goalCond = "the file notes.txt exists"

// goalActive sets a goal and lets it run for age.
func goalActive(f *fixture, age time.Duration) {
	f.emit(f.ev("goal.set", map[string]any{"condition": goalCond}))
	if age > 0 {
		f.advance(age)
	}
}

// nextFrame is how far ahead the indicator asks for its next frame (0 =
// no frame asked for).
func nextFrame(f *fixture) time.Duration {
	d := goalDeadline(f.m)
	if d.IsZero() {
		return 0
	}
	return d.Sub(f.m.now)
}

// BG-26: the footer shows the goal indicator after the permission mode
// while a goal is active, with the elapsed time since goal.set, and
// drops it when the goal ends.
func TestGoalIndicatorFooter(t *testing.T) {
	f := tui5Fixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	if s := f.footerText(); strings.Contains(s, "/goal") {
		t.Fatalf("indicator without a goal:\n%s", s)
	}
	goalActive(f, 0)
	if s := f.footerText(); !strings.Contains(s, "  ◎ /goal active · ") || strings.Contains(s, "active (") {
		t.Fatalf("fresh goal:\n%s", s)
	}
	f.advance(45 * time.Second)
	if s := f.footerText(); !strings.Contains(s, "◎ /goal active (45s)") {
		t.Fatalf("after 45s:\n%s", s)
	}
	f.advance(3 * time.Minute)
	f.configChanged("acceptEdits")
	if s := f.footerText(); !strings.Contains(s, "⏵⏵ accept edits on · ◎ /goal active (3m)") {
		t.Fatalf("with a mode:\n%s", s)
	}
	f.emit(f.ev("goal.cleared", map[string]any{"condition": goalCond, "reason": "user"}))
	if s := f.footerText(); strings.Contains(s, "/goal") {
		t.Fatalf("indicator after goal.cleared:\n%s", s)
	}
}

// Frames tick only while a goal is active: every 200 ms when the colour
// breathes (true colour, motion on), else only when the elapsed text
// changes.
func TestGoalIndicatorFrames(t *testing.T) {
	f := tui5Fixture(t)
	if d := nextFrame(f); d != 0 {
		t.Fatalf("idle without a goal asks for a frame in %v", d)
	}
	goalActive(f, 2500*time.Millisecond)
	if got := f.m.goalBreathe(); got != "" {
		t.Fatalf("breathing without true colour: %q", got)
	}
	if d := nextFrame(f); d != 500*time.Millisecond {
		t.Fatalf("elapsed tick in %v, want 500ms", d)
	}
	f.advance(2 * time.Minute)
	if d := nextFrame(f); d != 57500*time.Millisecond {
		t.Fatalf("after a minute the text ticks per minute, got %v", d)
	}

	f.m.o.Term.Profile = colorprofile.TrueColor
	if got := f.m.goalBreathe(); got != "full" {
		t.Fatalf("true colour, full motion: %q", got)
	}
	if d := nextFrame(f); d != 100*time.Millisecond { // 12:02:02.5 → the next 200 ms step
		t.Fatalf("breathing frame in %v, want 100ms", d)
	}
	// Frame 10 (2 s into the 4 s wave) is the darkest: #afd7ff × 0.82.
	f.advance(3500 * time.Millisecond)
	lines, _ := f.m.Render(f.m.w, f.m.h)
	if raw := strings.Join(lines, "\n"); !strings.Contains(raw, "\x1b[38;2;144;176;209m◎ /goal active (2m)") {
		t.Fatalf("frame 10 colour missing:\n%q", lines[len(lines)-1])
	}
	f.advance(2 * time.Second) // frame 0: the plain token colour
	lines, _ = f.m.Render(f.m.w, f.m.h)
	if raw := strings.Join(lines, "\n"); !strings.Contains(raw, "\x1b[38;5;153m◎ /goal active (2m)") {
		t.Fatalf("frame 0 colour missing:\n%q", lines[len(lines)-1])
	}

	f.m.o.Motion = anim.MotionReduced
	if got := f.m.goalBreathe(); got != "reduced" {
		t.Fatalf("reduced motion: %q", got)
	}
	f.m.o.Motion = anim.MotionOff
	if got := f.m.goalBreathe(); got != "" {
		t.Fatalf("motion off: %q", got)
	}
	if d := nextFrame(f); d <= time.Second {
		t.Fatalf("motion off still asks for a frame in %v", d)
	}
	f.m.o.Motion = anim.MotionFull

	// The app clock arms the hook's deadline.
	var armed time.Duration
	f.m.ticker = anim.Ticker{Schedule: func(d time.Duration, _ func(time.Time) tea.Msg) tea.Cmd {
		armed = d
		return nil
	}}
	f.m.arm()
	f.m.ticker = anim.Ticker{Schedule: noTick}
	if armed <= 0 || armed > statusline.GoalFrameStep {
		t.Fatalf("the app armed a frame in %v", armed)
	}

	f.emit(f.ev("goal.achieved", map[string]any{"condition": goalCond, "turns": 1, "duration_ms": 126000}))
	if d := nextFrame(f); d != 0 {
		t.Fatalf("an ended goal asks for a frame in %v", d)
	}
}

func TestGoalIndicatorGolden(t *testing.T) {
	tui5Golden(t, "goal-indicator", func(f *fixture) {
		f.configChanged("acceptEdits")
		goalActive(f, 3*time.Minute+10*time.Second)
	})
}
