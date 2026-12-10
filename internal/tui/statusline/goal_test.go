package statusline

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// goalCtx is a footer context whose session has g as its goal.
func goalCtx(cfg map[string]string, g *state.Goal) Ctx {
	s := sessionWith(cfg)
	s.SeedGoal(g)
	return ctx(s)
}

func goalEvent(seq int64, typ string, at time.Time) state.Event {
	ev := state.Event{}
	ev.ID, ev.Type, ev.Sequence, ev.OccurredAt = typ, typ, seq, at
	ev.Payload = []byte(`{"condition":"tests pass"}`)
	return ev
}

// noteRow is the notifications row (NoticeRows) with no notice, without its
// right alignment ("" when empty).
func noteRow(c Ctx, w int) string {
	rows := NoticeRows(c, "", w)
	if len(rows) == 0 {
		return ""
	}
	return strings.TrimLeft(rows[0], " ")
}

func value(vals map[string]string) func(string) string {
	return func(name string) string { return vals[name] }
}

// BG-26: `◎ /goal active (<elapsed>)`, the elapsed part as one unit and
// absent under a second or without a set time.
func TestGoalSegmentText(t *testing.T) {
	for _, tc := range []struct {
		age  time.Duration
		want string
	}{
		{0, "◎ /goal active"},
		{999 * time.Millisecond, "◎ /goal active"},
		{time.Second, "◎ /goal active (1s)"},
		{45*time.Second + 900*time.Millisecond, "◎ /goal active (45s)"},
		{59*time.Second + 999*time.Millisecond, "◎ /goal active (59s)"},
		{time.Minute, "◎ /goal active (1m)"},
		{3*time.Minute + 20*time.Second, "◎ /goal active (3m)"},
		{119*time.Second + 600*time.Millisecond, "◎ /goal active (2m)"}, // seconds round up into the minute
		{59*time.Minute + 59*time.Second, "◎ /goal active (59m)"},
		{time.Hour, "◎ /goal active (1h)"},
		{23*time.Hour + 59*time.Minute, "◎ /goal active (23h)"},
		{49 * time.Hour, "◎ /goal active (2d)"},
		{-5 * time.Second, "◎ /goal active"}, // daemon clock ahead of ours
	} {
		c := goalCtx(nil, &state.Goal{Condition: "tests pass", SetAt: now.Add(-tc.age)})
		c.ComposerEmpty = false
		if got := plain(noteRow(c, 80)); got != tc.want {
			t.Errorf("age %v: row %q, want %q", tc.age, got, tc.want)
		}
	}
	// A goal read midway (no set time) has no elapsed part.
	c := goalCtx(nil, &state.Goal{Condition: "tests pass"})
	c.ComposerEmpty = false
	if got := plain(noteRow(c, 80)); got != "◎ /goal active" {
		t.Errorf("no set_at: row %q", got)
	}
}

// No goal, or a goal that ended, shows nothing.
func TestGoalSegmentOnlyWhileActive(t *testing.T) {
	s := sessionWith(nil)
	if got := plain(noteRow(ctx(s), 80)); got != "" {
		t.Fatalf("indicator without a goal: %q", got)
	}
	s.Apply(goalEvent(1, "goal.set", now.Add(-90*time.Second)))
	if got := plain(noteRow(ctx(s), 80)); got != "◎ /goal active (1m)" {
		t.Fatalf("active goal: %q", got)
	}
	for i, typ := range []string{"goal.achieved", "goal.cleared"} {
		s2 := sessionWith(nil)
		s2.Apply(goalEvent(1, "goal.set", now.Add(-time.Minute)))
		s2.Apply(goalEvent(2, typ, now))
		if got := plain(noteRow(ctx(s2), 80)); got != "" {
			t.Fatalf("%d: indicator after %s: %q", i, typ, got)
		}
	}
}

