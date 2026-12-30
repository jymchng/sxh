// Package wtlock handles the lock sxh puts on the worktree a session
// works in (`git worktree lock`, as Claude Code 2.1.358 does: the
// knowledge file 06, "Worktree tools"). It runs git and imports nothing
// of sxh, so the daemon, the command line and the terminal UI share it.
//
// A locked worktree is refused by `git worktree remove` (with one
// --force or none) and skipped by `git worktree prune`. sxh's own lock
// is therefore released before sxh removes a worktree, also when the
// process it names is gone (after a crash or a restart of the daemon).
// A lock with any other reason (the user's, Claude Code's) is never
// touched: the removal is refused and says so.
package wtlock

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// Prefix starts the reason of a session's lock, AgentPrefix that of an
// isolated agent's (Claude Code 2.1.358: "claude agent agent-<id> (pid
// <n> start <n>)", live, 2026-12-30).
const (
	Prefix      = "sxh session "
	AgentPrefix = "sxh agent "
)

// Reason is the reason of a session's lock: the name the worktree was
// asked for, and the process that holds it with its start time.
func Reason(name string, pid int, startUnix int64) string {
	return fmt.Sprintf("%s%s (pid %d start %d)", Prefix, name, pid, startUnix)
}

// AgentReason is the reason of the lock on an isolated agent's worktree
// while the agent runs.
func AgentReason(name string, pid int, startUnix int64) string {
	return fmt.Sprintf("%s%s (pid %d start %d)", AgentPrefix, name, pid, startUnix)
}

func git(ctx context.Context, repo string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func same(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// State reads the lock of the worktree at path of the repository repo
// (any directory of it): locked, and the reason ("" for a lock without
// one). A path that is no worktree of repo is not locked.
func State(ctx context.Context, repo, path string) (reason string, locked bool) {
	out, err := git(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return "", false
	}
	in := false
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			in = same(strings.TrimPrefix(line, "worktree "), path)
		case in && line == "locked":
			return "", true
		case in && strings.HasPrefix(line, "locked "):
			return strings.TrimPrefix(line, "locked "), true
		}
	}
	return "", false
}

// Ours reports a lock sxh made.
func Ours(reason string) bool {
	return strings.HasPrefix(reason, Prefix) || strings.HasPrefix(reason, AgentPrefix)
}

// Foreign is the error of a removal that meets a lock sxh did not make.
type Foreign struct{ Path, Reason string }

func (e *Foreign) Error() string {
	why := "no reason given"
	if e.Reason != "" {
		why = "reason: " + e.Reason
	}
	return fmt.Sprintf("the worktree %s is locked with `git worktree lock` by something other than sxh (%s); it was left as it is. `git worktree unlock %s` unlocks it", e.Path, why, e.Path)
}

// Release unlocks the worktree at path when sxh locked it, whichever
// process the lock names. It returns a *Foreign error, and unlocks
// nothing, when the lock is someone else's; nil when there is no lock.
// Callers check for uncommitted and unmerged work before they call it.
func Release(ctx context.Context, repo, path string) error {
	reason, locked := State(ctx, repo, path)
	if !locked {
		return nil
	}
	if !Ours(reason) {
		return &Foreign{Path: path, Reason: reason}
	}
	if out, err := git(ctx, repo, "worktree", "unlock", path); err != nil {
		return fmt.Errorf("git worktree unlock %s: %s", path, out)
	}
	return nil
}

// Take locks the worktree at path for a session, with reason. A lock
// sxh made earlier (a session that left without unlocking, a process
// that is gone) is replaced, so the reason names the holder of now; a
// foreign lock is left and returned as a *Foreign error.
func Take(ctx context.Context, repo, path, reason string) error {
	if err := Release(ctx, repo, path); err != nil {
		return err
	}
	if out, err := git(ctx, repo, "worktree", "lock", "--reason", reason, path); err != nil {
		return fmt.Errorf("git worktree lock %s: %s", path, out)
	}
	return nil
}
