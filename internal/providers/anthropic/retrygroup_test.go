package anthropic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// OWN-122: CLAUDE_CODE_RETRY_GROUP_HEADER adds anthropic-retry-group-id,
// a UUID that the tries of one request share and that the next request
// changes (Claude Code 2.1.358, live: three tries answered 529 carried
// one value). Off by default.
func TestRetryGroupHeader(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		got = append(got, r.Header.Get(providers.RetryGroupHeader))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, okSSE)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Model: "claude-opus-4-7", Client: srv.Client()})
	req := providers.Request{Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}}}}
	call := func(ctx context.Context) {
		t.Helper()
		stream, err := a.CreateResponse(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		stream.Close()
	}
	call(context.Background())
	if got[0] != "" {
		t.Fatalf("header without the variable: %q", got[0])
	}
	e, _ := netx.NewEnvs(netx.Config{}, func(string) (string, bool) { return "", false }, nil).For([]netx.EnvLayer{{Label: "test", Values: map[string]string{providers.EnvRetryGroupHeader: "1"}}})
	on := netx.WithEnv(context.Background(), e)
	try := providers.WithRetryGroup(on)
	call(try)
	call(try) // a retry of the same request
	call(providers.WithRetryGroup(on))
	call(on) // a caller that does not retry
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	for _, id := range got[1:] {
		if !uuid.MatchString(id) {
			t.Fatalf("not a UUID: %q", id)
		}
	}
	if got[1] != got[2] || got[3] == got[1] || got[4] == got[3] || got[4] == got[1] {
		t.Fatalf("groups %q", got[1:])
	}
}
