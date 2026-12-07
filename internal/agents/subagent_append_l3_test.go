package agents_test

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// CONF-143: --append-subagent-system-prompt (session config
// subagent_append_system_prompt) ends the system prompt of the
// session's subagents, not the session's own.
func TestSubagentAppendSystemPrompt(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "find the answer", "CHILD find the answer", false)),
			text("done"),
		}},
		{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{text("42")}},
	}})
	sid := h.session("p", "controller")
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": sid, "subagent_append_system_prompt": "SUBAGENT RULE: be brief."}, nil); err != nil {
		t.Fatal(err)
	}
	tid := h.submit(sid, "delegate")
	h.waitTurn(sid, tid, "COMPLETED")
	child := h.d.Fake().RequestsFor("child")
	parent := h.d.Fake().RequestsFor("parent")
	if len(child) == 0 || len(parent) == 0 {
		t.Fatal("no requests")
	}
	if !strings.HasSuffix(strings.TrimSpace(child[0].System), "SUBAGENT RULE: be brief.") {
		t.Fatalf("subagent system prompt:\n%s", child[0].System)
	}
	if strings.Contains(parent[0].System, "SUBAGENT RULE") {
		t.Fatal("the parent got the subagent text")
	}
}
