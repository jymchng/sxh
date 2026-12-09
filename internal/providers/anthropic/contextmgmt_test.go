package anthropic

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// COMPACT-15: with thinking on, Claude Code's context_management (the
// clear_thinking_20251015 edit keeping every thinking block) under its
// beta; a server that refuses it gets the request again without it, and
// later requests leave it out.
func TestContextManagement(t *testing.T) {
	var mu sync.Mutex
	type seen struct {
		cm   string
		beta string
	}
	var got []seen
	refuse := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]json.RawMessage
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		got = append(got, seen{string(body["context_management"]), r.Header.Get("anthropic-beta")})
		mu.Unlock()
		if refuse && body["context_management"] != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"context_management: Extra inputs are not permitted"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, okSSE)
	}))
	defer srv.Close()

	req := providers.Request{Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}}},
		Effort: providers.EffortHigh}
	const edit = `{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]}`

	refuse = false
	a := New(Options{BaseURL: srv.URL, Model: "claude-opus-4-7", Client: srv.Client()})
	if err := drain(t, a, req); err != nil {
		t.Fatal(err)
	}
	if got[0].cm != edit || !strings.Contains(got[0].beta, betaContextManagement) {
		t.Fatalf("thinking on: %+v", got[0])
	}
	off := req
	off.Thinking = providers.ThinkingDisabled
	if err := drain(t, a, off); err != nil {
		t.Fatal(err)
	}
	// Without thinking the edit is left out; the beta stays, as on
	// Claude Code's helper calls.
	if got[1].cm != "" || !strings.Contains(got[1].beta, betaContextManagement) {
		t.Fatalf("thinking off: %+v", got[1])
	}
	old := New(Options{BaseURL: srv.URL, Model: "claude-3-7-sonnet-latest", Client: srv.Client()})
	if err := drain(t, old, req); err != nil {
		t.Fatal(err)
	}
	if got[2].cm != "" || strings.Contains(got[2].beta, betaContextManagement) {
		t.Fatalf("claude-3: %+v", got[2])
	}

	refuse = true
	got = nil
	b := New(Options{BaseURL: srv.URL, Model: "claude-opus-4-7", Client: srv.Client()})
	for i := 0; i < 2; i++ {
		if err := drain(t, b, req); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	if len(got) != 3 || got[0].cm != edit || got[1].cm != "" || got[2].cm != "" || strings.Contains(got[2].beta, betaContextManagement) {
		t.Fatalf("refused: %+v", got)
	}
}