// Claude Code 2.1.336 draws the indicator on the notifications row above
// the composer, right-aligned with a 2-column margin, after any notice and
// a dim ` · `; never in the footer. A notice too long for the row is cut
// with "…" (Claude Code 2.1.341); the goal is never cut for it.
func TestGoalSegmentPlacementAndSeparator(t *testing.T) {
	g := &state.Goal{Condition: "tests pass", SetAt: now.Add(-3 * time.Minute)}
	c := goalCtx(map[string]string{"permission_mode": "acceptEdits"}, g)
	if got := plain(Footer(c, "", 120)); strings.Contains(got, "/goal") {
		t.Fatalf("goal in the footer: %q", got)
	}
	rows := NoticeRows(c, "", 120)
	if len(rows) != 1 || plain(rows[0]) != strings.Repeat(" ", 118-19)+"◎ /goal active (3m)" {
		t.Fatalf("alone: %q", rows)
	}
	rows = NoticeRows(c, "esc again to clear", 120)
	if len(rows) != 1 || !strings.HasSuffix(plain(rows[0]), "esc again to clear · ◎ /goal active (3m)") {
		t.Fatalf("with a notice: %q", rows)
	}
	styled := c.Theme.Render(theme.Subtle, " · ") + c.Theme.Render(theme.Suggestion, "◎ /goal active (3m)")
	if !strings.Contains(rows[0], styled) {
		t.Fatalf("separator is not the dim ` · ` before the indicator in the permission colour:\n%q", rows[0])
	}
	// Narrow: the notice is cut, the goal stays whole on the row.
	long := "permission modes needs daemon support (permission_modes)"
	rows = NoticeRows(c, long, 40)
	if len(rows) != 1 || plain(rows[0]) != "  permission mo… · ◎ /goal active (3m)" {
		t.Fatalf("narrow: %q", rows)
	}
	for _, r := range rows {
		if w := len([]rune(plain(r))); w > 38 {
			t.Fatalf("narrow row %q is %d cells", plain(r), w)
		}
	}
	if NoticeRows(ctx(sessionWith(nil)), "", 120) != nil {
		t.Fatal("rows with nothing to show")
	}
}

// A paused goal (a state sxhd does not have today) is static.
func TestGoalSegmentPaused(t *testing.T) {
	g := &state.Goal{Condition: "tests pass", SetAt: now.Add(-3 * time.Minute), Paused: true}
	c := goalCtx(nil, g)
	c.ComposerEmpty = false
	c.Value = value(map[string]string{GoalBreatheValue: "full"})
	c.Now = now.Add(2 * time.Second) // frame 10 if it were breathing
	if got, want := noteRow(c, 80), c.Theme.Render(theme.Suggestion, "◎ /goal paused"); got != want {
		t.Fatalf("paused: %q, want %q", got, want)
	}
	if d := GoalDeadline(g, now, true); !d.IsZero() {
		t.Fatalf("a paused goal asks for a frame at %v", d)
	}
}

// Frame 0 is the base colour, frame 10 the darkest (18 % towards black),
// and the wave is symmetric.
func TestGoalFrameColours(t *testing.T) {
	base := theme.Default().Spec(theme.Suggestion) // 256-colour 153 = #afd7ff
	if got := GoalFrameSpec(base, 0, false); got != base {
		t.Fatalf("frame 0 is not the base colour: %+v", got)
	}
	lum := func(i int, reduced bool) uint32 {
		r, g, b := rgb(GoalFrameSpec(base, i, reduced).FG)
		return r + g + b
	}
	r, g, b := rgb(GoalFrameSpec(base, 10, false).FG)
	if r != 144 || g != 176 || b != 209 { // 175, 215, 255 × 0.82
		t.Fatalf("frame 10 = rgb(%d,%d,%d), want rgb(144,176,209)", r, g, b)
	}
	for i := 1; i < GoalFrames; i++ {
		if i != 10 && lum(i, false) <= lum(10, false) {
			t.Errorf("frame %d is as dark as frame 10", i)
		}
		if lum(i, false) != lum(GoalFrames-i, false) {
			t.Errorf("frames %d and %d differ", i, GoalFrames-i)
		}
		if i <= 10 && lum(i, false) >= lum(i-1, false) {
			t.Errorf("frame %d is not darker than frame %d", i, i-1)
		}
	}
	// Reduced motion: the same extremes in at most nine steps.
	seen := map[uint32]bool{}
	for i := 0; i < GoalFrames; i++ {
		seen[lum(i, true)] = true
	}
	if lum(0, true) != lum(0, false) || lum(10, true) != lum(10, false) || len(seen) > 9 || len(seen) < 3 {
		t.Fatalf("reduced frames: %d levels", len(seen))
	}
	if GoalFrame(time.UnixMilli(0)) != 0 || GoalFrame(time.UnixMilli(2000)) != 10 || GoalFrame(time.UnixMilli(4199)) != 0 {
		t.Fatal("frames do not advance every 200 ms over 4 s")
	}
}

