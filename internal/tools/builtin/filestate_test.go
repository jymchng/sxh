package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
)

// sessionCaller runs tools through an executor (no gate) as one session.
func sessionCaller(t *testing.T, reg *tools.Registry, session string) func(name string, in map[string]any) tools.Result {
	t.Helper()
	ex := tools.NewExecutor(reg, nil, 0, nil, nil)
	t.Cleanup(func() { ForgetFileReads(session) })
	return func(name string, in map[string]any) tools.Result {
		t.Helper()
		raw, _ := json.Marshal(in)
		res, err := ex.ExecuteCall(context.Background(), tools.Call{SessionID: session, Name: name, Input: raw})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
}

// touchLater moves a file's modification time forward, as a later
// change by someone else would.
func touchLater(t *testing.T, p string) {
	t.Helper()
	later := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
}

// TOOL-01: edit_file and write_file refuse an existing file the session
// has not read, with Claude Code's text; a new file needs no read; a
// write or an edit counts as a read.
func TestEditWriteRequireRead(t *testing.T) {
	ws, reg := testWorkspace(t)
	call := sessionCaller(t, reg, "ses_readfirst")
	p := filepath.Join(ws.Root(), "a.txt")
	if err := os.WriteFile(p, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		in   map[string]any
	}{
		{"edit_file", map[string]any{"path": "a.txt", "old_string": "one", "new_string": "1"}},
		{"write_file", map[string]any{"path": "a.txt", "content": "x"}},
	} {
		res := call(c.name, c.in)
		if !res.IsError || res.Output != errNotRead {
			t.Fatalf("%s unread: %+v", c.name, res)
		}
	}
	if data, _ := os.ReadFile(p); string(data) != "one\ntwo\n" {
		t.Fatalf("file changed: %q", data)
	}
	// A new file needs no read; it then counts as read.
	if res := call("write_file", map[string]any{"path": "new.txt", "content": "fresh\n"}); res.IsError {
		t.Fatalf("new file: %+v", res)
	}
	if res := call("edit_file", map[string]any{"path": "new.txt", "old_string": "fresh", "new_string": "edited"}); res.IsError {
		t.Fatalf("edit after own write: %+v", res)
	}
	// The Read alias (Claude Code's name) counts as a read.
	RegisterClaudeCodeAliases(reg)
	if res := call("Read", map[string]any{"file_path": p}); res.IsError {
		t.Fatalf("Read: %+v", res)
	}
	if res := call("edit_file", map[string]any{"path": "a.txt", "old_string": "one", "new_string": "1"}); res.IsError {
		t.Fatalf("edit after Read: %+v", res)
	}
	// Two edits in a row: the first counts as a read.
	if res := call("edit_file", map[string]any{"path": "a.txt", "old_string": "two", "new_string": "2"}); res.IsError {
		t.Fatalf("second edit: %+v", res)
	}
	if res := call("write_file", map[string]any{"path": "a.txt", "content": "all new\n"}); res.IsError {
		t.Fatalf("write after edits: %+v", res)
	}
	// Another session has read nothing.
	other := sessionCaller(t, reg, "ses_readfirst_other")
	if res := other("edit_file", map[string]any{"path": "a.txt", "old_string": "all", "new_string": "ALL"}); res.Output != errNotRead {
		t.Fatalf("other session: %+v", res)
	}
	// A compaction forgets the reads.
	ForgetFileReads("ses_readfirst")
	if res := call("edit_file", map[string]any{"path": "a.txt", "old_string": "all", "new_string": "ALL"}); res.Output != errNotRead {
		t.Fatalf("after compaction: %+v", res)
	}
}

// TOOL-01, TOOL-20: a range of lines counts as a read; a whole-file read
// cut at the token cap (a partial view) does not.
func TestReadKinds(t *testing.T) {
	ws, reg := testWorkspace(t)
	call := sessionCaller(t, reg, "ses_readkinds")
	p := filepath.Join(ws.Root(), "big.txt")
	if err := os.WriteFile(p, []byte(strings.Repeat("line of some text\n", 7000)), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := call("read_file", map[string]any{"path": "big.txt"}); res.IsError || !strings.Contains(res.Output, "[Truncated: PARTIAL view") {
		t.Fatal(res.Output)
	}
	if res := call("write_file", map[string]any{"path": "big.txt", "content": "x"}); res.Output != errNotRead {
		t.Fatalf("cut read: %+v", res)
	}
	if res := call("read_file", map[string]any{"path": "big.txt", "offset": 10, "limit": 5}); res.IsError {
		t.Fatal(res.Output)
	}
	if res := call("edit_file", map[string]any{"path": "big.txt", "old_string": strings.Repeat("line of some text\n", 7000), "new_string": "short\n"}); res.IsError {
		t.Fatalf("edit after range read: %+v", res)
	}
}

// TOOL-01: a file changed on disk since it was read: write_file refuses
// it (unless the whole file was read and its text is the same); edit_file
// applies an edit that still applies inside the workspace, with Claude
// Code's note, and refuses one that does not.
func TestModifiedSinceRead(t *testing.T) {
	ws, reg := testWorkspace(t)
	call := sessionCaller(t, reg, "ses_stale")
	p := filepath.Join(ws.Root(), "s.txt")
	if err := os.WriteFile(p, []byte("alpha\nbeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	call("read_file", map[string]any{"path": "s.txt"})
	// Touched, same text: a whole read compares the content.
	touchLater(t, p)
	if res := call("write_file", map[string]any{"path": "s.txt", "content": "w1\n"}); res.IsError {
		t.Fatalf("same text: %+v", res)
	}
	// Changed by someone else.
	if err := os.WriteFile(p, []byte("w1\nadded by linter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	touchLater(t, p)
	if res := call("write_file", map[string]any{"path": "s.txt", "content": "w2\n"}); res.Output != errModifiedSinceRead {
		t.Fatalf("write stale: %+v", res)
	}
	res := call("edit_file", map[string]any{"path": "s.txt", "old_string": "w1", "new_string": "W1"})
	if res.IsError || !strings.HasSuffix(res.Output, noteStaleRecovered) {
		t.Fatalf("edit stale applies: %+v", res)
	}
	if err := os.WriteFile(p, []byte("W1\nW1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	touchLater(t, p)
	if res := call("edit_file", map[string]any{"path": "s.txt", "old_string": "W1", "new_string": "x"}); res.Output != errModifiedSinceRead {
		t.Fatalf("edit stale ambiguous: %+v", res)
	}
}

// Claude Code's Edit refusals.
func TestEditRefusals(t *testing.T) {
	ws, reg := testWorkspace(t)
	call := sessionCaller(t, reg, "ses_editref")
	p := filepath.Join(ws.Root(), "e.txt")
	if err := os.WriteFile(p, []byte("a b a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	call("read_file", map[string]any{"path": "e.txt"})
	cases := []struct {
		in   map[string]any
		want string
	}{
		{map[string]any{"path": "e.txt", "old_string": "a", "new_string": "a"}, errEditNoChange},
		{map[string]any{"path": "e.txt", "old_string": "zz", "new_string": "y"}, "String to replace not found in file.\nString: zz"},
		{map[string]any{"path": "e.txt", "old_string": "a", "new_string": "y"}, "Found 2 matches of the string to replace, but replace_all is false. To replace all occurrences, set replace_all to true. To replace only one occurrence, please provide more context to uniquely identify the instance.\nString: a"},
		{map[string]any{"path": "e.txt", "old_string": "", "new_string": "y"}, errEditFileExists},
		{map[string]any{"path": "missing.txt", "old_string": "a", "new_string": "y"}, "File does not exist. Note: your current working directory is " + ws.Root() + "."},
	}
	for _, c := range cases {
		if res := call("edit_file", c.in); !res.IsError || res.Output != c.want {
			t.Fatalf("%v: %+v", c.in, res)
		}
	}
	if res := call("edit_file", map[string]any{"path": "e.txt", "old_string": "a", "new_string": "y", "replace_all": true}); res.IsError {
		t.Fatalf("replace_all: %+v", res)
	}
	if res := call("edit_file", map[string]any{"path": "sub/created.txt", "old_string": "", "new_string": "hello\n"}); res.IsError {
		t.Fatalf("create: %+v", res)
	}
	if data, _ := os.ReadFile(filepath.Join(ws.Root(), "sub/created.txt")); string(data) != "hello\n" {
		t.Fatalf("created: %q", data)
	}
}

// The read-first refusal comes before the permission gate asks.
func TestReadFirstBeforeGate(t *testing.T) {
	ws, reg := testWorkspace(t)
	if err := os.WriteFile(filepath.Join(ws.Root(), "g.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gate := &recordGate{}
	ex := tools.NewExecutor(reg, gate, 0, nil, nil)
	defer ForgetFileReads("ses_gate")
	res, err := ex.ExecuteCall(context.Background(), tools.Call{SessionID: "ses_gate", Name: "edit_file", Input: json.RawMessage(`{"path":"g.txt","old_string":"x","new_string":"y"}`)})
	if err != nil || res.Output != errNotRead || len(gate.reqs) != 0 {
		t.Fatalf("res %+v err %v asked %d", res, err, len(gate.reqs))
	}
}
