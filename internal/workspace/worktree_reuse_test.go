package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// OWN-122, Claude Code 2.1.358 (live): a second `-p … -w feat` runs in
// the worktree the first made. sxh refused it ("already exists and is
// not empty"). The worktree is used again only when sxh made it: at the
// default path under its base directory, listed by git as a worktree of
// this repository, on the branch of that name.
func TestCreateSessionWorktreeReuse(t *testing.T) {
	ctx := context.Background()
	repo := gitRepo(t)
	base := t.TempDir()
	spec := WorktreeSpec{Repo: repo, Name: "feat", BaseDir: base, Reuse: true}
	first, err := CreateSessionWorktree(ctx, spec)
	if err != nil || first.Reused || !first.Created {
		t.Fatalf("first: %v %+v", err, first)
	}
	// Work of the first session: a commit and an uncommitted file.
	if err := os.WriteFile(filepath.Join(first.Path, "b.txt"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, first.Path, "add", "-A")
	gitIn(t, first.Path, "commit", "-q", "-m", "work")
	if err := os.WriteFile(filepath.Join(first.Path, "c.txt"), []byte("c"), 0o644); err != nil {
		t.Fatal(err)
	}
	again, err := CreateSessionWorktree(ctx, spec)
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if !again.Reused || again.Created || again.Path != first.Path || again.Branch != "sxh/feat" || again.RepoRoot != first.RepoRoot {
		t.Fatalf("second: %+v, first %+v", again, first)
	}
	// The earlier commit counts as the worktree's work.
	if want := strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD")); again.Base != want {
		t.Fatalf("base %q, want the repository's HEAD %q", again.Base, want)
	}
	for _, f := range []string{"b.txt", "c.txt"} {
		if _, err := os.Stat(filepath.Join(first.Path, f)); err != nil {
			t.Fatalf("the worktree's files were touched: %v", err)
		}
	}

	// Without Reuse (the agents' and the tools' worktrees): refused as before.
	plain := spec
	plain.Reuse = false
	if _, err := CreateSessionWorktree(ctx, plain); err == nil || !strings.Contains(err.Error(), "already exists and is not empty") {
		t.Fatalf("without Reuse: %v", err)
	}
	// An explicit path is never taken over.
	explicit := spec
	explicit.Path = first.Path
	if _, err := CreateSessionWorktree(ctx, explicit); err == nil || !strings.Contains(err.Error(), "already exists and is not empty") {
		t.Fatalf("explicit path: %v", err)
	}

	// On another branch, or detached: refused, and nothing is switched.
	gitIn(t, first.Path, "stash", "-u", "-q")
	gitIn(t, first.Path, "checkout", "-q", "-b", "other")
	if _, err := CreateSessionWorktree(ctx, spec); err == nil || !strings.Contains(err.Error(), "on branch other, not on sxh/feat") {
		t.Fatalf("another branch: %v", err)
	}
	if got := strings.TrimSpace(gitIn(t, first.Path, "rev-parse", "--abbrev-ref", "HEAD")); got != "other" {
		t.Fatalf("the worktree was switched to %q", got)
	}
	gitIn(t, first.Path, "checkout", "-q", "--detach")
	if _, err := CreateSessionWorktree(ctx, spec); err == nil || !strings.Contains(err.Error(), "a detached HEAD") {
		t.Fatalf("detached: %v", err)
	}
}

// A directory at the default path that git does not list as a worktree
// of this repository is not taken over: neither a plain directory, nor
// a worktree of another repository.
func TestCreateSessionWorktreeReuseRefusesForeignDirs(t *testing.T) {
	ctx := context.Background()
	repo := gitRepo(t)
	base := t.TempDir()
	spec := WorktreeSpec{Repo: repo, Name: "feat", BaseDir: base, Reuse: true}
	first, err := CreateSessionWorktree(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	path := first.Path
	if _, err := RemoveWorktree(ctx, repo, path, "sxh/feat"); err != nil {
		t.Fatal(err)
	}
	// A plain directory with a file.
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(path, "mine.txt")
	if err := os.WriteFile(keep, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateSessionWorktree(ctx, spec); err == nil || !strings.Contains(err.Error(), "is not a worktree of this repository") {
		t.Fatalf("plain directory: %v", err)
	}
	if b, err := os.ReadFile(keep); err != nil || string(b) != "mine" {
		t.Fatalf("the directory was touched: %v %q", err, b)
	}
	// A worktree of another repository on a branch of the same name.
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	other := gitRepo(t)
	gitIn(t, other, "worktree", "add", "-q", "-b", "sxh/feat", path)
	if _, err := CreateSessionWorktree(ctx, spec); err == nil || !strings.Contains(err.Error(), "is not a worktree of this repository") {
		t.Fatalf("another repository's worktree: %v", err)
	}
	if got := strings.TrimSpace(gitIn(t, path, "rev-parse", "--abbrev-ref", "HEAD")); got != "sxh/feat" {
		t.Fatalf("the other repository's worktree was changed: %q", got)
	}
}
