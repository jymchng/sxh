package app

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// runTurn drives a full turn: submit → started → streamed reply → tool
// call → approval → approve → result → completed.
func TestFlowSubmitStreamToolApprove(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.checkFrame()
	if !strings.Contains(f.screen(), "? for shortcuts") {
		t.Fatalf("idle footer missing:\n%s", f.screen())
	}

	f.typeText("list the files here")
	f.key("enter")
	subs := f.link.CallsTo("turn.submit")
	if len(subs) != 1 || subs[0].Args[1] != "list the files here" {
		t.Fatalf("turn.submit calls = %+v", subs)
	}
	scr := f.screen()
	if !strings.Contains(scr, "❯ list the files here") || !strings.Contains(scr, "esc to interrupt") {
		t.Fatalf("optimistic prompt / spinner missing:\n%s", scr)
	}

	start := f.clock.Now()
	turn := map[string]any{"turn_id": "turn-1"}
	ev := f.ev("turn.started", turn)
	ev.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: "list the files here", Status: state.TurnRunning, StartedAt: &start, CreatedAt: start}
	user := f.ev("message.created", map[string]any{"item_id": "it-1", "turn_id": "turn-1", "type": state.ItemUser})
	user.Item = item("it-1", "turn-1", state.ItemUser, 1, map[string]any{"text": "list the files here"})
	f.emit(ev, user)
	f.emit(f.eph("message.delta", map[string]any{"turn_id": "turn-1", "delta": "I'll list "}))
	f.emit(f.eph("message.delta", map[string]any{"turn_id": "turn-1", "delta": "the files.\n"}))
	f.advance(3 * time.Second)
	scr = f.screen()
	for _, want := range []string{"❯ list the files here", "I'll list the files.", "  esc to interrupt"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
	// The spinner row stays under the text while it streams (Claude Code
	// 2.1.358, live: docs/cc-parity/captures/cc-2.1.358/terminal-5).
	if !strings.Contains(scr, "Tailing…") {
		t.Fatalf("no spinner row while text streams:\n%s", scr)
	}
	// The interrupt hint is a footer segment (design §4.4), and the idle
	// "? for shortcuts" hint is gone while the turn runs.
	if foot := lastLine(scr); !strings.Contains(foot, "esc to interrupt") || strings.Contains(scr, "? for shortcuts") {
		t.Fatalf("footer while running = %q:\n%s", foot, scr)
	}
	f.checkFrame()

	call := f.ev("message.created", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("it-2", "turn-1", state.ItemToolCall, 2, map[string]any{"call_id": "call-1", "name": "Bash", "arguments": map[string]any{"command": "ls -la"}})
	perm := f.ev("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "Bash", "operation": "execute", "state": "PENDING", "expires_at": start.Add(10 * time.Minute).UnixNano()})
	status := f.ev("turn.completed", map[string]any{"turn_id": "turn-1", "status": state.TurnWaitingForApproval})
	f.emit(call, perm, status)
	scr = f.screen()
	for _, want := range []string{"Running ls -la", "Bash command", "ls -la", "Do you want to proceed?", "❯ 1. Yes", "2. No", "tab to amend · esc to cancel"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("permission pane missing %q:\n%s", want, scr)
		}
	}
	f.checkFrame()

	f.key("enter")
	dec := f.link.CallsTo("permission.decide")
	if len(dec) != 1 || dec[0].Args[0] != "ap-1" || !dec[0].Args[1].(daemonlink.Decision).Approve {
		t.Fatalf("decide calls = %+v", dec)
	}
	approved := f.ev("permission.approved", map[string]any{"approval_id": "ap-1", "state": "APPROVED", "resolved_by": f.link.ClientID()})
	f.emit(approved)
	if strings.Contains(f.screen(), "Do you want to proceed?") {
		t.Fatalf("pane should close after approval:\n%s", f.screen())
	}

	res := f.ev("message.created", map[string]any{"item_id": "it-3", "turn_id": "turn-1", "type": state.ItemToolResult})
	res.Item = item("it-3", "turn-1", state.ItemToolResult, 3, map[string]any{"call_id": "call-1", "output": map[string]any{"output": "a.txt\nb.txt\nc.txt\nd.txt\ne.txt", "is_error": false}})
	reply := f.ev("message.created", map[string]any{"item_id": "it-4", "turn_id": "turn-1", "type": state.ItemAssistant})
	reply.Item = item("it-4", "turn-1", state.ItemAssistant, 4, map[string]any{"text": "There are **five** files."})
	f.advance(2 * time.Second)
	end := f.clock.Now()
	done := f.ev("turn.completed", map[string]any{"turn_id": "turn-1", "status": state.TurnCompleted})
	done.Turn = &state.Turn{ID: "turn-1", Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &end}
	f.emit(res, reply, done)
	scr = f.screen()
	// The finished listing folds into a group (REND-24).
	for _, want := range []string{"  Listed 1 directory\n", "There are five files.", "for 5s", "? for shortcuts"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("final screen missing %q:\n%s", want, scr)
		}
	}
	if strings.Contains(scr, "esc to interrupt") {
		t.Fatalf("spinner still visible after completion:\n%s", scr)
	}
	f.checkFrame()
	t.Log("\n" + scr)
}
