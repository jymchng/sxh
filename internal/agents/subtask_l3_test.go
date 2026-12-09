package agents_test

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// /subtask (agent.fork, Claude Code 2.1.337): the user's task goes to a
// background fork holding the whole conversation; its report comes back
// as the task notification. Nothing to fork before the first message.
func TestAgentForkSubtask(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "first", Match: "^remember SUBMARK-9$", Steps: []fake.ScriptStep{text("noted SUBMARK")}},
		{Name: "child", Match: "Your directive: check the parser tests now$", Steps: []fake.ScriptStep{text("subtask report")}},
		{Name: "child2", Match: "Your directive: check the parser again$", Steps: []fake.ScriptStep{text("second report")}},
		{Name: "notice", Match: "<summary>Agent \"", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	var res struct {
		Started        bool   `json:"started"`
		Refused        string `json:"refused"`
		Name           string `json:"name"`
		Description    string `json:"description"`
		ChildSessionID string `json:"child_session_id"`
	}
	if err := h.c.Do(h.ctx, "agent.fork", map[string]any{"session_id": sid, "task": "check the parser tests now"}, &res); err != nil || res.Started {
		t.Fatalf("before any message: %+v %v", res, err)
	}
	h.waitTurn(sid, h.submit(sid, "remember SUBMARK-9"), "COMPLETED")
	if err := h.c.Do(h.ctx, "agent.fork", map[string]any{"session_id": sid, "task": "check the parser tests now"}, &res); err != nil {
		t.Fatal(err)
	}
	if !res.Started || res.Name != "check-the-parser" || res.Description != "check the parser tests now" || res.ChildSessionID == "" {
		t.Fatalf("agent.fork: %+v", res)
	}
	// The fork runs as a background subagent (Claude Code 2.1.337).
	if all := requestText(h.req("child", 0)); !strings.Contains(all, "remember SUBMARK-9") || !strings.Contains(all, "noted SUBMARK") {
		t.Fatalf("the fork lacks the conversation:\n%s", all)
	}
	h.eventually("notification turn", func() bool { return len(h.d.Fake().RequestsFor("notice")) == 1 })
	// A second subtask with the same words gets a new name.
	var res2 struct {
		Name string `json:"name"`
	}
	if err := h.c.Do(h.ctx, "agent.fork", map[string]any{"session_id": sid, "task": "check the parser again"}, &res2); err != nil || res2.Name != "check-the-parser-2" {
		t.Fatalf("second fork: %+v %v", res2, err)
	}
	// Wait for the second background fork to report before the daemon stops.
	h.req("notice", 1)
}
