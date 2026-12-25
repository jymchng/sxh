package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/mcp/mcptest"
)

func pipeServer(t *testing.T, srv *mcptest.Server, h Handlers) *Client {
	t.Helper()
	cr, sw := io.Pipe()
	sr, cw := io.Pipe()
	go func() { _ = srv.Serve(sr, sw); sw.Close() }()
	c, err := DialPipeWith(ctxT(t), cr, cw, ClientInfo{Name: "sxh-test"}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// EXT-10: a client with a request handler declares the elicitation
// capability and answers elicitation/create while a tool call waits.
func TestElicitationRoundTrip(t *testing.T) {
	srv := mcptest.NewServer()
	srv.Extended = true
	var gotMethod string
	var gotParams struct {
		Message         string          `json:"message"`
		RequestedSchema json.RawMessage `json:"requestedSchema"`
	}
	c := pipeServer(t, srv, Handlers{Request: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		gotMethod = method
		_ = json.Unmarshal(params, &gotParams)
		return map[string]any{"action": "accept", "content": map[string]any{"name": "Ada", "age": 36}}, nil
	}})
	if !strings.Contains(string(srv.ClientCaps), `"elicitation"`) {
		t.Fatalf("client capabilities = %s", srv.ClientCaps)
	}
	res, err := c.CallTool(ctxT(t), "ask", json.RawMessage(`{"message":"Who are you?"}`))
	if err != nil {
		t.Fatal(err)
	}
	out := ContentText(res.Content)
	if gotMethod != MethodElicit || gotParams.Message != "Who are you?" || !strings.Contains(string(gotParams.RequestedSchema), `"name"`) {
		t.Fatalf("request = %s %+v", gotMethod, gotParams)
	}
	if out != `action=accept content={"age":36,"name":"Ada"}` {
		t.Fatalf("tool result = %q", out)
	}
}

// Without a handler the capability is not declared and a server
// request is refused.
func TestElicitationNotDeclaredWithoutHandler(t *testing.T) {
	srv := mcptest.NewServer()
	srv.Extended = true
	c := pipeServer(t, srv, Handlers{})
	if strings.Contains(string(srv.ClientCaps), "elicitation") {
		t.Fatalf("client capabilities = %s", srv.ClientCaps)
	}
	res, err := c.CallTool(ctxT(t), "ask", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(ContentText(res.Content), "does not support elicitation") {
		t.Fatalf("result = %+v", res)
	}
}

// A handler error answers a JSON-RPC error; the tool reports it.
func TestElicitationHandlerError(t *testing.T) {
	srv := mcptest.NewServer()
	srv.Extended = true
	c := pipeServer(t, srv, Handlers{Request: func(context.Context, string, json.RawMessage) (any, error) {
		return nil, &RPCError{Code: -32600, Message: "no session"}
	}})
	res, err := c.CallTool(ctxT(t), "ask", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(ContentText(res.Content), "no session") {
		t.Fatalf("result = %+v", res)
	}
}

// The channel capability is read from initialize.
func TestChannelCapabilityAndNotification(t *testing.T) {
	srv := mcptest.NewServer()
	srv.Extended, srv.Channel = true, true
	got := make(chan json.RawMessage, 1)
	c := pipeServer(t, srv, Handlers{Notification: func(method string, params json.RawMessage) {
		if method == MethodChannel {
			got <- params
		}
	}})
	if !c.Info().HasChannel {
		t.Fatal("HasChannel = false")
	}
	if _, err := c.CallTool(ctxT(t), "channel", json.RawMessage(`{"text":"hi there"}`)); err != nil {
		t.Fatal(err)
	}
	p := <-got
	if !strings.Contains(string(p), `"content":"hi there"`) {
		t.Fatalf("params = %s", p)
	}
}

// Claude Code 2.1.339's initialize (captured): revision 2025-11-25 and
// capabilities {"roots":{"listChanged":true},"elicitation":{"form":{},"url":{}}}.
// roots/list is answered with one {uri} per root.
func TestRootsAndURLElicitationCapabilities(t *testing.T) {
	srv := mcptest.NewServer()
	srv.Extended = true
	var got struct {
		Mode, URL, ElicitationID string
	}
	done := make(chan string, 1)
	c := pipeServer(t, srv, Handlers{
		Request: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			var p struct {
				Mode          string `json:"mode"`
				URL           string `json:"url"`
				ElicitationID string `json:"elicitationId"`
			}
			_ = json.Unmarshal(params, &p)
			got.Mode, got.URL, got.ElicitationID = p.Mode, p.URL, p.ElicitationID
			return map[string]any{"action": "accept"}, nil
		},
		Roots: func() []string { return []string{"/work/my project"} },
		Notification: func(method string, params json.RawMessage) {
			if method == "notifications/elicitation/complete" {
				done <- string(params)
			}
		},
	})
	if want := `{"elicitation":{"form":{},"url":{}},"roots":{"listChanged":true}}`; string(srv.ClientCaps) != want {
		t.Fatalf("client capabilities = %s, want %s", srv.ClientCaps, want)
	}
	res, err := c.CallTool(ctxT(t), "roots", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out := ContentText(res.Content); out != `{"roots":[{"uri":"file:///work/my%20project"}]}` {
		t.Fatalf("roots = %s", out)
	}
	res, err = c.CallTool(ctxT(t), "ask_url", json.RawMessage(`{"url":"https://example.com/a"}`))
	if err != nil {
		t.Fatal(err)
	}
	if out := ContentText(res.Content); out != `action=accept result={"action":"accept"}` {
		t.Fatalf("ask_url = %s", out)
	}
	if got.Mode != "url" || got.URL != "https://example.com/a" || got.ElicitationID != "elicit-url-1" {
		t.Fatalf("request = %+v", got)
	}
	select {
	case p := <-done:
		if p != `{"elicitationId":"elicit-url-1"}` {
			t.Fatalf("completion = %s", p)
		}
	case <-ctxT(t).Done():
		t.Fatal("no completion notification")
	}
}

// Claude Code 2.1.337 declares {roots:{listChanged:true}, elicitation}
// and no sampling capability (function w, the client capabilities), and
// registers no sampling handler: a server's sampling/createMessage is
// answered -32601 "Method not found", the MCP SDK's answer to a request
// with no handler.
func TestSamplingNotOfferedAndRefused(t *testing.T) {
	srv := mcptest.NewServer()
	srv.Extended = true
	c := pipeServer(t, srv, Handlers{
		Request: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			t.Errorf("the request handler was given %s", method)
			return nil, nil
		},
		Roots: func() []string { return []string{"/work"} },
	})
	var caps map[string]json.RawMessage
	if err := json.Unmarshal(srv.ClientCaps, &caps); err != nil {
		t.Fatal(err)
	}
	if _, ok := caps["sampling"]; ok || len(caps) != 2 {
		t.Fatalf("client capabilities = %s, want roots and elicitation only", srv.ClientCaps)
	}
	res, err := c.CallTool(ctxT(t), "sample", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out := ContentText(res.Content); out != "error -32601: Method not found" {
		t.Fatalf("sampling/createMessage answered %q", out)
	}
}

// A tools/call carries Claude Code's _meta (captured from 2.1.339:
// {"claudecode/toolUseId": id, "progressToken": n}); a server that sends
// neither a response nor progress past the idle limit is given up with
// Claude Code's text.
func TestCallMetaAndIdleLimit(t *testing.T) {
	srv := mcptest.NewServer()
	srv.Extended = true
	c := pipeServer(t, srv, Handlers{})
	res, err := c.CallToolWith(ctxT(t), "meta", nil, CallOptions{ToolUseID: "toolu_1"})
	if err != nil {
		t.Fatal(err)
	}
	if out := ContentText(res.Content); out != `{"claudecode/toolUseId":"toolu_1","progressToken":1}` {
		t.Fatalf("_meta = %s", out)
	}
	_, err = c.CallToolWith(ctxT(t), "slow", json.RawMessage(`{"ms":3000}`), CallOptions{Idle: 50 * time.Millisecond, Tick: 20 * time.Millisecond, Server: "probe"})
	var idle *IdleTimeoutError
	if !errors.As(err, &idle) {
		t.Fatalf("err = %v", err)
	}
	want := `MCP server "probe" tool "slow" sent no response or progress for 0s; aborting. If this server is configured in your MCP settings, set a per-server "timeout" (ms) to allow longer silent runs for just this server; otherwise set CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT (ms) globally (0 disables).`
	if err.Error() != want {
		t.Fatalf("text = %s", err)
	}
	// Progress notifications (every 50 ms) keep a call that outlasts the
	// idle limit alive. The limit leaves room for a loaded machine.
	res, err = c.CallToolWith(ctxT(t), "progress", json.RawMessage(`{"ms":2500}`), CallOptions{Idle: time.Second, Tick: 20 * time.Millisecond})
	if err != nil || ContentText(res.Content) != "progress done" {
		t.Fatalf("progress call = %v, %v", res, err)
	}
}

func TestIdleLimitAndBaselineEnv(t *testing.T) {
	t.Setenv("CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT", "")
	if d := IdleLimit(ServerConfig{Command: "x"}); d != 30*time.Minute {
		t.Fatalf("stdio = %v", d)
	}
	if d := IdleLimit(ServerConfig{URL: "https://example.com/mcp"}); d != 5*time.Minute {
		t.Fatalf("remote = %v", d)
	}
	if d := IdleLimit(ServerConfig{Command: "x", TimeoutMS: 999, HasTimeout: true}); d != 30*time.Minute {
		t.Fatalf("timeout under the floor = %v", d)
	}
	if d := IdleLimit(ServerConfig{Command: "x", TimeoutMS: 7000, HasTimeout: true}); d != 7*time.Second {
		t.Fatalf("per-server timeout = %v", d)
	}
	t.Setenv("CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT", "0")
	if d := IdleLimit(ServerConfig{Command: "x"}); d != 0 {
		t.Fatalf("disabled = %v", d)
	}
	t.Setenv("SXH_MCP_TOOL_IDLE_TIMEOUT", "2500")
	t.Setenv("CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT", "")
	if d := IdleLimit(ServerConfig{Command: "x"}); d != 2500*time.Millisecond {
		t.Fatalf("sxh name = %v", d)
	}
	got := BaselineEnv([]string{"HOME=/h", "SECRET=1", "PATH=/bin", "SHELL=() { :; }", "USER=u"})
	if strings.Join(got, " ") != "HOME=/h PATH=/bin USER=u" {
		t.Fatalf("baseline = %q", got)
	}
}

// D348-40: while a person answers the server's form, a tool call does
// not count as silent (Claude Code 2.1.348), and an HTTP request does not
// time out (doWithin).
func TestOpenFormPausesIdleLimit(t *testing.T) {
	srv := mcptest.NewServer()
	srv.Extended = true
	c := pipeServer(t, srv, Handlers{Request: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		time.Sleep(1500 * time.Millisecond) // the person reads and answers
		return map[string]any{"action": "accept", "content": map[string]any{"name": "Ada"}}, nil
	}})
	res, err := c.CallToolWith(ctxT(t), "ask", json.RawMessage(`{"message":"Who?"}`), CallOptions{Idle: time.Second, Tick: 50 * time.Millisecond, Server: "probe"})
	if err != nil || !strings.HasPrefix(ContentText(res.Content), "action=accept") {
		t.Fatalf("call = %v, %v", res, err)
	}
}

// The answer of a form restarts the silence of the running calls, also
// when no idle check fell into the time the form was open.
func TestAnsweredFormRestartsIdleLimit(t *testing.T) {
	c := &Client{}
	last := &atomic.Int64{}
	last.Store(time.Now().Add(-time.Hour).UnixNano())
	c.progress.Store("1", last)
	c.touchCalls()
	if silent := time.Since(time.Unix(0, last.Load())); silent > time.Minute {
		t.Fatalf("silent for %v after the form", silent)
	}
}

func TestOpenFormPausesRequestTimeout(t *testing.T) {
	old := RequestTimeout
	RequestTimeout = 50 * time.Millisecond
	defer func() { RequestTimeout = old }()
	var forms atomic.Int32
	forms.Store(1)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(250 * time.Millisecond)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer hs.Close()
	req, _ := http.NewRequest(http.MethodPost, hs.URL, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resp, err := doWithin(hs.Client(), req.WithContext(ctx), cancel, &forms)
	if err != nil {
		t.Fatalf("with an open form: %v", err)
	}
	resp.Body.Close()
	forms.Store(0)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	if _, err := doWithin(hs.Client(), req.WithContext(ctx2), cancel2, &forms); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("without a form: %v", err)
	}
}

// D348-40: a form open when its connection closes for a reconnect or a
// sign-in (the pool's HandOff) stays open; without one it is cancelled.
func TestFormSurvivesHandOff(t *testing.T) {
	for _, handoff := range []bool{true, false} {
		srv := mcptest.NewServer()
		srv.Extended = true
		opened := make(chan context.Context, 1)
		c := pipeServer(t, srv, Handlers{Request: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			opened <- ctx
			<-ctx.Done()
			return nil, ctx.Err()
		}})
		go func() { _, _ = c.CallTool(context.Background(), "ask", json.RawMessage(`{"message":"Who?"}`)) }()
		ctx := <-opened
		if handoff {
			c.HandOff(func() *Client { return nil })
		}
		_ = c.Close()
		select {
		case <-ctx.Done():
			if handoff {
				t.Fatal("the form was cancelled by a reconnect")
			}
		case <-time.After(300 * time.Millisecond):
			if !handoff {
				t.Fatal("the form stayed open after the connection ended")
			}
		}
	}
}
