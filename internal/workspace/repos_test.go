package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// D352-04 (Claude Code 2.1.352, live, captures cc-2.1.353/diff-tabs): a
// session's repositories are the start folder's, each added directory's
// and, when the start folder is not in a repository, each repository
// directly inside it.
func TestSessionRepos(t *testing.T) {
	ctx := context.Background()
	names := func(rs []Repo) string {
		out := ""
		for _, r := range rs {
			out += r.Name + " "
		}
		return out
	}
	main := gitRepo(t)
	other := gitRepo(t)
	write(t, main, "sub/x.txt", "x")
	plain := t.TempDir()

	// The start folder's repository, then the added one; a folder of
	// the start repository and a folder outside any repository add none.
	got := SessionRepos(ctx, main, []string{filepath.Join(main, "sub"), other, plain})
	if len(got) != 2 || got[0].Path != main || got[0].Root != realPath(t, main) || got[0].Name != filepath.Base(main) ||
		got[1].Path != other || got[1].Name != filepath.Base(other) {
		t.Fatalf("start + added: %+v", got)
	}
	// A start folder below the repository's top: git runs in the start
	// folder, the name is the repository's.
	got = SessionRepos(ctx, filepath.Join(main, "sub"), nil)
	if len(got) != 1 || got[0].Path != filepath.Join(main, "sub") || got[0].Root != realPath(t, main) || got[0].Name != filepath.Base(main) {
		t.Fatalf("subfolder: %+v", got)
	}
	// A start folder that is not a repository: the repositories
	// directly inside it, by name; deeper ones and plain folders not.
	multi := t.TempDir()
	for _, n := range []string{"r2", "r1"} {
		dir := filepath.Join(multi, n)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "init", "-q", "-b", "main")
	}
	deep := filepath.Join(multi, "plain", "deep")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, deep, "init", "-q", "-b", "main")
	write(t, multi, "file.txt", "f")
	if got = SessionRepos(ctx, multi, []string{other}); names(got) != "r1 r2 "+filepath.Base(other)+" " {
		t.Fatalf("folder of repositories: %+v", got)
	}
	if r, ok := RepoAt(got, filepath.Join(multi, "r2")); !ok || r.Name != "r2" {
		t.Fatalf("RepoAt: %+v %v", r, ok)
	}
	if _, ok := RepoAt(got, deep); ok {
		t.Fatal("RepoAt found a repository that is not the session's")
	}
	if got = SessionRepos(ctx, plain, nil); len(got) != 0 {
		t.Fatalf("no repository: %+v", got)
	}
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
