package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// TestSummaryAfterAWakeUpCountsTheWait: a turn that ended with a
// background agent running reads `Waiting for 1 background agent to
// finish`; the row after the turn the agent's end starts counts from
// that first turn's start, the wait included (Claude Code 2.1.358,
// live). A prompt of the user after such a turn starts its own count.
func TestSummaryAfterAWakeUpCountsTheWait(t *testing.T) {
	m, f := finishedTurn(t)
	f.call("T1", "k1", "Agent", map[string]any{"description": "Count lines", "run_in_background": true})
	f.durable("subagent.started", map[string]any{"child_session_id": "ch", "call_id": "k1", "turn_id": "T1", "description": "Count lines", "background": true})
	f.tick(2 * time.Second)
	f.finish("T1", state.TurnCompleted, "")
	f.tick(9 * time.Second)
	f.sync(f.durable("subagent.completed", map[string]any{"child_session_id": "ch", "status": "completed"}))
	start := func(id, trigger string) {
		f.seq++
		at := f.at
		turn := &state.Turn{ID: id, SessionID: "S1", Input: "x", Status: state.TurnRunning, StartedAt: &at, CreatedAt: at, UpdatedAt: at}
		if trigger != "" {
			turn.Metadata = map[string]string{"trigger": trigger, "source": "subagent"}
		}
		f.apply(state.Event{
			Envelope: events.Envelope{Type: "turn.started", Sequence: f.seq, Payload: mustJSON(f.t, map[string]any{"turn_id": id})},
			Turn:     turn,
		})
	}
	start("T2", "task_notification")
	f.assistant("T2", "The agent is done.")
	f.tick(time.Second)
	f.finish("T2", state.TurnCompleted, "")
	scr := screenText(m, f.s, 100, 24, opts())
	if !strings.Contains(scr, "Waiting for 1 background agent to finish") || !strings.Contains(scr, " for 12s · done ") {
		t.Fatalf("the row after the wake-up turn counts 2 s + 9 s + 1 s:\n%s", scr)
	}
	// A prompt typed after a turn that left an agent running counts
	// from its own start.
	m, f = finishedTurn(t)
	f.call("T1", "k1", "Agent", map[string]any{"description": "Count lines", "run_in_background": true})
	f.durable("subagent.started", map[string]any{"child_session_id": "ch", "call_id": "k1", "turn_id": "T1", "description": "Count lines", "background": true})
	f.tick(2 * time.Second)
	f.finish("T1", state.TurnCompleted, "")
	f.tick(9 * time.Second)
	f.sync(f.durable("subagent.completed", map[string]any{"child_session_id": "ch", "status": "completed"}))
	start("T2", "")
	f.assistant("T2", "An answer.")
	f.tick(time.Second)
	f.finish("T2", state.TurnCompleted, "")
	if scr := screenText(m, f.s, 100, 24, opts()); !strings.Contains(scr, " for 1s · done ") {
		t.Fatalf("a typed prompt counts its own turn:\n%s", scr)
	}
}
