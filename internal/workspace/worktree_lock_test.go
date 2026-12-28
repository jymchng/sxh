package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/workspace/wtlock"
)

func lockedWorktree(t *testing.T, name string) (g *Git, repo, path string) {
	t.Helper()
	repo = gitRepo(t)
	g = NewGit(repo)
	path = filepath.Join(t.TempDir(), name)
	if _, err := g.run(context.Background(), "worktree", "add", "-q", "-b", "worktree-"+name, path); err != nil {
		t.Fatal(err)
	}
	return g, repo, path
}

// A session's worktree is locked with a reason in Claude Code 2.1.358's
// form, and unlocked again (live, tests/parity/told/auto-worktree).
func TestWorktreeLockReason(t *testing.T) {
	reason := SessionLockReason("feat/one", 123, time.Unix(456, 0))
	if reason != "sxh session feat/one (pid 123 start 456)" {
		t.Fatal(reason)
	}
	g, repo, path := lockedWorktree(t, "wt")
	ctx := context.Background()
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
	if _, locked := wtlock.State(ctx, repo, path); locked {
		t.Fatal("still locked")
	}
}

// A lock sxh made is no obstacle to removing the worktree, also when
// the process it names is gone (a daemon that crashed or restarted);
// entering the worktree again gives the lock a new reason.
func TestStaleSessionLock(t *testing.T) {
	g, repo, path := lockedWorktree(t, "stale")
	ctx := context.Background()
	stale := SessionLockReason("stale", 999999999, time.Unix(1, 0)) // no such process
	if _, err := g.run(ctx, "worktree", "lock", "--reason", stale, path); err != nil {
		t.Fatal(err)
	}
	// git itself refuses, with --force too.
	if _, err := g.run(ctx, "worktree", "remove", "--force", path); err == nil {
		t.Fatal("git removed a locked worktree: the test assumes it does not")
	}
	// Entered again: the reason names the holder of now.
	fresh := SessionLockReason("stale", os.Getpid(), time.Now())
	if err := g.WorktreeLock(ctx, path, fresh); err != nil {
		t.Fatal(err)
	}
	if reason, locked := wtlock.State(ctx, repo, path); !locked || reason != fresh {
		t.Fatalf("after entering again: %q %v", reason, locked)
	}
	// And a stale one goes with the worktree.
	if err := g.WorktreeUnlock(ctx, path); err != nil {
		t.Fatal(err)
	}
	if _, err := g.run(ctx, "worktree", "lock", "--reason", stale, path); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveWorktree(ctx, repo, path, "worktree-stale"); err != nil {
		t.Fatalf("a worktree with sxh's stale lock was not removed: %v", err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the worktree is still there")
	}
}

// A lock sxh did not make stays: the worktree is not removed, not
// locked over, and the error says why.
func TestForeignWorktreeLock(t *testing.T) {
	for _, reason := range []string{"claude session feat (pid 1 start 2)", "mine, keep out", ""} {
		g, repo, path := lockedWorktree(t, "foreign")
		ctx := context.Background()
		args := []string{"worktree", "lock"}
		if reason != "" {
			args = append(args, "--reason", reason)
		}
		if _, err := g.run(ctx, append(args, path)...); err != nil {
			t.Fatal(err)
		}
		var foreign *wtlock.Foreign
		_, err := RemoveWorktree(ctx, repo, path, "worktree-foreign")
		if !errors.As(err, &foreign) || !strings.Contains(err.Error(), "by something other than sxh") || !strings.Contains(err.Error(), "git worktree unlock "+path) {
			t.Fatalf("%q: removal error %v", reason, err)
		}
		if _, serr := os.Stat(path); serr != nil {
			t.Fatalf("%q: the worktree was removed", reason)
		}
		if err := g.WorktreeLock(ctx, path, SessionLockReason("x", 1, time.Now())); !errors.As(err, &foreign) {
			t.Fatalf("%q: locking over it: %v", reason, err)
		}
		if err := g.WorktreeUnlock(ctx, path); !errors.As(err, &foreign) {
			t.Fatalf("%q: unlocking it: %v", reason, err)
		}
		if got, locked := wtlock.State(ctx, repo, path); !locked || got != reason {
			t.Fatalf("%q: the lock changed: %q %v", reason, got, locked)
		}
	}
}
