package workspace

import "context"

// WorktreeHook replaces git for worktrees: Claude Code 2.1.337 runs a
// configured WorktreeCreate hook instead of "git worktree add" (for any
// version control system, so no git repository is required), and a
// WorktreeRemove hook to remove a worktree a hook made.
type WorktreeHook interface {
	// CreateWorktree makes a worktree named name for the directory cwd
	// and returns its absolute path; handled is false when no hook is
	// configured (git is used).
	CreateWorktree(ctx context.Context, cwd, name string) (path string, handled bool, err error)
	// RemoveWorktree removes the worktree at path; handled is false when
	// git should remove it.
	RemoveWorktree(ctx context.Context, cwd, path string) (handled bool, err error)
}

type worktreeHookKey struct{}

// WithWorktreeHook returns ctx carrying h for CreateSessionWorktree and
// RemoveWorktree.
func WithWorktreeHook(ctx context.Context, h WorktreeHook) context.Context {
	if h == nil {
		return ctx
	}
	return context.WithValue(ctx, worktreeHookKey{}, h)
}

// CreateHook is a WorktreeHook that says without running whether it makes
// worktrees.
type CreateHook interface{ CreatesWorktrees() bool }

// HookMakesWorktrees reports whether ctx has a hook that makes the
// worktrees: a folder outside Git then gets one too.
func HookMakesWorktrees(ctx context.Context) bool {
	h, ok := worktreeHookFrom(ctx).(CreateHook)
	return ok && h.CreatesWorktrees()
}

type leavingKey struct{}

// Leaving marks ctx for RemoveWorktree of the worktree its session works
// in (ExitWorktree): the hook's input then names it as cwd (Claude Code
// 2.1.354, live, zwt).
func Leaving(ctx context.Context) context.Context {
	return context.WithValue(ctx, leavingKey{}, true)
}

// IsLeaving reports a context of Leaving.
func IsLeaving(ctx context.Context) bool { return ctx.Value(leavingKey{}) != nil }

func worktreeHookFrom(ctx context.Context) WorktreeHook {
	h, _ := ctx.Value(worktreeHookKey{}).(WorktreeHook)
	return h
}
