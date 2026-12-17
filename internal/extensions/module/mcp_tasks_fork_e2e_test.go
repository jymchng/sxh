package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

func mcpTaskConfig(c *config.Config) {
	c.MCP.Servers = map[string]config.MCPServer{"test": mcpExtendedConfig(false)}
	allowMCP(c)
	c.MCP.AutoBackground = "200ms"
}

// D347-06: CLAUDE_CODE_DISABLE_MCP_TASKS (the settings' env) keeps a long
// MCP call in the foreground (Claude Code 2.1.347).
func TestMCPTasksDisabledByEnv(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, mcpTaskConfig)
	if _, err := e.c.WorkspaceTrustSet(context.Background(), e.ws, true); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e.ws, ".sxh"), 0o700); err != nil {
		t.Fatal(err)
	}
	e.write(".sxh/settings.json", `{"env": {"CLAUDE_CODE_DISABLE_MCP_TASKS": "1"}}`)
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__test__slow", Args: json.RawMessage(`{"ms":900}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "be slow"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	if got := lastToolResult(e.d.Fake().Requests()[1]); !strings.Contains(got, "slow done after 900ms") {
		t.Fatalf("result = %q", got)
	}
	if ev := e.events(sid, "mcp.task_started"); len(ev) != 0 {
		t.Fatalf("task_started = %v", ev)
	}
}

// D347-06: a long MCP call of a fork moves to the background as an MCP
// task of the fork (Claude Code 2.1.347: MCP tasks in forks); another
// subagent's call stays in the foreground.
func TestMCPTasksInForks(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, mcpTaskConfig)
	sid := e.session(e.c, "admin")
	agentCall := func(id, typ, prompt string) fake.ToolCall {
		args, _ := json.Marshal(map[string]any{"description": "slow job", "prompt": prompt, "subagent_type": typ, "run_in_background": false})
		return fake.ToolCall{ID: id, Name: "Agent", Args: args}
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "pf", Match: "^fork it$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{agentCall("a1", "fork", "FORK-SLOW")}},
			{Text: []string{"parent done"}},
		}},
		{Name: "pg", Match: "^delegate it$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{agentCall("a2", "general-purpose", "GP-SLOW")}},
			{Text: []string{"parent done"}},
		}},
		{Name: "cf", Match: "FORK-SLOW", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "m1", Name: "mcp__test__slow", Args: json.RawMessage(`{"ms":1200}`)}}},
			{Text: []string{"fork done"}},
		}},
		{Name: "cg", Match: "GP-SLOW", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "m2", Name: "mcp__test__slow", Args: json.RawMessage(`{"ms":900}`)}}},
			{Text: []string{"gp done"}},
		}},
		{Name: "rest", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
	}})
	child := func(typ string) string {
		t.Helper()
		var id string
		waitFor(t, "the "+typ+" child session", func() bool {
			for _, ev := range e.events(sid, "subagent.started") {
				if c, _ := ev["child_session_id"].(string); c != "" && ev["subagent_type"] == typ {
					id = c
					return true
				}
			}
			return false
		})
		return id
	}
	if tr := e.run(e.c, sid, "fork it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	fork := child("fork")
	waitFor(t, "the fork's MCP task", func() bool { return len(e.events(fork, "mcp.task_started")) == 1 })
	// The fork's report may start a notification turn at any moment:
	// queue behind it instead of failing as busy.
	q, err := e.c.TurnSubmitWith(context.Background(), sid, "delegate it", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the delegate turn", func() bool {
		var got client.Turn
		if err := e.c.Do(context.Background(), "turn.get", map[string]any{"session_id": sid, "turn_id": q.ID}, &got); err != nil {
			return false
		}
		if got.Status == "FAILED" || got.Status == "CANCELLED" {
			t.Fatalf("turn = %s (%s)", got.Status, got.Error)
		}
		return got.Status == "COMPLETED"
	})
	gp := child("general-purpose")
	if ev := e.events(gp, "mcp.task_started"); len(ev) != 0 {
		t.Fatalf("a general-purpose subagent's call moved: %v", ev)
	}
}
