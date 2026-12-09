package agents_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// AGENT-26 (TOOL-53): as Claude Code's cleanupStaleAgentWorktrees, agent
// worktrees left alone longer than cleanupPeriodDays go when a session
// opens in the repository, unless they hold work (an uncommitted file,
// a commit no other ref holds).
func TestStaleAgentWorktreesSwept(t *testing.T) {
	h := start(t)
	gitRepo(t, h.ws)
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	old := time.Now().Add(-40 * 24 * time.Hour)
	mk := func(name string) string {
		p := filepath.Join(h.ws, ".sxh-worktrees", name)
		git(h.ws, "worktree", "add", "-q", "-b", "worktree-"+name, p)
		return p
	}
	clean, dirty, committed, fresh, other := mk("agent-0123abcd"), mk("agent-1111aaaa"), mk("agent-2222bbbb"), mk("agent-3333cccc"), mk("mywork")
	if err := os.WriteFile(filepath.Join(dirty, "wip.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(committed, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "work")
	for _, p := range []string{clean, dirty, committed, other} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	h.session("s", "controller")
	h.eventually("the clean stale worktree is removed", func() bool {
		_, err := os.Stat(clean)
		return os.IsNotExist(err) && !strings.Contains(gitBranches(t, h.ws), "worktree-agent-0123abcd")
	})
	for _, p := range []string{dirty, committed, fresh, other} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s removed: %v", p, err)
		}
	}
	if b := gitBranches(t, h.ws); !strings.Contains(b, "worktree-agent-2222bbbb") || strings.Contains(b, "worktree-agent-0123abcd") {
		t.Fatalf("branches: %s", b)
	}
}
