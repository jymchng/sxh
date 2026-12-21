package linear

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// D352-04 in linear mode: with several repositories in the session
// (Claude Code 2.1.352's /diff tabs) the list names them and says which
// one is read; "r" and a number reads another; one repository changes
// nothing.
func TestLinearDiffRepositories(t *testing.T) {
	var out bytes.Buffer
	p := New(&out)
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	repos := []DiffRepo{{Path: "/w/main", Name: "main"}, {Path: "/w/other", Name: "other"}}
	var picked []string
	p.DiffRepo = func(path string) {
		picked = append(picked, path)
		p.ShowDiff(Diff{IsRepo: true, Repo: path, Repos: repos, Files: []DiffFile{{Path: "b.go", Added: 1}},
			Diff: "diff --git a/b.go b/b.go\n--- a/b.go\n+++ b/b.go\n@@ -1 +1,2 @@\n one\n+two\n"})
	}
	p.ShowDiff(Diff{IsRepo: true, Repo: "/w/main", Repos: repos})
	if got, want := out.String(), "diff: no uncommitted changes\nRepository 1 of 2, main. Type r and a number, then Enter, for another: r1 main, r2 other.\n"; got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if !p.DiffOpen() {
		t.Fatal("the list is closed: another repository cannot be picked")
	}
	out.Reset()
	if _, handled := p.Input(s, "r2"); !handled || len(picked) != 1 || picked[0] != "/w/other" {
		t.Fatalf("r2: handled=%v picked=%v", handled, picked)
	}
	if got := out.String(); !strings.HasPrefix(got, "Selected: other, repository 2 of 2\ndiff: 1 file changed, +1 -0\n  1. b.go (+1 -0)\n") ||
		!strings.Contains(got, "Repository 2 of 2, other. Type r and a number, then Enter, for another: r1 main, r2 other.\n") {
		t.Fatalf("after r2:\n%s", got)
	}
	out.Reset()
	if _, handled := p.Input(s, "1"); !handled || !strings.Contains(out.String(), "Selected: b.go, file 1 of 1, 1 added, 0 removed\n") {
		t.Fatalf("file 1: %v\n%s", handled, out.String())
	}
	out.Reset()
	if _, handled := p.Input(s, "r9"); !handled || !strings.Contains(out.String(), `"r9" isn't an option. Enter a number between 1 and 2.`) || len(picked) != 1 {
		t.Fatalf("r9: %v\n%s", handled, out.String())
	}

	// One repository: the list as before, and "r1" is a prompt.
	out.Reset()
	p.ShowDiff(Diff{IsRepo: true, Repo: "/w/main", Repos: repos[:1], Files: []DiffFile{{Path: "a.go", Added: 1}}})
	if strings.Contains(out.String(), "Repository") {
		t.Fatalf("one repository:\n%s", out.String())
	}
	if _, handled := p.Input(s, "r1"); handled || p.DiffOpen() {
		t.Fatalf("r1 with one repository was taken by the list")
	}
}
