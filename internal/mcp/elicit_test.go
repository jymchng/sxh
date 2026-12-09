package mcp

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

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
