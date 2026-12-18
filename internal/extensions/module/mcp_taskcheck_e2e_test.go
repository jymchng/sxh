package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// W-08: an interactive session lists the deferred tool McpTaskCheck with
// Claude Code 2.1.351's hint; it answers for an unknown id with Claude
// Code's text and, for a background MCP task of the session, with the
// task's state (capture cc-2.1.351/r2-gaps-b/mcptaskcheck-*.json).
func TestMcpTaskCheck(t *testing.T) {
	t.Parallel()
	on := true
	e := ext10Env(t, false, func(c *config.Config) {
		c.MCP.AutoBackground = "200ms"
		c.Tools.DeferBuiltins = &on
		c.MCP.ToolSearch = ""
	})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "s1", Tool: "ToolSearch", Args: json.RawMessage(`{"query":"select:McpTaskCheck"}`)},
		fake.ToolCallStep{CallID: "k1", Tool: "McpTaskCheck", Args: json.RawMessage(`{"task_id":"bxyz12345"}`)},
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__test__slow", Args: json.RawMessage(`{"ms":60000}`)}, // still running at the second turn, also on a slow machine
		fake.TextStep{Chunks: []string{"started"}},
	)
	if tr := e.run(e.c, sid, "check it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	const line = "\nMcpTaskCheck: When the user asks how a background MCP task is going, whether it is done, or whether its stop worked, use it to find out, and not TaskGet; never to wait for a task or to poll it.\n"
	if ctx := modelContext(reqs[0]); !strings.Contains(ctx, line) || contains(toolNames(reqs[0]), "McpTaskCheck") {
		t.Fatalf("deferred list = %q", ctx)
	}
	if got := lastToolResult(reqs[2]); got != "Task bxyz12345 cannot be checked: this conversation does not hold a server's id for a background MCP task with that id." {
		t.Fatalf("unknown id = %q", got)
	}
	tasks, err := e.c.MCPTasks(context.Background(), sid)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %v, %v", tasks, err)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "k2", Tool: "McpTaskCheck", Args: json.RawMessage(`{"task_id":"` + tasks[0].ID + `"}`)},
		fake.TextStep{Chunks: []string{"it runs"}},
	)
	if tr := e.run(e.c, sid, "how is it going"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs = e.d.Fake().Requests()
	if got := lastToolResult(reqs[len(reqs)-1]); !strings.HasPrefix(got, "MCP task "+tasks[0].ID+" (test/slow) is still running after ") {
		t.Fatalf("running task = %q", got)
	}
}
