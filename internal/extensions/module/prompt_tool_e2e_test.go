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
// runs the call with that input.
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
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_prompt_tool": "Bash"}, nil); err == nil {
		t.Fatal("a non-MCP tool was accepted")
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Bash", Args: json.RawMessage(`{"command":"echo PERMITTED"}`)},
		fake.ToolCallStep{CallID: "c2", Tool: "Bash", Args: json.RawMessage(`{"command":"echo forbidden"}`)},
		fake.ToolCallStep{CallID: "c3", Tool: "Bash", Args: json.RawMessage(`{"command":"echo rewrite-me"}`)},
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
}
