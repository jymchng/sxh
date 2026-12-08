package agents_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// agent.background (BG-06, AGENT-02): a client moves a running foreground
// child to the background; the parent's task call returns at once, its
// turn goes on, and the parent is notified when the child finishes.
// agent.foreground (AGENT-07 `f`) brings a background child forward for
// every client; both are durable events in the parent and need the
// controller role.
func TestAgentBackgroundAndForeground(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^fg$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "slow job", "SLOW go", false)),
			text("parent went on"),
		}},
		{Name: "child", Match: "^SLOW", Steps: []fake.ScriptStep{{Text: []string{"slow result"}, Hold: "slow"}}},
		{Name: "notice", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.headlessSession("p", "controller")
	tid := h.submit(sid, "fg")
	ctx, cancel := context.WithTimeout(h.ctx, 20*time.Second)
	defer cancel()
	if err := h.d.Fake().WaitHeld(ctx, "slow"); err != nil {
		t.Fatal(err)
	}
	child := h.children(sid)[0]

	// An observer may not move it.
	obs := h.d.Client(t)
	if _, err := obs.SessionAttach(h.ctx, sid, "observer"); err != nil {
		t.Fatal(err)
	}
	if _, err := obs.AgentBackground(h.ctx, child); rpcCode(err) != -32004 {
		t.Fatalf("observer agent.background: %v", err)
	}
	// Foregrounding a foreground child changes nothing.
	if r, err := h.c.AgentForeground(h.ctx, child); err != nil || r.Moved || r.Background {
		t.Fatalf("foreground of a foreground child: %+v %v", r, err)
	}

	res, err := h.c.AgentBackground(h.ctx, child)
	if err != nil || !res.Moved || !res.Background || res.Status != "running" {
		t.Fatalf("agent.background: %+v %v", res, err)
	}
	h.waitTurn(sid, tid, "COMPLETED") // the parent did not wait for the held child
	reqs := h.d.Fake().RequestsFor("parent")
	if got := toolResultText(reqs[1].Messages[len(reqs[1].Messages)-1]); !strings.HasPrefix(got, "Async agent launched successfully.") {
		t.Fatalf("task result after agent.background: %q", got)
	}
	if again, err := h.c.AgentBackground(h.ctx, child); err != nil || again.Moved {
		t.Fatalf("second agent.background: %+v %v", again, err)
	}
	if ev := h.events(sid, "subagent.backgrounded"); len(ev) != 1 || payload(ev[0])["child_session_id"] != child {
		t.Fatalf("subagent.backgrounded %v", ev)
	}

	// Now a background child: foreground it.
	fg, err := h.c.AgentForeground(h.ctx, child)
	if err != nil || !fg.Moved || fg.Background {
		t.Fatalf("agent.foreground: %+v %v", fg, err)
	}
	if root, err := h.c.SessionTree(h.ctx, sid); err != nil || !root.Children[0].Foreground {
		t.Fatalf("tree after foreground: %+v %v", root, err)
	}
	if ev := h.events(sid, "subagent.foregrounded"); len(ev) != 1 {
		t.Fatalf("subagent.foregrounded %v", ev)
	}

	// The child finishes: one completion, one notification turn.
	h.d.Fake().Release("slow")
	h.eventually("completion notice", func() bool { return len(h.d.Fake().RequestsFor("notice")) == 1 })
	done := h.events(sid, "subagent.completed")
	if len(done) != 1 || payload(done[0])["background"] != true {
		t.Fatalf("completed %v", done)
	}
	if root, _ := h.c.SessionTree(h.ctx, sid); root.Children[0].Foreground {
		t.Fatal("a finished child is still foreground")
	}
	if r, err := h.c.AgentBackground(h.ctx, child); err != nil || r.Moved || r.Status != "completed" {
		t.Fatalf("agent.background on a finished child: %+v %v", r, err)
	}
	if _, err := h.c.AgentBackground(h.ctx, sid); err == nil {
		t.Fatal("agent.background on a primary session accepted")
	}
}
