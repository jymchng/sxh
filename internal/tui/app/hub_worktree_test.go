package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/workspace/wtlock"
)

// gitWorktree makes a repository with one commit and a worktree of it.
func gitWorktree(t *testing.T) (repo, wt string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	repo, wt = filepath.Join(dir, "repo"), filepath.Join(dir, "wt")
	run := func(d string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", d, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run(repo, "init", "-q")
	run(repo, "commit", "-q", "--allow-empty", "-m", "first")
	run(repo, "worktree", "add", "-q", wt)
	return repo, wt
}

// SESS-16: removing a worktree session from the hub asks about the
// worktree. Work on no remote is named, n keeps the worktree, y removes
// it with the session.
func TestHubRemoveAsksAboutTheWorktree(t *testing.T) {
	repo, wt := gitWorktree(t)
	f := hubFixture(t)
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": hubEntries()}),
		"session.archive":  okv(map[string]any{"id": "ses-3", "status": "ARCHIVED"}),
		"session.delete":   okv(map[string]any{"deleted": true}),
		"turn.cancel":      okv(map[string]any{"ok": true}),
		"session.get":      okv(map[string]any{"id": "ses-3", "metadata": map[string]string{"worktree_path": wt, "worktree_repo": repo}}),
		"session.list": okv(map[string]any{"sessions": []any{
			map[string]any{"id": "ses-3", "workspace_path": wt, "metadata": map[string]string{"worktree_path": wt}},
			map[string]any{"id": "ses-1", "workspace_path": repo},
		}}),
	})
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-3")
	f.key("ctrl+x")
	f.key("ctrl+x")
	// One commit that is on no remote: the question names it.
	f.has("Worktree has 1 unpushed commit. y discard · n keep · esc cancel")
	if n := len(f.link.CallsTo("session.delete")); n != 0 {
		t.Fatalf("deleted before the answer (%d)", n)
	}
	f.key("n")
	if n := len(f.link.CallsTo("session.delete")); n != 1 {
		t.Fatalf("n did not remove the session (%d)", n)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("n removed the worktree: %v", err)
	}
}

func TestWorktreeQuestionAndRemoval(t *testing.T) {
	repo, wt := gitWorktree(t)
	clean := []sessWorktree{{id: "a", repo: repo, path: wt}}
	if text, loses := worktreeQuestion(clean); loses || text != "Remove its git worktree too? y remove · n keep · esc cancel" {
		t.Fatalf("clean: %q %v", text, loses)
	}
	lossy := []sessWorktree{{id: "a", repo: repo, path: wt, dirty: true, unpushed: 2}, {id: "b", path: "/x"}}
	if text, loses := worktreeQuestion(lossy); !loses || text != "2 worktrees have 2 unpushed commits + changes. y discard · n keep · esc cancel" {
		t.Fatalf("lossy: %q %v", text, loses)
	}
	// Work on no remote stays without discard.
	if left := removeWorktrees(lossy[:1], false); len(left) != 1 {
		t.Fatalf("left %v", left)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatal("the worktree went without discard")
	}
	if left := removeWorktrees(lossy[:1], true); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
	if _, err := os.Stat(wt); err == nil {
		t.Fatal("discard left the worktree")
	}
}

// Claude Code 2.1.346 (D346-07): removing a session from the hub never
// removes a worktree that another session uses, and does not ask about
// it.
func TestHubRemoveKeepsAWorktreeAnotherSessionUses(t *testing.T) {
	repo, wt := gitWorktree(t)
	f := hubFixture(t)
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": hubEntries()}),
		"session.archive":  okv(map[string]any{"id": "ses-3", "status": "ARCHIVED"}),
		"session.delete":   okv(map[string]any{"deleted": true}),
		"turn.cancel":      okv(map[string]any{"ok": true}),
		"session.get":      okv(map[string]any{"id": "ses-3", "metadata": map[string]string{"worktree_path": wt, "worktree_repo": repo}}),
		"session.list": okv(map[string]any{"sessions": []any{
			map[string]any{"id": "ses-3", "workspace_path": wt, "metadata": map[string]string{"worktree_path": wt}},
			map[string]any{"id": "ses-9", "workspace_path": filepath.Join(wt, "sub")},
		}}),
	})
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-3")
	f.key("ctrl+x")
	f.key("ctrl+x")
	if n := len(f.link.CallsTo("session.delete")); n != 1 {
		t.Fatalf("the session was not removed without a question (%d)", n)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("the worktree another session uses was removed: %v", err)
	}
}

func TestUsesWorktree(t *testing.T) {
	for _, c := range []struct {
		u    worktreeUser
		want bool
	}{
		{worktreeUser{WorkspacePath: "/r/wt"}, true},
		{worktreeUser{WorkspacePath: "/r/wt/pkg"}, true},
		{worktreeUser{WorkspacePath: "/r/wt2"}, false},
		{worktreeUser{WorkspacePath: "/r", Metadata: map[string]string{"worktree_path": "/r/wt/"}}, true},
		{worktreeUser{WorkspacePath: "/r"}, false},
	} {
		if got := usesWorktree(c.u, "/r/wt"); got != c.want {
			t.Errorf("%+v: %v", c.u, got)
		}
	}
}

// The hub removes the worktree of a session that locked it (a stale
// lock too), keeps one with work unless told to discard, and keeps one
// that something other than sxh locked.
func TestHubRemovesALockedWorktree(t *testing.T) {
	ctx := context.Background()
	stale := wtlock.Reason("wt", 999999999, 1)
	lock := func(repo, wt, reason string) {
		t.Helper()
		if out, err := gitIn(repo, "worktree", "lock", "--reason", reason, wt); err != nil {
			t.Fatalf("lock: %v %s", err, out)
		}
	}
	repo, wt := gitWorktree(t)
	lock(repo, wt, stale)
	// Work on no remote: it stays without discard, and so does the lock.
	if left := removeWorktrees([]sessWorktree{{id: "a", repo: repo, path: wt, unpushed: 1}}, false); len(left) != 1 {
		t.Fatalf("left %v", left)
	}
	if reason, locked := wtlock.State(ctx, repo, wt); !locked || reason != stale {
		t.Fatalf("a removal that was not made changed the lock: %q %v", reason, locked)
	}
	if left := removeWorktrees([]sessWorktree{{id: "a", repo: repo, path: wt, unpushed: 1}}, true); len(left) != 0 {
		t.Fatalf("with sxh's lock: left %v", left)
	}
	if _, err := os.Stat(wt); err == nil {
		t.Fatal("the worktree is still there")
	}

	repo, wt = gitWorktree(t)
	lock(repo, wt, "kept by hand")
	left := removeWorktrees([]sessWorktree{{id: "a", repo: repo, path: wt}}, true)
	if len(left) != 1 || left[0] != wt+" (locked by something other than sxh)" {
		t.Fatalf("foreign lock: left %v", left)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatal("a worktree with a foreign lock was removed")
	}
	if reason, _ := wtlock.State(ctx, repo, wt); reason != "kept by hand" {
		t.Fatalf("the foreign lock changed: %q", reason)
	}
}
