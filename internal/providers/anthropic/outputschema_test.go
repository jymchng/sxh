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

// Fact 02:61: CLAUDE_CODE_DISABLE_STRUCTURED_OUTPUTS (any value) and
// CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS turn structured outputs off:
// no output_config.format and no beta (Claude Code 2.1.337 `sfr`).
func TestStructuredOutputsDisabled(t *testing.T) {
	for _, name := range []string{"CLAUDE_CODE_DISABLE_STRUCTURED_OUTPUTS", "CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS"} {
		var raw, beta string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			beta = r.Header.Get("anthropic-beta")
			b, _ := io.ReadAll(r.Body)
			raw = string(b)
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		}))
		a := New(Options{BaseURL: srv.URL, APIKey: "k", Model: "m", Client: srv.Client()})
		t.Setenv(name, "1")
		s, err := a.CreateResponse(context.Background(), providers.Request{
			Messages:     []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}}},
			OutputSchema: json.RawMessage(`{"type":"object"}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
		srv.Close()
		t.Setenv(name, "")
		if strings.Contains(raw, "json_schema") || strings.Contains(beta, "structured-outputs") {
			t.Fatalf("%s: format or beta sent: beta %q body %s", name, beta, raw)
		}
	}
}
