package anthropic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// OWN-122: a request with no tool has "tools": [] where Claude Code has
// it, after "system" (2.1.358, live, parity run oddcli/tools-bogus); a
// side query keeps it at the end, once.
func TestRequestWithNoToolsHasAnEmptyList(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Client: srv.Client()})
	_, _ = a.CreateResponse(context.Background(), providers.Request{Model: "claude-opus-5-6", System: "s"})
	_, _ = a.CreateResponse(context.Background(), providers.Request{Model: "claude-opus-5-6", System: "s", Helper: true})
	if len(bodies) != 2 {
		t.Fatalf("%d requests", len(bodies))
	}
	if b := bodies[0]; strings.Count(b, `"tools":[]`) != 1 || strings.Index(b, `"tools":[]`) > strings.Index(b, `"max_tokens"`) {
		t.Errorf("main request: %s", b)
	}
	if b := bodies[1]; strings.Count(b, `"tools"`) != 1 || !strings.Contains(b, `"tools":[]`) {
		t.Errorf("side query: %s", b)
	}
}
