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
