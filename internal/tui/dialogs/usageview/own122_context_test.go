package usageview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Claude Code 2.1.358's /context in the terminal (live, OWN-122): no
// row for deferred tools, and the MCP tools of `/context all` by name.
func TestContextListHasNoDeferredRowsAndSortsMCPTools(t *testing.T) {
	var c Context
	c.ContextWindow, c.EstimatedTokens, c.Model = 200000, 42000, "gpt-6-luna"
	c.Breakdown = map[string]int64{"system": 12000, "tools": 7000, "mcp_tools_deferred": 6000, "system_tools_deferred": 16000, "messages": 2000}
	c.ToolSearch = true
	c.MCPTools = []ContextTool{{Name: "mcp__lab__echo"}, {Name: "mcp__lab__picture"}, {Name: "mcp__lab__fail"}, {Name: "mcp__lab__long_output"}}
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode}
	got := ansi.Strip(strings.Join(ContextLines(env, c, ContextOptions{All: true}, 120), "\n"))
	if strings.Contains(got, "(deferred)") || !strings.Contains(got, "System tools: 7k") {
		t.Fatalf("list:\n%s", got)
	}
	e, f, l, p := strings.Index(got, "mcp__lab__echo"), strings.Index(got, "mcp__lab__fail"), strings.Index(got, "mcp__lab__long_output"), strings.Index(got, "mcp__lab__picture")
	if e < 0 || !(e < f && f < l && l < p) {
		t.Fatalf("order:\n%s", got)
	}
}
