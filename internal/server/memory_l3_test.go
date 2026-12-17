package server_test

// L3 protocol tests of memory (docs/protocol/memory.md).

import (
	"context"
	"encoding/json"
	"github.com/sxh-io/sxh/internal/providers"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

func TestMemoryMethodsEventsTraversalAndAuthorization(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t, client.Options{ClientID: "mem-ctl"})
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	col := collect(t, c, sid)

	put, err := c.MemoryPut(ctx, sid, "project", "notes/build.md", "Run make test.\n", false)
	if err != nil || !put.Created || put.Entry.Path != "notes/build.md" || put.Entry.Bytes != 15 {
		t.Fatalf("put: %v %+v", err, put)
	}
	_, err = c.MemoryPut(ctx, sid, "project", "notes/build.md", "again", true)
	wantCode(t, err, -32002, "create_only on an existing file")
	upd, err := c.MemoryPut(ctx, sid, "project", "notes/build.md", "Run make test-all.\n", false)
	if err != nil || upd.Created {
		t.Fatalf("overwrite: %v %+v", err, upd)
	}
	got, err := c.MemoryGet(ctx, sid, "project", "notes/build.md")
	if err != nil || got.Content != "Run make test-all.\n" || got.Scope != "project" {
		t.Fatalf("get: %v %+v", err, got)
	}
	if _, err := c.MemoryPut(ctx, sid, "user", "prefs.md", "tabs", false); err != nil {
		t.Fatal(err)
	}

	rem, err := c.MemoryRemember(ctx, sid, "  prefer   small commits ", "")
	if err != nil {
		t.Fatal(err)
	}
	wantLine := "- " + time.Now().UTC().Format("2006-01-02") + ": prefer small commits"
	if rem.Scope != "project" || rem.Path != "MEMORY.md" || rem.Line != wantLine {
		t.Fatalf("remember: %+v", rem)
	}
	_, err = c.MemoryRemember(ctx, sid, "   ", "")
	wantCode(t, err, -32602, "empty note")

	l, err := c.MemoryList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, e := range l.Entries {
		listed = append(listed, e.Scope+":"+e.Path)
	}
	if strings.Join(listed, ",") != "user:prefs.md,project:MEMORY.md,project:notes/build.md" ||
		l.IndexFile != "MEMORY.md" || !strings.HasPrefix(l.Roots["project"], filepath.Join(d.Dir, "projects")+"/") || filepath.Base(l.Roots["project"]) != "memory" ||
		l.Roots["user"] != filepath.Join(d.Dir, "memory", "user") {
		t.Fatalf("list: %v %+v", listed, l)
	}

	// Invalid paths never touch the filesystem.
	for _, bad := range []string{"../escape.md", "/etc/passwd", "a/../../b.md", ".hidden", `a\b.md`, "x/./y.md"} {
		_, err := c.MemoryPut(ctx, sid, "project", bad, "x", false)
		wantCode(t, err, -32602, "path "+bad)
	}
	_, err = c.MemoryPut(ctx, sid, "bogus", "a.md", "x", false)
	wantCode(t, err, -32602, "unknown scope")
	if _, err := os.Stat(filepath.Join(d.Dir, "memory", "escape.md")); err == nil {
		t.Fatal("a traversal wrote outside the scope")
	}
	_, err = c.MemoryGet(ctx, sid, "project", "nope.md")
	wantCode(t, err, -32001, "missing file")

	// memory.updated carries the caller as "by" and never the content.
	waitFor(t, "memory.updated", func() bool { return len(col.of("memory.updated")) >= 4 })
	first := col.of("memory.updated")[0]
	if first["scope"] != "project" || first["path"] != "notes/build.md" || first["op"] != "created" || first["by"] != "mem-ctl" {
		t.Fatalf("memory.updated: %+v", first)
	}
	if _, has := first["content"]; has {
		t.Fatal("memory.updated must not carry content")
	}

	// Authorization: observers read but cannot write.
	obs := d.Client(t)
	attach(t, obs, sid, "observer")
	if _, err := obs.MemoryList(ctx, sid); err != nil {
		t.Fatalf("observer list: %v", err)
	}
	_, err = obs.MemoryPut(ctx, sid, "project", "x.md", "x", false)
	wantCode(t, err, -32004, "observer put")
	_, err = obs.MemoryRemember(ctx, sid, "note", "")
	wantCode(t, err, -32004, "observer remember")
	_, err = obs.MemoryDelete(ctx, sid, "project", "notes/build.md")
	wantCode(t, err, -32004, "observer delete")
	_, err = d.Client(t).MemoryPut(ctx, sid, "project", "x.md", "x", false)
	wantCode(t, err, -32000, "unattached put")

	// The index is loaded with the instruction files, at the start of
	// the first user message (Claude Code's auto-memory entry).
	submitAndWait(t, d, c, sid, "hello", "COMPLETED")
	if first := lastRequest(t, d).Messages[0].Text(); !strings.Contains(first, "MEMORY.md (user's auto-memory, persists across conversations):\n\n") || !strings.Contains(first, "prefer small commits") {
		t.Fatalf("the memory index is not in the user context:\n%s", first)
	}

	del, err := c.MemoryDelete(ctx, sid, "project", "notes")
	if err != nil || len(del) != 1 || del[0] != "notes/build.md" {
		t.Fatalf("delete: %v %v", err, del)
	}

	// Files survive a restart; another session of the same workspace
	// shares the project scope.
	d.Restart(t)
	c = d.Client(t)
	other := newSession(t, c, filepath.Join(d.Dir, "ws"), "")
	l, err = c.MemoryList(ctx, other)
	if err != nil || len(l.Entries) != 2 {
		t.Fatalf("memory after restart in another session: %v %+v", err, l)
	}
}

