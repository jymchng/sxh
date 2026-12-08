package extmodule_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// PROMPT: a connected MCP server's instructions reach the model as
// Claude Code's mcp_instructions_delta, once; a server that goes away is
// named in the disconnected form.
func TestMCPServerInstructionsNotice(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		sc := mcpServerConfig()
		env := map[string]string{"MCPTEST_INSTRUCTIONS": "Use echo for greetings."}
		for k, v := range sc.Env {
			env[k] = v
		}
		sc.Env = env
		c.MCP.Servers = map[string]config.MCPServer{"test": sc}
		allowMCP(c)
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if _, err := e.c.MCPRestart(ctx, sid, "test"); err != nil { // connected before the first turn
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(e.c, sid, "hello")
	reqs := e.d.Fake().Requests()
	want := "# MCP Server Instructions\n\nThe following MCP servers have provided instructions for how to use their tools and resources:\n\n## test\nUse echo for greetings."
	if got := modelContext(reqs[len(reqs)-1]); !strings.Contains(got, want) {
		t.Fatalf("no instructions notice:\n%s", got)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(e.c, sid, "again")
	reqs = e.d.Fake().Requests()
	if got := modelContext(reqs[len(reqs)-1]); strings.Count(got, "# MCP Server Instructions") != 1 {
		t.Fatalf("instructions announced %d times:\n%s", strings.Count(got, "# MCP Server Instructions"), got)
	}
}
