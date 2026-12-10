package trust

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

// fakeRepos lays out, without git, a repository r (with a submodule s), a
// linked worktree wt of r outside its folder, and a bare repository b.git
// with a worktree bwt.
func fakeRepos(t *testing.T, root string) (r, wt, sub, bare, bwt string) {
	r = mkdir(t, root, "r")
	mkdir(t, r, ".git", "worktrees", "wt")
	write(t, "../..\n", r, ".git", "worktrees", "wt", "commondir")
	wt = mkdir(t, root, "wt")
	write(t, "gitdir: "+filepath.Join(r, ".git", "worktrees", "wt")+"\n", wt, ".git")
	sub = mkdir(t, r, "s")
	mkdir(t, r, ".git", "modules", "s")
	write(t, "gitdir: ../.git/modules/s\n", sub, ".git")
	bare = mkdir(t, root, "b.git")
	mkdir(t, bare, "worktrees", "bwt")
	write(t, "../..\n", bare, "worktrees", "bwt", "commondir")
	bwt = mkdir(t, root, "bwt")
	write(t, "gitdir: "+filepath.Join(bare, "worktrees", "bwt")+"\n", bwt, ".git")
	return
}

// T6 (Claude Code 2.1.341, live): the repository a folder belongs to is
// the main worktree's folder, also for a linked worktree; a bare
// repository's own folder for its worktrees; a submodule is its own.
func TestRepository(t *testing.T) {
	root, _ := Canonical(t.TempDir())
	r, wt, sub, bare, bwt := fakeRepos(t, root)
	deep := mkdir(t, r, "a", "b")
	for in, want := range map[string]string{r: r, deep: r, wt: r, mkdir(t, wt, "x"): r, sub: sub, bwt: bare, mkdir(t, root, "none"): ""} {
		if got := Repository(in); got != want {
			t.Errorf("Repository(%s) = %q, want %q", in, got, want)
		}
	}
}

// T6: a Yes recorded for a repository's root covers its folders and its
// linked worktrees elsewhere; Status reports the repository and whether
// it is trusted.
func TestRepositoryTrust(t *testing.T) {
	ctx := context.Background()
	s := New(testDB(t))
	root, _ := Canonical(t.TempDir())
	s.SetHome(mkdir(t, root, "home"))
	r, wt, _, _, _ := fakeRepos(t, root)
	sub := mkdir(t, r, "sub")

	st, err := s.Get(ctx, sub)
	if err != nil || st.Trusted || st.Repo != r || st.RepoTrusted {
		t.Fatalf("before: %+v %v", st, err)
	}
	if _, err := s.Set(ctx, sub, true, "t"); err != nil {
		t.Fatal(err)
	}
	if st, _ = s.Get(ctx, sub); !st.Trusted || st.RepoTrusted {
		t.Fatalf("folder only: %+v", st)
	}
	if _, err := s.Set(ctx, r, true, "t"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{r, sub, wt} {
		if st, _ = s.Get(ctx, p); !st.Trusted || !st.RepoTrusted {
			t.Errorf("%s: %+v", p, st)
		}
	}
	if st, _ = s.Get(ctx, wt); st.DecidedPath != r {
		t.Errorf("worktree decided at %q", st.DecidedPath)
	}
}

// T6: a repository that holds the home folder may be trusted ("This
// repository holds your home folder"; Claude Code records it); the
// record covers that repository's folders only, not another repository
// inside it, and the plain home folder is still refused.
func TestRepositoryHoldingHome(t *testing.T) {
	ctx := context.Background()
	s := New(testDB(t))
	root, _ := Canonical(t.TempDir())
	home := mkdir(t, root, "home")
	s.SetHome(home)
	proj := mkdir(t, home, "proj")
	if _, err := s.Set(ctx, home, true, "t"); !errors.Is(err, ErrHomeFolder) {
		t.Fatalf("plain home: %v", err)
	}
	mkdir(t, home, ".git")
	nested := mkdir(t, home, "other")
	mkdir(t, nested, ".git")
	st, _ := s.Get(ctx, proj)
	if st.Repo != home || !st.RepoHoldsHome || st.Trusted {
		t.Fatalf("before: %+v", st)
	}
	if _, err := s.Set(ctx, home, true, "t"); err != nil {
		t.Fatal(err)
	}
	if st, _ = s.Get(ctx, proj); !st.Trusted || !st.RepoTrusted {
		t.Fatalf("proj: %+v", st)
	}
	if st, _ = s.Get(ctx, nested); st.Trusted {
		t.Fatalf("another repository inside: %+v", st)
	}
}

// T6: the folders above a folder, in its repository, that hold skills or
// commands.
func TestHigherUp(t *testing.T) {
	root, _ := Canonical(t.TempDir())
	r := mkdir(t, root, "r")
	mkdir(t, r, ".git")
	write(t, "x", r, ".claude", "skills", "a", "SKILL.md")
	mid := mkdir(t, r, "mid")
	write(t, "x", mid, ".sxh", "commands", "c.md")
	mkdir(t, mid, "empty", ".claude", "skills")
	low := mkdir(t, mid, "empty", "low")
	if got := HigherUp(low); !reflect.DeepEqual(got, []string{mid, r}) {
		t.Fatalf("HigherUp = %v", got)
	}
	if got := HigherUp(r); got != nil {
		t.Fatalf("at the root: %v", got)
	}
}
