package workspace

import (
	"context"
	"fmt"
	"os"
	"os/exec"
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
//
// The fetch is the one git command of the daemon that runs with the
// user's git environment (UserGitEnv): their global and system git
// config, credential helper and SSH agent, as Claude Code's fetch in the
// user's shell has them, so that a private repository can be fetched.
// Every other git command of the daemon keeps the clean environment.
func FetchPullRequest(ctx context.Context, repo string, n int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	g := NewGit(repo)
	cmd := exec.CommandContext(ctx, "git", "fetch", "--no-tags", "origin", "pull/"+strconv.Itoa(n)+"/head")
	cmd.Dir = g.dir()
	cmd.Env = UserGitEnv(os.Environ())
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("workspace: could not fetch pull request #%d from origin: timed out", n)
		}
		return "", fmt.Errorf("workspace: could not fetch pull request #%d from origin: %s", n, firstLineOf(string(out), err))
	}
	sha, err := g.run(ctx, "rev-parse", "FETCH_HEAD")
	if err != nil || strings.TrimSpace(sha) == "" {
		return "", fmt.Errorf("workspace: could not resolve pull request #%d", n)
	}
	return strings.TrimSpace(sha), nil
}

// UserGitEnv is the environment of the pull request fetch: the daemon's
// own environment (the user's, since the daemon runs as the user) with
// HOME, XDG_CONFIG_HOME, GIT_CONFIG_GLOBAL, the credential helpers'
// variables and SSH_AUTH_SOCK kept. The variables that would point git
// at another repository or work tree are removed, and the fetch never
// prompts (GIT_TERMINAL_PROMPT=0): the daemon has no terminal.
func UserGitEnv(environ []string) []string {
	out := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
			"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR", "GIT_NAMESPACE",
			"GIT_PREFIX", "GIT_CEILING_DIRECTORIES", "GIT_TERMINAL_PROMPT":
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GIT_TERMINAL_PROMPT=0")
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
