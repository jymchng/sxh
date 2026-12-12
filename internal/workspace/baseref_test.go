package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// TOOL-73: the base of a new worktree as Claude Code 2.1.337 resolves
// it (worktree.baseRef fresh or head).
func TestResolveBaseRef(t *testing.T) {
	ctx := context.Background()
	up := t.TempDir()
	gitT(t, up, "init", "-q", "-b", "main")
	gitT(t, up, "commit", "-q", "--allow-empty", "-m", "one")
	clone := t.TempDir() + "/c"
	gitT(t, up, "clone", "-q", up, clone)
	if got, err := ResolveBaseRef(ctx, clone, BaseRefHead); got != "" || err != nil {
		t.Fatalf("head = %q, %v", got, err)
	}
	if got, err := ResolveBaseRef(ctx, clone, ""); got != "origin/main" || err != nil {
		t.Fatalf("fresh = %q, %v", got, err)
	}
	// a repository without an origin falls back to HEAD (the fetch fails)
	if got, err := ResolveBaseRef(ctx, up, BaseRefFresh); got != "" || err != nil {
		t.Fatalf("no origin = %q, %v", got, err)
	}

	t.Run("a stale repository is fetched first", func(t *testing.T) {
		gitT(t, up, "commit", "-q", "--allow-empty", "-m", "two")
		want := gitOut(t, up, "rev-parse", "HEAD")
		// A repository that never fetched (no FETCH_HEAD) counts as stale.
		if err := os.Remove(filepath.Join(clone, ".git", "FETCH_HEAD")); err != nil {
			t.Fatal(err)
		}
		if got, err := ResolveBaseRef(ctx, clone, BaseRefFresh); got != "origin/main" || err != nil {
			t.Fatalf("fresh = %q, %v", got, err)
		}
		if got := gitOut(t, clone, "rev-parse", "origin/main"); got != want {
			t.Fatalf("origin/main = %s, want the fetched %s", got, want)
		}
		// A repository fetched within the day is not fetched again.
		gitT(t, up, "commit", "-q", "--allow-empty", "-m", "three")
		if got, err := ResolveBaseRef(ctx, clone, BaseRefFresh); got != "origin/main" || err != nil {
			t.Fatalf("fresh = %q, %v", got, err)
		}
		if got := gitOut(t, clone, "rev-parse", "origin/main"); got != want {
			t.Fatalf("origin/main moved to %s within the day", got)
		}
		// An old FETCH_HEAD: fetched again.
		old := time.Now().Add(-25 * time.Hour)
		if err := os.Chtimes(filepath.Join(clone, ".git", "FETCH_HEAD"), old, old); err != nil {
			t.Fatal(err)
		}
		if _, err := ResolveBaseRef(ctx, clone, BaseRefFresh); err != nil {
			t.Fatal(err)
		}
		if got, want := gitOut(t, clone, "rev-parse", "origin/main"), gitOut(t, up, "rev-parse", "HEAD"); got != want {
			t.Fatalf("origin/main = %s after a day, want %s", got, want)
		}
	})

	t.Run("a failed refresh keeps the known ref", func(t *testing.T) {
		c2 := t.TempDir() + "/c2"
		gitT(t, up, "clone", "-q", up, c2)
		gitT(t, c2, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
		if got, err := ResolveBaseRef(ctx, c2, BaseRefFresh); got != "origin/main" || err != nil {
			t.Fatalf("fresh = %q, %v", got, err)
		}
	})

	t.Run("master when origin has no main", func(t *testing.T) {
		up2 := t.TempDir()
		gitT(t, up2, "init", "-q", "-b", "master")
		gitT(t, up2, "commit", "-q", "--allow-empty", "-m", "one")
		c3 := t.TempDir() + "/c3"
		gitT(t, up2, "clone", "-q", up2, c3)
		gitT(t, c3, "symbolic-ref", "-d", "refs/remotes/origin/HEAD")
		if got, err := ResolveBaseRef(ctx, c3, BaseRefFresh); got != "origin/master" || err != nil {
			t.Fatalf("fresh = %q, %v", got, err)
		}
	})

	// Claude Code refuses where the fetch succeeded but the ref does not
	// exist afterwards (a clone without a fetch refspec): no fall back
	// to HEAD.
	t.Run("fetched but no such ref", func(t *testing.T) {
		c4 := t.TempDir()
		gitT(t, c4, "init", "-q", "-b", "work")
		gitT(t, c4, "commit", "-q", "--allow-empty", "-m", "local")
		gitT(t, c4, "config", "remote.origin.url", up) // a remote without a fetch refspec
		got, err := ResolveBaseRef(ctx, c4, BaseRefFresh)
		if err == nil || got != "" {
			t.Fatalf("fresh = %q, %v; want an error", got, err)
		}
		for _, want := range []string{
			`Failed to resolve base branch "origin/main": the fetch from origin succeeded, but git show-ref found no such ref afterwards`,
			`set worktree.baseRef to "head" in sxh settings.`,
		} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error lacks %q:\n%v", want, err)
			}
		}
		// The worktree is not created from HEAD instead.
		if _, werr := CreateSessionWorktree(ctx, WorktreeSpec{Repo: c4, Name: "x", BaseDir: t.TempDir(), BaseErr: err}); werr == nil || werr.Error() != err.Error() {
			t.Fatalf("CreateSessionWorktree = %v, want the base error", werr)
		}
		// worktree.baseRef head still works there.
		if got, err := ResolveBaseRef(ctx, c4, BaseRefHead); got != "" || err != nil {
			t.Fatalf("head = %q, %v", got, err)
		}
	})
}
