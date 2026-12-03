package agents_test

import (
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// HUB-12: session.terminate stops a session for good: the running and
// queued turns are cancelled, a background child is terminated with it,
// its processes stop, the session is COMPLETED and refuses new turns, and
// a second call is a no-op.
func TestSessionTerminate(t *testing.T) {
	h := start(t)
	caps, err := h.c.Capabilities(h.ctx)
	if err != nil || !caps.Has("session_terminate") || !caps.HasMethod("session.terminate") {
		t.Fatalf("runtime.capabilities lacks session_terminate (%v)", err)
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "spawn", Match: "^spawn$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "kid", "KID", true)), text("spawned"),
		}},
		{Name: "kid", Match: "^KID$", Steps: []fake.ScriptStep{{Text: []string{"kid"}, Hold: "kid-hold"}}},
		{Name: "work", Match: "^work$", Steps: []fake.ScriptStep{{Text: []string{"x"}, Hold: "work-hold"}}},
		{Name: "any", Match: ".", Steps: []fake.ScriptStep{text("ok")}},
	}})
	p := h.session("parent", "admin")
	h.waitTurn(p, h.submit(p, "spawn"), "COMPLETED")
	kids := h.children(p)
	if len(kids) != 1 {
		t.Fatalf("children %v", kids)
	}
	if err := h.d.Fake().WaitHeld(h.ctx, "kid-hold"); err != nil {
		t.Fatal(err)
	}
	work := h.submit(p, "work")
	if err := h.d.Fake().WaitHeld(h.ctx, "work-hold"); err != nil {
		t.Fatal(err)
	}
	later, err := h.c.TurnSubmitWith(h.ctx, p, "later", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	proc, err := h.c.ProcessStart(h.ctx, p, "sleep 60", client.ProcessStartOptions{})
	if err != nil {
		t.Fatal(err)
	}

	res, err := h.c.SessionTerminate(h.ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Terminated || res.Status != "COMPLETED" || res.CancelledTurns != 2 || len(res.Children) != 1 || res.Children[0] != kids[0] {
		t.Fatalf("terminate result %+v", res)
	}
	h.waitTurn(p, work, "CANCELLED")
	h.waitTurn(p, later.ID, "CANCELLED")
	h.waitTurn(kids[0], h.lastTurn(kids[0]), "CANCELLED")
	for _, id := range []string{p, kids[0]} {
		s, err := h.d.App.SessionGet(h.ctx, id)
		if err != nil || s.Status.String() != "COMPLETED" || s.CurrentTurnID != "" {
			t.Fatalf("session %s after terminate: %+v %v", id, s, err)
		}
		if len(h.events(id, "session.terminated")) != 1 {
			t.Fatalf("session %s: no session.terminated", id)
		}
	}
	h.eventually("process stopped", func() bool {
		pr, err := h.c.ProcessGet(h.ctx, proc.ID)
		return err == nil && pr.Status != "running"
	})
	if _, err := h.c.TurnSubmitWith(h.ctx, p, "more", client.SubmitOptions{}); err == nil {
		t.Fatal("a terminated session accepted a turn")
	}
	again, err := h.c.SessionTerminate(h.ctx, p)
	if err != nil || again.Terminated {
		t.Fatalf("second terminate: %+v %v", again, err)
	}
	// Archive still works on a terminated session.
	if _, err := h.d.App.SessionArchive(h.ctx, p); err != nil {
		t.Fatal(err)
	}
	h.d.Fake().Release("kid-hold")
	h.d.Fake().Release("work-hold")
}
