package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Claude Code's Esc and Ctrl+C table (2.1.337 avo/JH; live 2.1.346,
// docs/cc-parity/captures/cc-2.1.346/esc-ctrlc-table).

// runningChildView views the background child while it runs a turn.
func runningChildView(t *testing.T) *fixture {
	t.Helper()
	f := tui5Fixture(t)
	f.route(router{"session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}})})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	subagents(f)
	f.link.Snap.Cursor = 1000
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
		if id == "ses-1" {
			return f.link.Snap, nil
		}
		s := childSnapshot(id)
		s.Turns[0].Status = state.TurnRunning
		return s, nil
	}
	f.run(f.m.viewChild("ses-c1"), 0)
	if f.m.s.ID() != "ses-c1" || f.m.s.ActiveTurn() == nil {
		t.Fatalf("not viewing a running child: %s", f.m.s.ID())
	}
	return f
}

// f1, f2: Esc stops the viewed agent and the view stays; Esc on an agent
// that does not run returns to main.
func TestEscStopsTheViewedAgentThenReturnsToMain(t *testing.T) {
	f := runningChildView(t)
	f.key("esc")
	if c := f.link.CallsTo("turn.cancel"); len(c) != 1 || c[0].Args[0] != "ses-c1" {
		t.Fatalf("turn.cancel calls = %+v", c)
	}
	if f.m.s.ID() != "ses-c1" || childView(f.m) == nil {
		t.Fatalf("esc on a running agent left its view: %s", f.m.s.ID())
	}

	g := childViewFixture(t, nil) // the child's turn is over
	g.key("esc")
	if g.m.s.ID() != "ses-1" || childView(g.m) != nil {
		t.Fatalf("esc on a stopped agent did not return to main: %s", g.m.s.ID())
	}
	if n := len(g.link.CallsTo("turn.cancel")); n != 0 {
		t.Fatalf("returning to main cancelled a turn (%d)", n)
	}

	// A draft keeps its own Esc.
	h := childViewFixture(t, nil)
	h.typeText("draft")
	h.key("esc")
	if h.m.s.ID() != "ses-c1" || h.m.comp.Value() != "draft" {
		t.Fatalf("esc with a draft: view %s, draft %q", h.m.s.ID(), h.m.comp.Value())
	}
}

// g1, g2: Ctrl+C stops the viewed agent and returns to main, without
// arming exit; the next Ctrl+C arms it.
func TestCtrlCStopsTheViewedAgentAndReturnsToMain(t *testing.T) {
	f := runningChildView(t)
	f.key("ctrl+c")
	if c := f.link.CallsTo("turn.cancel"); len(c) != 1 || c[0].Args[0] != "ses-c1" {
		t.Fatalf("turn.cancel calls = %+v", c)
	}
	if f.m.s.ID() != "ses-1" || childView(f.m) != nil {
		t.Fatalf("ctrl+c did not return to main: %s", f.m.s.ID())
	}
	if strings.Contains(f.screen(), "again to exit") || f.m.quiting {
		t.Fatalf("ctrl+c in an agent's view armed exit:\n%s", f.screen())
	}

	g := childViewFixture(t, nil)
	g.key("ctrl+c")
	if g.m.s.ID() != "ses-1" || len(g.link.CallsTo("turn.cancel")) != 0 {
		t.Fatalf("ctrl+c on a stopped agent: view %s, cancels %d", g.m.s.ID(), len(g.link.CallsTo("turn.cancel")))
	}
}

// d2: Ctrl+C on the idle session stops the background agents, adds the
// `∷ Background agents stopped` row and arms exit. Esc does nothing (d1).
func TestCtrlCStopsBackgroundAgents(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{"agent.cancel": okv(map[string]any{"cancelled": true}), "session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}})})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	subagents(f)
	completeTurn(f, "turn-1")
	f.key("esc")
	if n := len(f.link.CallsTo("agent.cancel")); n != 0 {
		t.Fatalf("esc stopped background agents (%d)", n)
	}
	f.advance(2 * doublePress)
	f.key("ctrl+c")
	if n := len(f.link.CallsTo("agent.cancel")); n != 2 {
		t.Fatalf("agent.cancel calls = %d", n)
	}
	f.has("∷ "+AgentsStoppedText, "again to exit")
	if strings.Contains(f.screen(), "Stopped 2 agent") {
		t.Fatalf("the ctrl+c form shows the toast:\n%s", f.screen())
	}
	if f.m.quiting {
		t.Fatal("one ctrl+c quit")
	}
	f.key("ctrl+c")
	if !f.m.quiting {
		t.Fatal("the second ctrl+c did not quit")
	}

	// One grouped, passive request when the daemon has agent.cancel_all.
	g := tui5Fixture(t)
	feats := append([]string{"durable_events", "ephemeral_events", "replay", "replay_to_live", "multi_client", "approvals", "tools", string(GateAgentCancelAll)}, tui5Features...)
	g.m.o.Caps = daemonlink.CapabilitiesFrom("0.1.0", append([]string{"agent.cancel_all"}, tui5Methods...), feats)
	g.link.Caps = g.m.o.Caps
	g.route(router{"agent.cancel_all": okv(map[string]any{"session_id": "ses-1"}), "session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}})})
	subagents(g)
	completeTurn(g, "turn-1")
	g.key("ctrl+c")
	if p := g.lastCall("agent.cancel_all"); p == nil || p["passive"] != true {
		t.Fatalf("agent.cancel_all params = %+v", p)
	}
	g.has("∷ " + AgentsStoppedText)

	// A daemon that stored the row itself: the client adds none.
	h := tui5Fixture(t)
	h.m.o.Caps = daemonlink.CapabilitiesFrom("0.1.0", append([]string{"agent.cancel_all"}, tui5Methods...), feats)
	h.link.Caps = h.m.o.Caps
	h.route(router{"agent.cancel_all": okv(map[string]any{"session_id": "ses-1", "row": true}), "session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}})})
	subagents(h)
	completeTurn(h, "turn-1")
	h.key("ctrl+c")
	if h.lastCall("agent.cancel_all") == nil || strings.Contains(h.screen(), AgentsStoppedText) {
		t.Fatalf("a second row beside the daemon's:\n%s", h.screen())
	}
}

// edit-queued-prompts: with no turn running and an empty draft, Esc or
// Ctrl+C takes the queued prompts back into the composer.
func TestEscAndCtrlCEditQueuedPrompts(t *testing.T) {
	for _, k := range []string{"esc", "ctrl+c"} {
		f := tui5Fixture(t)
		f.m.queue = append(f.m.queue, promptInput("first queued"), promptInput("second queued"))
		f.key(k)
		if got := f.m.comp.Value(); got != "first queued\nsecond queued" {
			t.Fatalf("%s: draft = %q", k, got)
		}
		if len(f.m.queue) != 0 {
			t.Fatalf("%s: the queue kept %d prompts", k, len(f.m.queue))
		}
		if strings.Contains(f.screen(), "again to exit") {
			t.Fatalf("%s armed exit", k)
		}
	}
}
