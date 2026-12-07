package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
)

func TestMain(m *testing.M) {
	mcptest.MaybeServeStdio()
	os.Exit(m.Run())
}

func stdioConfig(name string) ServerConfig {
	cmd, env := mcptest.Command()
	return ServerConfig{Name: name, Scope: ScopeUser, MCPServer: config.MCPServer{Command: cmd, Env: env}}
}

func ctxT(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func exerciseClient(t *testing.T, c *Client) {
	t.Helper()
	ctx := ctxT(t)
	info := c.Info()
	if info.Name != "sxh-mcptest" || !info.HasTools || !info.HasPrompts || !info.HasResources {
		t.Fatalf("server info = %+v", info)
	}
	tools, err := c.ListTools(ctx)
	if err != nil || len(tools) != 5 || tools[0].Name != "echo" {
		t.Fatalf("ListTools = %+v, %v", tools, err)
	}
	if !strings.Contains(string(tools[0].InputSchema), `"text"`) {
		t.Fatalf("echo schema = %s", tools[0].InputSchema)
	}
	res, err := c.CallTool(ctx, "echo", json.RawMessage(`{"text":"hi"}`))
	if err != nil || res.IsError || ContentText(res.Content) != "echo: hi" {
		t.Fatalf("echo = %+v, %v", res, err)
	}
	res, err = c.CallTool(ctx, "fail", nil)
	if err != nil || !res.IsError {
		t.Fatalf("fail = %+v, %v", res, err)
	}
	var rpcErr *RPCError
	if _, err = c.CallTool(ctx, "nope", nil); !errors.As(err, &rpcErr) || rpcErr.Code != -32602 {
		t.Fatalf("unknown tool error = %v", err)
	}
	prompts, err := c.ListPrompts(ctx)
	if err != nil || len(prompts) != 1 || prompts[0].Name != "greet" || !prompts[0].Arguments[0].Required {
		t.Fatalf("ListPrompts = %+v, %v", prompts, err)
	}
	pr, err := c.GetPrompt(ctx, "greet", map[string]string{"who": "Ada"})
	if err != nil || len(pr.Messages) != 1 || pr.Messages[0].Content.Text != "Say hello to Ada." {
		t.Fatalf("GetPrompt = %+v, %v", pr, err)
	}
	rs, err := c.ListResources(ctx)
	if err != nil || len(rs) != 1 || rs[0].URI != "test://hello" {
		t.Fatalf("ListResources = %+v, %v", rs, err)
	}
	content, err := c.ReadResource(ctx, "test://hello")
	if err != nil || len(content) != 1 || content[0].Text != "hello from the test server" {
		t.Fatalf("ReadResource = %+v, %v", content, err)
	}
}

func TestStdioClientEndToEnd(t *testing.T) {
	c, err := Dial(ctxT(t), stdioConfig("test"), t.TempDir(), ClientInfo{Name: "sxh-test"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	exerciseClient(t, c)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("connection not done after Close")
	}
	if _, err := c.ListTools(ctxT(t)); !errors.Is(err, ErrClosed) {
		t.Fatalf("call after close = %v, want ErrClosed", err)
	}
}

func TestHTTPClientEndToEnd(t *testing.T) {
	srv := mcptest.NewServer()
	hs := httptest.NewServer(srv.HTTPHandler())
	defer hs.Close()
	cfg := ServerConfig{Name: "web", MCPServer: config.MCPServer{URL: hs.URL, Headers: map[string]string{"Authorization": "Bearer x"}}}
	c, err := Dial(ctxT(t), cfg, "", ClientInfo{Name: "sxh-test"}, hs.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	exerciseClient(t, c) // tools/call answers arrive as SSE, the rest as JSON
}

func TestPipeClientPaginationAndListChanged(t *testing.T) {
	srv := mcptest.NewServer()
	srv.Paginate = true
	cr, sw := io.Pipe()
	sr, cw := io.Pipe()
	go func() { _ = srv.Serve(sr, sw); sw.Close() }()
	got := make(chan string, 4)
	c, err := DialPipe(ctxT(t), cr, cw, ClientInfo{Name: "sxh-test"}, func(method string, _ json.RawMessage) { got <- method })
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	tools, err := c.ListTools(ctxT(t))
	if err != nil || len(tools) != 5 {
		t.Fatalf("paginated ListTools = %d tools, %v", len(tools), err)
	}
	if _, err := c.CallTool(ctxT(t), "add_tool", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-got:
		if m != "notifications/tools/list_changed" {
			t.Fatalf("notification = %q", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no list_changed notification")
	}
}

func TestCallHonoursContext(t *testing.T) {
	cr, _ := io.Pipe() // a server that never answers
	_, cw := io.Pipe()
	go func() { // drain nothing: writes block until closed
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := DialPipe(ctx, cr, cw, ClientInfo{}, nil)
	if err == nil {
		t.Fatal("handshake with a silent server succeeded")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("handshake did not honour the context: %s", time.Since(start))
	}
}

type recorder struct {
	mu     sync.Mutex
	states []State
}

func (r *recorder) add(s State) {
	r.mu.Lock()
	r.states = append(r.states, s)
	r.mu.Unlock()
}

func (r *recorder) statuses() []Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Status, 0, len(r.states))
	for _, s := range r.states {
		out = append(out, s.Status)
	}
	return out
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestPoolLazyStartCallAndStatus(t *testing.T) {
	rec := &recorder{}
	p := NewPool(PoolOptions{OnChange: rec.add})
	defer p.Close()
	ws := t.TempDir()
	st := p.Register(ws, stdioConfig("test"))
	if st.Status != StatusIdle || st.Transport != "stdio" {
		t.Fatalf("registered state = %+v (must not start eagerly)", st)
	}
	if len(rec.statuses()) != 0 {
		t.Fatalf("status events before first use: %v", rec.statuses())
	}
	res, err := p.CallTool(ctxT(t), ws, "test", "echo", json.RawMessage(`{"text":"pool"}`))
	if err != nil || ContentText(res.Content) != "echo: pool" {
		t.Fatalf("CallTool = %+v, %v", res, err)
	}
	st, _ = p.State(ws, "test")
	if st.Status != StatusConnected || len(st.Tools) != 5 || len(st.Prompts) != 1 || len(st.Resources) != 1 {
		t.Fatalf("state = %+v", st)
	}
	if got := rec.statuses(); len(got) != 2 || got[0] != StatusConnecting || got[1] != StatusConnected {
		t.Fatalf("status changes = %v", got)
	}
	// The same definition keeps the connection; another workspace has
	// its own entry.
	p.Register(ws, stdioConfig("test"))
	if st, _ := p.State(ws, "test"); st.Status != StatusConnected {
		t.Fatalf("re-register dropped the connection: %+v", st)
	}
	if _, ok := p.State(t.TempDir(), "test"); ok {
		t.Fatal("server leaked into another workspace")
	}
	if _, err := p.Ensure(ctxT(t), ws, "missing"); !errors.Is(err, ErrUnknownServer) {
		t.Fatalf("unknown server error = %v", err)
	}
}

func TestPoolListChangedRefreshesTools(t *testing.T) {
	p := NewPool(PoolOptions{})
	defer p.Close()
	ws := t.TempDir()
	p.Register(ws, stdioConfig("test"))
	if _, err := p.CallTool(ctxT(t), ws, "test", "add_tool", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "tool list refresh", func() bool {
		st, _ := p.State(ws, "test")
		return len(st.Tools) == 6
	})
}

func TestPoolRestartsCrashedServerWithBackoff(t *testing.T) {
	rec := &recorder{}
	p := NewPool(PoolOptions{OnChange: rec.add, BackoffBase: 50 * time.Millisecond})
	defer p.Close()
	ws := t.TempDir()
	p.Register(ws, stdioConfig("test"))
	if _, err := p.Ensure(ctxT(t), ws, "test"); err != nil {
		t.Fatal(err)
	}
	// The crash tool exits the process before answering.
	if _, err := p.CallTool(ctxT(t), ws, "test", "crash", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("call on crashed server = %v, want ErrClosed", err)
	}
	waitFor(t, "failed status", func() bool {
		for _, s := range rec.statuses() {
			if s == StatusFailed {
				return true
			}
		}
		return false
	})
	// It comes back on its own after the backoff.
	waitFor(t, "automatic reconnect", func() bool {
		st, _ := p.State(ws, "test")
		return st.Status == StatusConnected && st.Restarts >= 1
	})
	res, err := p.CallTool(ctxT(t), ws, "test", "echo", json.RawMessage(`{"text":"again"}`))
	if err != nil || ContentText(res.Content) != "echo: again" {
		t.Fatalf("call after reconnect = %+v, %v", res, err)
	}
}

func TestPoolFailedStartBacksOffAndRestartForces(t *testing.T) {
	p := NewPool(PoolOptions{BackoffBase: time.Hour, BackoffMax: time.Hour})
	defer p.Close()
	ws := t.TempDir()
	bad := ServerConfig{Name: "bad", MCPServer: config.MCPServer{Command: "/nonexistent/sxh-mcp-server"}}
	p.Register(ws, bad)
	st, err := p.Ensure(ctxT(t), ws, "bad")
	if err == nil || st.Status != StatusFailed || st.Error == "" || st.NextRetry.IsZero() {
		t.Fatalf("first attempt: %+v, %v", st, err)
	}
	if _, err := p.Ensure(ctxT(t), ws, "bad"); !errors.Is(err, ErrBackoff) {
		t.Fatalf("second attempt = %v, want ErrBackoff", err)
	}
	// A changed definition replaces the entry and is tried at once.
	good := stdioConfig("bad")
	if st := p.Register(ws, good); st.Status != StatusIdle {
		t.Fatalf("replaced definition state = %+v", st)
	}
	if st, err := p.Ensure(ctxT(t), ws, "bad"); err != nil || st.Status != StatusConnected {
		t.Fatalf("after replace: %+v, %v", st, err)
	}
	if st, err := p.Restart(ctxT(t), ws, "bad"); err != nil || st.Status != StatusConnected || st.Restarts != 1 {
		t.Fatalf("Restart: %+v, %v", st, err)
	}
	p.Remove(ws, "bad")
	if _, ok := p.State(ws, "bad"); ok {
		t.Fatal("removed server still listed")
	}
}

func TestParseServersAndFingerprint(t *testing.T) {
	t.Setenv("SXH_TEST_TOKEN", "s3cret")
	doc := `{"mcpServers":{
		"db":{"command":"db-server","args":["--port","${SXH_TEST_PORT:-7000}"],"env":{"TOKEN":"${SXH_TEST_TOKEN}"}},
		"web":{"type":"http","url":"https://mcp.example.com/mcp","headers":{"Authorization":"Bearer ${SXH_TEST_TOKEN}"}},
		"bad name":{"command":"x"},
		"both":{"command":"x","url":"https://a.example"},
		"sse":{"type":"sse","url":"https://a.example/sse"}
	}}`
	servers, errs := ParseServers([]byte(doc), ScopeProject, ".mcp.json")
	// "both" is a stdio server: like Claude Code's schema, the stdio
	// entry ignores keys it does not know ("url").
	if len(servers) != 4 || len(errs) != 1 {
		t.Fatalf("servers=%d errs=%v", len(servers), errs)
	}
	both, db, sse, web := servers[0], servers[1], servers[2], servers[3]
	if both.Transport() != "stdio" || both.URL != "" {
		t.Fatalf("both = %+v", both)
	}
	if sse.Transport() != "sse" || !sse.IsSSE() {
		t.Fatalf("sse = %+v", sse)
	}
	if db.Name != "db" || db.Args[1] != "7000" || db.Env["TOKEN"] != "s3cret" || db.Transport() != "stdio" {
		t.Fatalf("db = %+v", db)
	}
	if web.Transport() != "http" || web.Headers["Authorization"] != "Bearer s3cret" {
		t.Fatalf("web = %+v", web)
	}
	if strings.Contains(web.Summary(), "s3cret") || strings.Contains(db.Summary(), "s3cret") {
		t.Fatal("summary leaks a secret")
	}
	changed := db
	changed.Args = []string{"--port", "7001"}
	if db.Fingerprint() == changed.Fingerprint() || db.Fingerprint() != servers[1].Fingerprint() {
		t.Fatal("fingerprint must change with the definition and be stable otherwise")
	}
}
