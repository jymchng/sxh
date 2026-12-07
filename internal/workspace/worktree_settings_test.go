package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func sparseRepo(t *testing.T) string {
	t.Helper()
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	run("init", "-q")
	for _, f := range []string{"a/x.txt", "b/y.txt", "top.txt"} {
		p := filepath.Join(dir, f)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(f), 0o644)
	}
	run("add", ".")
	run("commit", "-qm", "init")
	return dir
}

func TestWorktreeSparseAndSymlinks(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	repo := sparseRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, "node_modules", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	wt, err := CreateSessionWorktree(context.Background(), WorktreeSpec{
		Repo: repo, Name: "s1", Path: filepath.Join(repo, ".wt", "s1"),
		SparsePaths: []string{"a"}, SymlinkDirs: []string{"node_modules", "missing", "../escape", "/abs"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(wt.Path, "a", "x.txt")); err != nil {
		t.Fatal("sparse path not checked out")
	}
	if _, err := os.Stat(filepath.Join(wt.Path, "b", "y.txt")); err == nil {
		t.Fatal("path outside the cone checked out")
	}
	if _, err := os.Stat(filepath.Join(wt.Path, "top.txt")); err != nil {
		t.Fatal("cone mode keeps top-level files")
	}
	fi, err := os.Lstat(filepath.Join(wt.Path, "node_modules"))
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("node_modules not linked")
	}
	if _, err := os.Lstat(filepath.Join(wt.Path, "missing")); err == nil {
		t.Fatal("missing source linked")
	}
}
