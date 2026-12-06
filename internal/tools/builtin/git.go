package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// gitStatus reports repository status.
type gitStatus struct{ git *workspace.Git }

func (t *gitStatus) Definition() tools.Definition {
	return tools.Definition{
		Name:        "git_status",
		Description: "Show git working-tree status (porcelain), a shortcut for `git status --porcelain`. For anything else (log, show, branches, staging part of the changes, push), run git with execute_shell.",
		InputSchema: schema(`{}`),
		Effects:     []tools.Effect{tools.EffectRead},
	}
}

func (t *gitStatus) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	if !t.git.IsRepo(ctx) {
		return tools.Result{Output: "not a git repository", IsError: true}, nil
	}
	out, err := t.git.Status(ctx)
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	if out == "" {
		out = "clean"
	}
	return tools.Result{Output: out}, nil
}

// gitDiff shows a bounded diff summary.
type gitDiff struct{ git *workspace.Git }

func (t *gitDiff) Definition() tools.Definition {
	return tools.Definition{
		Name:        "git_diff",
		Description: "Show a diff stat of unstaged changes, a shortcut for `git diff --stat`. For anything else (log, show, branches, staging part of the changes, push), run git with execute_shell.",
		InputSchema: schema(`{}`),
		Effects:     []tools.Effect{tools.EffectRead},
	}
}

func (t *gitDiff) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	if !t.git.IsRepo(ctx) {
		return tools.Result{Output: "not a git repository", IsError: true}, nil
	}
	out, err := t.git.Diff(ctx)
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	if out == "" {
		out = "no unstaged changes"
	}
	return tools.Result{Output: out}, nil
}

// gitCommit stages everything and commits.
type gitCommit struct{ git *workspace.Git }

func (t *gitCommit) Definition() tools.Definition {
	return tools.Definition{
		Name:        "git_commit",
		Description: "Stage all changes and create a git commit. Commit only when the user asks. For anything else (log, show, branches, staging part of the changes, push), run git with execute_shell.",
		InputSchema: schema(`{"message":{"type":"string"}}`),
		Effects:     []tools.Effect{tools.EffectWrite},
		ResourceKey: "message",
	}
}

func (t *gitCommit) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Message string `json:"message"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	if strings.TrimSpace(a.Message) == "" {
		return tools.Result{}, fmt.Errorf("message is required")
	}
	if err := t.git.Add(ctx); err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	out, err := t.git.Commit(ctx, a.Message)
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	return tools.Result{Output: out}, nil
}

// worktreesDir is the managed area for linked worktrees, inside the
// workspace root so path containment keeps holding.
const worktreesDir = ".sxh-worktrees"

// createWorktree creates a linked worktree with a new branch.
type createWorktree struct {
	git *workspace.Git
	ws  *workspace.Workspace
}

func (t *createWorktree) Definition() tools.Definition {
	return tools.Definition{
		Name:        "create_worktree",
		Description: "Create a git worktree under .sxh-worktrees/<name> with a new branch. The session does not move into it: give its path to the tools that should work there, or use enter_worktree to move the session into a worktree. For anything else (log, show, branches, staging part of the changes, push), run git with execute_shell.",
		InputSchema: schema(`{"name":{"type":"string"},"branch":{"type":"string"}}`),
		Effects:     []tools.Effect{tools.EffectWrite},
		ResourceKey: "name",
	}
}

func (t *createWorktree) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Name   string `json:"name"`
		Branch string `json:"branch"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	if !safeName(a.Name) {
		return tools.Result{Output: "name must be alphanumeric with - _ . and not contain path separators", IsError: true}, nil
	}
	if !t.git.IsRepo(ctx) {
		return tools.Result{Output: "not a git repository", IsError: true}, nil
	}
	path, err := t.ws.Resolve(filepath.Join(worktreesDir, a.Name))
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	branch := a.Branch
	if branch == "" {
		branch = "sxh/" + a.Name
	}
	if err := t.git.WorktreeAdd(ctx, path, branch); err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	return tools.Result{Output: "created worktree at " + path, Data: map[string]any{"path": path, "branch": branch}}, nil
}

// removeWorktree removes a managed linked worktree.
type removeWorktree struct {
	git *workspace.Git
	ws  *workspace.Workspace
}

func (t *removeWorktree) Definition() tools.Definition {
	return tools.Definition{
		Name:        "remove_worktree",
		Description: "Remove a git worktree previously created under .sxh-worktrees/<name> with create_worktree. For anything else (log, show, branches, staging part of the changes, push), run git with execute_shell.",
		InputSchema: schema(`{"name":{"type":"string"}}`),
		Effects:     []tools.Effect{tools.EffectWrite},
		ResourceKey: "name",
	}
}

func (t *removeWorktree) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Name string `json:"name"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	if !safeName(a.Name) {
		return tools.Result{Output: "invalid worktree name", IsError: true}, nil
	}
	path, err := t.ws.Resolve(filepath.Join(worktreesDir, a.Name))
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	if err := t.git.WorktreeRemove(ctx, path); err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	return tools.Result{Output: "removed worktree at " + path}, nil
}

// safeName validates user-supplied directory names.
func safeName(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	if strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		alnum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !alnum && r != '-' && r != '_' && r != '.' {
			return false
		}
	}
	return true
}
