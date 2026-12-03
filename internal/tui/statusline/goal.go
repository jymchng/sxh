package statusline

import (
	"fmt"
	"math"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The goal indicator (BG-26): `◎ /goal active (<elapsed>)` in the footer
// while a goal is set, after the permission mode. It mirrors Claude Code
// 2.1.335's footer component: the text takes the `permission` colour
// (sxh: theme.Suggestion, the colour of the permission dialogs) and
// "breathes" towards black while the goal is active.

// GoalGlyph is U+25CE BULLSEYE, the indicator's glyph.
const GoalGlyph = "◎"

// Breathing animation: GoalFrames frames over GoalBreathPeriod, the
// colour blended towards black by at most goalBreathDepth.
const (
	GoalFrames       = 20
	GoalBreathPeriod = 4 * time.Second
	GoalFrameStep    = GoalBreathPeriod / GoalFrames // 200 ms
	goalBreathDepth  = 0.18
)

// GoalBreatheValue is the Ctx.Value name the app publishes the breathing
// mode under: "full", "reduced" or "" (no animation: motion off, or a
// terminal or theme without true colour).
const GoalBreatheValue = "goal.breathe"

func init() {
	// After the mode (10), before `waiting` (12): a state segment.
	RegisterSegment(Segment{Name: "goal", Priority: 11, Render: goalSegment})
}

func goalSegment(c Ctx) (string, string) {
	if c.S == nil {
		return "", ""
	}
	g := c.S.Background().Goal()
	if g == nil {
		return "", ""
	}
	sp := c.Theme.Spec(theme.Suggestion)
	if mode := c.Val(GoalBreatheValue); mode != "" && !g.Paused && c.Theme.Colorful() {
		sp = GoalFrameSpec(sp, GoalFrame(c.Now), mode == "reduced")
	}
	return sp.Render(GoalGlyph + " " + GoalText(g, c.Now)), ""
}

// GoalText is the indicator's text without the glyph: `/goal active`,
// plus ` (<elapsed>)` once the goal is a second old. A goal whose set
// time is unknown (joined midway) has no elapsed part. A paused goal is
// the static `/goal paused`.
func GoalText(g *state.Goal, now time.Time) string {
	if g.Paused {
		return "/goal paused"
	}
	if g.SetAt.IsZero() {
		return "/goal active"
	}
	e := now.Sub(g.SetAt)
	if e < time.Second {
		return "/goal active"
	}
	return "/goal active (" + FormatMostSignificant(e) + ")"
}

// FormatMostSignificant renders a duration as its largest unit only:
// 45s, 3m, 1h, 2d (Claude Code's formatter with mostSignificantOnly:
// seconds are floored under a minute and rounded above, so 119.6 s is 2m).
func FormatMostSignificant(d time.Duration) string {
	ms := d.Milliseconds()
	if ms < 0 {
		ms = 0
	}
	if ms < 60_000 {
		return fmt.Sprintf("%ds", ms/1000)
	}
	days := ms / 86_400_000
	hours := ms % 86_400_000 / 3_600_000
	mins := ms % 3_600_000 / 60_000
	secs := int64(math.Round(float64(ms%60_000) / 1000))
	if secs == 60 {
		secs = 0
		mins++
	}
	if mins == 60 {
		mins = 0
		hours++
	}
	if hours == 24 {
		hours = 0
		days++
	}
	switch {
	case days > 0:
		return fmt.Sprintf("%dd", days)
	case hours > 0:
		return fmt.Sprintf("%dh", hours)
	case mins > 0:
		return fmt.Sprintf("%dm", mins)
	}
	return fmt.Sprintf("%ds", secs)
}

// GoalFrame is the breathing frame shown at now. Frames follow the wall
// clock, so every client breathes in step.
func GoalFrame(now time.Time) int {
	return int(now.UnixMilli() / GoalFrameStep.Milliseconds() % GoalFrames)
}

// GoalBlend is how far frame i moves the colour towards black:
// 0.18 × (0.5 − 0.5·cos(2πi/20)), zero at frame 0 and largest at frame
// 10. Reduced motion quantises the wave to eighths (fewer, coarser steps).
func GoalBlend(i int, reduced bool) float64 {
	w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/GoalFrames)
	if reduced {
		w = math.Round(w*8) / 8
	}
	return goalBreathDepth * w
}

// GoalFrameSpec is base with its foreground at breathing frame i. Frame 0
// (and a base without a foreground) is base unchanged.
func GoalFrameSpec(base theme.Spec, i int, reduced bool) theme.Spec {
	t := GoalBlend(i, reduced)
	if base.FG == nil || t <= 0 {
		return base
	}
	r, g, b := rgb(base.FG)
	mix := func(x uint32) uint32 { return uint32(math.Round(float64(x) * (1 - t))) }
	out := base
	out.FG = ansi.TrueColor(mix(r)<<16 | mix(g)<<8 | mix(b))
	return out
}

// GoalDeadline is when the indicator next changes: the next breathing
// frame (when breathe) or the next change of the elapsed text (every
// second for the first minute, then every minute). Zero when no goal is
// active, so nothing ticks without one.
func GoalDeadline(g *state.Goal, now time.Time, breathe bool) time.Time {
	if g == nil || g.Paused {
		return time.Time{}
	}
	var next time.Time
	if !g.SetAt.IsZero() {
		period := time.Second
		if now.Sub(g.SetAt) >= time.Minute {
			period = time.Minute
		}
		next = anim.NextBoundary(g.SetAt, now, period)
		if now.Before(g.SetAt) {
			next = g.SetAt.Add(time.Second) // clock skew: the text first changes at 1s
		}
	}
	if breathe {
		step := GoalFrameStep.Milliseconds()
		next = anim.Earliest(next, time.UnixMilli((now.UnixMilli()/step+1)*step))
	}
	return next
}
