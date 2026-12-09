package transcript

import (
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// A goal run (BG-31): Claude Code keeps working inside one query while a
// /goal is not met, so its transcript has one `✻ Worked for …` row, after
// the last evaluation, timed from the start of the run. sxh runs every
// continuation as a turn of its own; the turns of a run share that one
// row: a turn whose evaluation was "not yet met… continuing" has no
// summary row, and the row of the turn that ends the run counts from the
// run's first turn.

// goalContinues reports whether turn t ended on a goal evaluation that
// was not met and the goal went on: the next turn is the goal's
// continuation, or the evaluation's mark is the turn's last goal mark and
// the next turn follows (or is about to start). A goal that was achieved,
// cleared or paused at this turn ends the run. The continuation rule
// needs no mark, so it also holds for a session opened later (marks come
// from live events only).
func goalContinues(s *state.Session, t *state.Turn) bool {
	if s == nil || t == nil {
		return false
	}
	ts := s.Turns()
	i := len(ts) - 1
	for i >= 0 && ts[i].ID != t.ID {
		i--
	}
	if i < 0 {
		return false
	}
	if i+1 < len(ts) && ts[i+1].Metadata["trigger"] == "goal_continue" {
		return true
	}
	b := s.Background()
	last := ""
	for _, m := range b.MarksFor(t.ID) {
		switch m.Kind {
		case state.MarkGoalNotMet, state.MarkGoalAchieved, state.MarkGoalCleared, state.MarkGoalPaused, state.MarkGoalFailed:
			last = m.Kind
		}
	}
	if last != state.MarkGoalNotMet {
		return false
	}
	if i+1 < len(ts) {
		return true
	}
	g := b.Goal()
	return g != nil && !g.Paused
}

// goalRunStart is when the run of turns ending with t started: t's own
// start, or for a goal continuation the start of the first of the turns
// before it whose summary row goalContinues hides.
func goalRunStart(s *state.Session, t *state.Turn) *time.Time {
	start := t.StartedAt
	// Only a continuation the goal sent extends a run (a prompt the user
	// typed meanwhile starts its own).
	if s == nil || start == nil || t.Metadata["trigger"] != "goal_continue" {
		return start
	}
	ts := s.Turns()
	i := len(ts) - 1
	for i >= 0 && ts[i].ID != t.ID {
		i--
	}
	for j := i - 1; j >= 0; j-- {
		p := ts[j]
		if p.StartedAt == nil || !goalContinues(s, p) {
			break
		}
		start = p.StartedAt
	}
	return start
}
