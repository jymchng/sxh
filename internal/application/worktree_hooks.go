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

// TaskHookInfo is the task a TaskCreated or TaskCompleted hook is about
// (Claude Code's task_id, task_subject, task_description, and the
// teammate fields of agent teams).
type TaskHookInfo struct {
	ID, Subject, Description string
	TeammateName, TeamName   string
}

// TaskHookRunner runs the TaskCreated or TaskCompleted hooks of a
// session. blocked: a hook refused (exit 2 or "block"); feedback is
// Claude Code's "<Event> hook feedback:\n<stderr>" for the model.
type TaskHookRunner func(ctx context.Context, sessionID, turnID, event string, task TaskHookInfo) (blocked bool, feedback string)

// RegisterTaskHookRunner sets the runner (the extensions module's
// hooks).
func (s *Services) RegisterTaskHookRunner(r TaskHookRunner) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.taskHooks = r
}

// RunTaskHooks runs TaskCreated ("TaskCreated") or TaskCompleted
// ("TaskCompleted") hooks for a task tool: on a block the tool deletes
// the new task (TaskCreated) or keeps its status (TaskCompleted) and
// fails with feedback.
func (s *Services) RunTaskHooks(ctx context.Context, sessionID, turnID, event string, task TaskHookInfo) (blocked bool, feedback string) {
	s.ext.mu.RLock()
	r := s.ext.taskHooks
	s.ext.mu.RUnlock()
	if r == nil {
		return false, ""
	}
	return r(ctx, sessionID, turnID, event, task)
}
