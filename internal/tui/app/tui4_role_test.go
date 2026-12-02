package app

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// LAUNCH --role: an observer cannot submit (the composer says why); a
// controller sees approval panes read only ("Waiting for an approver").
func TestObserverComposerDisabled(t *testing.T) {
	f := newFixture(t, daemonlink.RoleObserver)
	f.mustContain("attached as observer · read only")
	f.typeText("hello")
	f.key("enter")
	if n := len(f.link.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("observer submitted %d turn(s)", n)
	}
}

func TestControllerSeesApprovalReadOnly(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	start := f.clock.Now()
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "turn-1", "status": state.TurnRunning}))
	call := f.ev("message.created", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("it-2", "turn-1", state.ItemToolCall, 2, map[string]any{"call_id": "call-1", "name": "execute_shell", "arguments": map[string]any{"command": "ls -la"}})
	perm := f.ev("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "execute_shell", "operation": "execute", "state": "PENDING", "expires_at": start.Add(10 * time.Minute).UnixNano()})
	f.emit(call, perm, f.ev("turn.completed", map[string]any{"turn_id": "turn-1", "status": state.TurnWaitingForApproval}))
	scr := f.screen()
	if !strings.Contains(scr, "Waiting for an approver") || !strings.Contains(scr, "controller") {
		t.Fatalf("controller pane:\n%s", scr)
	}
	f.key("enter")
	if n := len(f.link.CallsTo("permission.decide")); n != 0 {
		t.Fatalf("controller decided %d approval(s)", n)
	}
}
