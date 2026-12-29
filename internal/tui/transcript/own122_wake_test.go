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
	// The detailed view has the first turn's own time in place of
	// "Waiting for …" (Claude Code 2.1.358, live, ctrl+o).
	d := opts()
	d.Detailed = true
	if scr := screenText(m, f.s, 100, 40, d); strings.Contains(scr, "Waiting for 1 background agent to finish") || !strings.Contains(scr, " for 2s · done ") {
		t.Fatalf("detailed view:\n%s", scr)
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

// TestSummaryAfterTwoWakeUps: two background agents that end in two
// wake-up turns. The first wake-up turn still waits for the other agent
// and says so; the row after the second counts from the first turn's
// start (Claude Code 2.1.358, live: agents of 0 s and 9 s, `Waiting for 2
// background agents to finish`, `Waiting for 1 background agent to
// finish`, then `Worked for 10s`).
func TestSummaryAfterTwoWakeUps(t *testing.T) {
	m, f := finishedTurn(t)
	for _, id := range []string{"a", "b"} {
		f.call("T1", "k"+id, "Agent", map[string]any{"description": "Agent " + id, "run_in_background": true})
		f.durable("subagent.started", map[string]any{"child_session_id": "ch" + id, "call_id": "k" + id, "turn_id": "T1", "description": "Agent " + id, "background": true})
	}
	f.tick(time.Second)
	f.finish("T1", state.TurnCompleted, "")
	wake := func(id string) {
		f.seq++
		at := f.at
		f.apply(state.Event{
			Envelope: events.Envelope{Type: "turn.started", Sequence: f.seq, Payload: mustJSON(f.t, map[string]any{"turn_id": id})},
			Turn: &state.Turn{ID: id, SessionID: "S1", Input: "x", Status: state.TurnRunning, StartedAt: &at, CreatedAt: at, UpdatedAt: at,
				Metadata: map[string]string{"trigger": "task_notification", "source": "subagent"}},
		})
		f.assistant(id, "Noted "+id+".")
		f.tick(time.Second)
		f.finish(id, state.TurnCompleted, "")
	}
	f.tick(2 * time.Second)
	f.sync(f.durable("subagent.completed", map[string]any{"child_session_id": "cha", "status": "completed"}))
	wake("T2")
	f.tick(7 * time.Second)
	f.sync(f.durable("subagent.completed", map[string]any{"child_session_id": "chb", "status": "completed"}))
	wake("T3")
	scr := screenText(m, f.s, 100, 30, opts())
	if !strings.Contains(scr, "Waiting for 2 background agents to finish") || !strings.Contains(scr, "Waiting for 1 background agent to finish") {
		t.Fatalf("the two waits:\n%s", scr)
	}
	if strings.Count(scr, " · done ") != 1 || !strings.Contains(scr, " for 12s · done ") {
		t.Fatalf("one time row, 1+2+1+7+1 s:\n%s", scr)
	}
}

// A workflow that still runs when a turn ends counts beside the agents
// (Claude Code 2.1.358, live: `Waiting for 1 background agent and 1
// dynamic workflow to finish`; after the turn the agent's end started,
// `Waiting for 1 dynamic workflow to finish`; the row after the
// workflow's own turn counts the whole wait).
func TestSummaryWaitsForWorkflows(t *testing.T) {
	m, f := finishedTurn(t)
	t0 := f.at
	f.call("T1", "k1", "Agent", map[string]any{"description": "Slow helper", "run_in_background": true})
	f.durable("subagent.started", map[string]any{"child_session_id": "ch", "call_id": "k1", "turn_id": "T1", "description": "Slow helper", "background": true})
	f.call("T1", "k2", "Workflow", map[string]any{"script": "x"})
	f.durable("workflow.started", map[string]any{"task_id": "w1", "run_id": "wf_1", "call_id": "k2", "name": "ztuwf", "started_at": t0})
	f.tick(time.Second)
	f.finish("T1", state.TurnCompleted, "")
	f.tick(40 * time.Second)
	f.sync(f.durable("subagent.completed", map[string]any{"child_session_id": "ch", "status": "completed"}))
	start := func(id string) {
		f.seq++
		at := f.at
		f.apply(state.Event{
			Envelope: events.Envelope{Type: "turn.started", Sequence: f.seq, Payload: mustJSON(f.t, map[string]any{"turn_id": id})},
			Turn: &state.Turn{ID: id, SessionID: "S1", Input: "x", Status: state.TurnRunning, StartedAt: &at, CreatedAt: at, UpdatedAt: at,
				Metadata: map[string]string{"trigger": "task_notification", "source": "subagent"}},
		})
	}
	start("T2")
	f.assistant("T2", "The agent is done.")
	f.tick(time.Second)
	f.finish("T2", state.TurnCompleted, "")
	f.tick(3 * time.Second)
	f.sync(f.durable("workflow.ended", map[string]any{"task_id": "w1", "status": "completed", "agent_count": 1, "duration_ms": 45000}))
	start("T3")
	f.assistant("T3", "The workflow is done.")
	f.tick(time.Second)
	f.finish("T3", state.TurnCompleted, "")
	scr := screenText(m, f.s, 100, 30, opts())
	for _, want := range []string{"✻ Waiting for 1 background agent and 1 dynamic workflow to finish\n", "✻ Waiting for 1 dynamic workflow to finish\n", " for 46s · done "} {
		if !strings.Contains(scr, want) {
			t.Errorf("missing %q:\n%s", want, scr)
		}
	}
}

// A prompt typed and answered while an agent of an earlier turn runs
// waits for it too, and the row after the agent's turn counts from that
// prompt (Claude Code 2.1.358, live: `Waiting for 1 background agent to
// finish` under both turns, then `Churned for 42s`). A prompt cancelled
// before any output leaves the turn before it the last one: its
// waiting row is the live one alone.
func TestTypedTurnWaitsForAnEarlierAgent(t *testing.T) {
	m, f := finishedTurn(t)
	f.call("T1", "k1", "Agent", map[string]any{"description": "Slow helper", "run_in_background": true})
	f.durable("subagent.started", map[string]any{"child_session_id": "ch", "call_id": "k1", "turn_id": "T1", "description": "Slow helper", "background": true})
	f.tick(time.Second)
	f.finish("T1", state.TurnCompleted, "")
	start := func(id, trigger string) {
		f.seq++
		at := f.at
		turn := &state.Turn{ID: id, SessionID: "S1", Input: "x", Status: state.TurnRunning, StartedAt: &at, CreatedAt: at, UpdatedAt: at}
		if trigger != "" {
			turn.Metadata = map[string]string{"trigger": trigger, "source": "subagent"}
		}
		f.apply(state.Event{Envelope: events.Envelope{Type: "turn.started", Sequence: f.seq, Payload: mustJSON(f.t, map[string]any{"turn_id": id})}, Turn: turn})
	}
	// Cancelled before any output: no item of the turn is left.
	f.tick(5 * time.Second)
	start("T2", "")
	f.finish("T2", state.TurnCancelled, "")
	if scr := screenText(m, f.s, 100, 24, opts()); strings.Contains(scr, "Waiting for 1 background agent to finish") {
		t.Fatalf("the waiting row of the last turn shown belongs to the live area:\n%s", scr)
	}
	f.tick(5 * time.Second)
	start("T3", "")
	f.assistant("T3", "An answer.")
	f.tick(30 * time.Second)
	f.finish("T3", state.TurnCompleted, "")
	f.tick(11 * time.Second)
	f.sync(f.durable("subagent.completed", map[string]any{"child_session_id": "ch", "status": "completed"}))
	start("T4", "task_notification")
	f.assistant("T4", "The agent is done.")
	f.tick(time.Second)
	f.finish("T4", state.TurnCompleted, "")
	scr := screenText(m, f.s, 100, 30, opts())
	if strings.Count(scr, "Waiting for 1 background agent to finish") != 2 || !strings.Contains(scr, " for 42s · done ") {
		t.Fatalf("both turns wait; the last row counts 30 s + 11 s + 1 s:\n%s", scr)
	}
}
