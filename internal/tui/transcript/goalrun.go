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
	next, ok := s.TurnAfter(t.ID)
	if !ok {
		return false
	}
	if next != nil && next.Metadata["trigger"] == "goal_continue" {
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
	if next != nil {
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
	if s != nil && start != nil && t.Metadata["trigger"] == wakeTrigger {
		return wakeRunStart(s, t)
	}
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

// wakeTrigger marks the turn a finished background agent starts (its
// <task-notification> is the turn's input).
const wakeTrigger = "task_notification"

// wakeRunStart is the start of the turn that began the wait t ends: a
// turn that ended with background agents running draws `Waiting for N
// background agents to finish` in place of its time, and the row after
// the turn an agent's end starts counts from that turn's start, the
// wait included (Claude Code 2.1.358, live: an agent of 6 s gave
// `✻ Churned for 7s`; with a first turn of 5 s before it, see the
// knowledge file).
func wakeRunStart(s *state.Session, t *state.Turn) *time.Time {
	start := t.StartedAt
	ts := s.Turns()
	i := len(ts) - 1
	for i >= 0 && ts[i].ID != t.ID {
		i--
	}
	for j := i - 1; j >= 0; j-- {
		p := ts[j]
		if p.StartedAt == nil || p.Status != state.TurnCompleted || bgAtTurnEnd(s, p) == 0 {
			break
		}
		start = p.StartedAt
		if p.Metadata["trigger"] != wakeTrigger {
			break
		}
	}
	return start
}

// GoalRunUnloaded reports whether the run of goal continuations that
// ends with the session's last turn reaches back past the loaded turns
// (PERF-HIST-05): its summary row's duration counts from the run's first
// turn, so the app reads the older history.
func GoalRunUnloaded(s *state.Session) bool {
	if s == nil || !s.HasOlder() {
		return false
	}
	ts := s.Turns()
	if len(ts) == 0 {
		return false
	}
	t := ts[len(ts)-1]
	if t.StartedAt == nil || t.Metadata["trigger"] != "goal_continue" {
		return false
	}
	for j := len(ts) - 2; j >= 0; j-- {
		if p := ts[j]; p.StartedAt == nil || !goalContinues(s, p) {
			return false
		}
	}
	return true
}
