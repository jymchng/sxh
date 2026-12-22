package agents_test

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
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

// Claude Code: a /subtask fork takes a slot and is never refused by the
// concurrency limit; the model's own Agent call is.
func TestSubtaskIsNeverRefusedByTheLimit(t *testing.T) {
	h := start(t, func(c *config.Config) { c.Agents.MaxParallel = 1 })
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "held job", "HELD go", true)), text("started"),
		}},
		{Name: "more", Match: "^one more$", Steps: []fake.ScriptStep{
			calls(taskCall("c2", "second job", "SECOND go", true)), text("refused"),
		}},
		{Name: "held", Match: "^HELD", Steps: []fake.ScriptStep{{Text: []string{"held done"}, Hold: "held"}}},
		{Name: "fork", Match: "Your directive: look at the tests$", Steps: []fake.ScriptStep{text("fork report")}},
		{Name: "notice", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "spawn"), "COMPLETED")
	h.waitTurn(sid, h.submit(sid, "one more"), "COMPLETED")
	if res := allToolResults(h.d.Fake()); !strings.Contains(res, "Concurrent subagent limit reached: 1 are already running, so this one has not started. Launch it again once one you started has finished, without asking the user first.") {
		t.Fatalf("the model's call was not refused at the limit:\n%s", res)
	}
	var res struct {
		Started bool   `json:"started"`
		Refused string `json:"refused"`
	}
	if err := h.c.Do(h.ctx, "agent.fork", map[string]any{"session_id": sid, "task": "look at the tests"}, &res); err != nil || !res.Started || res.Refused != "" {
		t.Fatalf("/subtask at the limit: %+v %v", res, err)
	}
	h.eventually("the fork reports", func() bool { return len(h.d.Fake().RequestsFor("notice")) >= 1 })
	h.d.Fake().Release("held")
	h.eventually("the held agent reports", func() bool { return len(h.d.Fake().RequestsFor("notice")) >= 2 })
}

// Claude Code's fork rules for the model's Agent call: no fork from a
// fork, no remote fork; with fork mode off (CLAUDE_CODE_FORK_SUBAGENT=0)
// "fork" is no type and the tool's text drops it, while /subtask still
// forks.
func TestForkRules(t *testing.T) {
	forkArgs := func(extra map[string]any) fake.ToolCall {
		a := map[string]any{"description": "fork job", "prompt": "NESTED go", "subagent_type": "fork"}
		for k, v := range extra {
			a[k] = v
		}
		return toolCall("f"+a["prompt"].(string)[:1]+a["description"].(string)[:1], "Agent", a)
	}
	t.Run("nested and remote", func(t *testing.T) {
		h := start(t)
		h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
			{Name: "first", Match: "^hello$", Steps: []fake.ScriptStep{text("hi")}},
			{Name: "parent", Match: "^fork it$", Steps: []fake.ScriptStep{
				calls(toolCall("r1", "Agent", map[string]any{"description": "remote fork", "prompt": "R", "subagent_type": "fork", "isolation": "remote"})),
				calls(toolCall("f1", "Agent", map[string]any{"description": "outer fork", "prompt": "OUTER go", "subagent_type": "fork"})),
				text("forked"),
			}},
			{Name: "child", Match: "Your directive: OUTER go$", Steps: []fake.ScriptStep{calls(forkArgs(nil)), text("outer report")}},
			{Name: "notice", Match: "<summary>Agent \"", Steps: []fake.ScriptStep{text("noted")}},
		}})
		sid := h.session("p", "controller")
		h.waitTurn(sid, h.submit(sid, "hello"), "COMPLETED")
		h.waitTurn(sid, h.submit(sid, "fork it"), "COMPLETED")
		h.eventually("notice", func() bool { return len(h.d.Fake().RequestsFor("notice")) == 1 })
		res := allToolResults(h.d.Fake())
		for _, want := range []string{
			"Fork cannot use isolation: \"remote\" — a remote session cannot inherit the conversation context. Omit isolation (or use \"worktree\"), or spawn a named agent type for remote work.",
			"Fork is not available inside a forked worker. Complete your task directly using your tools.",
		} {
			if !strings.Contains(res, want) {
				t.Fatalf("missing %q in\n%s", want, res)
			}
		}
		if n := len(h.children(sid)); n != 1 {
			t.Fatalf("%d children, want the outer fork only", n)
		}
	})
	t.Run("fork mode off", func(t *testing.T) {
		h := start(t, func(c *config.Config) { c.Agents.DisableFork = true })
		h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
			{Name: "parent", Match: "^fork it$", Steps: []fake.ScriptStep{
				calls(toolCall("f1", "Agent", map[string]any{"description": "a fork", "prompt": "F", "subagent_type": "fork"})),
				text("no fork"),
			}},
			{Name: "fork", Match: "Your directive: look at the tests$", Steps: []fake.ScriptStep{text("fork report")}},
			{Name: "notice", Match: "<summary>Agent \"", Steps: []fake.ScriptStep{text("noted")}},
		}})
		sid := h.session("p", "controller")
		h.waitTurn(sid, h.submit(sid, "fork it"), "COMPLETED")
		if res := allToolResults(h.d.Fake()); !strings.Contains(res, `Agent type 'fork' not found. Available agents: `) || strings.Contains(res, "agents: fork") {
			t.Fatalf("fork not refused as an unknown type:\n%s", res)
		}
		var desc, schema string
		for _, tl := range h.req("parent", 0).Tools {
			if tl.Name == "Agent" {
				desc, schema = tl.Description, string(tl.InputSchema)
			}
		}
		if !strings.Contains(desc, "When using the Agent tool, specify a subagent_type parameter to select which agent type to use. If omitted, the general-purpose agent is used.") ||
			strings.Contains(desc, "fork") || !strings.Contains(desc, "- Subagents run in the background by default; you'll be notified when one completes. Pass `run_in_background: false` only when") ||
			!strings.Contains(schema, `"run_in_background"`) {
			t.Fatalf("Agent tool with fork mode off:\n%s\n%s", desc, schema)
		}
		var res struct {
			Started bool `json:"started"`
		}
		if err := h.c.Do(h.ctx, "agent.fork", map[string]any{"session_id": sid, "task": "look at the tests"}, &res); err != nil || !res.Started {
			t.Fatalf("/subtask with fork mode off: %+v %v", res, err)
		}
		h.eventually("the fork reports", func() bool { return len(h.d.Fake().RequestsFor("notice")) >= 1 })
	})
}
