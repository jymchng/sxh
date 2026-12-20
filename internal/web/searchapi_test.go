package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
)

func envOf(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestHTTPSearcherGETTemplate(t *testing.T) {
	var gotURL, gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURL, gotKey = r.URL.RequestURI(), r.Header.Get("X-Key")
		fmt.Fprint(w, `{"data":{"items":[{"hits":[
			{"name":"Go","link":"https://go.dev/","about":"The Go language"},
			{"name":"No link"},
			{"name":"Docs","link":"https://go.dev/doc/","about":"Docs"},
			{"name":"Third","link":"https://pkg.go.dev/"}]}]}}`)
	}))
	defer srv.Close()
	h := &HTTPSearcher{Backend: "http", BaseURL: srv.URL + "/", Count: 2,
		Spec: SpecFromConfig(HTTPSpec{Method: http.MethodGet}, &config.WebSearchHTTP{
			URL:     "{url}/api?q={query}&n={count}&k=${URL_KEY}",
			Headers: map[string]string{"X-Key": "Bearer ${MY_KEY}"},
			Results: "data.items[0].hits",
			Fields:  &config.WebSearchFields{Title: "name", URL: "link", Snippet: "about"},
		}),
		Lookup: envOf(map[string]string{"MY_KEY": "s3cret", "URL_KEY": "a&b"}),
	}
	o, err := h.Search(context.Background(), SearchRequest{Query: "go lang"})
	if err != nil {
		t.Fatal(err)
	}
	if gotURL != "/api?q=go+lang&n=2&k=a%26b" || gotKey != "Bearer s3cret" {
		t.Fatalf("request %q key %q", gotURL, gotKey)
	}
	hits := o.Items[0].Hits
	if len(hits) != 2 || hits[0].URL != "https://go.dev/" || hits[0].Snippet != "The Go language" || hits[1].Title != "Docs" {
		t.Fatalf("hits %+v", hits)
	}
	text := SearchResultText(o)
	if !strings.Contains(text, `Links: [{"title":"Go","url":"https://go.dev/"},{"title":"Docs","url":"https://go.dev/doc/"}]`) || strings.Contains(text, "snippet") {
		t.Fatalf("the Links line must carry title and URL only:\n%s", text)
	}
}

func TestHTTPSearcherPOSTBody(t *testing.T) {
	var body map[string]any
	var ctype string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctype = r.Header.Get("Content-Type")
		_ = json.NewDecoder(r.Body).Decode(&body)
		fmt.Fprint(w, `{"results":[{"title":"A","url":"https://a.example/"}]}`)
	}))
	defer srv.Close()
	h := &HTTPSearcher{Backend: "http", BaseURL: srv.URL,
		Spec: SpecFromConfig(HTTPSpec{}, &config.WebSearchHTTP{Method: "post", URL: "{url}",
			Body:    json.RawMessage(`{"q":"{query}","limit":"{count}","only":"{allowed_domains}","skip":"{blocked_domains}","opts":{"lang":"en"}}`),
			Results: "results"}),
	}
	if _, err := h.Search(context.Background(), SearchRequest{Query: `say "hi"`, AllowedDomains: []string{"a.example"}}); err != nil {
		t.Fatal(err)
	}
	if body["q"] != `say "hi"` || body["limit"] != float64(10) || ctype != "application/json" {
		t.Fatalf("body %v type %q", body, ctype)
	}
	if only, _ := body["only"].([]any); len(only) != 1 || only[0] != "a.example" {
		t.Fatalf("allowed domains %v", body["only"])
	}
	if _, has := body["skip"]; has {
		t.Fatal("an empty domain list must leave its key out")
	}
	if body["opts"].(map[string]any)["lang"] != "en" {
		t.Fatalf("nested object %v", body["opts"])
	}
}

func TestHTTPSearcherErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/denied":
			http.Error(w, "Authentication required", http.StatusUnauthorized)
		case "/notjson":
			fmt.Fprint(w, "<html>")
		case "/object":
			fmt.Fprint(w, `{"results":{"a":1}}`)
		case "/empty":
			fmt.Fprint(w, `{"results":null}`)
		default:
			fmt.Fprint(w, `{"other":[]}`)
		}
	}))
	defer srv.Close()
	run := func(path string, spec config.WebSearchHTTP, env map[string]string) (SearchOutcome, error) {
		spec.URL = "{url}" + path
		if spec.Results == "" {
			spec.Results = "results"
		}
		h := &HTTPSearcher{Backend: "http", BaseURL: srv.URL, Spec: SpecFromConfig(HTTPSpec{}, &spec), Lookup: envOf(env)}
		return h.Search(context.Background(), SearchRequest{Query: "x"})
	}
	for _, c := range []struct {
		path string
		spec config.WebSearchHTTP
		want string
	}{
		{"/denied", config.WebSearchHTTP{}, "http search API returned HTTP 401: Authentication required"},
		{"/notjson", config.WebSearchHTTP{}, "http search API: bad response"},
		{"/object", config.WebSearchHTTP{}, `results path "results" is not an array`},
		{"/other", config.WebSearchHTTP{}, `results path "results" not found`},
		{"/ok", config.WebSearchHTTP{Headers: map[string]string{"Authorization": "Bearer ${UNSET_KEY}"}}, "${UNSET_KEY} is not set in the environment"},
	} {
		_, err := run(c.path, c.spec, nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.path, err, c.want)
		}
	}
	o, err := run("/empty", config.WebSearchHTTP{}, nil)
	if err != nil || len(o.Items) != 1 || len(o.Items[0].Hits) != 0 {
		t.Fatalf("a null result list is no results, not an error: %+v %v", o, err)
	}
	if !strings.Contains(SearchResultText(o), "No links found.") {
		t.Fatal(SearchResultText(o))
	}
}

func TestHTTPSearcherSiteFilterAndPostFilter(t *testing.T) {
	var q string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q = r.URL.Query().Get("q")
		fmt.Fprint(w, `{"results":[{"title":"A","url":"https://a.example/x"},{"title":"B","url":"https://b.example/"}]}`)
	}))
	defer srv.Close()
	h := &HTTPSearcher{Backend: "http", BaseURL: srv.URL,
		Spec: SpecFromConfig(HTTPSpec{}, &config.WebSearchHTTP{URL: "{url}/?q={query}", Results: "results", SiteFilter: "site:{domain}"})}
	o, err := h.Search(context.Background(), SearchRequest{Query: "go", AllowedDomains: []string{"a.example", "c.example"}})
	if err != nil {
		t.Fatal(err)
	}
	if q != "go site:a.example OR site:c.example" {
		t.Fatalf("query %q", q)
	}
	if hits := o.Items[0].Hits; len(hits) != 1 || hits[0].URL != "https://a.example/x" {
		t.Fatalf("the hits are filtered whatever the engine did: %+v", o.Items)
	}
	if !strings.Contains(SearchResultText(o), "1 result left out by allowed_domains or blocked_domains.") {
		t.Fatal(SearchResultText(o))
	}
}

func TestPresetsOverrideAndOptionalKey(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		fmt.Fprint(w, `{"payload":{"hits":[{"title":"Go","link":"https://go.dev/"}]}}`)
	}))
	defer srv.Close()
	client := func(context.Context) *http.Client { return srv.Client() }
	override := &config.WebSearchHTTP{Results: "payload.hits", Fields: &config.WebSearchFields{URL: "link"}}
	for _, key := range []string{"", "tok"} {
		s := &APISearcher{Backend: "searxng", URL: srv.URL, APIKey: key, HTTP: override, Client: client}
		o, err := s.Search(context.Background(), SearchRequest{Query: "go"})
		if err != nil || len(o.Items[0].Hits) != 1 {
			t.Fatalf("key %q: %+v %v", key, o, err)
		}
	}
	if auth[0] != "" || auth[1] != "Bearer tok" {
		t.Fatalf("searxng sends Authorization only with a key: %q", auth)
	}
	if _, err := (&APISearcher{Backend: "searxng"}).Search(context.Background(), SearchRequest{Query: "x"}); err == nil ||
		err.Error() != "searxng search needs the instance URL (web.search.url or SXH_SEARXNG_URL)" {
		t.Fatalf("searxng without a URL: %v", err)
	}
	if _, err := (&APISearcher{Backend: "nope"}).Search(context.Background(), SearchRequest{Query: "x"}); err == nil {
		t.Fatal("an unknown preset")
	}
}

