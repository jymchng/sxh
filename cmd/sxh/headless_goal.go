package main

import (
	"time"

	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// goalFollow follows the goal `sxh -p "/goal <condition>"` set. Claude
// Code 2.1.351's goal is a Stop hook of the print run (live, captures/
// cc-2.1.351/r3-dmn/goal-p.txt): while the evaluator finds the
// condition unmet, the model goes on in the same run ("Stop hook
// feedback:\n[<condition>]: <reason>"), and one result ends the run
// once it is met. sxh's goal loop (internal/goals) runs each
// continuation as a turn of its own: the run takes it as its turn.
type goalFollow struct {
	condition string // empty: no goal was set by the run
	reason    string // the last "not met" verdict's reason
	ended     bool   // achieved, cleared, paused or deferred: no continuation follows
	// stop holds, by turn, the feedback of the Stop hooks that blocked
	// its end (hook.stop_continues): the session's next turn is the
	// run's, as Claude Code goes on in the same run (2.1.358, live,
	// parity run oddhooks/stop-forever).
	stop map[string][]string
}

// follows reports a run that may go on after its turn: a goal, or Stop
// hooks that blocked a turn's end.
func (g *goalFollow) follows() bool { return g.condition != "" || len(g.stop) > 0 }

// stopEvent notes hook.stop_continues.
func (g *goalFollow) stopEvent(e state.Event) {
	if e.Type != "hook.stop_continues" {
		return
	}
	var p struct {
		TurnID   string   `json:"turn_id"`
		Feedback []string `json:"feedback"`
	}
	if e.Decode(&p) != nil || p.TurnID == "" {
		return
	}
	if g.stop == nil {
		g.stop = map[string][]string{}
	}
	g.stop[p.TurnID] = p.Feedback
}

// event notes the goal's events.
func (g *goalFollow) event(e state.Event) {
	g.stopEvent(e)
	if g.condition == "" {
		return
	}
	switch e.Type {
	case "goal.evaluated":
		var p struct {
			Met    bool   `json:"met"`
			Reason string `json:"reason"`
			Error  string `json:"error"`
		}
		if e.Decode(&p) != nil {
			return
		}
		if p.Error != "" {
			// A check that gave no verdict: nothing asks again in print
			// mode, and the run ends with its answer (2.1.354, live,
			// xslash_goal_finish_it).
			g.ended = true
		} else if !p.Met {
			g.reason = p.Reason
		}
	case "goal.achieved", "goal.cleared", "goal.paused", "goal.deferred", goals.EventStopOverridden:
		g.ended = true
	}
}

// next is the goal's continuation the run takes after turn cur: a
// queued or running turn the goal loop started, not yet done.
func (g *goalFollow) next(s *state.Session, done map[string]bool, cur string) *state.Turn {
	if !g.follows() {
		return nil
	}
	for _, t := range s.Turns() {
		if t.ID == cur || done[t.ID] || state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted {
			continue
		}
		if t.Metadata["source"] != "system" {
			continue
		}
		if g.stop[cur] != nil && t.Metadata["stop_hook_after_turn"] == cur {
			return t
		}
		if g.condition == "" {
			continue
		}
		switch t.Metadata["trigger"] {
		case "goal_continue", "goal_checkin":
			return t
		}
	}
	return nil
}

// stopWaiting reports that Stop hooks blocked the end of turn cur and
// its continuation has not been taken yet.
func (g *goalFollow) stopWaiting(cur string) bool { return g.stop[cur] != nil }

// ccStopFeedback writes Claude Code's synthetic user message of a turn
// that Stop hooks continued, and once a run its notification
// (stream-json, live 2.1.358, parity run oddhooks/stop-forever).
func (r headlessRun) ccStopFeedback(feedback []string) {
	if r.format != formatStreamJSON || r.cc == nil {
		return
	}
	now := time.Now()
	for _, text := range feedback {
		r.emit(map[string]any{"type": "user", "message": map[string]any{"role": "user",
			"content": []any{map[string]any{"type": "text", "text": text}}},
			"parent_tool_use_id": nil, "session_id": r.sid, "uuid": ccUUID(r.sid, "stop-feedback", text, ccTime(now)),
			"timestamp": ccTime(now), "isSynthetic": true,
			"hook_feedback": map[string]any{"event": "Stop", "text_at": len("Stop hook feedback:\n")}})
	}
	r.ccStopHookProblem()
}

// ccStopHookProblem writes the notification of a Stop hook that
// blocked or failed, once a run.
func (r headlessRun) ccStopHookProblem() {
	if r.format != formatStreamJSON || r.cc == nil || r.cc.stopProblem {
		return
	}
	r.cc.stopProblem = true
	r.emit(map[string]any{"type": "system", "subtype": "notification", "key": "stop-hook-error",
		"text": "stop hook problem · ctrl+o to see", "priority": "immediate",
		"session_id": r.sid, "uuid": ccUUID(r.sid, "stop-hook-error"), "written_at": ccTime(time.Now())})
}

// waiting reports that the run waits for the goal's evaluation: the
// goal is still set and has not ended.
func (g *goalFollow) waiting(s *state.Session) bool {
	return g.condition != "" && !g.ended && s.Background().Goal() != nil
}

// ccGoalFeedback writes Claude Code's synthetic user message of a goal
// continuation (stream-json, live 2.1.354).
func (r headlessRun) ccGoalFeedback(condition, reason string) {
	if r.format != formatStreamJSON {
		return
	}
	now := time.Now()
	r.emit(map[string]any{"type": "user", "message": map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "text", "text": goals.FeedbackText(condition, reason)}}},
		"parent_tool_use_id": nil, "session_id": r.sid, "uuid": ccUUID(r.sid, "goal-feedback", reason, ccTime(now)),
		"timestamp": ccTime(now), "isSynthetic": true, "goal_not_met": true,
		"hook_feedback": map[string]any{"event": "Stop", "text_at": len("Stop hook feedback:\n")}})
}

// ccStopOverridden writes Claude Code's two messages of a stop that
// hooks, or the goal's check, blocked too often in a row (stream-json,
// live 2.1.354, captures/cc-2.1.354/goal).
func (r headlessRun) ccStopOverridden(e state.Event) {
	var p struct {
		Message  string   `json:"message"`
		Feedback []string `json:"feedback"`
	}
	if e.Decode(&p) != nil || p.Message == "" {
		return
	}
	if r.cc != nil {
		r.cc.stopOverridden = true
		if len(p.Feedback) > 0 {
			// The feedback that was not followed counts as a turn.
			r.cc.goalTurns++
			r.ccStopFeedback(p.Feedback)
		}
	}
	if r.format != formatStreamJSON {
		return
	}
	at := ccTime(e.At())
	r.emit(map[string]any{"type": "system", "subtype": "informational", "content": p.Message, "level": "warning",
		"uuid": ccUUID(r.sid, "stop-overridden", e.ID), "session_id": r.sid, "written_at": at})
	r.emit(map[string]any{"type": "system", "subtype": "notification", "key": "stop-hook-block-cap", "text": p.Message,
		"priority": "high", "color": "warning",
		"uuid": ccUUID(r.sid, "stop-overridden-notice", e.ID), "session_id": r.sid, "written_at": at})
}
