package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/workspace/wtlock"
)

func lockRepo(t *testing.T) (repo, wt string, run func(d string, args ...string) string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	repo, wt = filepath.Join(dir, "repo"), filepath.Join(dir, "wt")
	run = func(d string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", d, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run(repo, "init", "-q")
	run(repo, "commit", "-q", "--allow-empty", "-m", "first")
	// A remote that has the commit, so the worktree holds nothing unpushed.
	run(repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	run(repo, "worktree", "add", "-q", wt)
	return repo, wt, run
}

// `sxh rm` removes the worktree of a session that locked it, also when
// the lock names a process that is gone; work in it is still asked
// about first, and a lock sxh did not make keeps the worktree.
func TestRemoveWorktreeAndItsLock(t *testing.T) {
	ctx := context.Background()
	stale := wtlock.Reason("wt", 999999999, 1)

	repo, wt, run := lockRepo(t)
	run(repo, "worktree", "lock", "--reason", stale, wt)
	if err := removeWorktree(repo, wt, "ab12", "", ""); err != nil {
		t.Fatalf("a clean worktree with sxh's lock: %v", err)
	}
	if _, err := os.Stat(wt); err == nil {
		t.Fatal("the worktree is still there")
	}

	// Uncommitted work: the check comes before the lock is touched.
	repo, wt, run = lockRepo(t)
	run(repo, "worktree", "lock", "--reason", stale, wt)
	if err := os.WriteFile(filepath.Join(wt, "new.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := removeWorktree(repo, wt, "ab12", "", "")
	if err == nil || !strings.Contains(err.Error(), "uncommitted changes") || !strings.Contains(err.Error(), "--discard-unpushed") {
		t.Fatalf("dirty worktree: %v", err)
	}
	if reason, locked := wtlock.State(ctx, repo, wt); !locked || reason != stale {
		t.Fatalf("a refused removal changed the lock: %q %v", reason, locked)
	}
	head := run(wt, "rev-parse", "--short", "HEAD")
	if err := removeWorktree(repo, wt, "ab12", head+"@ab12", ""); err != nil {
		t.Fatalf("with --discard-unpushed: %v", err)
	}
	if _, err := os.Stat(wt); err == nil {
		t.Fatal("the worktree is still there after the discard")
	}

	// A foreign lock: nothing is deleted, with any flag.
	repo, wt, run = lockRepo(t)
	run(repo, "worktree", "lock", "--reason", "claude session wt (pid 1 start 2)", wt)
	head = run(wt, "rev-parse", "--short", "HEAD")
	for _, flags := range [][2]string{{"", ""}, {head + "@ab12", ""}, {"", "ab12"}} {
		err := removeWorktree(repo, wt, "ab12", flags[0], flags[1])
		if err == nil || !strings.Contains(err.Error(), "by something other than sxh") {
			t.Fatalf("foreign lock, flags %v: %v", flags, err)
		}
		if _, serr := os.Stat(wt); serr != nil {
			t.Fatalf("foreign lock, flags %v: the worktree was deleted", flags)
		}
	}
	if reason, locked := wtlock.State(ctx, repo, wt); !locked || !strings.HasPrefix(reason, "claude session") {
		t.Fatalf("the foreign lock changed: %q %v", reason, locked)
	}
}
