package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// PROMPT-27: fast mode sends "speed": "fast" after output_config with
// Claude Code's fast-mode beta.
func TestFastModeSpeed(t *testing.T) {
	var raw []byte
	var beta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		beta = r.Header.Get("anthropic-beta")
		raw, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, APIKey: "k", Model: "claude-opus-5-5", Client: srv.Client()})
	s, err := a.CreateResponse(context.Background(), providers.Request{
		Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}}},
		Effort:   "high", Speed: providers.SpeedFast,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	var body map[string]json.RawMessage
	_ = json.Unmarshal(raw, &body)
	if string(body["speed"]) != `"fast"` || !strings.Contains(beta, providers.BetaFastMode) {
		t.Fatalf("speed=%s beta=%q", body["speed"], beta)
	}
	if i, j := strings.Index(string(raw), `"output_config"`), strings.Index(string(raw), `"speed"`); i < 0 || j < i {
		t.Fatalf("speed is not after output_config: %s", raw)
	}
}
