package app

import (
	"time"

	"github.com/charmbracelet/colorprofile"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// The footer's goal indicator (BG-26, statusline/goal.go): this file
// gives it its clock. Frames are requested only while a goal is active:
// one per breathing step (200 ms) when the colour animates, and one per
// change of the elapsed text otherwise.

func init() {
	RegisterStatusValue(statusline.GoalBreatheValue, func(m *Model) string { return m.goalBreathe() })
	RegisterDeadlineHook(goalDeadline)
}

// goalDeadline is the indicator's next frame (zero without a goal).
func goalDeadline(m *Model) time.Time {
	return statusline.GoalDeadline(m.s.Background().Goal(), m.now, m.goalBreathe() != "")
}

// goalBreathe is the breathing mode of the goal indicator: "full",
// "reduced" (coarser steps) or "" (a plain colour). As in Claude Code the
// colour animates only in true colour, and not with motion off or while
// the terminal is unfocused.
func (m *Model) goalBreathe() string {
	if m.o.Term.Profile != colorprofile.TrueColor || !m.th.Colorful() {
		return ""
	}
	switch m.motion() {
	case anim.MotionFull:
		return "full"
	case anim.MotionReduced:
		return "reduced"
	}
	return ""
}
