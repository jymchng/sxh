package application

import (
	"context"

	"github.com/sxh-io/sxh/internal/workspace"
)

// WorktreeHookProvider gives the worktree hooks (Claude Code's
// WorktreeCreate and WorktreeRemove) of a session, or of a workspace
// before its session exists (sessionID ""); nil when none apply.
type WorktreeHookProvider func(ctx context.Context, sessionID, workspacePath string) workspace.WorktreeHook

// RegisterWorktreeHookProvider sets the provider (the extensions
// module's hooks).
func (s *Services) RegisterWorktreeHookProvider(p WorktreeHookProvider) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.worktreeHooks = p
}

// worktreeCtx returns ctx carrying the worktree hooks of a session (or
// workspace) for workspace.CreateSessionWorktree and RemoveWorktree.
func (s *Services) worktreeCtx(ctx context.Context, sessionID, workspacePath string) context.Context {
	s.ext.mu.RLock()
	p := s.ext.worktreeHooks
	s.ext.mu.RUnlock()
	var h workspace.WorktreeHook
	if p != nil {
		h = p(ctx, sessionID, workspacePath)
	}
	if f := ModsWorktreeHook; f != nil { // mods: vcs.isolate, vcs.release
		h = f(ctx, sessionID, workspacePath, h)
	}
	if h == nil {
		return ctx
	}
	return workspace.WithWorktreeHook(ctx, h)
}

// ModsWorktreeHook wraps a session's worktree hooks in the mods'
// vcs.isolate and vcs.release (set by internal/mods/engine); inner is
// the settings hooks' (nil when none).
var ModsWorktreeHook func(ctx context.Context, sessionID, workspacePath string, inner workspace.WorktreeHook) workspace.WorktreeHook
