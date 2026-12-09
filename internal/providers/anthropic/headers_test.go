package anthropic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// An Authorization header (for example a gateway token) replaces x-api-key.
func TestAnthropicCustomHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, APIKey: "sk-ant", Model: "m", Client: srv.Client(),
		Header: http.Header{"Authorization": {"Bearer gw"}, "X-Team": {"core"}}})
	_, _ = a.CreateResponse(context.Background(), providers.Request{})
	if got.Get("x-api-key") != "" || got.Get("Authorization") != "Bearer gw" || got.Get("X-Team") != "core" ||
		got.Get("anthropic-version") == "" {
		t.Fatalf("headers sent: %v", got)
	}
}

// CONF-57: --betas reach the anthropic-beta header, after the
// provider's own, without repeats.
func TestAddBetas(t *testing.T) {
	r, _ := http.NewRequest(http.MethodPost, "http://x", nil)
	r.Header.Set("anthropic-beta", "a, b")
	(&Adapter{}).setBetas(r.Header, []string{"b", "c"})
	if got := r.Header.Get("anthropic-beta"); got != "a,b,c" {
		t.Fatalf("anthropic-beta = %q", got)
	}
}
