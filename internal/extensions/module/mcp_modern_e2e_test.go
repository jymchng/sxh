package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

func modernServerConfig(mode string) config.MCPServer {
	cmd, _ := mcptest.Command()
	return config.MCPServer{Command: cmd, Args: []string{"-test.run=^$"}, Env: map[string]string{mcptest.EnvVar: "1," + mode}}
}

// A skill served by a revision 2026-07-28 MCP server is listed as
// "<server>:<skill>" and loaded from the server through the Skill tool;
// its shell expansion does not run.
func TestMCPServedSkillLoads(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"sk": modernServerConfig("modern,skills")}
		c.MCP.Blocking = true
		allowMCP(c)
	}})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "s1", Tool: "Skill", Args: json.RawMessage(`{"skill":"sk:greet-user","args":"Ada"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "greet"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	if sys := modelContext(reqs[0]); !strings.Contains(sys, "- sk:greet-user: Greet the user warmly.") {
		t.Fatalf("skill index = %s", sys)
	}
	txt := reqText(reqs[1])
	if !strings.Contains(txt, "Greet Ada warmly.") || strings.Contains(txt, "SHOULD-NOT-RUN\\n") || strings.Contains(txt, "was not loaded") {
		t.Fatalf("skill body = %s", txt)
	}
}

// A server still connecting when the turn starts is not waited for:
// WaitForMcpServers is offered and reports it once it connects.
func TestWaitForMcpServers(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"late": modernServerConfig("slowstart")}
		c.MCP.ConnectWait = config.Duration(50 * time.Millisecond)
		// Offered only when tool search is off (Claude Code 2.1.346).
		c.MCP.ToolSearch = "false"
		allowMCP(c)
	}})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "w1", Tool: "WaitForMcpServers", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "use late"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	if names := toolNames(reqs[0]); !contains(names, "WaitForMcpServers") || contains(names, "mcp__late__echo") {
		t.Fatalf("first tools = %v", names)
	}
	if txt := reqText(reqs[1]); !strings.Contains(txt, "ready: true") || !strings.Contains(txt, "Connected (their tools are now available — call them directly): late") {
		t.Fatalf("wait result = %s", txt)
	}
}

// TestWaitForMcpServersNotOfferedWithToolSearch (08-mcp, probed on
// Claude Code 2.1.346): with tool search on, a server still connecting
// does not bring WaitForMcpServers into the tools.
func TestWaitForMcpServersNotOfferedWithToolSearch(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"late": modernServerConfig("slowstart")}
		c.MCP.ConnectWait = config.Duration(50 * time.Millisecond)
		c.MCP.ToolSearch = "true"
		allowMCP(c)
	}})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"done"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if names := toolNames(e.d.Fake().Requests()[0]); contains(names, "WaitForMcpServers") {
		t.Fatalf("tools = %v", names)
	}
}

// TestPrintModeWaitsForServers (09-settings, Claude Code 2.1.346,
// probed): a print-mode session holds its turn until each server has
// connected or failed, whatever MCP_CONNECT_TIMEOUT_MS says; the first
// request carries the late server's tools.
func TestPrintModeWaitsForServers(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"late": modernServerConfig("slowstart")}
		c.MCP.ConnectWait = config.Duration(50 * time.Millisecond)
		allowMCP(c)
	}})
	sid := e.session(e.c, "admin")
	if err := e.c.Do(context.Background(), "session.configure", map[string]any{"session_id": sid, "mcp_non_interactive": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"done"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if names := toolNames(e.d.Fake().Requests()[0]); !contains(names, "mcp__late__echo") || contains(names, "WaitForMcpServers") {
		t.Fatalf("first tools = %v", names)
	}
}
