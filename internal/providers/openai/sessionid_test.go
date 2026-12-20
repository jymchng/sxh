package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// An OpenAI-compatible endpoint (Command Code, LiteLLM, ...) gets the
// conversation's session id as X-Claude-Code-Session-Id and
// X-SXH-Session-Id, and as X-Session-Id (OpenCode's header) (OWN-078); a configured header of the same name wins.
func TestOpenAISessionIDHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, APIKey: "k", Model: "m", Client: srv.Client()})
	_, _ = a.CreateResponse(context.Background(), providers.Request{Metadata: &providers.Metadata{SessionID: "ses_abc"}})
	if got.Get("X-Claude-Code-Session-Id") != "ses_abc" || got.Get("X-SXH-Session-Id") != "ses_abc" || got.Get("X-Session-Id") != "ses_abc" {
		t.Fatalf("session headers: %v", got)
	}
	_, _ = a.CreateResponse(providers.WithSessionID(context.Background(), "ses_root"), providers.Request{Metadata: &providers.Metadata{SessionID: "ses_abc"}})
	if got.Get("X-Claude-Code-Session-Id") != "ses_root" {
		t.Fatalf("context id not used: %v", got)
	}

	b := New(Options{BaseURL: srv.URL, APIKey: "k", Model: "m", Client: srv.Client(),
		Header: http.Header{"X-Claude-Code-Session-Id": {"mine"}}})
	_, _ = b.CreateResponse(context.Background(), providers.Request{Metadata: &providers.Metadata{SessionID: "ses_abc"}})
	if v := got.Values("X-Claude-Code-Session-Id"); len(v) != 1 || v[0] != "mine" || got.Get("X-SXH-Session-Id") != "ses_abc" {
		t.Fatalf("configured header: %v", got)
	}

	_, _ = a.CreateResponse(context.Background(), providers.Request{})
	if got.Get("X-Claude-Code-Session-Id") != "" || got.Get("X-SXH-Session-Id") != "" || got.Get("X-Session-Id") != "" {
		t.Fatalf("headers without a session: %v", got)
	}
}
