package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// PROMPT-19: Request.OutputSchema goes as response_format json_schema.
func TestOutputSchemaAsResponseFormat(t *testing.T) {
	var body map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, openaiSSE)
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
	if got := string(body["response_format"]); got != `{"type":"json_schema","json_schema":{"name":"output","schema":{"type":"object"},"strict":true}}` {
		t.Fatalf("response_format = %s", got)
	}
}
