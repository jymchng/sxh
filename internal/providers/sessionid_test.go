package providers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The session id headers (OWN-078): X-SXH-Session-Id and X-Session-Id always,
// X-Claude-Code-Session-Id except to api.anthropic.com, a configured
// header of the same name wins, nothing without a session id.
func TestSessionIDHeaders(t *testing.T) {
	cases := []struct {
		name, url, id string
		preset        http.Header
		sxh, cc       string
	}{
		{"gateway", "https://api.commandcode.ai/provider/v1/chat/completions", "ses_1", nil, "ses_1", "ses_1"},
		{"anthropic api host", "https://api.anthropic.com/v1/messages", "ses_1", nil, "ses_1", ""},
		{"anthropic api host, any case", "https://API.Anthropic.com/v1/messages", "ses_1", nil, "ses_1", ""},
		{"no session", "https://gw.example/v1/messages", "", nil, "", ""},
		{"custom header wins", "https://gw.example/v1/messages", "ses_1",
			http.Header{"X-Claude-Code-Session-Id": {"mine"}, "X-Sxh-Session-Id": {"mine2"}}, "mine2", "mine"},
		{"unsendable id", "https://gw.example/v1/messages", "bad\nid", nil, "", ""},
		{"too long", "https://gw.example/v1/messages", strings.Repeat("a", 257), nil, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(WithSessionID(context.Background(), c.id), http.MethodPost, c.url, nil)
			for k, v := range c.preset {
				req.Header[k] = v
			}
			setSessionHeaders(req)
			if got := req.Header.Get(HeaderSXHSessionID); got != c.sxh {
				t.Errorf("%s = %q, want %q", HeaderSXHSessionID, got, c.sxh)
			}
			if got, want := req.Header.Get(HeaderSessionID), c.sxh; c.preset == nil && got != want {
				t.Errorf("%s = %q, want %q", HeaderSessionID, got, want)
			}
			if got := req.Header.Get(HeaderClaudeCodeSessionID); got != c.cc {
				t.Errorf("%s = %q, want %q", HeaderClaudeCodeSessionID, got, c.cc)
			}
		})
	}
}

// A request's metadata gives the session id when the context has none;
// the context's id stays when it has one.
func TestRequestContextSessionID(t *testing.T) {
	req := Request{Metadata: &Metadata{SessionID: "ses_md"}}
	if got := SessionIDFrom(RequestContext(context.Background(), req)); got != "ses_md" {
		t.Fatalf("from metadata: %q", got)
	}
	ctx := WithSessionID(context.Background(), "ses_ctx")
	if got := SessionIDFrom(RequestContext(ctx, req)); got != "ses_ctx" {
		t.Fatalf("context id replaced: %q", got)
	}
	if got := SessionIDFrom(RequestContext(context.Background(), Request{})); got != "" {
		t.Fatalf("no metadata: %q", got)
	}
}
