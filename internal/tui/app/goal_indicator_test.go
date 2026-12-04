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

// noticeRow is the notifications row: the row right above the
// composer's top rule.
func (f *fixture) noticeRow() string {
	lines := strings.Split(f.screen(), "\n")
	var rules []int
	for i, l := range lines {
		if strings.HasPrefix(l, "────") {
			rules = append(rules, i)
		}
	}
	if len(rules) < 2 || rules[len(rules)-2] == 0 {
		return ""
	}
	return lines[rules[len(rules)-2]-1]
}

// BG-26: as in Claude Code 2.1.336, the goal indicator sits right-aligned
// on the notifications row above the composer (not in the footer) while
// a goal is active, with the elapsed time since goal.set, after any
// notice; it leaves when the goal ends.
func TestGoalIndicatorNoticeRow(t *testing.T) {
	f := tui5Fixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	// Right-aligned with a 2-column margin: the row ends at column 118
	// (the screen trims trailing blanks).
	if s := f.noticeRow(); strings.TrimSpace(s) != "" {
		t.Fatalf("notifications row without a goal: %q", s)
	}
	goalActive(f, 0)
	if s := f.noticeRow(); !strings.HasSuffix(s, "◎ /goal active") || strings.Contains(s, "active (") || len([]rune(s)) != 118 {
		t.Fatalf("fresh goal: %q", s)
	}
	if s := f.footerText(); strings.Contains(s, "/goal") {
		t.Fatalf("goal in the footer:\n%s", s)
	}
	f.advance(45 * time.Second)
	if s := f.noticeRow(); !strings.HasSuffix(s, "◎ /goal active (45s)") {
		t.Fatalf("after 45s: %q", s)
	}
	// A notice goes before the goal, after a dim " · ".
	f.m.toasts.Show("ctrl+y to paste deleted text", f.m.now, 5*time.Second)
	if s := f.noticeRow(); !strings.HasSuffix(s, "ctrl+y to paste deleted text · ◎ /goal active (45s)") {
		t.Fatalf("with a notice: %q", s)
	}
	if s := f.footerText(); strings.Contains(s, "paste deleted") {
		t.Fatalf("notice in the footer:\n%s", s)
	}
	f.m.toasts.Clear()
	f.advance(3 * time.Minute)
	f.configChanged("acceptEdits")
	if s := f.noticeRow(); !strings.HasSuffix(s, "◎ /goal active (3m)") {
		t.Fatalf("with a mode: %q", s)
	}
	if s := f.footerText(); !strings.Contains(s, "⏵⏵ accept edits on") || strings.Contains(s, "/goal") {
		t.Fatalf("footer with a mode:\n%s", s)
	}
	f.emit(f.ev("goal.cleared", map[string]any{"condition": goalCond, "reason": "user"}))
	if s := f.noticeRow(); strings.Contains(s, "/goal") {
		t.Fatalf("indicator after goal.cleared: %q", s)
	}
}

// A double-press exit message replaces the footer (Claude Code), it is
// not a notice above the composer.
func TestExitHintReplacesFooter(t *testing.T) {
	f := tui5Fixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	f.m.toasts.ShowFooter("Press Ctrl-C again to exit", f.m.now, time.Second)
	if s := strings.TrimSpace(f.footerText()); !strings.HasPrefix(s, "Press Ctrl-C again to exit") {
		t.Fatalf("footer: %q", s)
	}
	if s := f.noticeRow(); strings.Contains(s, "Press Ctrl-C") {
		t.Fatalf("exit hint on the notifications row: %q", s)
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
