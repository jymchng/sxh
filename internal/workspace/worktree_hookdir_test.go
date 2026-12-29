package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A folder a WorktreeCreate hook names is refused when git resolves it
// to another working tree (Claude Code 2.1.358, live,
// auto-worktree-base/hooks); a real worktree and a folder outside any
// repository are taken.
func TestHookWorktreeMustBeItsOwn(t *testing.T) {
	ctx := context.Background()
	g, repo, wt := lockedWorktree(t, "own")
	_ = g
	inside := filepath.Join(repo, "hooked")
	if err := os.Mkdir(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	err := hookWorktreeIsItsOwn(ctx, inside)
	realRepo, _ := filepath.EvalSymlinks(repo)
	want := "Refusing to use " + inside + " as an isolation worktree: git resolves its working tree to " + realRepo +
		" (a core.worktree redirect, or a checkout discovered above it), so commands run there would write outside the worktree. Remove the redirect, restore the worktree's own .git, or recreate the worktree, then retry."
	if err == nil || err.Error() != want {
		t.Fatalf("a folder inside a checkout:\n got %v\nwant %s", err, want)
	}
	if err := hookWorktreeIsItsOwn(ctx, wt); err != nil {
		t.Fatalf("a worktree of its own: %v", err)
	}
	if err := hookWorktreeIsItsOwn(ctx, t.TempDir()); err != nil {
		t.Fatalf("a folder outside any repository: %v", err)
	}
}

// A new worktree's branch made from the remote's branch does not follow
// it (Claude Code 2.1.358, live, auto-worktree-base).
func TestNewWorktreeBranchHasNoUpstream(t *testing.T) {
	ctx := context.Background()
	repo := gitRepo(t)
	git := func(dir string, args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null"}
		out, _ := cmd.CombinedOutput()
		return strings.TrimSpace(string(out))
	}
	origin := filepath.Join(t.TempDir(), "origin.git")
	git(repo, "clone", "-q", "--bare", ".", origin)
	git(repo, "remote", "add", "origin", origin)
	git(repo, "fetch", "-q", "origin")
	path := filepath.Join(t.TempDir(), "wt")
	wt, err := CreateSessionWorktree(ctx, WorktreeSpec{Repo: repo, Name: "based", Branch: "worktree-based", Path: path, Base: "origin/main"})
	if err != nil {
		t.Fatal(err)
	}
	if out := git(wt.Path, "rev-parse", "--abbrev-ref", "@{u}"); !strings.Contains(out, "no upstream configured") {
		t.Fatalf("the new branch follows %q", out)
	}
}
