package app

import (
	"testing"
	"time"
)

// BG-06, KEY-06: Ctrl+B with a foreground child agent running (and no
// shell) calls agent.background for that child; the gate closed says so.
func TestCtrlBBackgroundsForegroundAgent(t *testing.T) {
	f := tui5Fixture(t, append(append([]string{}, tui5Features...), "agent_background")...)
	f.route(router{"agent.background": okv(map[string]any{"session_id": "ses-c2", "backgrounded": true, "status": "running"})})
	subagents(f) // c1 runs in the background, c2 in the foreground
	f.key("ctrl+b")
	if p := f.lastCall("agent.background"); p["session_id"] != "ses-c2" || len(f.link.CallsTo("agent.background")) != 1 {
		t.Fatalf("agent.background: %+v", p)
	}
	f.advance(10 * time.Millisecond)
	f.has("Moved to the background")
	// The event marks the child as a background run: nothing left to move.
	f.emit(f.ev("subagent.backgrounded", map[string]any{"child_session_id": "ses-c2", "call_id": "c2", "turn_id": "turn-1"}))
	if c := f.m.s.Agents().ForCall("c2"); c == nil || !c.Background {
		t.Fatalf("child after subagent.backgrounded: %+v", c)
	}
	f.key("ctrl+b")
	if n := len(f.link.CallsTo("agent.background")); n != 1 {
		t.Fatalf("a second ctrl+b called agent.background again (%d)", n)
	}
	f.has("No shell command or agent is running in the foreground")

	// A daemon without agent.background.
	g := tui5Fixture(t)
	subagents(g)
	g.key("ctrl+b")
	g.has("Backgrounding needs daemon support (agent_background)")
}
