package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// WebSearch sends Claude Code's side request (web_search_20250305 forced
// through tool_choice, domain filters, max_uses) and reports the blocks
// in order, error codes included.
func TestWebSearchServerTool(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "ak" {
			t.Errorf("request %s key %q", r.URL.Path, r.Header.Get("x-api-key"))
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		_, _ = io.WriteString(w, `{"content":[
 {"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{"query":"go 1.25"}},
 {"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":[{"type":"web_search_result","title":"Go 1.25","url":"https://go.dev/blog/go1.25"}]},
 {"type":"server_tool_use","id":"srvtoolu_2","name":"web_search","input":{"query":"x"}},
 {"type":"web_search_tool_result","tool_use_id":"srvtoolu_2","content":{"type":"web_search_tool_result_error","error_code":"max_uses_exceeded"}},
 {"type":"text","text":"Go 1.25 is out."}],
 "usage":{"input_tokens":10,"output_tokens":5,"server_tool_use":{"web_search_requests":2}}}`)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, APIKey: "ak", Model: "claude-test", Client: srv.Client()})
	resp, err := a.WebSearch(context.Background(), providers.WebSearchRequest{
		Prompt: "Perform a web search for the query: go 1.25", System: "sys",
		AllowedDomains: []string{"go.dev"}, MaxUses: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	tool := got["tools"].([]any)[0].(map[string]any)
	if tool["type"] != "web_search_20250305" || tool["max_uses"] != float64(8) || tool["allowed_domains"].([]any)[0] != "go.dev" {
		t.Fatalf("tool %v", tool)
	}
	if tc := got["tool_choice"].(map[string]any); tc["type"] != "tool" || tc["name"] != "web_search" || got["model"] != "claude-test" || got["system"] != "sys" {
		t.Fatalf("request %v", got)
	}
	b := resp.Blocks
	if len(b) != 5 || b[0].Query != "go 1.25" || len(b[1].Hits) != 1 || b[1].Hits[0].URL != "https://go.dev/blog/go1.25" ||
		b[3].ErrorCode != "max_uses_exceeded" || b[4].Text != "Go 1.25 is out." || resp.Usage.InputTokens != 10 {
		t.Fatalf("blocks %+v", b)
	}
	// Fact 15:7: the searches the server ran are counted.
	if resp.Usage.WebSearchRequests != 2 {
		t.Fatalf("web search requests = %d", resp.Usage.WebSearchRequests)
	}
}
