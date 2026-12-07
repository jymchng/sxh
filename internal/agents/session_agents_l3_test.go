package agents_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// CONF-146: --agents (session config agents) defines agent types for
// the session's task tool, with their own system prompt.
func TestSessionAgents(t *testing.T) {
	h := start(t)
	args, _ := json.Marshal(map[string]any{"description": "review", "prompt": "CHILD review it", "subagent_type": "reviewer"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "c1", Name: "task", Args: args}),
			text("done"),
		}},
		{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{text("looks fine")}},
	}})
	sid := h.session("p", "controller")
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": sid,
		"agents": `{"reviewer": {"description": "Reviews code", "prompt": "You are a strict code reviewer."}}`}, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": sid, "agents": `{"x": {"prompt": "p"}}`}, nil); err == nil {
		t.Fatal("an agent without description was accepted")
	}
	tid := h.submit(sid, "delegate")
	h.waitTurn(sid, tid, "COMPLETED")
	parent := h.d.Fake().RequestsFor("parent")
	child := h.d.Fake().RequestsFor("child")
	if len(child) == 0 || !strings.Contains(child[0].System, "You are a strict code reviewer.") {
		t.Fatalf("child requests %d", len(child))
	}
	found := false
	for _, tl := range parent[0].Tools {
		if tl.Name == "task" && strings.Contains(tl.Description, "reviewer") {
			found = true
		}
	}
	if !found {
		t.Fatal("the task tool does not list the reviewer agent")
	}
}
