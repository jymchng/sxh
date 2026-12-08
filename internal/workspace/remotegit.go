package workspace

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Git operations of remote agents (REMOTE-03..06): the parent's state
// is pushed to a branch of a git remote both machines reach, the remote
// daemon makes the agent's worktree from it, and the agent's branch
// comes back the same way. Unlike Git.run these commands run with the
// user's environment (HOME, SSH agent, credential helpers): they talk
// to a git server. GIT_TERMINAL_PROMPT=0 keeps them from waiting on a
// password prompt.

// netGitTimeout bounds one networked git command.
const netGitTimeout = 3 * time.Minute

// RemoteGit runs git in a repository for remote agents.
type RemoteGit struct {
	Dir string
	// Env, when set, adds variables (KEY=VALUE) to the user's
	// environment.
	Env []string
}

func (g RemoteGit) run(ctx context.Context, args ...string) (string, error) {
	return g.runEnv(ctx, nil, args...)
}

func (g RemoteGit) runEnv(ctx context.Context, env []string, args ...string) (string, error) {
	tctx, cancel := context.WithTimeout(ctx, netGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "git", args...)
	cmd.Dir = g.Dir
	cmd.Env = append(append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS="), g.Env...), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if tctx.Err() != nil {
			msg = "timed out"
		}
		return "", fmt.Errorf("git %s: %s", args[0], msg)
	}
	return strings.TrimSpace(string(out)), nil
}

// HasRemote reports whether the repository has the git remote name.
func (g RemoteGit) HasRemote(ctx context.Context, name string) bool {
	_, err := g.run(ctx, "remote", "get-url", "--", name)
	return err == nil
}

// identity is the committer of sxh's own commits when the repository
// names none.
func (g RemoteGit) identity(ctx context.Context) []string {
	var env []string
	if v, _ := g.run(ctx, "config", "user.name"); v == "" {
		env = append(env, "GIT_AUTHOR_NAME=sxh", "GIT_COMMITTER_NAME=sxh")
	}
	if v, _ := g.run(ctx, "config", "user.email"); v == "" {
		env = append(env, "GIT_AUTHOR_EMAIL=sxh@localhost", "GIT_COMMITTER_EMAIL=sxh@localhost")
	}
	return env
}

// SnapshotCommit returns a commit holding the working tree as it is,
// uncommitted and untracked (not ignored) files included, without
// touching the index, the working tree or any branch: HEAD itself when
// nothing is uncommitted (dirty=false), else a new commit whose parent
// is HEAD, built in a temporary index.
func (g RemoteGit) SnapshotCommit(ctx context.Context, message string) (sha string, dirty bool, err error) {
	head, err := g.run(ctx, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil || head == "" {
		return "", false, fmt.Errorf("the repository has no commit yet")
	}
	status, err := g.run(ctx, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return "", false, err
	}
	if status == "" {
		return head, false, nil
	}
	tmp, err := os.CreateTemp("", "sxh-remote-index-")
	if err != nil {
		return "", false, err
	}
	idx := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(idx) // git creates it
	defer os.Remove(idx)
	env := []string{"GIT_INDEX_FILE=" + idx}
	if _, err := g.runEnv(ctx, env, "read-tree", "HEAD"); err != nil {
		return "", false, err
	}
	if _, err := g.runEnv(ctx, env, "add", "-A", "--", "."); err != nil {
		return "", false, err
	}
	tree, err := g.runEnv(ctx, env, "write-tree")
	if err != nil {
		return "", false, err
	}
	sha, err = g.runEnv(ctx, append(env, g.identity(ctx)...), "commit-tree", tree, "-p", head, "-m", message)
	if err != nil {
		return "", false, err
	}
	return sha, true, nil
}

// PushCommit pushes a commit to branch on the git remote (a new branch,
// or a fast-forward of it).
func (g RemoteGit) PushCommit(ctx context.Context, remote, sha, branch string) error {
	_, err := g.run(ctx, "push", "--quiet", "--", remote, sha+":refs/heads/"+branch)
	return err
}

// PushBranch pushes a local branch to the same name on the git remote.
func (g RemoteGit) PushBranch(ctx context.Context, remote, branch string) error {
	_, err := g.run(ctx, "push", "--quiet", "--", remote, "refs/heads/"+branch+":refs/heads/"+branch)
	return err
}

// DeleteRemoteBranch removes branch from the git remote.
func (g RemoteGit) DeleteRemoteBranch(ctx context.Context, remote, branch string) error {
	_, err := g.run(ctx, "push", "--quiet", "--", remote, ":refs/heads/"+branch)
	return err
}

// FetchBranch fetches branch from the git remote into
// refs/remotes/<remote>/<branch> and returns its commit.
func (g RemoteGit) FetchBranch(ctx context.Context, remote, branch string) (string, error) {
	if _, err := g.run(ctx, "fetch", "--quiet", "--", remote, "+refs/heads/"+branch+":refs/remotes/"+remote+"/"+branch); err != nil {
		return "", err
	}
	return g.run(ctx, "rev-parse", "--verify", "--quiet", "refs/remotes/"+remote+"/"+branch+"^{commit}")
}

// HasCommit reports whether sha names a commit of the repository.
func (g RemoteGit) HasCommit(ctx context.Context, sha string) bool {
	_, err := g.run(ctx, "cat-file", "-e", sha+"^{commit}")
	return err == nil
}

// CommitAll commits every uncommitted change of the working tree
// (untracked files included) on the current branch. committed is false
// when there was nothing to commit.
func (g RemoteGit) CommitAll(ctx context.Context, message string) (committed bool, err error) {
	status, err := g.run(ctx, "status", "--porcelain", "--untracked-files=all")
	if err != nil || status == "" {
		return false, err
	}
	if _, err := g.run(ctx, "add", "-A", "--", "."); err != nil {
		return false, err
	}
	if _, err := g.runEnv(ctx, g.identity(ctx), "commit", "--quiet", "--no-verify", "-m", message); err != nil {
		return false, err
	}
	return true, nil
}

// CommitsSince counts the commits of HEAD that base lacks.
func (g RemoteGit) CommitsSince(ctx context.Context, base string) int {
	out, err := g.run(ctx, "rev-list", "--count", base+"..HEAD")
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(out)
	return n
}

// Head is the commit of HEAD ("" when unknown).
func (g RemoteGit) Head(ctx context.Context) string {
	out, _ := g.run(ctx, "rev-parse", "HEAD")
	return out
}

// TopLevel is the repository's top folder.
func (g RemoteGit) TopLevel(ctx context.Context) (string, error) {
	out, err := g.run(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return filepath.Clean(out), nil
}
