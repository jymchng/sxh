package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "user.email", "t@sxh.local")
	run("config", "user.name", "t")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-q", "-m", "initial")
	return dir
}

func TestGitWrapperOperations(t *testing.T) {
	root := gitRepo(t)
	g := NewGit(root)
	ctx := context.Background()

	if !g.IsRepo(ctx) {
		t.Fatal("IsRepo")
	}
	if g2 := NewGit(t.TempDir()); g2.IsRepo(ctx) {
		t.Fatal("empty dir must not be a repo")
	}
	branch, err := g.CurrentBranch(ctx)
	if err != nil || branch != "main" {
		t.Fatalf("branch: %v %s", err, branch)
	}
	head, err := g.Head(ctx)
	if err != nil || head.Subject != "initial" || len(head.Hash) < 7 {
		t.Fatalf("head: %v %+v", err, head)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if status, err := g.Status(ctx); err != nil || !strings.Contains(status, "b.txt") {
		t.Fatalf("status: %v %q", err, status)
	}
	if _, err := g.Diff(ctx); err != nil {
		t.Fatal(err)
	}
	if err := g.Add(ctx); err != nil {
		t.Fatal(err)
	}
	if out, err := g.Commit(ctx, "second"); err != nil || !strings.Contains(out, "second") {
		t.Fatalf("commit: %v %s", err, out)
	}
	if status, _ := g.Status(ctx); strings.Contains(status, "b.txt") {
		t.Fatalf("status after commit: %q", status)
	}

	wtPath := filepath.Join(root, ".sxh-worktrees", "feature")
	if err := g.WorktreeAdd(ctx, wtPath, "sxh/feature"); err != nil {
		t.Fatalf("worktree add: %v", err)
	}
	wts, err := g.WorktreeList(ctx)
	if err != nil || len(wts) != 2 {
		t.Fatalf("worktrees: %v %+v", err, wts)
	}
	found := false
	for _, w := range wts {
		if strings.HasSuffix(w.Path, "feature") && w.Branch == "sxh/feature" {
			found = true
		}
	}
	if !found {
		t.Fatalf("worktree not listed: %+v", wts)
	}
	if err := g.WorktreeRemove(ctx, wtPath); err != nil {
		t.Fatalf("worktree remove: %v", err)
	}
	if wts, _ = g.WorktreeList(ctx); len(wts) != 1 {
		t.Fatal("worktree not removed")
	}

	// Failing git surfaces combined output.
	if err := g.Add(ctx, "nonexistent-file"); err == nil {
		t.Fatal("git add of missing path must fail")
	}
}
