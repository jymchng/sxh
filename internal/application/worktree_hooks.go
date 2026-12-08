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
	if p == nil {
		return ctx
	}
	return workspace.WithWorktreeHook(ctx, p(ctx, sessionID, workspacePath))
}
