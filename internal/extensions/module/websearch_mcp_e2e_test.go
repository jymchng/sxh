package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// OWN-087: web.search.backend "mcp" runs WebSearch through a tool of an
// MCP server the session sees; the tool's text links become the hits,
// in Claude Code's WebSearch result.
func TestWebSearchMCPBackend(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{modules: func() []application.Module { return []application.Module{&application.WebModule{}} }, configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"searx": mcpServerConfig()}
		c.Web.Search = config.WebSearch{Backend: "mcp", MCP: &config.WebSearchMCP{Server: "searx", Tool: "echo",
			Arguments: json.RawMessage(`{"text":"Results for {query}:\n- [Go docs](https://go.dev/doc/)\nhttps://pkg.go.dev/ Go packages"}`)}}
	}})
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "w1", Tool: "WebSearch", Args: json.RawMessage(`{"query":"golang"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	// The WebSearch prompt is answered as a person would, by a client
	// attached as approver.
	approver := e.d.Client(t)
	if _, err := approver.SessionAttach(context.Background(), sid, "approver"); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			list, _ := approver.PermissionList(context.Background(), client.ApprovalListOptions{SessionID: sid, State: "PENDING"})
			for _, a := range list {
				_, _ = approver.Approve(context.Background(), a.ID, "")
			}
		}
	}()
	tr := e.run(e.c, sid, "search the web")
	if tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	all := reqText(reqs[len(reqs)-1])
	want := `Web search results for query: "golang"` + "\n\n" + `Links: [{"title":"Go docs","url":"https://go.dev/doc/"},{"title":"Go packages","url":"https://pkg.go.dev/"}]`
	quoted, _ := json.Marshal(want) // reqText is the request as JSON
	if !strings.Contains(all, strings.Trim(string(quoted), `"`)) {
		t.Fatalf("model saw:\n%s", all)
	}
}
