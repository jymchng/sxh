package mcp

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
)

// TestAfterCallReconnects: once a call ended a stdio server, AfterCall
// starts it again, so what is read next finds it connected (Claude Code
// 2.1.358, live, capture cc-2.1.358/extensions-runtime, cases mc1 and
// mc3: the call after "Connection closed" works and no tool is gone).
func TestAfterCallReconnects(t *testing.T) {
	p := NewPool(PoolOptions{BackoffBase: time.Hour, BackoffMax: time.Hour})
	defer p.Close()
	ws := t.TempDir()
	p.Register(ws, stdioConfig("test"))
	if _, err := p.Ensure(ctxT(t), ws, "test"); err != nil {
		t.Fatal(err)
	}
	_, err := p.Call(ctxT(t), CallSpec{Workspace: ws, Server: "test", Tool: "crash"})
	if !errors.Is(err, ErrClosed) {
		t.Fatalf("crash: %v", err)
	}
	p.AfterCall(ctxT(t), ws, "test", err, 10*time.Second)
	if st, _ := p.State(ws, "test"); st.Status != StatusConnected || len(st.Tools) == 0 {
		t.Fatalf("after the call: %s, %d tools (%s)", st.Status, len(st.Tools), st.Error)
	}
	// A tool list the server announced under a call is in when
	// AfterCall returns.
	if _, err := p.Call(ctxT(t), CallSpec{Workspace: ws, Server: "test", Tool: "add_tool"}); err != nil {
		t.Fatal(err)
	}
	p.AfterCall(ctxT(t), ws, "test", nil, 10*time.Second)
	st, _ := p.State(ws, "test")
	found := false
	for _, tool := range st.Tools {
		found = found || tool.Name == "extra"
	}
	if !found {
		t.Fatalf("the added tool is not listed: %d tools", len(st.Tools))
	}
}

// TestResultText: a resource's text and a link as the model reads them.
func TestResultText(t *testing.T) {
	for _, c := range []struct {
		in   Content
		want string
	}{
		{Content{Type: "text", Text: "plain"}, "plain"},
		{Content{Type: "resource", Resource: &ResourceContent{URI: "mem://n", Text: "body"}}, "[Resource from srv at mem://n] body"},
		{Content{Type: "resource_link", Name: "l", URI: "mem://l", Description: "A link"}, "[Resource link: l] mem://l (A link)"},
		{Content{Type: "resource_link", Name: "l", URI: "mem://l"}, "[Resource link: l] mem://l"},
	} {
		if got := ResultText("srv", c.in); got != c.want {
			t.Errorf("%+v: %q, want %q", c.in, got, c.want)
		}
	}
}

// TestCallTimeoutText: a call past the pool's limit ends with Claude
// Code's text.
func TestCallTimeoutText(t *testing.T) {
	p := NewPool(PoolOptions{CallTimeout: 1200 * time.Millisecond})
	defer p.Close()
	ws := t.TempDir()
	cmd, env := mcptest.CommandWith(true, false)
	p.Register(ws, ServerConfig{Name: "test", Scope: ScopeUser, MCPServer: config.MCPServer{Command: cmd, Env: env}})
	_, err := p.Call(ctxT(t), CallSpec{Workspace: ws, Server: "test", Tool: "slow", Arguments: json.RawMessage(`{"ms":5000}`)})
	var late *CallTimeoutError
	if !errors.As(err, &late) || err.Error() != `MCP server "test" tool "slow" timed out after 1s` {
		t.Fatalf("err = %v", err)
	}
}

