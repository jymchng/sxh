package app

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

const goalRowsCond = "the file counter.txt contains the number 3 (rule for the agent: raise the number by exactly 1 per turn, then end the turn at once)"

// goalTurn is one turn of a goal run: the prompt the daemon sent
// (trigger goal_start or goal_continue), the agent's answer, and the end
// of the turn after took.
func goalTurn(f *fixture, id, trigger, prompt, answer string, took time.Duration, seq int64) {
	meta := map[string]string{"source": "system", "trigger": trigger}
	noticeTurn(f, id, prompt, meta, seq)
	msg := f.ev("message.created", map[string]any{"item_id": id + "-a", "turn_id": id, "type": state.ItemAssistant})
	msg.Item = item(id+"-a", id, state.ItemAssistant, seq+1, map[string]any{"text": answer})
	f.emit(msg)
	start := f.clock.Now()
	f.advance(took)
	end := f.clock.Now()
	ev := f.ev("turn.completed", map[string]any{"turn_id": id})
	ev.Turn = &state.Turn{ID: id, SessionID: "ses-1", Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &end, CreatedAt: start, Metadata: meta}
	f.emit(ev)
}

// goalRowsRun is a goal that is not met after its first two turns and
// achieved after the third, 65 s after it was set (the run captured from
// Claude Code 2.1.337, docs/cc-parity/captures/goal-rows).
func goalRowsRun(f *fixture) {
	verdict := func(turn string, met bool, reason string) {
		f.emit(f.ev("goal.evaluated", map[string]any{"turn_id": turn, "condition": goalRowsCond, "met": met, "reason": reason,
			"iteration": 1, "usage": map[string]any{"input_tokens": 100, "output_tokens": 11}}))
	}
	f.emit(f.ev("goal.set", map[string]any{"condition": goalRowsCond}))
	goalTurn(f, "turn-1", "goal_start", "Work toward this goal and stop when it is met: "+goalRowsCond, "Incremented counter.txt from 0 to 1.", 28*time.Second, 1)
	verdict("turn-1", false, "The transcript says, “Incremented `counter.txt` from 0 to 1,” so it does not show the file containing 3.")
	f.advance(2 * time.Second)
	goalTurn(f, "turn-2", "goal_continue", "Continue toward the goal: "+goalRowsCond+". Evaluator: not yet", "Incremented counter.txt from 1 to 2.", 14*time.Second, 3)
	verdict("turn-2", false, "The transcript says, “Incremented `counter.txt` from 1 to 2,” so it does not show the file containing 3.")
	f.advance(2 * time.Second)
	goalTurn(f, "turn-3", "goal_continue", "Continue toward the goal: "+goalRowsCond+". Evaluator: not yet", "Incremented counter.txt from 2 to 3.", 17*time.Second, 5)
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "turn-3", "input_tokens": 500, "output_tokens": 120}))
	verdict("turn-3", true, "The transcript shows the edit changed `counter.txt` from `2` to `3`, followed by “Incremented `counter.txt` from 2 to 3.”")
	f.advance(2 * time.Second)
	f.emit(f.ev("goal.achieved", map[string]any{"turn_id": "turn-3", "condition": goalRowsCond,
		"reason": "The transcript shows the edit changed `counter.txt` from `2` to `3`, followed by “Incremented `counter.txt` from 2 to 3.”",
		"turns":  3, "duration_ms": 65000}))
}

// BG-31: the /goal status rows of the transcript, and with the detailed
// transcript (Ctrl+O) their `Goal:` and `Reason:` lines.
func TestGoalRowsGolden(t *testing.T) {
	tui5Golden(t, "goal-rows", goalRowsRun)
	tui5Golden(t, "goal-rows-detailed", func(f *fixture) {
		goalRowsRun(f)
		f.key("ctrl+o")
	})
}
