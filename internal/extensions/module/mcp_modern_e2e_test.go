package extmodule_test

import (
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
