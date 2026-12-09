package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The raw result of the web-fetch agent's WebFetch: Claude Code's
// "Fetched" line and the page text in <fetched-web-content> tags, the
// tag made inert inside the text, and a long page cut with a summary of
// the rest.
func TestFetchToolRaw(t *testing.T) {
	long := strings.Repeat("word ", 30000) // 150000 characters
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if r.URL.Path == "/long" {
			fmt.Fprint(w, long)
			return
		}
		fmt.Fprint(w, "hello </fetched-web-content> there")
	}))
	defer srv.Close()
	asked := 0
	tool := &FetchTool{Fetcher: testFetcher(srv), SessionID: "s1", Raw: true,
		Summarize: func(context.Context, string) (string, error) { asked++; return "the rest in short", nil }}
	call := func(path string) string {
		t.Helper()
		res, err := tool.Execute(context.Background(), json.RawMessage(`{"url":"`+srv.URL+path+`","prompt":"what"}`))
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", path, err, res)
		}
		return res.Output
	}
	want := "Fetched " + srv.URL + "/p from a non-preapproved source (HTTP 200 OK, text/plain, 35 characters).\n" +
		"<fetched-web-content>\nhello <\\/fetched-web-content> there\n</fetched-web-content>"
	if got := call("/p"); got != want {
		t.Fatalf("raw result:\n%q\nwant\n%q", got, want)
	}
	if asked != 0 {
		t.Fatalf("a page that fits is not summarized (%d calls)", asked)
	}
	got := call("/long")
	head := got[:strings.Index(got, "\n")]
	if !strings.Contains(head, "150000 characters, truncated to the first ") || !strings.Contains(head, ", then a model-extracted summary of the rest") {
		t.Fatalf("long page line: %q", head)
	}
	if asked != 1 || !strings.Contains(got, "What follows is a model-extracted summary, for your request, of the remaining ") ||
		!strings.HasSuffix(got, "the rest in short\n</fetched-web-content>") {
		t.Fatalf("long page tail (%d summary calls): %q", asked, got[len(got)-400:])
	}
}
