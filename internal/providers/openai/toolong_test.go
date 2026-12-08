package openai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// COMPACT-12: the refusals of OpenAI-compatible servers reach the agent
// loop as prompt-too-long errors, which reactive compaction answers.
func TestPromptTooLongRefusals(t *testing.T) {
	cases := []struct {
		status        int
		body          string
		actual, limit int64
	}{
		{400, `{"error":{"message":"This model's maximum context length is 128000 tokens. However, your messages resulted in 130500 tokens. Please reduce the length of the messages.","type":"invalid_request_error","code":"context_length_exceeded"}}`, 130500, 128000},
		{400, `{"error":{"message":"Input exceeds the context window","code":"context_length_exceeded"}}`, 0, 0},
		{413, `{"error":{"message":"Request Entity Too Large"}}`, 0, 0},
	}
	for _, c := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, c.body)
		}))
		a := New(Options{BaseURL: srv.URL, Model: "gpt-test", Client: srv.Client()})
		_, err := a.CreateResponse(context.Background(), providers.Request{Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}}}})
		srv.Close()
		tl, ok := providers.PromptTooLong(err)
		if !ok || tl.Actual != c.actual || tl.Limit != c.limit {
			t.Errorf("HTTP %d: %+v %v (err %v)", c.status, tl, ok, err)
		}
	}
}
