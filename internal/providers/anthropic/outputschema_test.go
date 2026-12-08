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

// PROMPT-19: Request.OutputSchema goes as output_config.format with
// Claude Code's structured-outputs beta.
func TestOutputSchemaAsOutputConfig(t *testing.T) {
	var body map[string]json.RawMessage
	var beta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		beta = r.Header.Get("anthropic-beta")
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, APIKey: "k", Model: "m", Client: srv.Client()})
	s, err := a.CreateResponse(context.Background(), providers.Request{
		Messages:     []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}}},
		OutputSchema: json.RawMessage(`{"type":"object"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if got := string(body["output_config"]); got != `{"format":{"type":"json_schema","schema":{"type":"object"}}}` {
		t.Fatalf("output_config = %s", got)
	}
	if !strings.Contains(beta, "structured-outputs-2025-12-15") {
		t.Fatalf("beta = %q", beta)
	}
}
