package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A session's worktree is locked with a reason in Claude Code 2.1.358's
// form, and unlocked again (live, tests/parity/told/auto-worktree).
func TestWorktreeLockReason(t *testing.T) {
	reason := SessionLockReason("feat/one", 123, time.Unix(456, 0))
	if reason != "sxh session feat/one (pid 123 start 456)" {
		t.Fatal(reason)
	}
	repo := gitRepo(t)
	g := NewGit(repo)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "wt")
	if _, err := g.run(ctx, "worktree", "add", "-q", "-b", "worktree-wt", path); err != nil {
		t.Fatal(err)
	}
	if err := g.WorktreeLock(ctx, path, reason); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(repo, ".git", "worktrees", "wt", "locked"))
	if err != nil || strings.TrimSpace(string(raw)) != reason {
		t.Fatalf("locked file: %q %v", raw, err)
	}
	if err := g.WorktreeUnlock(ctx, path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".git", "worktrees", "wt", "locked")); err == nil {
		t.Fatal("still locked")
	}
}
