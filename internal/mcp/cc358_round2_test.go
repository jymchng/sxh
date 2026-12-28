package mcp

import (
	"encoding/json"
	"errors"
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
