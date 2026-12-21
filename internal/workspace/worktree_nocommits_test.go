package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Claude Code makes no worktree in a repository with no commits
// (2.1.352 and 2.1.353, captures/cc-2.1.353/bg-no-commits): its answer
// names HEAD. sxh let git make one on an orphan branch. After the first
// commit the same call makes the worktree.
func TestCreateSessionWorktreeNeedsACommit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("config", "user.email", "t@sxh.local")
	git("config", "user.name", "t")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if HasCommits(ctx, dir) {
		t.Fatal("HasCommits in a new repository")
	}
	path := filepath.Join(dir, ".sxh", "worktrees", "wt")
	spec := WorktreeSpec{Repo: dir, Name: "wt", Branch: "worktree-wt", Path: path}
	_, err := CreateSessionWorktree(ctx, spec)
	if !errors.Is(err, ErrNoCommits) {
		t.Fatalf("error %v, want ErrNoCommits", err)
	}
	const want = `Failed to resolve base branch "HEAD": git rev-parse returned no commit for HEAD (for example in a new repository, or on a branch without a commit yet), so sxh has nothing to base a worktree on. It may also be that the git that sxh runs (which may not be the one in your shell) is not working. Running git status in this repository may show more.`
	if err.Error() != want {
		t.Fatalf("text %q", err.Error())
	}
	if _, serr := os.Stat(path); !os.IsNotExist(serr) {
		t.Fatalf("a worktree folder was made: %v", serr)
	}
	if list, _ := NewGit(dir).WorktreeList(ctx); len(list) != 1 {
		t.Fatalf("worktrees %v", list)
	}

	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "first")
	if !HasCommits(ctx, dir) {
		t.Fatal("HasCommits after the first commit")
	}
	wt, err := CreateSessionWorktree(ctx, spec)
	if err != nil || !wt.Created || wt.Branch != "worktree-wt" {
		t.Fatalf("after the first commit: %+v, %v", wt, err)
	}
	if !strings.HasPrefix(NoCommitsInPlaceText, "No worktree was made because this repository has no commits yet. Until its first commit, you can edit files in place,") {
		t.Fatal("NoCommitsInPlaceText is not Claude Code's")
	}
}
