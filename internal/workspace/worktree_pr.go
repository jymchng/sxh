package workspace

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A worktree named after a pull request (Claude Code's `--worktree
// "#123"` or `--worktree <pull request URL>`): the worktree starts from
// the pull request's head, fetched from origin, and is named pr-<n>.

var (
	prNumber = regexp.MustCompile(`^#(\d+)$`)
	prURL    = regexp.MustCompile(`^https?://[^/\s]+/[^/\s]+/[^/\s]+/pull/(\d+)(?:[/?#].*)?$`)
)

// PullRequestNumber reports the pull request a worktree name stands for.
func PullRequestNumber(name string) (int, bool) {
	name = strings.TrimSpace(name)
	for _, re := range []*regexp.Regexp{prNumber, prURL} {
		if m := re.FindStringSubmatch(name); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
				return n, true
			}
		}
	}
	return 0, false
}

// PullRequestWorktreeName is the worktree name of a pull request.
func PullRequestWorktreeName(n int) string { return "pr-" + strconv.Itoa(n) }

// FetchPullRequest fetches the head of pull request n from origin and
// returns its commit.
func FetchPullRequest(ctx context.Context, repo string, n int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	g := NewGit(repo)
	if out, err := g.run(ctx, "fetch", "--no-tags", "origin", "pull/"+strconv.Itoa(n)+"/head"); err != nil {
		return "", fmt.Errorf("workspace: could not fetch pull request #%d from origin: %s", n, firstLineOf(out, err))
	}
	sha, err := g.run(ctx, "rev-parse", "FETCH_HEAD")
	if err != nil || strings.TrimSpace(sha) == "" {
		return "", fmt.Errorf("workspace: could not resolve pull request #%d", n)
	}
	return strings.TrimSpace(sha), nil
}

func firstLineOf(out string, err error) string {
	out = strings.TrimSpace(out)
	if out == "" && err != nil {
		out = err.Error()
	}
	if i := strings.IndexByte(out, '\n'); i >= 0 {
		out = out[:i]
	}
	return out
}
