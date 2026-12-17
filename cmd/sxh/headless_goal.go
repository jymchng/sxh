package main

import (
	"time"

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
}

// event notes the goal's events.
func (g *goalFollow) event(e state.Event) {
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
		if e.Decode(&p) == nil && !p.Met && p.Error == "" {
			g.reason = p.Reason
		}
	case "goal.achieved", "goal.cleared", "goal.paused", "goal.deferred":
		g.ended = true
	}
}

// next is the goal's continuation the run takes after turn cur: a
// queued or running turn the goal loop started, not yet done.
func (g *goalFollow) next(s *state.Session, done map[string]bool, cur string) *state.Turn {
	if g.condition == "" {
		return nil
	}
	for _, t := range s.Turns() {
		if t.ID == cur || done[t.ID] || state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted {
			continue
		}
		if t.Metadata["source"] != "system" {
			continue
		}
		switch t.Metadata["trigger"] {
		case "goal_continue", "goal_checkin":
			return t
		}
	}
	return nil
}

// waiting reports that the run waits for the goal's evaluation: the
// goal is still set and has not ended.
func (g *goalFollow) waiting(s *state.Session) bool {
	return g.condition != "" && !g.ended && s.Background().Goal() != nil
}

// ccGoalFeedback writes Claude Code's synthetic user message of a goal
// continuation (stream-json, live 2.1.351).
func (r headlessRun) ccGoalFeedback(condition, reason string) {
	if r.format != formatStreamJSON {
		return
	}
	now := time.Now()
	r.emit(map[string]any{"type": "user", "message": map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "text", "text": "Stop hook feedback:\n[" + condition + "]: " + reason}}},
		"parent_tool_use_id": nil, "session_id": r.sid, "uuid": ccUUID(r.sid, "goal-feedback", reason, ccTime(now)),
		"timestamp": ccTime(now), "isSynthetic": true})
}
