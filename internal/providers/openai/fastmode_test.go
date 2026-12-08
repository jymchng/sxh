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

// PROMPT-27: fast mode on an OpenAI-compatible provider is the priority
// service tier on the same model.
func TestFastModeServiceTier(t *testing.T) {
	var body map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, openaiSSE)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, APIKey: "k", Model: "m", Client: srv.Client()})
	for _, speed := range []string{providers.SpeedFast, ""} {
		body = nil
		s, err := a.CreateResponse(context.Background(), providers.Request{
			Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}}},
			Speed:    speed,
		})
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
		want := ""
		if speed != "" {
			want = `"priority"`
		}
		if got := string(body["service_tier"]); got != want {
			t.Fatalf("speed %q: service_tier = %s", speed, got)
		}
	}
}
