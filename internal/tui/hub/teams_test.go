package hub

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// The lead's screens in Claude Code 2.1.339's teams capture (parity
// scenario teams.tui):
//
//	● Agent(Look around)
//
//	● Teammate started.
//
//	● Teammate @mate finished
//	  Mate report: all quiet.
//
//	  ● main
//	  ◯ mate  Look around                                     idle
func TestTeammateRowsAsClaudeCode(t *testing.T) {
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.item("u", "t1", state.ItemUser, map[string]any{"text": "start a teammate"})
	f.item("c", "t1", state.ItemToolCall, map[string]any{"call_id": "k1", "name": "Agent",
		"arguments": map[string]any{"description": "Look around", "name": "mate", "prompt": "look"}})
	f.ev("subagent.started", map[string]any{"child_session_id": "ch", "call_id": "k1", "turn_id": "t1", "description": "Look around",
		"background": true, "teammate": true, "name": "mate", "team_name": "session-1", "color": "blue", "model": "claude-opus-5-5"}, nil, nil)
	f.item("r", "t1", state.ItemToolResult, map[string]any{"call_id": "k1", "output": map[string]any{"output": "Spawned successfully.",
		"data": map[string]any{"teammate": true, "name": "mate", "status": "running"}}})
	f.item("a", "t1", state.ItemAssistant, map[string]any{"text": "Teammate started."})
	f.turn("t1", nil, state.TurnCompleted)
	f.ev("subagent.completed", map[string]any{"child_session_id": "ch", "call_id": "k1", "status": "completed"}, nil, nil)

	mail := `Another Claude session sent a message:
<teammate-message teammate_id="mate" color="blue">
{"type":"idle_notification","from":"mate","timestamp":"2026-12-10T10:00:00.000Z","idleReason":"available","result":"Mate report: all quiet.\nSecond line."}
</teammate-message>`
	meta := map[string]string{"source": "message", "trigger": "teammate_message", "from": "mate"}
	f.turn("t2", meta, state.TurnRunning)
	f.item("u2", "t2", state.ItemUser, map[string]any{"text": mail})
	f.item("a2", "t2", state.ItemAssistant, map[string]any{"text": "Lead saw the teammate go idle."})
	f.turn("t2", meta, state.TurnCompleted)

	out := f.render(100, false)
	for _, bad := range []string{"Backgrounded agent", "claude-opus-5-5", "Another Claude session", "Waiting for", "✻"} {
		if strings.Contains(out, bad) {
			t.Errorf("shows %q:\n%s", bad, out)
		}
	}
	if !strings.Contains(out, "● Agent(Look around)\n") || !strings.Contains(out, "● Teammate @mate finished\n  Mate report: all quiet.…\n") {
		t.Fatalf("teammate rows:\n%s", out)
	}
	if d := f.render(100, true); !strings.Contains(d, "  Mate report: all quiet.\n  Second line.") {
		t.Fatalf("detailed mail:\n%s", d)
	}
	rows := panelAt(f, 0, 100, 5, "", -1)
	if len(rows) != 2 || !strings.HasPrefix(rows[1], "  ◯ mate  Look around") || !strings.HasSuffix(rows[1], "idle") {
		t.Fatalf("panel rows:\n%s", strings.Join(rows, "\n"))
	}
}
