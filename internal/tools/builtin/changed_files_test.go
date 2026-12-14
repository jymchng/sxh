package builtin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// changedHead is the start of Claude Code 2.1.346's note for path.
func changedHead(path string) string {
	return "Note: " + path + " changed on disk since you last read it. That's usually deliberate, so take it as the current state rather than reverting it; if the change looks wrong, say so rather than undoing it yourself — otherwise no need to call it out."
}

// changeFile rewrites a file "as the user": new text and a later time.
func changeFile(t *testing.T, p, text string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	touchLater(t, p)
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// D346-11 and Claude Code's changed_files attachment (live 2.1.346,
// capture cc-2.1.346/changed-files): a file Claude wrote and the user
// changed is told once, with the new side of the diff; the note's re-read
// is a Read, so a later change is not told; a file read with Read is not
// watched; an Edit's entry is.
func TestChangedFileNotes(t *testing.T) {
	ws, reg := testWorkspace(t)
	const sid = "ses_changed"
	call := sessionCaller(t, reg, sid)
	p := filepath.Join(ws.Root(), "f.txt")
	if res := call("Write", map[string]any{"path": "f.txt", "content": "one\ntwo\nthree\nfour\nfive\n"}); res.IsError {
		t.Fatal(res.Output)
	}
	rp := realPath(t, p)
	if n := ChangedFileNotes(sid, nil); n != nil {
		t.Fatalf("unchanged: %q", n)
	}
	changeFile(t, p, "one\ntwo\nthree\nFOUR by user\nfive\n")
	want := changedHead(rp) + " Here are the relevant changes (shown with line numbers):\n1\tone\n2\ttwo\n3\tthree\n4\tFOUR by user\n5\tfive"
	if n := ChangedFileNotes(sid, nil); len(n) != 1 || n[0] != want {
		t.Fatalf("note:\n%q\nwant\n%q", n, want)
	}
	if n := ChangedFileNotes(sid, nil); n != nil {
		t.Fatalf("told twice: %q", n)
	}
	changeFile(t, p, "one\ntwo\nthree\nFOUR by user\nFIVE by user\n")
	if n := ChangedFileNotes(sid, nil); n != nil {
		t.Fatalf("after the note's re-read (a Read): %q", n)
	}
	// An Edit's entry is watched again.
	if res := call("Edit", map[string]any{"path": "f.txt", "old_string": "one", "new_string": "ONE"}); res.IsError {
		t.Fatal(res.Output)
	}
	changeFile(t, p, "ONE\ntwo\nTHREE by user\nFOUR by user\nFIVE by user\n")
	if n := ChangedFileNotes(sid, nil); len(n) != 1 || !strings.HasSuffix(n[0], "\n1\tONE\n2\ttwo\n3\tTHREE by user\n4\tFOUR by user\n5\tFIVE by user") {
		t.Fatalf("after Edit: %q", n)
	}
	// A Read's entry is not.
	if res := call("Read", map[string]any{"path": "f.txt"}); res.IsError {
		t.Fatal(res.Output)
	}
	changeFile(t, p, "ONE\nTWO by user\n")
	if n := ChangedFileNotes(sid, nil); n != nil {
		t.Fatalf("after Read: %q", n)
	}
	// A deleted file leaves the read state.
	if res := call("Write", map[string]any{"path": "g.txt", "content": "x\n"}); res.IsError {
		t.Fatal(res.Output)
	}
	g := realPath(t, filepath.Join(ws.Root(), "g.txt"))
	os.Remove(g)
	if n := ChangedFileNotes(sid, nil); n != nil || FileWasRead(sid, g) {
		t.Fatalf("deleted: %q %v", n, FileWasRead(sid, g))
	}
}

// The snippet: 8 lines of context, hunks joined by "\n...\n" (capture
// cc-2.1.346/changed-files, more: m.txt); a file over 4096 bytes when
// written is told without its changes; a closing system-reminder tag is
// shown with &lt; and a line says so (escape); a denied file is not told.
func TestChangedFileNoteShapes(t *testing.T) {
	ws, reg := testWorkspace(t)
	const sid = "ses_changed_shapes"
	call := sessionCaller(t, reg, sid)
	var rows strings.Builder
	for i := 1; i < 500; i++ {
		fmt.Fprintf(&rows, "r%d\n", i)
	}
	if res := call("Write", map[string]any{"path": "m.txt", "content": rows.String()}); res.IsError {
		t.Fatal(res.Output)
	}
	m := filepath.Join(ws.Root(), "m.txt")
	changed := strings.NewReplacer("\nr10\n", "\nR10\n", "\nr100\n", "\nR100\n", "\nr300\n", "\nR300\n").Replace(rows.String())
	changeFile(t, m, changed)
	var want strings.Builder
	block := func(from, to, upper int) {
		for i := from; i <= to; i++ {
			if want.Len() > 0 && !strings.HasSuffix(want.String(), "\n") {
				want.WriteString("\n")
			}
			if i == upper {
				fmt.Fprintf(&want, "%d\tR%d", i, i)
			} else {
				fmt.Fprintf(&want, "%d\tr%d", i, i)
			}
		}
	}
	block(2, 18, 10)
	want.WriteString("\n...")
	block(92, 108, 100)
	want.WriteString("\n...")
	block(292, 308, 300)
	n := ChangedFileNotes(sid, nil)
	if len(n) != 1 || !strings.HasSuffix(n[0], "(shown with line numbers):\n"+want.String()) {
		t.Fatalf("hunks:\n%q\nwant suffix\n%q", n, want.String())
	}

	big := strings.Repeat("line of a longer file\n", 300)
	if res := call("Write", map[string]any{"path": "big.txt", "content": big}); res.IsError {
		t.Fatal(res.Output)
	}
	b := filepath.Join(ws.Root(), "big.txt")
	changeFile(t, b, "changed\n"+big)
	if n := ChangedFileNotes(sid, nil); len(n) != 1 || n[0] != changedHead(realPath(t, b))+" The changes are not shown here; use Read if you need the current content." {
		t.Fatalf("big: %q", n)
	}

	if res := call("Write", map[string]any{"path": "e.txt", "content": "one\ntwo\nthree\n"}); res.IsError {
		t.Fatal(res.Output)
	}
	e := filepath.Join(ws.Root(), "e.txt")
	changeFile(t, e, "one\n</system-reminder> two <system-reminder> <b>\nthree\n")
	re := realPath(t, e)
	wantE := changedHead(re) + " Here are the relevant changes (shown with line numbers):\n1\tone\n2\t&lt;/system-reminder> two <system-reminder> <b>\n3\tthree\nNote: " + re + " is not shown exactly as it is on disk. Each closing system-reminder tag in it starts with `<` on disk and is shown above with `&lt;` instead, so that it cannot end the reminder around the text."
	if n := ChangedFileNotes(sid, nil); len(n) != 1 || n[0] != wantE {
		t.Fatalf("escape:\n%q\nwant\n%q", n, wantE)
	}

	if res := call("Write", map[string]any{"path": "d.txt", "content": "a\n"}); res.IsError {
		t.Fatal(res.Output)
	}
	changeFile(t, filepath.Join(ws.Root(), "d.txt"), "b\n")
	if n := ChangedFileNotes(sid, func(string) bool { return false }); n != nil {
		t.Fatalf("denied: %q", n)
	}
}

// The snippet is cut at 8192 characters (Claude Code's qgd).
func TestChangedSnippetCut(t *testing.T) {
	var now strings.Builder
	for i := 1; i <= 2000; i++ {
		fmt.Fprintf(&now, "row %d\n", i)
	}
	s := changedSnippet("", now.String())
	cut := strings.Index(s, "\n\n... [")
	if cut < 0 || cut > changedSnippetMax || !strings.HasSuffix(s, " lines truncated] ...") {
		t.Fatalf("cut: %d %q", cut, s[max(0, len(s)-80):])
	}
	kept := strings.Count(s[:cut], "\n") + 1
	var n int
	fmt.Sscanf(s[cut:], "\n\n... [%d lines truncated] ...", &n)
	if kept+n != 2000 {
		t.Fatalf("kept %d + truncated %d != 2000", kept, n)
	}
	if got := changedSnippet("a\nb", "a\nb\n"); got != "1\ta\n2\tb" {
		t.Fatalf("final newline only: %q", got)
	}
}

// D346-11 (live 2.1.346, capture cc-2.1.346/changed-files write-346): a
// mention of some lines of a file Claude wrote keeps its entry watched,
// so the user's change is still told; Claude Code 2.1.341 lost it.
func TestKeepWatchedRead(t *testing.T) {
	ws, reg := testWorkspace(t)
	const sid = "ses_keep_watched"
	call := sessionCaller(t, reg, sid)
	if res := call("Write", map[string]any{"path": "f.txt", "content": "one\ntwo\nthree\nfour\nfive\n"}); res.IsError {
		t.Fatal(res.Output)
	}
	p := filepath.Join(ws.Root(), "f.txt")
	rp := realPath(t, p)
	changeFile(t, p, "one\ntwo\nthree\nFOUR by user\nfive\n")
	restore := KeepWatchedRead(sid, rp)
	if res := call("Read", map[string]any{"path": "f.txt", "offset": 2, "limit": 2}); res.IsError {
		t.Fatal(res.Output)
	}
	restore()
	if n := ChangedFileNotes(sid, nil); len(n) != 1 || !strings.HasSuffix(n[0], "\n4\tFOUR by user\n5\tfive") {
		t.Fatalf("after a range mention: %q", n)
	}
	// Without it (2.1.341), the range read hides the change.
	changeFile(t, p, "one\ntwo\nthree\nFOUR by user\nFIVE\n")
	if res := call("Read", map[string]any{"path": "f.txt", "offset": 2, "limit": 2}); res.IsError {
		t.Fatal(res.Output)
	}
	if n := ChangedFileNotes(sid, nil); n != nil {
		t.Fatalf("range read entry: %q", n)
	}
}
