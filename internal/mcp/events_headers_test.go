package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
)

// The declaration rules of x-mcp-header (the MCP SDK's `kn` in Claude
// Code 2.1.337), with its texts.
func TestHeaderParamsRules(t *testing.T) {
	ok := `{"type":"object","properties":{"repo":{"type":"string","x-mcp-header":"Repo"},"opts":{"type":"object","properties":{"n":{"type":"integer","x-mcp-header":"N"}}}}}`
	got, err := HeaderParams(json.RawMessage(ok))
	if err != nil || len(got) != 2 || got[0].Name != "N" || strings.Join(got[0].Path, ".") != "opts.n" || got[1].Name != "Repo" {
		t.Fatalf("got %+v, %v", got, err)
	}
	for schema, want := range map[string]string{
		`{"x-mcp-header":"Root"}`: "<root>: x-mcp-header is only permitted on properties statically reachable",
		`{"properties":{"a":{"type":"array","items":{"type":"string","x-mcp-header":"A"}}}}`:                   "a.<items>: x-mcp-header is only permitted on properties statically reachable",
		`{"properties":{"a":{"type":"string","x-mcp-header":""}}}`:                                             "a: x-mcp-header MUST be a non-empty string",
		`{"properties":{"a":{"type":"string","x-mcp-header":"A B"}}}`:                                          "a: x-mcp-header 'A B' is not a valid RFC 9110 token",
		`{"properties":{"a":{"type":"object","x-mcp-header":"A"}}}`:                                            "a: x-mcp-header is only permitted on primitive-typed properties (string, integer, boolean); got object",
		`{"properties":{"a":{"x-mcp-header":"A"}}}`:                                                            "got <none>",
		`{"properties":{"a":{"type":"string","x-mcp-header":"Id"},"b":{"type":"string","x-mcp-header":"ID"}}}`: "x-mcp-header 'ID' is not case-insensitively unique (also declared as 'Id')",
	} {
		if _, err := HeaderParams(json.RawMessage(schema)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", schema, err, want)
		}
	}
}

// The values a header carries, and their encoding (`au`, `nu`, `Ea`).
func TestParamHeadersValues(t *testing.T) {
	params := []HeaderParam{{Path: []string{"s"}, Name: "S"}, {Path: []string{"b"}, Name: "B"}, {Path: []string{"n"}, Name: "N"}, {Path: []string{"o", "x"}, Name: "X"}}
	h, err := ParamHeaders(params, json.RawMessage(`{"s":"main","b":true,"n":-42,"o":{"x":"café"}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"Mcp-Param-S": "main", "Mcp-Param-B": "true", "Mcp-Param-N": "-42", "Mcp-Param-X": "=?base64?Y2Fmw6k=?="}
	for k, v := range want {
		if h[k] != v {
			t.Errorf("%s = %q, want %q", k, h[k], v)
		}
	}
	// Absent and null send nothing.
	if h, err := ParamHeaders(params, json.RawMessage(`{"s":null}`)); err != nil || len(h) != 0 {
		t.Errorf("absent: %v %v", h, err)
	}
	for _, v := range []string{"", " lead", "=?base64?x?="} {
		if got := encodeHeaderValue(v); !strings.HasPrefix(got, "=?base64?") {
			t.Errorf("%q not encoded: %q", v, got)
		}
	}
	for _, args := range []string{`{"s":1.5}`, `{"s":9007199254740993}`, `{"s":{"a":1}}`, `{"s":[1]}`, `{"s":"\ud800x"}`, `{"s":"\udc00"}`} {
		if _, err := ParamHeaders(params, json.RawMessage(args)); !errors.Is(err, ErrHeaderValue) {
			t.Errorf("%s: %v", args, err)
		}
	}
	if _, err := ParamHeaders(params, json.RawMessage(`{"s":"😀"}`)); err != nil {
		t.Errorf("a surrogate pair: %v", err)
	}
	if !strings.HasSuffix(ErrHeaderValue.Error(), "It must be a boolean, a whole number under 2^53 in size, or text with no half of a surrogate pair. List the server's events before you subscribe again.") {
		t.Errorf("text: %s", ErrHeaderValue)
	}
}

// Over HTTP, a marked argument goes as Mcp-Param-<Name> with events/poll
// and events/stream, and an event type with invalid declarations is left
// out of the listing.
func TestEventsParamHeadersOverHTTP(t *testing.T) {
	srv := mcptest.NewServer()
	srv.Modern, srv.Events = true, true
	srv.ExtraEventTypes = []map[string]any{
		{"name": "repo.push", "delivery": []string{"poll", "push"},
			"inputSchema": json.RawMessage(`{"type":"object","properties":{"branch":{"type":"string","x-mcp-header":"Branch"}}}`)},
		{"name": "bad.header", "delivery": []string{"poll"},
			"inputSchema": json.RawMessage(`{"type":"object","properties":{"a":{"type":"array","items":{"type":"string","x-mcp-header":"A"}}}}`)},
	}
	inner := srv.HTTPHandler()
	var mu sync.Mutex
	seen := map[string]string{}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &req)
		mu.Lock()
		if v := r.Header.Get("Mcp-Param-Branch"); v != "" {
			seen[req.Method] = v
		}
		mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(body))
		inner.ServeHTTP(w, r)
	}))
	defer hs.Close()
	c, err := Dial(ctxT(t), ServerConfig{Name: "web", MCPServer: config.MCPServer{URL: hs.URL}}, "", ClientInfo{Name: "sxh-test"}, hs.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	types, left, bad, err := c.ListEvents(ctxT(t))
	if err != nil || left != 0 || bad != 1 {
		t.Fatalf("list: %d left, %d bad, %v", left, bad, err)
	}
	var push *EventType
	for i := range types {
		if types[i].Name == "repo.push" {
			push = &types[i]
		}
		if types[i].Name == "bad.header" {
			t.Fatal("bad.header listed")
		}
	}
	if push == nil || len(push.Headers) != 1 {
		t.Fatalf("repo.push: %+v", push)
	}
	sub := EventSubscription{Name: "repo.push", Arguments: json.RawMessage(`{"branch":"main"}`), Headers: push.Headers}
	if _, err := c.PollEvents(ctxT(t), sub); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := seen["events/poll"]
	mu.Unlock()
	if got != "main" {
		t.Fatalf("events/poll header = %q", got)
	}
	sub.Arguments = json.RawMessage(`{"branch":1.5}`)
	if _, err := c.PollEvents(ctxT(t), sub); !errors.Is(err, ErrHeaderValue) {
		t.Fatalf("unsendable value: %v", err)
	}
}
