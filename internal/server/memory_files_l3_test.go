package server_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Claude Code 2.1.337's handling of memory files under the file tools:
// the frontmatter stamp (stampNewMemoryContent), the index size notice
// after a write (ZHe) and Read's age reminder (eZt). The model's next
// Edit of a stamped file applies without another Read.
func TestMemoryFilesUnderFileTools(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	l, err := c.MemoryList(ctx, sid)
	if err != nil || l.Roots["project"] == "" {
		t.Fatalf("memory.list: %v %+v", err, l)
	}
	root := l.Roots["project"]
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(root, "old.md")
	if err := os.WriteFile(old, []byte("---\nname: old\n---\n\nOLD-FACT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-5 * 24 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(root, "fresh.md")
	index := filepath.Join(root, "MEMORY.md")
	arg := func(m map[string]any) json.RawMessage { b, _ := json.Marshal(m); return b }
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{
			{ID: "w1", Name: "Write", Args: arg(map[string]any{"file_path": fresh, "content": "---\nname: Fresh Fact\ndescription: a fact\nmetadata:\n  type: project\n---\n\nFRESH\n"})},
			{ID: "w2", Name: "Write", Args: arg(map[string]any{"file_path": index, "content": strings.Repeat("- [a](a.md) — b\n", 201)})},
			{ID: "r1", Name: "Read", Args: arg(map[string]any{"file_path": old})},
		}},
		{ToolCalls: []fakeCall{{ID: "e1", Name: "Edit", Args: arg(map[string]any{"file_path": fresh, "old_string": "FRESH", "new_string": "FRESHER"})}}},
		{Text: []string{"done"}},
	}})
	submitAndWait(t, d, c, sid, "remember", "COMPLETED")
	req := lastRequest(t, d)
	for _, id := range []string{"w1", "w2", "r1", "e1"} {
		if res := toolResult(t, req, id); res.IsError {
			t.Fatalf("%s: %+v", id, res)
		}
	}
	data, err := os.ReadFile(fresh)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if !strings.HasPrefix(got, "---\nname: fresh-fact\ndescription: a fact\nmetadata:\n  node_type: memory\n  type: project\n  originSessionId: "+sid+"\n  modified: ") || !strings.HasSuffix(got, "Z\n---\n\nFRESHER\n") {
		t.Fatalf("the memory file is not stamped:\n%s", got)
	}
	if idx, _ := os.ReadFile(index); strings.Contains(string(idx), "node_type") {
		t.Fatal("the index was stamped")
	}
	if res := toolResult(t, req, "r1"); !strings.HasPrefix(res.Content, "<system-reminder>This memory is 5 days old. Memories are point-in-time observations") || !strings.Contains(res.Content, "OLD-FACT") {
		t.Fatalf("no age reminder:\n%s", res.Content)
	}
	all := ""
	for _, m := range req.Messages {
		all += m.Text() + "\n"
	}
	if !strings.Contains(all, "PostToolUse:Write hook additional context: Error: this write left the memory index at MEMORY.md at 201 lines, over its 200-line read limit.") || !strings.Contains(all, "Rewrite it to under 140 lines now: keep one line per entry, move detail into topic files, and merge or drop stale entries.") {
		t.Fatalf("no index size notice in:\n%s", all)
	}
}

// D347-20 (Claude Code 2.1.351, live 2026-12-17, capture
// cc-2.1.351/r2-probe-dmn/memory-writes.txt): Write does not overwrite a
// memory file the session never read; a new memory file is written, its
// result without the "file state is current" note (the stamp changed
// it); the MEMORY.md index loaded into the context is replaced while it
// is unchanged.
func TestMemoryFilesNotOverwrittenUnread(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	l, err := c.MemoryList(ctx, sid)
	if err != nil || l.Roots["project"] == "" {
		t.Fatalf("memory.list: %v %+v", err, l)
	}
	root := l.Roots["project"]
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(root, "old.md")
	if err := os.WriteFile(old, []byte("---\nname: old\n---\n\nOLD-FACT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(root, "MEMORY.md")
	if err := os.WriteFile(index, []byte("- [old](old.md) — old fact\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(root, "fresh.md")
	arg := func(m map[string]any) json.RawMessage { b, _ := json.Marshal(m); return b }
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{
			{ID: "w1", Name: "Write", Args: arg(map[string]any{"file_path": old, "content": "---\nname: old\n---\n\nREPLACED\n"})},
			{ID: "w2", Name: "Write", Args: arg(map[string]any{"file_path": fresh, "content": "---\nname: fresh\ndescription: a fact\n---\n\nFRESH\n"})},
			{ID: "w3", Name: "Write", Args: arg(map[string]any{"file_path": index, "content": "- [old](old.md) — old fact\n- [fresh](fresh.md) — a fact\n"})},
		}},
		{Text: []string{"done"}},
	}})
	submitAndWait(t, d, c, sid, "remember", "COMPLETED")
	req := lastRequest(t, d)
	if res := toolResult(t, req, "w1"); !res.IsError || !strings.Contains(res.Content, "File has not been read yet. Read it first before writing to it.") {
		t.Fatalf("w1 (unread memory): %+v", res)
	}
	if data, _ := os.ReadFile(old); !strings.Contains(string(data), "OLD-FACT") {
		t.Fatalf("the unread memory was overwritten:\n%s", data)
	}
	if res := toolResult(t, req, "w2"); res.IsError || res.Content != "File created successfully at: "+fresh {
		t.Fatalf("w2 (new memory): %+v", res)
	}
	if res := toolResult(t, req, "w3"); res.IsError {
		t.Fatalf("w3 (loaded index): %+v", res)
	}
}
