package server

import (
	"context"
	"encoding/json"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Workspace area routes: file listing, git, roots, worktree sessions, the
// user "!" shell and the todo list. Protocol: docs/protocol/workspace.md.

func init() {
	RegisterRoutes("workspace", workspaceRoutes)
	RegisterFeatures("workspace_files", "workspace_git", "workspace_roots", "worktree_sessions", "user_shell", "todos")
}

// sessionIDParam decodes and requires params.session_id.
func sessionIDParam(params json.RawMessage, v any) *jsonrpc.Error {
	if rerr := DecodeParams(params, v); rerr != nil {
		return rerr
	}
	var p struct {
		SessionID string `json:"session_id"`
	}
	_ = json.Unmarshal(params, &p)
	if p.SessionID == "" {
		return jsonrpc.InvalidParams("session_id is required")
	}
	return nil
}

func workspaceRoutes(s *Server) []RouteSpec {
	app := s.App()
	ctl := attachment.Controller

	rootsDTO := func(r application.RootsResult) *dto.WorkspaceRoots {
		roots := r.Roots
		if roots == nil {
			roots = []string{}
		}
		return &dto.WorkspaceRoots{Primary: r.Primary, Roots: roots, Added: r.Added, Removed: r.Removed}
	}
	dirHandler := func(add bool) func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		return func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Path      string `json:"path"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			if p.Path == "" {
				return nil, jsonrpc.InvalidParams("path is required")
			}
			var r application.RootsResult
			var err error
			if add {
				r, err = app.SessionAddDir(ctx, p.SessionID, p.Path, ClientIDFrom(ctx))
			} else {
				r, err = app.SessionRemoveDir(ctx, p.SessionID, p.Path, ClientIDFrom(ctx))
			}
			if err != nil {
				return nil, MapError(err)
			}
			return rootsDTO(r), nil
		}
	}

	return []RouteSpec{
		{Method: methods.WorkspaceFiles, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID   string `json:"session_id"`
				Query       string `json:"query"`
				Limit       int    `json:"limit"`
				IncludeDirs bool   `json:"include_dirs"`
				Cursor      string `json:"cursor"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			if p.Limit < 0 {
				return nil, jsonrpc.InvalidParams("limit must not be negative")
			}
			res, roots, err := app.WorkspaceFiles(ctx, p.SessionID, workspace.ListOptions{
				Query: p.Query, Limit: p.Limit, IncludeDirs: p.IncludeDirs, Cursor: p.Cursor,
			})
			if err != nil {
				return nil, MapError(err)
			}
			return dto.FromFileList(res, roots), nil
		}},
		{Method: methods.WorkspaceGitStatus, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			res, err := app.WorkspaceGitStatus(ctx, p.SessionID)
			if err != nil {
				return nil, MapError(err)
			}
			return dto.FromGitStatus(res), nil
		}},
		{Method: methods.WorkspaceGitDiff, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Staged    bool   `json:"staged"`
				Path      string `json:"path"`
				StatOnly  bool   `json:"stat_only"`
				MaxBytes  int64  `json:"max_bytes"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			res, err := app.WorkspaceGitDiff(ctx, p.SessionID, workspace.DiffOptions{
				Staged: p.Staged, Path: p.Path, StatOnly: p.StatOnly, MaxBytes: p.MaxBytes,
			})
			if err != nil {
				return nil, MapError(err)
			}
			return dto.FromGitDiff(res), nil
		}},
		{Method: methods.WorkspaceRoots, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			r, err := app.WorkspaceRoots(ctx, p.SessionID)
			if err != nil {
				return nil, MapError(err)
			}
			return rootsDTO(r), nil
		}},
		{Method: methods.SessionAddDir, Role: ctl, Session: SessionParam, Handler: dirHandler(true)},
		{Method: methods.SessionRemoveDir, Role: ctl, Session: SessionParam, Handler: dirHandler(false)},
		{Method: methods.SessionCreateWorktree, Transport: ctl, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Name           string `json:"name"`
				WorkspacePath  string `json:"workspace_path"`
				IdempotencyKey string `json:"idempotency_key"`
				Worktree       struct {
					Name   string `json:"name"`
					Branch string `json:"branch"`
					Path   string `json:"path"`
				} `json:"worktree"`
			}
			if rerr := DecodeParams(params, &p); rerr != nil {
				return nil, rerr
			}
			sess, wt, _, err := app.SessionCreateWorktree(ctx, application.WorktreeOptions{
				Name: p.Name, WorkspacePath: p.WorkspacePath, IdempotencyKey: p.IdempotencyKey,
				WorktreeName: p.Worktree.Name, Branch: p.Worktree.Branch, Path: p.Worktree.Path,
			})
			if err != nil {
				return nil, MapError(err)
			}
			return &dto.WorktreeSession{Session: dto.FromSession(sess), Worktree: dto.FromWorktree(wt)}, nil
		}},
		{Method: methods.SessionShell, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID      string `json:"session_id"`
				Command        string `json:"command"`
				TimeoutMS      int64  `json:"timeout_ms"`
				IdempotencyKey string `json:"idempotency_key"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			if p.TimeoutMS < 0 || p.TimeoutMS > application.MaxShellTimeout.Milliseconds() {
				return nil, jsonrpc.InvalidParams("timeout_ms must be between 0 and 600000")
			}
			res, err := app.SessionShell(ctx, application.ShellOptions{
				SessionID: p.SessionID, Command: p.Command, Timeout: time.Duration(p.TimeoutMS) * time.Millisecond,
				IdempotencyKey: p.IdempotencyKey, By: ClientIDFrom(ctx),
			})
			if err != nil {
				return nil, MapError(err)
			}
			return &dto.ShellResult{
				ShellID: res.ShellID, ItemID: res.ItemID, ExitCode: res.ExitCode, Stdout: res.Stdout, Stderr: res.Stderr,
				Truncated: res.Truncated, TimedOut: res.TimedOut, DurationMS: res.DurationMS, Deferred: res.Deferred,
			}, nil
		}},
		{Method: methods.SessionTodos, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			snap, err := app.SessionTodos(ctx, p.SessionID)
			if err != nil {
				return nil, MapError(err)
			}
			out := &dto.SessionTodos{Todos: dto.FromTodos(snap.Todos), ItemID: snap.ItemID, TurnID: snap.TurnID}
			if !snap.UpdatedAt.IsZero() {
				at := snap.UpdatedAt
				out.UpdatedAt = &at
			}
			return out, nil
		}},
	}
}
