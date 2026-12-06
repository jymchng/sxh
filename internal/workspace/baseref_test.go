package workspace

import (
	"context"
	"os/exec"
	"testing"
)

func gitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestResolveBaseRef(t *testing.T) {
	ctx := context.Background()
	up := t.TempDir()
	gitT(t, up, "init", "-q", "-b", "main")
	gitT(t, up, "commit", "-q", "--allow-empty", "-m", "one")
	clone := t.TempDir() + "/c"
	gitT(t, up, "clone", "-q", up, clone)
	if got := ResolveBaseRef(ctx, clone, BaseRefHead); got != "" {
		t.Fatalf("head = %q", got)
	}
	if got := ResolveBaseRef(ctx, clone, ""); got != "origin/main" {
		t.Fatalf("fresh = %q", got)
	}
	// a repository without an origin falls back to HEAD
	if got := ResolveBaseRef(ctx, up, BaseRefFresh); got != "" {
		t.Fatalf("no origin = %q", got)
	}
}
