package server_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// Memory recall as Claude Code 2.1.337 (HEa, wYt, KKi, JVi): the
// selector sees the list of memory files and the prompt, and what it
// picks joins the conversation at the next tool-round boundary, headed
// by "Memory: <path>:" (with the age sentence of an old memory). The
// index is not loaded, and a recalled file is not recalled again.
func TestMemoryRecall(t *testing.T) {
	t.Setenv("SXH_MEMORY_RECALL", "1")
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	sid := newSession(t, c, ws, "controller")
	l, err := c.MemoryList(ctx, sid)
	if err != nil || l.Roots["project"] == "" {
		t.Fatalf("memory.list: %v %+v", err, l)
	}
	root := l.Roots["project"]
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string, age time.Duration) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	write("MEMORY.md", "- [Build](build.md) — INDEX-MARKER\n", 0)
	write("build.md", "---\nname: build\ndescription: how the project builds\nmetadata:\n  type: project\n---\n\nBUILD-FACT\n", 72*time.Hour)
	write("taste.md", "---\nname: taste\ndescription: favourite colour\nmetadata:\n  type: user\n---\n\nTASTE-FACT\n", time.Hour)

	// The model's first answer takes longer than the selector's, so the
	// recall is ready at the boundary after its tool call.
	writeFile(t, ws, "a.txt", "A\n")
	pwd, _ := json.Marshal(map[string]any{"file_path": filepath.Join(ws, "a.txt")})
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{
		{MatchSystem: "You are selecting memories", Steps: []fakeStep{
			{Text: []string{`{"selected_memories": ["[project] build.md", "missing.md"]}`}},
			{Text: []string{`{"selected_memories": ["build.md"]}`}},
		}},
		{Match: "how do", Steps: []fakeStep{
			{ToolCalls: []fakeCall{{ID: "b1", Name: "Read", Args: pwd}}, FirstTokenDelayMS: 400},
			{Text: []string{"with make"}},
		}},
		{Match: "and again", Steps: []fakeStep{
			{ToolCalls: []fakeCall{{ID: "b2", Name: "Read", Args: pwd}}, FirstTokenDelayMS: 400},
			{Text: []string{"still make"}},
		}},
	}})
	submitAndWait(t, d, c, sid, "how do I build this", "COMPLETED")

	var selector, main []string
	text := func(i int) string {
		var b strings.Builder
		for _, m := range d.Fake().Requests()[i].Messages {
			b.WriteString(m.Text() + "\n")
		}
		return b.String()
	}
	for i, r := range d.Fake().Requests() {
		if strings.HasPrefix(r.System, "You are selecting memories") {
			selector = append(selector, text(i))
		} else if len(r.Tools) > 0 {
			main = append(main, text(i))
		}
	}
	if len(selector) != 1 || len(main) != 2 {
		t.Fatalf("%d selector and %d main requests", len(selector), len(main))
	}
	if !strings.HasPrefix(selector[0], "Available memories:\n- [user] taste.md (") || !strings.Contains(selector[0], "): favourite colour\n- [project] build.md (") ||
		!strings.Contains(selector[0], "Select memories relevant to:\nhow do I build this") || strings.Contains(selector[0], "MEMORY.md") {
		t.Fatalf("selector request:\n%s", selector[0])
	}
	if strings.Contains(main[0], "INDEX-MARKER") || strings.Contains(main[0], "BUILD-FACT") {
		t.Fatalf("the first request carries the index or a memory:\n%s", main[0])
	}
	want := "<system-reminder>\nRetrieved for possible relevance — use only if it actually applies to what the user asked.\n\nThis memory is 3 days old. Memories are point-in-time observations, not live state — claims about code behavior or file:line citations may be outdated. Verify against current code before asserting as fact.\n\nMemory: " + filepath.Join(root, "build.md") + ":\n\n---\nname: build\n"
	if !strings.Contains(main[1], want) || !strings.Contains(main[1], "BUILD-FACT\n\n</system-reminder>") || strings.Contains(main[1], "TASTE-FACT") {
		t.Fatalf("the recalled memory is missing from:\n%s", main[1])
	}

	// A second prompt: the selector keeps its conversation, and the file
	// it picks again is not recalled twice.
	submitAndWait(t, d, c, sid, "and again please", "COMPLETED")
	reqs := d.Fake().Requests()
	last := ""
	for _, m := range reqs[len(reqs)-1].Messages {
		if m.Role == providers.RoleUser { // the fake model echoes what it reads
			last += m.Text() + "\n"
		}
	}
	if strings.Count(last, "BUILD-FACT") != 1 {
		t.Fatalf("the memory was recalled %d times:\n%s", strings.Count(last, "BUILD-FACT"), last)
	}
}
