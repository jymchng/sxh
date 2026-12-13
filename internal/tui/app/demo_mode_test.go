package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// OWN-041, fact 16:34: in demo mode (IS_DEMO) the approval of a
// project's new MCP server is not asked, as Claude Code 2.1.346 skips
// its start-up steps (captures/cc-2.1.346/demo-mode); the server stays
// unapproved.
func TestDemoModeSkipsMCPApproval(t *testing.T) {
	t.Setenv("IS_DEMO", "1")
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.link.CallFn = func(method string, params, result any) error { return nil }
	f.emit(f.ev("mcp.server_approval_required", map[string]any{"server": "github", "workspace": "/home/dev/src/calc",
		"transport": "stdio", "summary": "npx -y @modelcontextprotocol/server-github", "source": ".mcp.json"}))
	if s := f.screen(); strings.Contains(s, "New MCP server found in this project") {
		t.Fatalf("mcp pane in demo mode:\n%s", s)
	}
	if n := len(f.link.CallsTo("mcp.approve")); n != 0 {
		t.Fatalf("demo mode answered: %d calls", n)
	}
}
