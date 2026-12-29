package builtin

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestGlobKeepsFolderOrderForEqualTimes: files changed at the same
// moment are listed in the order their folder lists them (ripgrep's
// --sort=modified is a stable sort of an unsorted walk: Claude Code
// 2.1.358, live, oddsearch), not by name; an older file still comes
// first, and Grep's file list breaks the tie by name.
func TestGlobKeepsFolderOrderForEqualTimes(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	// Written from z to a so that a folder listing by creation differs
	// from the names' order, as a hashed listing does.
	names := []string{"zeta.txt", "nul.txt", "latin1.txt", "bom.txt", "sub/inner.txt", "empty.txt", "alpha.txt"}
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, n := range names {
		putFile(t, root, n, []byte("alpha\n"))
		if err := os.Chtimes(filepath.Join(root, n), when, when); err != nil {
			t.Fatal(err)
		}
	}
	putFile(t, root, "old.txt", []byte("alpha\n"))
	old := when.Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(root, "old.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	// The folder's own order, read as ripgrep's walk does.
	var want []string
	var list func(dir, rel string)
	list = func(dir, rel string) {
		f, err := os.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		entries, err := f.ReadDir(-1)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			switch {
			case e.IsDir():
				list(filepath.Join(dir, e.Name()), rel+e.Name()+"/")
			case e.Name() != "old.txt":
				want = append(want, rel+e.Name())
			}
		}
	}
	list(root, "")
	want = append([]string{"old.txt"}, want...)
	res := run(t, reg, "Glob", `{"pattern":"**/*.txt"}`)
	if got := strings.Split(res.Output, "\n"); res.IsError || !slices.Equal(got, want) {
		t.Errorf("Glob lists %q, the folders list %q", got, want)
	}
	sorted := []string{"alpha.txt", "bom.txt", "empty.txt", "latin1.txt", "nul.txt", "sub/inner.txt", "zeta.txt", "old.txt"}
	res = run(t, reg, "Grep", `{"pattern":"alpha"}`)
	if got := strings.Split(res.Output, "\n"); res.IsError || len(got) != 9 || !slices.Equal(got[1:], sorted) {
		t.Errorf("Grep lists %q, want the newest first and equal times by name: %q", got, sorted)
	}
}
