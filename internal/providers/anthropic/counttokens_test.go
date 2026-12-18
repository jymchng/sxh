package anthropic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// TOOL-20: count_tokens as Claude Code 2.1.341 calls it (parity capture
// read-state/partial-view.txt): path, betas and body.
func TestCountTokensRequest(t *testing.T) {
	var path, query, betas, accept, body string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path, query, betas, accept, body = r.URL.Path, r.URL.RawQuery, r.Header.Get("anthropic-beta"), r.Header.Get("Accept"), string(b)
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = io.WriteString(w, `{"input_tokens":42743}`)
		} else {
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"not_found_error","message":"no"}}`)
		}
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, APIKey: "k", Model: "claude-opus-5-5"})
	n, ok := providers.CountTokens(context.Background(), a, "claude-opus-5-5", "line 1\n<a>")
	if !ok || n != 42743 {
		t.Fatalf("count = %d %v", n, ok)
	}
	if path != "/v1/messages/count_tokens" || query != "beta=true" || accept != "application/json" {
		t.Fatalf("request: %s?%s accept %q", path, query, accept)
	}
	if want := "claude-code-20250219,interleaved-thinking-2025-05-14,context-management-2025-06-27,token-counting-2024-11-01"; betas != want {
		t.Fatalf("betas %q", betas)
	}
	if want := `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"line 1\n<a>"}],"tools":[]}`; body != want {
		t.Fatalf("body %s", body)
	}
	status = http.StatusNotFound
	if _, ok := providers.CountTokens(context.Background(), a, "claude-opus-5-5", "x"); ok {
		t.Fatal("a refused count counted")
	}
}

// Claude Code 2.1.351's /context counts with tools declared (parity run
// slash/context-json): "foo" and each tool's name, description and input
// schema, nothing else.
func TestCountRequestTokensWithTools(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		_, _ = io.WriteString(w, `{"input_tokens":1234}`)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, APIKey: "k", Model: "claude-opus-5-5"})
	n, err := a.CountRequestTokens(context.Background(), "claude-opus-5-5", "foo",
		[]providers.ToolDef{{Name: "CronList", Description: "List <jobs>", InputSchema: []byte(`{"type":"object","properties":{}}`), Deferred: true}, {Name: "X"}})
	if err != nil || n != 1234 {
		t.Fatalf("count = %d %v", n, err)
	}
	want := `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"foo"}],"tools":[{"name":"CronList","description":"List <jobs>","input_schema":{"type":"object","properties":{}}},{"name":"X","input_schema":{"type":"object"}}]}`
	if body != want {
		t.Fatalf("body\n%s\nwant\n%s", body, want)
	}
}
