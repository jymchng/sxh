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

// WebSearch asks with web_search_options and reports the url_citation
// annotations (else the answer's markdown links) as one hit set, after a
// server_tool_use block naming the query, then the answer's text.
func TestWebSearchOptions(t *testing.T) {
	answers := []string{
		`{"choices":[{"message":{"content":"Go 1.25 ([go.dev](https://go.dev/dl/))","annotations":[{"type":"url_citation","url_citation":{"url":"https://go.dev/dl/","title":"Downloads"}}]}}]}`,
		`{"choices":[{"message":{"content":"See [Go](https://go.dev/) and [Go](https://go.dev/)."}}]}`,
	}
	var got map[string]any
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		_, _ = io.WriteString(w, answers[n])
		n++
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, APIKey: "sk", Model: "gpt-test", Client: srv.Client()})
	resp, err := a.WebSearch(context.Background(), providers.WebSearchRequest{Prompt: "p", Query: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["web_search_options"]; !ok || got["stream"] != false {
		t.Fatalf("request %v", got)
	}
	b := resp.Blocks
	if len(b) != 3 || b[0].Type != providers.BlockServerToolUse || b[0].Query != "go" ||
		len(b[1].Hits) != 1 || b[1].Hits[0].Title != "Downloads" || b[2].Type != providers.BlockText {
		t.Fatalf("blocks %+v", b)
	}
	resp, err = a.WebSearch(context.Background(), providers.WebSearchRequest{Prompt: "p", Query: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if h := resp.Blocks[1].Hits; len(h) != 1 || h[0].URL != "https://go.dev/" {
		t.Fatalf("markdown links %+v", h)
	}
}