func TestBraveCountCap(t *testing.T) {
	var count string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count = r.URL.Query().Get("count")
		fmt.Fprint(w, `{"web":{"results":[]}}`)
	}))
	defer srv.Close()
	s := &APISearcher{Backend: "brave", URL: srv.URL, APIKey: "k", Count: 50}
	if _, err := s.Search(context.Background(), SearchRequest{Query: "x"}); err != nil {
		t.Fatal(err)
	}
	if count != "20" {
		t.Fatalf("brave asks for at most 20, got %q", count)
	}
}

func writeScript(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "search.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCommandSearcher(t *testing.T) {
	dir := t.TempDir()
	stdin := filepath.Join(dir, "stdin.json")
	ok := writeScript(t, `cat > `+stdin+`
printf '{"results":[{"title":"Go","url":"https://go.dev/","snippet":"lang"},{"title":"x"},{"title":"Bad","url":"https://bad.example/"}]}'
`)
	c := &CommandSearcher{Command: ok}
	o, err := c.Search(context.Background(), SearchRequest{Query: "golang", BlockedDomains: []string{"bad.example"}})
	if err != nil {
		t.Fatal(err)
	}
	if hits := o.Items[0].Hits; len(hits) != 1 || hits[0].URL != "https://go.dev/" || hits[0].Snippet != "lang" {
		t.Fatalf("hits %+v", o.Items)
	}
	var in map[string]any
	raw, _ := os.ReadFile(stdin)
	if err := json.Unmarshal(raw, &in); err != nil || in["query"] != "golang" || in["count"] != float64(10) {
		t.Fatalf("stdin %s", raw)
	}
	if bd, _ := in["blocked_domains"].([]any); len(bd) != 1 {
		t.Fatalf("stdin domains %s", raw)
	}
	for _, cse := range []struct{ script, want string }{
		{`printf '{"error":"quota exceeded"}'`, "search command: quota exceeded"},
		{`echo "no route" >&2; exit 3`, "search command exited with status 3: no route"},
		{`echo hello`, "its output is not JSON"},
	} {
		_, err := (&CommandSearcher{Command: writeScript(t, cse.script)}).Search(context.Background(), SearchRequest{Query: "x"})
		if err == nil || !strings.Contains(err.Error(), cse.want) {
			t.Errorf("%q: got %v, want %q", cse.script, err, cse.want)
		}
	}
	_, err = (&CommandSearcher{Command: "sleep 5", Timeout: 100 * time.Millisecond}).Search(context.Background(), SearchRequest{Query: "x"})
	if err == nil || !strings.Contains(err.Error(), "timed out after 100ms") {
		t.Fatalf("timeout: %v", err)
	}
}

