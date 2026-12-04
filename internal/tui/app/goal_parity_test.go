package app

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Claude Code prints "Goal set: <condition>" once, for the /goal prompt.
// A message the user queued during the goal's turn and that was taken at
// a tool round (delivered mid_turn) is the user's prompt, not another
// "Goal set:" line.
func TestGoalSetOnlyForTheGoalPrompt(t *testing.T) {
	f := tui5Fixture(t)
	start := f.clock.Now()
	meta := map[string]string{"source": "system", "trigger": "goal_start"}
	st := f.ev("turn.started", map[string]any{"turn_id": "turn-g"})
	st.Turn = &state.Turn{ID: "turn-g", SessionID: "ses-1", Status: state.TurnRunning, StartedAt: &start, CreatedAt: start, Metadata: meta}
	u := f.ev("message.created", map[string]any{"item_id": "g-u", "turn_id": "turn-g", "type": state.ItemUser})
	u.Item = item("g-u", "turn-g", state.ItemUser, 1, map[string]any{"text": "Work toward this goal and stop when it is met: all tests pass"})
	mid := f.ev("message.created", map[string]any{"item_id": "g-m", "turn_id": "turn-g", "type": state.ItemUser})
	mid.Item = item("g-m", "turn-g", state.ItemUser, 2, map[string]any{"text": "use subagents", "delivered": "mid_turn", "queued_turn_id": "turn-q"})
	steer := f.ev("message.created", map[string]any{"item_id": "g-s", "turn_id": "turn-g", "type": state.ItemUser})
	steer.Item = item("g-s", "turn-g", state.ItemUser, 3, map[string]any{"text": "thank you", "steered": true, "input_id": "in_1"})
	f.emit(st, u, mid, steer)
	f.advance(10 * time.Millisecond)
	f.has("Goal set: all tests pass", "use subagents", "thank you")
	f.lacks("Goal set: use subagents")
	f.lacks("Goal set: thank you")
}

// A turn that could not finish pauses the goal (it is not cleared), with
// Claude Code's notice.
func TestGoalPausedNotice(t *testing.T) {
	f := tui5Fixture(t)
	startTurn(f, "turn-1", "go", 1)
	f.emit(f.ev("goal.set", map[string]any{"condition": "all tests pass"}))
	f.emit(f.ev("goal.paused", map[string]any{"turn_id": "turn-1", "condition": "all tests pass", "reason": "provider 500", "cause": "turn_error"}))
	completeTurn(f, "turn-1")
	f.advance(10 * time.Millisecond)
	f.has("Goal paused · the last turn could not finish · send a message to continue")
	f.lacks("Goal cleared")
}

// /goal clear after an interrupted turn whose queued message left an
// empty queued turn behind still prints "Goal cleared: <condition>": the
// mark goes to the newest turn on screen, not to the item-less queued
// turn.
func TestGoalClearedAfterInterruptWithQueuedTurn(t *testing.T) {
	f := tui5Fixture(t)
	startTurn(f, "turn-1", "go", 1)
	f.emit(f.ev("goal.set", map[string]any{"condition": "all tests pass"}))
	q := f.ev("turn.queued", map[string]any{"turn_id": "turn-q", "position": 1})
	q.Turn = &state.Turn{ID: "turn-q", SessionID: "ses-1", Status: state.TurnQueued, CreatedAt: f.clock.Now()}
	f.emit(q)
	completeTurn(f, "turn-1")
	f.emit(f.ev("goal.cleared", map[string]any{"condition": "all tests pass", "reason": "user"}))
	f.advance(10 * time.Millisecond)
	f.has("Goal cleared: all tests pass")
}