// The segment breathes only when the app says so, and never under an
// ANSI-16 or NO_COLOR theme.
func TestGoalSegmentBreathes(t *testing.T) {
	g := &state.Goal{Condition: "tests pass", SetAt: now.Add(-3 * time.Minute)}
	c := goalCtx(nil, g)
	c.ComposerEmpty = false
	c.Now = now.Add(2 * time.Second) // `now` is a multiple of 4 s: frame 10
	if GoalFrame(c.Now) != 10 {
		t.Fatalf("test clock is at frame %d", GoalFrame(c.Now))
	}
	base := c.Theme.Spec(theme.Suggestion)
	still := base.Render("◎ /goal active (3m)")
	if got := noteRow(c, 80); got != still {
		t.Fatalf("without animation: %q", got)
	}
	c.Value = value(map[string]string{GoalBreatheValue: "full"})
	if got, want := noteRow(c, 80), GoalFrameSpec(base, 10, false).Render("◎ /goal active (3m)"); got != want || got == still {
		t.Fatalf("frame 10: %q, want %q", got, want)
	}
	c.Now = now
	if got := noteRow(c, 80); got != base.Render("◎ /goal active (3m)") {
		t.Fatalf("frame 0: %q", got)
	}
	c.Now = now.Add(2 * time.Second)
	ansi16, _ := theme.Builtin("ansi16")
	c.Theme = ansi16
	if got := noteRow(c, 80); got != ansi16.Render(theme.Suggestion, "◎ /goal active (3m)") {
		t.Fatalf("ansi16 animates: %q", got)
	}
}

func TestGoalDeadline(t *testing.T) {
	if d := GoalDeadline(nil, now, true); !d.IsZero() {
		t.Fatalf("no goal, deadline %v", d)
	}
	set := now.Add(-10*time.Second - 300*time.Millisecond)
	g := &state.Goal{SetAt: set}
	if d := GoalDeadline(g, now, false); !d.Equal(set.Add(11 * time.Second)) {
		t.Fatalf("first minute: next change at %v", d.Sub(set))
	}
	g.SetAt = now.Add(-90 * time.Second)
	if d := GoalDeadline(g, now, false); !d.Equal(now.Add(30 * time.Second)) {
		t.Fatalf("after a minute: next change in %v", d.Sub(now))
	}
	at := now.Add(250 * time.Millisecond)
	if d := GoalDeadline(g, at, true); !d.Equal(now.Add(400 * time.Millisecond)) {
		t.Fatalf("breathing: next frame at +%v", d.Sub(now))
	}
	// No set time: frames only when breathing.
	g = &state.Goal{}
	if d := GoalDeadline(g, now, false); !d.IsZero() {
		t.Fatalf("no set_at, no animation: deadline %v", d)
	}
	if d := GoalDeadline(g, now, true); !d.Equal(now.Add(200 * time.Millisecond)) {
		t.Fatalf("no set_at, breathing: +%v", d.Sub(now))
	}
	// Set in our future (clock skew): the text first changes at one second.
	g = &state.Goal{SetAt: now.Add(3 * time.Second)}
	if d := GoalDeadline(g, now, false); !d.Equal(now.Add(4 * time.Second)) {
		t.Fatalf("skewed: +%v", d.Sub(now))
	}
}

// A notice too long for the notifications row is cut to one row with "…",
// a 2-column margin on each side: Claude Code 2.1.341 at 120 columns
// (docs/cc-parity/captures/cc-2.1.341/midturn-commands/mcp-notice.txt).
func TestNoticeRowCutsLongNotice(t *testing.T) {
	c := ctx(sessionWith(nil))
	long := "No MCP servers loaded. If you just added one, restart Claude Code. If you declined a project's server, run `claude mcp reset-project-choices` first."
	rows := NoticeRows(c, long, 120)
	if len(rows) != 1 {
		t.Fatalf("rows: %q", rows)
	}
	want := "  No MCP servers loaded. If you just added one, restart Claude Code. If you declined a project's server, run `claude …"
	if got := plain(rows[0]); got != want {
		t.Fatalf("row\n got %q\nwant %q", got, want)
	}
	if got := plain(NoticeRows(c, "Session color set to: blue", 120)[0]); got != strings.Repeat(" ", 92)+"Session color set to: blue" {
		t.Fatalf("short notice: %q", got)
	}
}
