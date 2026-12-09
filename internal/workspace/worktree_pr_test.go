package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// LAUNCH-19: `--worktree "#7"` (or the pull request's URL) names the
// worktree pr-7 and starts it from the pull request's head.
func TestPullRequestWorktree(t *testing.T) {
	for in, want := range map[string]int{"#7": 7, " #123 ": 123, "https://github.com/o/r/pull/45": 45, "https://github.com/o/r/pull/45/files": 45,
		"7": 0, "#x": 0, "feature": 0, "https://github.com/o/r/issues/45": 0} {
		if n, ok := PullRequestNumber(in); n != want || ok != (want > 0) {
			t.Errorf("%q: %d %v", in, n, ok)
		}
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	origin, clone := filepath.Join(dir, "origin"), filepath.Join(dir, "clone")
	git := func(d string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", d, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.MkdirAll(origin, 0o755); err != nil {
		t.Fatal(err)
	}
	git(origin, "init", "-q")
	git(origin, "commit", "-q", "--allow-empty", "-m", "base")
	git(dir, "clone", "-q", origin, clone)
	git(origin, "commit", "-q", "--allow-empty", "-m", "the pull request")
	head := git(origin, "rev-parse", "HEAD")
	git(origin, "update-ref", "refs/pull/7/head", head)
	git(origin, "reset", "-q", "--hard", "HEAD~1")

	sha, err := FetchPullRequest(context.Background(), clone, 7)
	if err != nil || sha != head {
		t.Fatalf("fetch: %q %v, want %s", sha, err, head)
	}
	wt, err := CreateSessionWorktree(context.Background(), WorktreeSpec{Repo: clone, Name: PullRequestWorktreeName(7), Base: sha, BaseDir: filepath.Join(dir, "wts")})
	if err != nil {
		t.Fatal(err)
	}
	if got := git(wt.Path, "rev-parse", "HEAD"); got != head || wt.Name != "pr-7" {
		t.Fatalf("worktree %s at %s, want pr-7 at %s", wt.Name, got, head)
	}
	if _, err := FetchPullRequest(context.Background(), clone, 99); err == nil || !strings.Contains(err.Error(), "could not fetch pull request #99 from origin") {
		t.Fatalf("missing pull request: %v", err)
	}
}