func TestMCPSearcher(t *testing.T) {
	var gotArgs string
	call := func(texts []string, structured string, isErr bool) MCPCaller {
		return func(_ context.Context, server, tool string, args json.RawMessage) ([]string, json.RawMessage, bool, error) {
			gotArgs = server + "/" + tool + " " + string(args)
			return texts, json.RawMessage(structured), isErr, nil
		}
	}
	s := &MCPSearcher{Server: "searx", Tool: "search", Arguments: json.RawMessage(`{"q":"{query}","n":"{count}"}`),
		Call: call(nil, `{"results":[{"title":"Go","url":"https://go.dev/","content":"c"}]}`, false)}
	o, err := s.Search(context.Background(), SearchRequest{Query: "golang"})
	if err != nil || len(o.Items[0].Hits) != 1 || o.Items[0].Hits[0].Snippet != "c" {
		t.Fatalf("structured: %+v %v", o, err)
	}
	if gotArgs != `searx/search {"n":10,"q":"golang"}` {
		t.Fatalf("args %s", gotArgs)
	}
	s = &MCPSearcher{Server: "s", Tool: "t", Call: call([]string{`[{"title":"A","url":"https://a.example/"}]`}, "", false)}
	if o, err = s.Search(context.Background(), SearchRequest{Query: "x"}); err != nil || len(o.Items[0].Hits) != 1 || gotArgs != `s/t {"query":"x"}` {
		t.Fatalf("json text: %+v %v %s", o, err, gotArgs)
	}
	text := "Title: Go home\nURL: https://go.dev/\n\n- [Docs](https://go.dev/doc/) the docs\n"
	s = &MCPSearcher{Server: "s", Tool: "t", Call: call([]string{text}, "", false)}
	o, err = s.Search(context.Background(), SearchRequest{Query: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if hits := o.Items[0].Hits; len(hits) != 2 || hits[0].URL != "https://go.dev/doc/" || hits[0].Title != "Docs" || hits[1].Title != "Go home" {
		t.Fatalf("links in text: %+v", hits)
	}
	s = &MCPSearcher{Server: "s", Tool: "t", Call: call([]string{"rate limited"}, "", true)}
	if _, err := s.Search(context.Background(), SearchRequest{Query: "x"}); err == nil || !strings.Contains(err.Error(), "mcp search (s/t) failed: rate limited") {
		t.Fatalf("tool error: %v", err)
	}
	if _, err := (&MCPSearcher{}).Search(context.Background(), SearchRequest{Query: "x"}); err == nil {
		t.Fatal("no MCP caller")
	}
}

func TestBudgetRefills(t *testing.T) {
	now := time.Unix(1000, 0)
	rate := 60 // one search back per minute
	b := NewBudget(func() int { return 2 })
	b.Now = func() time.Time { return now }
	b.Refills = func(string) int { return rate }
	for i := 0; i < 2; i++ {
		if ok, _, _ := b.TryConsume("s"); !ok {
			t.Fatalf("search %d refused", i)
		}
	}
	ok, limit, refills := b.TryConsume("s")
	if ok || limit != 2 || refills != 60 {
		t.Fatalf("third search: ok=%v limit=%d refills=%d", ok, limit, refills)
	}
	now = now.Add(59 * time.Second)
	if ok, _, _ := b.TryConsume("s"); ok {
		t.Fatal("refilled too early")
	}
	now = now.Add(time.Second)
	if ok, _, _ := b.TryConsume("s"); !ok {
		t.Fatal("one search must come back after a minute")
	}
	if ok, _, _ := b.TryConsume("other"); !ok {
		t.Fatal("sessions have budgets of their own")
	}
	rate = 0
	now = now.Add(time.Hour)
	if ok, _, refills := b.TryConsume("s"); ok || refills != 0 {
		t.Fatal("rate 0 (the smaller of now and before) gives nothing back")
	}
}

func TestBudgetText(t *testing.T) {
	off := BudgetText(200, 0)
	if !strings.Contains(off, "(limit: 200 WebSearch calls, shared by every agent in this session; it does not refill). Continue with the information already gathered instead of searching again") {
		t.Fatal(off)
	}
	on := BudgetText(1, 100)
	for _, want := range []string{
		"(limit: 1 WebSearch call shared by every agent in this session; the budget refills at about 100 calls per hour, so searching becomes possible again later in the session).",
		"Do not pause or wait for the refill: continue with the information already gathered and say so in your answer; do not work around the limit",
		"ask the user to raise SXH_MAX_WEB_SEARCHES_PER_SESSION.",
	} {
		if !strings.Contains(on, want) {
			t.Fatalf("missing %q in\n%s", want, on)
		}
	}
}

type namedSearcher string

func (n namedSearcher) Name() string { return string(n) }
func (n namedSearcher) Search(context.Context, SearchRequest) (SearchOutcome, error) {
	return SearchOutcome{}, nil
}

func TestSearchDescriptionUSOnly(t *testing.T) {
	if !strings.Contains(SearchDescription(), " US-only.") {
		t.Fatal("Claude Code's WebSearch description says US-only; this test checks it is left out for other backends")
	}
	for name, want := range map[string]bool{"anthropic": true, "searxng": false, "http": false, "command": false, "mcp": false, "openai": false} {
		d := (&SearchTool{Searcher: namedSearcher(name)}).Definition().Description
		if strings.Contains(d, "US-only") != want {
			t.Errorf("%s: US-only shown = %v, want %v", name, !want, want)
		}
	}
	if d := (&SearchTool{}).Definition().Description; !strings.Contains(d, "US-only") {
		t.Error("without a session the description is Claude Code's")
	}
}

func TestLinksInDedupes(t *testing.T) {
	hits := LinksIn("see https://a.example/x, and [A](https://a.example/x)\nhttps://b.example/.")
	if len(hits) != 2 || hits[0].Title != "A" || hits[1].URL != "https://b.example/" {
		t.Fatalf("%+v", hits)
	}
}
