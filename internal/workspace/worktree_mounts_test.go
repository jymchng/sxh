package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseMountInfo(t *testing.T) {
	text := "22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw\n" +
		"237 45 0:61 / /var/tmp/wt/m rw,nosuid,nodev,relatime shared:539 - fuse /var/tmp/img.ntfs rw,user_id=1001\n" +
		`300 22 0:70 / /mnt/my\040disk\134x rw - tmpfs tmpfs rw` + "\n\nshort line\n"
	want := []string{"/", "/var/tmp/wt/m", `/mnt/my disk\x`}
	if got := parseMountInfo(text); !reflect.DeepEqual(got, want) {
		t.Fatalf("mount points %q, want %q", got, want)
	}
}

// withMounts makes the mount table hold these mount points.
func withMounts(t *testing.T, points ...string) {
	t.Helper()
	old := mountPoints
	mountPoints = func() []string { return points }
	t.Cleanup(func() { mountPoints = old })
}

func TestMountedInside(t *testing.T) {
	dir := t.TempDir()
	real, _ := filepath.EvalSymlinks(dir)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mount string
		want  bool
	}{
		{"/", false},
		{real, false},               // the worktree itself is a mount: not inside it
		{filepath.Dir(real), false}, // a mount above
		{real + "-other/m", false},  // a sibling whose name starts alike
		{filepath.Join(real, "m"), true},
		{filepath.Join(real, "a", "b", "c"), true},
	} {
		withMounts(t, "/proc", tc.mount)
		if got := MountedInside(dir); got != tc.want {
			t.Errorf("MountedInside with %s mounted = %v, want %v", tc.mount, got, tc.want)
		}
		if got := MountedInside(link); got != tc.want {
			t.Errorf("MountedInside (through a symlink) with %s mounted = %v, want %v", tc.mount, got, tc.want)
		}
	}
}

// Claude Code 2.1.352 (D352-17): removing a worktree that has a disk or
// folder mounted inside removes nothing: the worktree stays registered
// with its branch and its files (2.1.351 unregistered it and deleted
// the mounted files; captures/cc-2.1.353/worktree-mount). Without the
// mount the same call removes it.
func TestRemoveWorktreeKeepsMountedWorktree(t *testing.T) {
	repo := gitRepo(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	g := NewGit(repo)
	wt := filepath.Join(repo, ".sxh", "worktrees", "wt")
	if err := g.WorktreeAdd(ctx, wt, "worktree-wt"); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(wt, "m", "inside.txt")
	if err := os.MkdirAll(filepath.Dir(inside), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inside, []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(wt)
	withMounts(t, "/", filepath.Join(real, "m"))

	_, err := RemoveWorktree(ctx, repo, wt, "worktree-wt")
	if !errors.Is(err, ErrWorktreeMount) || err.Error() != "something is mounted in the worktree" {
		t.Fatalf("RemoveWorktree error %v, want ErrWorktreeMount", err)
	}
	if err := g.WorktreeRemove(ctx, wt); !errors.Is(err, ErrWorktreeMount) {
		t.Fatalf("WorktreeRemove error %v, want ErrWorktreeMount", err)
	}
	if _, err := os.Stat(inside); err != nil {
		t.Fatalf("the mounted file is gone: %v", err)
	}
	if _, ok, _ := FindWorktree(ctx, repo, wt); !ok {
		t.Fatal("the worktree is no longer registered")
	}
	if out, _ := exec.Command("git", "-C", repo, "branch", "--list", "worktree-wt").Output(); !strings.Contains(string(out), "worktree-wt") {
		t.Fatalf("the branch is gone: %q", out)
	}

	withMounts(t, "/")
	if branchErr, err := RemoveWorktree(ctx, repo, wt, "worktree-wt"); err != nil || branchErr != nil {
		t.Fatalf("RemoveWorktree without a mount: %v, %v", err, branchErr)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("the worktree is still there: %v", err)
	}
}