// TestPoolLimitsOfAKey: a workspace key with its own bounds (a session
// whose shell set MCP_TIMEOUT and MCP_TOOL_TIMEOUT) uses them; another
// key keeps the pool's.
func TestPoolLimitsOfAKey(t *testing.T) {
	p := NewPool(PoolOptions{CallTimeout: time.Minute, StartupTimeout: 20 * time.Second})
	defer p.Close()
	ws, other := t.TempDir(), t.TempDir()
	p.SetLimits(ws, 7*time.Second, 1200*time.Millisecond)
	if got := p.StartupTimeoutOf(ws); got != 7*time.Second {
		t.Fatalf("startup of the key = %s", got)
	}
	if got := p.StartupTimeoutOf(other); got != 20*time.Second {
		t.Fatalf("startup of another key = %s", got)
	}
	cmd, env := mcptest.CommandWith(true, false)
	p.Register(ws, ServerConfig{Name: "test", Scope: ScopeUser, MCPServer: config.MCPServer{Command: cmd, Env: env}})
	if got := p.CallTimeoutOf(ws, "test"); got != 1200*time.Millisecond {
		t.Fatalf("call bound of the key = %s", got)
	}
	_, err := p.Call(ctxT(t), CallSpec{Workspace: ws, Server: "test", Tool: "slow", Arguments: json.RawMessage(`{"ms":5000}`)})
	if err == nil || err.Error() != `MCP server "test" tool "slow" timed out after 1s` {
		t.Fatalf("err = %v", err)
	}
	p.SetLimits(ws, 0, 0)
	if p.StartupTimeoutOf(ws) != 20*time.Second || p.CallTimeoutOf(ws, "test") != time.Minute {
		t.Fatal("the key's bounds were not dropped")
	}
}

// TestRetryOfAFailedServer: while the pool tries a failed server again
// on its own, its state names the failure it retries after. Claude Code 2.1.358 (live) keeps a stdio
// server whose process ended "failed" in its lists.
func TestRetryOfAFailedServer(t *testing.T) {
	p := NewPool(PoolOptions{BackoffBase: 50 * time.Millisecond, BackoffMax: 50 * time.Millisecond, StartupTimeout: 3 * time.Second})
	defer p.Close()
	ws := t.TempDir()
	mark := filepath.Join(ws, "ran")
	// The first start ends at once, the next ones never answer.
	script := `if [ -e "` + mark + `" ]; then sleep 30; else : > "` + mark + `"; exit 1; fi`
	p.Register(ws, ServerConfig{Name: "bad", Scope: ScopeUser, MCPServer: config.MCPServer{Command: "sh", Args: []string{"-c", script}}})
	if _, err := p.Ensure(ctxT(t), ws, "bad"); err == nil {
		t.Fatal("the first start succeeded")
	}
	first, _ := p.State(ws, "bad")
	if first.Status != StatusFailed || first.Error == "" || first.RetryOf != "" {
		t.Fatalf("after the first start: %+v", first)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, _ := p.State(ws, "bad")
		if st.Status == StatusConnecting {
			if st.RetryOf != first.Error || st.Error != "" {
				t.Fatalf("during the retry: RetryOf %q, Error %q, want RetryOf %q", st.RetryOf, st.Error, first.Error)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no retry seen: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestWebSocketClientEndToEnd: a "ws" server on localhost (subprotocol
// "mcp", one message a text frame) connects, lists, is called and
// notifies, as the SSE one does.
func TestWebSocketClientEndToEnd(t *testing.T) {
	srv := mcptest.NewServer()
	hs := httptest.NewServer(srv.WSHandler())
	defer hs.Close()
	cfg := ServerConfig{Name: "sock", MCPServer: config.MCPServer{Type: "ws", URL: "ws" + strings.TrimPrefix(hs.URL, "http") + "/ws"}}
	notes := make(chan string, 4)
	c, err := Dial(ctxT(t), cfg, "", ClientInfo{Name: "sxh-test"}, hs.Client(), func(m string, _ json.RawMessage) { notes <- m })
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	exerciseClient(t, c)
	if _, err := c.CallTool(ctxT(t), "add_tool", nil); err != nil {
		t.Fatal(err)
	}
	if m := <-notes; m != "notifications/tools/list_changed" {
		t.Fatalf("notification = %q", m)
	}
	p := NewPool(PoolOptions{HTTPClient: hs.Client()})
	defer p.Close()
	if st := p.Register("/ws", cfg); st.Transport != "ws" {
		t.Fatalf("transport = %q", st.Transport)
	}
	if st, err := p.Ensure(ctxT(t), "/ws", "sock"); err != nil || st.Status != StatusConnected || len(st.Tools) == 0 {
		t.Fatalf("pool over ws: %+v, %v", st, err)
	}
}
