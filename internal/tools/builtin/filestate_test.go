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

// TOOL-01 (Claude Code 2.1.341, live 2026-12-11: docs/cc-parity/
// edit-grep.md): Edit and Write change an existing file the session never
// read. The Edit's result has no "file state is current" note (the model
// has not seen the whole file), and neither has the next Edit, until the
// file changes on disk; Write's result has it. A new file needs no read;
// an Edit that creates one says "updated".
func TestEditWriteUnreadFile(t *testing.T) {
	ws, reg := testWorkspace(t)
	call := sessionCaller(t, reg, "ses_unread")
	p := filepath.Join(ws.Root(), "a.txt")
	if err := os.WriteFile(p, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	updated := "The file a.txt has been updated successfully."
	if res := call("Edit", map[string]any{"path": "a.txt", "old_string": "one", "new_string": "1"}); res.IsError || res.Output != updated+unseenEditHead+"\n[your edit]\n2\ttwo" {
		t.Fatalf("edit unread: %+v", res)
	}
	if res := call("Edit", map[string]any{"path": "a.txt", "old_string": "two", "new_string": "2"}); res.IsError || res.Output != updated+unseenEditHead+"\n1\t1" {
		t.Fatalf("second edit, still unseen: %+v", res)
	}
	if data, _ := os.ReadFile(p); string(data) != "1\n2\n" {
		t.Fatalf("file: %q", data)
	}
	// Changed on disk after an unseen edit: the next Edit takes the note.
	if err := os.WriteFile(p, []byte("1\n2\nextra\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	touchLater(t, p)
	if res := call("Edit", map[string]any{"path": "a.txt", "old_string": "2", "new_string": "II"}); res.IsError || res.Output != updated+noteStateCurrent {
		t.Fatalf("edit after a change on disk: %+v", res)
	}
	if res := call("Edit", map[string]any{"path": "a.txt", "old_string": "II", "new_string": "ii"}); res.IsError || res.Output != updated+noteStateCurrent {
		t.Fatalf("edit after a noted edit: %+v", res)
	}
	q := filepath.Join(ws.Root(), "b.txt")
	if err := os.WriteFile(q, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := call("Write", map[string]any{"path": "b.txt", "content": "x\n"}); res.IsError || res.Output != "The file b.txt has been updated successfully."+noteStateCurrent {
		t.Fatalf("write unread: %+v", res)
	}
	if res := call("Edit", map[string]any{"path": "b.txt", "old_string": "x", "new_string": "y"}); res.IsError || res.Output != "The file b.txt has been updated successfully."+noteStateCurrent {
		t.Fatalf("edit after own write: %+v", res)
	}
	if res := call("Write", map[string]any{"path": "new.txt", "content": "fresh\n"}); res.IsError || res.Output != "File created successfully at: new.txt"+noteStateCurrent {
		t.Fatalf("new file: %+v", res)
	}
	if res := call("Edit", map[string]any{"path": "new2.txt", "old_string": "", "new_string": "fresh\n"}); res.IsError || res.Output != "The file new2.txt has been updated successfully."+noteStateCurrent {
		t.Fatalf("edit creating a file: %+v", res)
	}
	// The Read alias (Claude Code's name): a whole read gives the note.
	RegisterClaudeCodeAliases(reg)
	c := filepath.Join(ws.Root(), "c.txt")
	if err := os.WriteFile(c, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := call("Read", map[string]any{"file_path": c}); res.IsError {
		t.Fatalf("Read: %+v", res)
	}
	if res := call("Edit", map[string]any{"path": "c.txt", "old_string": "one", "new_string": "1"}); res.IsError || !strings.HasSuffix(res.Output, noteStateCurrent) {
		t.Fatalf("edit after Read: %+v", res)
	}
	// Touched only: a whole read compares the text.
	touchLater(t, c)
	if res := call("Edit", map[string]any{"path": "c.txt", "old_string": "1", "new_string": "I"}); res.IsError || !strings.HasSuffix(res.Output, noteStateCurrent) {
		t.Fatalf("edit after a touch: %+v", res)
	}
}

// TOOL-01, TOOL-20 (Claude Code 2.1.341, live 2026-12-11): after a Read
// cut at the token cap (a partial view) Write is refused as not read and
// Edit goes on; after a range of lines Edit goes on without the "file
// state is current" note; a range read then changed on disk takes the
// stale note, even when only touched.
func TestReadKinds(t *testing.T) {
	ws, reg := testWorkspace(t)
	call := sessionCaller(t, reg, "ses_readkinds")
	p := filepath.Join(ws.Root(), "big.txt")
	if err := os.WriteFile(p, []byte(strings.Repeat("line of some text\n", 7000)+"last\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := call("Read", map[string]any{"path": "big.txt"}); res.IsError || !strings.Contains(res.SystemNote, "[Truncated: PARTIAL view") {
		t.Fatal(res.SystemNote)
	}
	if res := call("Write", map[string]any{"path": "big.txt", "content": "x"}); res.Output != tools.ToolUseError(errNotRead) {
		t.Fatalf("write after a cut read: %+v", res)
	}
	if res := call("Edit", map[string]any{"path": "big.txt", "old_string": "last\n", "new_string": "LAST\n"}); res.IsError || res.Output != "The file big.txt has been updated successfully." {
		t.Fatalf("edit after a cut read: %+v", res)
	}
	r := filepath.Join(ws.Root(), "r.txt")
	if err := os.WriteFile(r, []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := call("Read", map[string]any{"path": "r.txt", "limit": 1}); res.IsError {
		t.Fatal(res.Output)
	}
	if res := call("Edit", map[string]any{"path": "r.txt", "old_string": "three", "new_string": "3"}); res.IsError || res.Output != "The file r.txt has been updated successfully." {
		t.Fatalf("edit after a range read: %+v", res)
	}
	if res := call("Read", map[string]any{"path": "r.txt", "offset": 2, "limit": 1}); res.IsError {
		t.Fatal(res.Output)
	}
	touchLater(t, r)
	if res := call("Edit", map[string]any{"path": "r.txt", "old_string": "3", "new_string": "III"}); res.IsError || !strings.HasSuffix(res.Output, noteStaleRecovered) {
		t.Fatalf("edit after a range read, touched: %+v", res)
	}
}

// TOOL-01: a file changed on disk since it was read: Write refuses
// it (unless the whole file was read and its text is the same); Edit
// applies an edit that still applies inside the workspace, with Claude
// Code's note, and refuses one that does not.
func TestModifiedSinceRead(t *testing.T) {
	ws, reg := testWorkspace(t)
	call := sessionCaller(t, reg, "ses_stale")
	p := filepath.Join(ws.Root(), "s.txt")
	if err := os.WriteFile(p, []byte("alpha\nbeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	call("Read", map[string]any{"path": "s.txt"})
	// Touched, same text: a whole read compares the content.
	touchLater(t, p)
	if res := call("Write", map[string]any{"path": "s.txt", "content": "w1\n"}); res.IsError {
		t.Fatalf("same text: %+v", res)
	}
	// Changed by someone else.
	if err := os.WriteFile(p, []byte("w1\nadded by linter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	touchLater(t, p)
	if res := call("Write", map[string]any{"path": "s.txt", "content": "w2\n"}); res.Output != tools.ToolUseError(errModifiedSinceRead) {
		t.Fatalf("write stale: %+v", res)
	}
	res := call("Edit", map[string]any{"path": "s.txt", "old_string": "w1", "new_string": "W1"})
	if res.IsError || !strings.HasSuffix(res.Output, noteStaleRecovered) {
		t.Fatalf("edit stale applies: %+v", res)
	}
	if err := os.WriteFile(p, []byte("W1\nW1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	touchLater(t, p)
	if res := call("Edit", map[string]any{"path": "s.txt", "old_string": "W1", "new_string": "x"}); res.Output != tools.ToolUseError(errModifiedSinceRead) {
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
	call("Read", map[string]any{"path": "e.txt"})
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
		// A refusal before the call ran carries Claude Code's tags.
		if res := call("Edit", c.in); !res.IsError || res.Output != tools.ToolUseError(c.want) {
			t.Fatalf("%v: %+v", c.in, res)
		}
	}
	if res := call("Edit", map[string]any{"path": "e.txt", "old_string": "a", "new_string": "y", "replace_all": true}); res.IsError {
		t.Fatalf("replace_all: %+v", res)
	}
	if res := call("Edit", map[string]any{"path": "sub/created.txt", "old_string": "", "new_string": "hello\n"}); res.IsError {
		t.Fatalf("create: %+v", res)
	}
	if data, _ := os.ReadFile(filepath.Join(ws.Root(), "sub/created.txt")); string(data) != "hello\n" {
		t.Fatalf("created: %q", data)
	}
}

// The read-state refusals come before the permission gate asks; an Edit
// of a file never read goes to the gate (Claude Code 2.1.341 asks, then
// edits).
func TestReadStateBeforeGate(t *testing.T) {
	ws, reg := testWorkspace(t)
	p := filepath.Join(ws.Root(), "g.txt")
	if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gate := &recordGate{}
	ex := tools.NewExecutor(reg, gate, 0, nil, nil)
	defer ForgetFileReads("ses_gate")
	exec := func(name, in string) tools.Result {
		t.Helper()
		res, err := ex.ExecuteCall(context.Background(), tools.Call{SessionID: "ses_gate", Name: name, Input: json.RawMessage(in)})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := exec("Edit", `{"path":"g.txt","old_string":"x","new_string":"y"}`); res.IsError || len(gate.reqs) != 1 {
		t.Fatalf("unread edit: %+v, asked %d", res, len(gate.reqs))
	}
	exec("Read", `{"path":"g.txt"}`)
	asked := len(gate.reqs)
	if err := os.WriteFile(p, []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	touchLater(t, p)
	if res := exec("Edit", `{"path":"g.txt","old_string":"y","new_string":"z"}`); res.Output != tools.ToolUseError(errModifiedSinceRead) || len(gate.reqs) != asked {
		t.Fatalf("stale edit: %+v, asked %d", res, len(gate.reqs)-asked)
	}
}

// Claude Code 2.1.341's note after a Bash command that looks like it
// rewrites files (WRITE_COMMAND_MARKERS), live 2026-12-11: the files the
// session read that changed on disk since, in the order read, relative to
// the command's directory.
func TestChangedReadsNote(t *testing.T) {
	ws, reg := testWorkspace(t)
	call := sessionCaller(t, reg, "ses_marker")
	dir := ws.Root()
	for _, f := range []string{"sub/q.txt", "s1.txt", "s2.txt"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte("one\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	call("Read", map[string]any{"path": "sub/q.txt"})
	call("Read", map[string]any{"path": "s1.txt"})
	call("Read", map[string]any{"path": "s2.txt"})
	if n := changedReadsNote("ses_marker", "sed -i 's/a/b/' s1.txt", dir); n != "" {
		t.Fatalf("nothing changed: %q", n)
	}
	touchLater(t, filepath.Join(dir, "sub/q.txt"))
	touchLater(t, filepath.Join(dir, "s1.txt"))
	for _, c := range []struct{ cmd, want string }{
		{"echo extra >> s1.txt", ""},
		{"python3 -c 'pass'", ""},
		{"gofmt -l .", ""},
		{"sed -i 's/one/uno/' sub/q.txt s1.txt && echo done", "[This command modified 2 files you've previously read: sub/q.txt, s1.txt. Call Read before editing.]"},
		// Named once per change (live: the next rewriting command named
		// only the file it changed again).
		{"npx prettier --write .", ""},
	} {
		if got := changedReadsNote("ses_marker", c.cmd, dir); got != c.want {
			t.Errorf("%s: %q, want %q", c.cmd, got, c.want)
		}
	}
	later := time.Now().Add(4 * time.Second)
	if err := os.Chtimes(filepath.Join(dir, "s1.txt"), later, later); err != nil {
		t.Fatal(err)
	}
	if got := changedReadsNote("ses_marker", "go fmt ./...", filepath.Join(dir, "sub")); got != "[This command modified 1 file you've previously read: "+filepath.Join(dir, "s1.txt")+". Call Read before editing.]" {
		t.Errorf("from sub: %q", got)
	}
	// Through Bash: the note follows the output, or stands alone.
	res := call("Bash", map[string]any{"command": "sed -i 's/one/uno/' s2.txt && echo done"})
	if res.Output != "done\n[This command modified 1 file you've previously read: s2.txt. Call Read before editing.]" {
		t.Fatalf("bash: %q", res.Output)
	}
	touchLater(t, filepath.Join(dir, "sub/q.txt"))
	res = call("Bash", map[string]any{"command": "sed -i 's/uno/eins/' s2.txt"})
	if res.Output != "[This command modified 2 files you've previously read: sub/q.txt, s2.txt. Call Read before editing.]" {
		t.Fatalf("bash, no output: %q", res.Output)
	}
}

// `cat <file>` through Bash shows the whole file: Claude Code 2.1.341
// (live 2026-12-11) then gives the next Edit the "file state is current"
// note, even after a change on disk; `head` does not count.
func TestCatCountsAsRead(t *testing.T) {
	ws, reg := testWorkspace(t)
	call := sessionCaller(t, reg, "ses_cat")
	for _, f := range []string{"c.txt", "h.txt"} {
		if err := os.WriteFile(filepath.Join(ws.Root(), f), []byte("one\ntwo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	call("Bash", map[string]any{"command": "cat c.txt"})
	call("Bash", map[string]any{"command": "head -n 1 h.txt"})
	if err := os.WriteFile(filepath.Join(ws.Root(), "c.txt"), []byte("one\ntwo\nextra\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	touchLater(t, filepath.Join(ws.Root(), "c.txt"))
	if res := call("Edit", map[string]any{"path": "c.txt", "old_string": "one", "new_string": "1"}); res.IsError || res.Output != "The file c.txt has been updated successfully."+noteStateCurrent {
		t.Fatalf("after cat: %+v", res)
	}
	if res := call("Edit", map[string]any{"path": "h.txt", "old_string": "one", "new_string": "1"}); res.IsError || res.Output != "The file h.txt has been updated successfully." {
		t.Fatalf("after head: %+v", res)
	}
	for cmd, want := range map[string]bool{"cat c.txt": true, "cat -n c.txt": true, "nl c.txt": true, "cat c.txt; true": true, "head -5 c.txt": true, "head -n 5 c.txt": true, "tail -5 c.txt": true, "sed -n '2,4p' c.txt": true, "sed -n 2,4p c.txt": true,
		"cat c.txt | wc": false, "cat a b": false, "tac c.txt": false, "cd . && cat c.txt": false, "sed -n '/x/p' c.txt": false, "head -5 c.txt d.txt": false, "grep x c.txt": false, "sed -n 2,4p c.txt | cat": false} {
		p, _, _ := shownFile(cmd, ws.Root())
		if got := p != ""; got != want {
			t.Errorf("%s: %v", cmd, got)
		}
	}
}
