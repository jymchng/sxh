package agents_test

import (
	"slices"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// D347-19 (Claude Code 2.1.347): /rewind stops the agents that the
// removed messages started; an agent started before the rewind point
// keeps running.
func TestRewindStopsAgentsOfRemovedMessages(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "keep", Match: "^keep$", Steps: []fake.ScriptStep{calls(taskCall("c1", "kept", "KEPT", true)), text("spawned")}},
		{Name: "drop", Match: "^drop$", Steps: []fake.ScriptStep{calls(taskCall("c2", "dropped", "DROPPED", true)), text("spawned")}},
		{Name: "kept", Match: "^KEPT$", Steps: []fake.ScriptStep{{Text: []string{"kept"}, Hold: "kept-hold"}}},
		{Name: "dropped", Match: "^DROPPED$", Steps: []fake.ScriptStep{{Text: []string{"dropped"}, Hold: "drop-hold"}}},
		{Name: "any", Match: ".", Steps: []fake.ScriptStep{text("ok")}},
	}})
	defer h.d.Fake().Release("kept-hold")
	defer h.d.Fake().Release("drop-hold")
	p := h.session("parent", "admin")
	h.waitTurn(p, h.submit(p, "keep"), "COMPLETED")
	if err := h.d.Fake().WaitHeld(h.ctx, "kept-hold"); err != nil {
		t.Fatal(err)
	}
	dropTurn := h.submit(p, "drop")
	h.waitTurn(p, dropTurn, "COMPLETED")
	if err := h.d.Fake().WaitHeld(h.ctx, "drop-hold"); err != nil {
		t.Fatal(err)
	}
	kids := h.children(p)
	if len(kids) != 2 {
		t.Fatalf("children %v", kids)
	}
	var res struct {
		AgentsStopped []string `json:"agents_stopped"`
	}
	if err := h.c.Do(h.ctx, "session.rewind", map[string]any{"session_id": p, "to_turn_id": dropTurn, "mode": "conversation", "position": "before"}, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.AgentsStopped) != 1 {
		t.Fatalf("stopped %v", res.AgentsStopped)
	}
	dropped := res.AgentsStopped[0]
	if !slices.Contains(kids, dropped) {
		t.Fatalf("stopped %s, not a child %v", dropped, kids)
	}
	for _, k := range kids {
		s, err := h.d.App.SessionGet(h.ctx, k)
		if err != nil {
			t.Fatal(err)
		}
		if k == dropped && s.Name != "dropped" || k != dropped && s.Name != "kept" {
			t.Fatalf("session %s (%s) stopped=%v", k, s.Name, k == dropped)
		}
	}
}