// MEM-03 as Claude Code 2.1.337: there is no memory tool; the model
// writes the memory directory with Write, without an approval, and the
// file is what memory.get reads.
func TestMemoryWrittenWithWrite(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	sid := newSession(t, c, ws, "controller")
	l, err := c.MemoryList(ctx, sid)
	if err != nil || l.Roots["project"] == "" {
		t.Fatalf("memory.list: %v %+v", err, l)
	}
	file := filepath.Join(l.Roots["project"], "tool.md")
	write, _ := json.Marshal(map[string]any{"file_path": file, "content": "from the model\n"})
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{{ID: "m1", Name: "Write", Args: write}}},
		{Text: []string{"remembered"}},
	}})
	submitAndWait(t, d, c, sid, "remember this", "COMPLETED")
	req := lastRequest(t, d)
	if res := toolResult(t, req, "m1"); res.IsError {
		t.Fatalf("write: %+v", res)
	}
	if !strings.Contains(req.System, "You have a persistent file-based memory at `"+l.Roots["project"]) {
		t.Fatalf("the prompt does not name the memory directory:\n%s", req.System)
	}
	got, err := c.MemoryGet(ctx, sid, "project", "tool.md")
	if err != nil || got.Content != "from the model\n" {
		t.Fatalf("tool write: %v %+v", err, got)
	}
	if n := len(replay(t, c, sid, "permission.requested")); n != 0 {
		t.Fatalf("a write in the memory directory asked for approval %d times", n)
	}
}

func TestMemoryDisabled(t *testing.T) {
	d, _ := startWS(t, func(c *configT) { c.Memory.Disabled = true })
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	_, err := c.MemoryList(ctx, sid)
	wantCode(t, err, -32005, "memory.list when disabled")
	_, err = c.MemoryRemember(ctx, sid, "note", "")
	wantCode(t, err, -32005, "memory.remember when disabled")
	submitAndWait(t, d, c, sid, "hi", "COMPLETED")
	req := lastRequest(t, d)
	for _, tool := range req.Tools {
		if tool.Name == "memory" {
			t.Fatal("the memory tool is offered although memory is disabled")
		}
	}
	if strings.Contains(req.System, "# Memory") {
		t.Fatalf("memory section injected although disabled:\n%s", req.System)
	}
}

// MEM-19 (owner decision 2026-12-08): the user's CLAUDE.md is loaded with
// Claude Code's label, and sxh's user memory index is shown to the
// model, labelled as auto-memory, before the project's.
func TestUserMemoryShown(t *testing.T) {
	d, userDir := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	writeFile(t, userDir, "CLAUDE.md", "USER-CLAUDE-MARKER\n")
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	if _, err := c.MemoryPut(ctx, sid, "user", "MEMORY.md", "- USER-INDEX-MARKER\n", false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MemoryPut(ctx, sid, "project", "MEMORY.md", "- PROJECT-INDEX-MARKER\n", false); err != nil {
		t.Fatal(err)
	}
	submitAndWait(t, d, c, sid, "hello", "COMPLETED")
	first := lastRequest(t, d).Messages[0].Text()
	userMD := "Contents of " + filepath.Join(userDir, "CLAUDE.md") + " (user's private global instructions for all projects):\n\nUSER-CLAUDE-MARKER"
	userIdx := "Contents of " + filepath.Join(d.Dir, "memory", "user", "MEMORY.md") + " (user's auto-memory, persists across conversations):\n\nEach line's leading \"> \" was added here: leave it out of edits to the file.\n\n> - USER-INDEX-MARKER"
	if !strings.Contains(first, userMD) || !strings.Contains(first, userIdx) {
		t.Fatalf("user instructions or memory missing:\n%s", first)
	}
	if strings.Index(first, "USER-INDEX-MARKER") > strings.Index(first, "PROJECT-INDEX-MARKER") {
		t.Fatalf("the user index must come before the project's:\n%s", first)
	}
	// 2.1.348 and later (D348-59, W-07): the indexes are in their own
	// block after the instructions, not under the instructions preamble.
	var blocks []string
	for _, b := range lastRequest(t, d).Messages[0].Blocks {
		if tb, ok := b.(providers.TextBlock); ok {
			blocks = append(blocks, tb.Text)
		}
	}
	if len(blocks) < 2 || !strings.Contains(blocks[0], "USER-CLAUDE-MARKER") || strings.Contains(blocks[0], "INDEX-MARKER") ||
		!strings.HasPrefix(blocks[1], "<system-reminder>\nAuto-memory is shown below.\n\nContents of ") {
		t.Fatalf("the memory block is not the second block: %+v", blocks)
	}
}
