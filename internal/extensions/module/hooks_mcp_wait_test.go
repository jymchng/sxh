package extmodule_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// TestMCPToolHookWaitsForItsServer: an mcp_tool hook on the first
// prompt calls a server that is not connected yet, once it is; its plain
// text reaches the model as "UserPromptSubmit hook success: <text>"
// (Claude Code 2.1.351, docs/cc-parity/captures/cc-2.1.351/hooks-mcp-
// tool; D347-29). Before, the hook failed at once with "MCP server
// 'test' not connected".
func TestMCPToolHookWaitsForItsServer(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"test": mcpServerConfig()}
		allowMCP(c)
		c.Hooks.UserPromptSubmit = hookList(config.HookSpec{Type: "mcp_tool", Server: "test", Tool: "echo",
			Input: json.RawMessage(`{"text":"note for ${prompt}"}`)})
	}})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	var all []string
	for _, r := range e.d.Fake().Requests() {
		for _, m := range r.Messages {
			for _, b := range m.Blocks {
				if tb, ok := b.(providers.TextBlock); ok {
					all = append(all, tb.Text)
				}
			}
		}
	}
	if got := strings.Join(all, "\n---\n"); !strings.Contains(got, "UserPromptSubmit hook success: echo: note for hello") {
		t.Fatalf("the hook's text did not reach the model:\n%s", got)
	}
}
