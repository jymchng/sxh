package builtin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// D347-20 (Claude Code 2.1.351, live 2026-12-17, capture
// cc-2.1.351/r2-probe-dmn/memory-writes.txt): Write refuses to overwrite
// a memory file the session never read ("File has not been read
// yet…"), where an ordinary unread file is overwritten; a new memory
// file needs no read; Edit of an unread memory file applies. A
// MEMORY.md index loaded into the context counts as seen: Write may
// replace it while it is unchanged, and refuses it, without the
// <tool_use_error> tags, once another writer added lines; Edit applies
// to it as to a file never read.
func TestMemoryFileWrites(t *testing.T) {
	ws, reg := testWorkspace(t)
	memDir := filepath.Join(ws.Root(), "mem")
	if err := os.MkdirAll(memDir, 0o755); err != nil {
		t.Fatal(err)
	}
	SetMemoryFiles(reg, func(_ context.Context, _, path string) bool {
		return strings.HasPrefix(path, memDir+string(filepath.Separator))
	})
	const session = "ses_memwrite"
	call := sessionCaller(t, reg, session)
	write := func(p, body string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := filepath.Join(memDir, "old.md")
	write(old, "OLD MEMORY BODY\n")
	res := call("Write", map[string]any{"file_path": old, "content": "new\n"})
	if !res.IsError || res.Output != "<tool_use_error>"+errNotRead+"</tool_use_error>" {
		t.Fatalf("write of an unread memory: %+v", res)
	}
	if data, _ := os.ReadFile(old); string(data) != "OLD MEMORY BODY\n" {
		t.Fatalf("memory overwritten: %q", data)
	}
	plain := filepath.Join(ws.Root(), "plain.txt")
	write(plain, "plain old\n")
	if res := call("Write", map[string]any{"file_path": plain, "content": "x\n"}); res.IsError {
		t.Fatalf("write of an unread ordinary file: %+v", res)
	}
	if res := call("Write", map[string]any{"file_path": filepath.Join(memDir, "fresh.md"), "content": "fresh\n"}); res.IsError {
		t.Fatalf("new memory file: %+v", res)
	}
	if res := call("Edit", map[string]any{"file_path": old, "old_string": "OLD", "new_string": "EDITED"}); res.IsError {
		t.Fatalf("edit of an unread memory: %+v", res)
	}

	// The loaded index.
	index := filepath.Join(memDir, "MEMORY.md")
	write(index, "- [old](old.md) — old memory\n")
	NoteFileLoaded(session, index, []byte("- [old](old.md) — old memory\n"), true)
	if res := call("Write", map[string]any{"file_path": index, "content": "- [old](old.md) — A\n"}); res.IsError {
		t.Fatalf("write of the unchanged loaded index: %+v", res)
	}
	ForgetFileReads(session)
	write(index, "- [old](old.md) — old memory\n")
	NoteFileLoaded(session, index, []byte("- [old](old.md) — old memory\n"), true)
	write(index, "- [old](old.md) — old memory\n- [other](other.md) — from another session\n")
	touchLater(t, index)
	res = call("Write", map[string]any{"file_path": index, "content": "- [old](old.md) — B\n"})
	if !res.IsError || res.Output != errLoadedChanged {
		t.Fatalf("write of the changed loaded index: %+v", res)
	}
	if res := call("Edit", map[string]any{"file_path": index, "old_string": "old memory", "new_string": "edited"}); res.IsError || strings.HasSuffix(res.Output, noteStateCurrent) {
		t.Fatalf("edit of the changed loaded index: %+v", res)
	}
	// A Read through the tool is kept over a later load.
	ForgetFileReads(session)
	RegisterClaudeCodeAliases(reg)
	if res := call("Read", map[string]any{"file_path": index}); res.IsError {
		t.Fatalf("Read: %+v", res)
	}
	data, _ := os.ReadFile(index)
	NoteFileLoaded(session, index, data, true)
	if r, ok := lastRead(session, index); !ok || r.loaded {
		t.Fatalf("a load replaced the Read: %+v", r)
	}
}
