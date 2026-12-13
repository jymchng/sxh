package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// CONF-148: --permission-prompt-tool (session config
// permission_prompt_tool) has an MCP tool answer the permission prompts:
// {"behavior":"allow"} runs the call, {"behavior":"deny","message":…}
// denies it with the message, {"behavior":"allow","updatedInput":…}
// runs the call with that input. The model reads the deny message and
// Claude Code's invalid-result text as they stand.
func TestPermissionPromptTool(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		srv := mcpServerConfig()
		if srv.Env == nil {
			srv.Env = map[string]string{}
		}
		srv.Env["MCPTEST_PERMISSION_TOOL"] = "1"
		c.MCP.Servers = map[string]config.MCPServer{"perm": srv}
	}})
	ctx := context.Background()
	sid := e.session(e.c, "controller")
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_prompt_tool": "mcp__perm__permission"}, nil); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Bash", Args: json.RawMessage(`{"command":"env echo PERMITTED"}`)},
		fake.ToolCallStep{CallID: "c2", Tool: "Bash", Args: json.RawMessage(`{"command":"env echo forbidden"}`)},
		fake.ToolCallStep{CallID: "c3", Tool: "Bash", Args: json.RawMessage(`{"command":"env echo rewrite-me"}`)},
		fake.ToolCallStep{CallID: "c4", Tool: "Bash", Args: json.RawMessage(`{"command":"env echo bad-answer"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr := e.run(e.c, sid, "run them")
	if tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	all := reqText(reqs[len(reqs)-1])
	// The tool's updatedInput replaces the call's input.
	if !strings.Contains(all, "PERMITTED") || !strings.Contains(all, "the permission tool says no") || !strings.Contains(all, "REWRITTEN") {
		t.Fatalf("model saw:\n%s", all)
	}
	// Claude Code 2.1.339's texts, as they stand: the tool's deny
	// message, and its refusal of an answer that is neither.
	if strings.Contains(all, "denied by permission policy") || strings.Contains(all, "the user said") {
		t.Fatalf("the denials are worded:\n%s", all)
	}
	if !strings.Contains(all, "The permission prompt tool returned an invalid permission result. Expected {behavior: 'allow', updatedInput?: object} or {behavior: 'deny', message: string}.") {
		t.Fatalf("no invalid-result text:\n%s", all)
	}
}

// PROMPT-25: as Claude Code 2.1.337 (qtr), a non-interactive session
// ("sxh -p") without a permission prompt tool is not offered
// AskUserQuestion, EnterPlanMode or ExitPlanMode (nobody could answer);
// with one, the tool answers the questions through its updatedInput
// answers (the plan approval goes the same way; this daemon has no plan
// mode to test it in).
func TestNonInteractiveQuestionsAndPlans(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{interactions: true, configure: func(c *config.Config) {
		srv := mcpServerConfig()
		if srv.Env == nil {
			srv.Env = map[string]string{}
		}
		srv.Env["MCPTEST_PERMISSION_TOOL"] = "1"
		c.MCP.Servers = map[string]config.MCPServer{"perm": srv}
	}})
	ctx := context.Background()
	offered := func(names []string) []string {
		var out []string
		for _, n := range names {
			if n == "AskUserQuestion" || n == "EnterPlanMode" || n == "ExitPlanMode" {
				out = append(out, n)
			}
		}
		return out
	}
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(e.c, sid, "interactive")
	reqs := e.d.Fake().Requests()
	if got := offered(toolNames(reqs[len(reqs)-1])); len(got) == 0 {
		t.Fatal("an interactive session is not offered AskUserQuestion")
	}
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "mcp_non_interactive": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(e.c, sid, "headless")
	reqs = e.d.Fake().Requests()
	if got := offered(toolNames(reqs[len(reqs)-1])); len(got) != 0 {
		t.Fatalf("a -p session without a prompt tool is offered %v", got)
	}

	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_prompt_tool": "mcp__perm__permission"}, nil); err != nil {
		t.Fatal(err)
	}
	ask := json.RawMessage(`{"questions":[{"question":"Which database?","header":"DB","multiSelect":false,"options":[{"label":"SQLite","description":"embedded"},{"label":"Postgres","description":"server"}]}]}`)
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "q1", Tool: "AskUserQuestion", Args: ask},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr := e.run(e.c, sid, "ask it")
	if tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs = e.d.Fake().Requests()
	if got := offered(toolNames(reqs[len(reqs)-1])); len(got) == 0 {
		t.Fatal("a -p session with a prompt tool is not offered AskUserQuestion")
	}
	if all := reqText(reqs[len(reqs)-1]); !strings.Contains(all, `Your questions have been answered: \"Which database?\"=\"SQLite\"`) {
		t.Fatal("the prompt tool's answer did not reach the model")
	}
}

// TestPromptToolLeavesUserInteractionTools (08-mcp; Claude Code
// 2.1.337): a tool that needs the person (_meta
// "anthropic/requiresUserInteraction") is not answered by the
// permission prompt tool: its prompt waits for a client.
func TestPromptToolLeavesUserInteractionTools(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, false, func(c *config.Config) {
		srv := c.MCP.Servers["test"]
		if srv.Env == nil {
			srv.Env = map[string]string{}
		}
		srv.Env["MCPTEST_PERMISSION_TOOL"] = "1"
		c.MCP.Servers["test"] = srv
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_prompt_tool": "mcp__test__permission"}, nil); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__test__interactive", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr := e.submit(sid, "go")
	var id string
	waitFor(t, "the interactive tool's prompt", func() bool {
		a := pendingApproval(t, e, sid)
		id = a.ID
		return a.Tool == "mcp__test__interactive"
	})
	if _, err := e.c.PermissionDecide(ctx, id, true, ""); err != nil {
		t.Fatal(err)
	}
	if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", got.Status, got.Error)
	}
	reqs := e.d.Fake().Requests()
	if all := reqText(reqs[len(reqs)-1]); !strings.Contains(all, "interactive ran") {
		t.Fatalf("the tool did not run:\n%s", all)
	}
}
