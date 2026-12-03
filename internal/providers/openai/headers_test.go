package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// Custom headers reach the endpoint; a configured Authorization header is
// sent instead of the bearer key, and only once.
func TestOpenAICustomHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, APIKey: "UNUSED", Model: "m", Client: srv.Client(),
		Header: http.Header{"Authorization": {"Bearer cmd-key"}, "X-Team": {"core"}}})
	_, _ = a.CreateResponse(context.Background(), providers.Request{})
	if v := got.Values("Authorization"); len(v) != 1 || v[0] != "Bearer cmd-key" || got.Get("X-Team") != "core" {
		t.Fatalf("headers sent: %v", got)
	}
	if got.Get("Content-Type") != "application/json" {
		t.Fatalf("content type: %v", got)
	}
}
