package transcript

import (
	"strings"
	"testing"
	"time"
)

// TOOL-10/TOOL-11: WebFetch and WebSearch rows as Claude Code draws
// WebFetch and WebSearch.
func TestWebToolRows(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	run := func(id, name string, args map[string]any, out string, extra map[string]any) {
		f.call("T1", id, name, args)
		f.toolStarted("T1", id, name)
		f.resultWith("T1", id, out, false, extra)
		f.toolEnded("T1", id, name, false)
	}
	run("c1", "WebFetch", map[string]any{"url": "https://go.dev/doc/", "prompt": "summary"}, "Go docs answer",
		map[string]any{"web": map[string]any{"kind": "fetch", "bytes": 12595, "code": 200, "code_text": "OK"}})
	run("c2", "WebSearch", map[string]any{"query": "go 1.25 release"}, "Web search results for query: ...",
		map[string]any{"web": map[string]any{"kind": "search", "search_count": 2, "duration_seconds": 65.2}})
	run("c3", "WebSearch", map[string]any{"query": "nothing"}, "x",
		map[string]any{"web": map[string]any{"kind": "search", "search_count": 0, "duration_seconds": 0.4}})
	scr := screenText(m, f.s, 100, 40, opts())
	for _, want := range []string{
		"● Fetch(https://go.dev/doc/)\n  ⎿ \u00a0Received 12.3KB (200 OK)",
		"● Web Search(\"go 1.25 release\")\n  ⎿ \u00a0Did 2 searches in 1m 5s",
		"● Web Search(\"nothing\")\n  ⎿ \u00a0Did no searches",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
	if strings.Contains(scr, "Go docs answer") {
		t.Fatalf("answer shown collapsed:\n%s", scr)
	}
	o := opts()
	o.Detailed = true
	if scr := screenText(m, f.s, 100, 40, o); !strings.Contains(scr, "Go docs answer") {
		t.Fatalf("detailed view lacks the answer:\n%s", scr)
	}
	// The detailed view names both arguments of the fetch (Claude Code
	// 2.1.358, live).
	if scr := screenText(m, f.s, 100, 40, o); !strings.Contains(scr, `● Fetch(url: "https://go.dev/doc/", prompt: "summary")`) {
		t.Fatalf("detailed fetch row:\n%s", scr)
	}
	for n, want := range map[int64]string{512: "512 bytes", 1024: "1KB", 1536 * 1024: "1.5MB"} {
		if got := webFileSize(n); got != want {
			t.Errorf("webFileSize(%d) = %q", n, got)
		}
	}
	if SearchSummary(1, 4.2) != "Did 1 search in 4s" || SearchSummary(3, 120) != "Did 3 searches in 2m" {
		t.Fatal(SearchSummary(1, 4.2), SearchSummary(3, 120))
	}
}
