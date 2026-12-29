package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
	RegisterFeatures("workspace_files", "workspace_files_ignored", "workspace_files_mention", "workspace_git", "workspace_git_base", FeatureWorkspaceGitRepos, "workspace_roots", "worktree_sessions", "worktree_reuse", "worktree_tools", "add_dir_check", "add_dir_extensions", "announced_rows", "user_shell", "todos", "tasks")
	// shell_respond: session.shell {respond} starts the model turn that
	// answers the command, session.shell_cancel stops a running command,
	// stdout and stderr are one stream (Claude Code 2.1.336).
	RegisterFeatures(FeatureShellRespond)
	// shell_background: session.shell_background (Ctrl+B) moves a running
	// command to the background, one still running at its timeout moves
	// there by itself, and the output of a successful command above
	// 30000 characters is saved to a file (Claude Code 2.1.336).
	RegisterFeatures(FeatureShellBackground)
	// local_commands: session.record_local_command keeps a slash command
	// that ran in the client, and its output, in the conversation as a
	// local_command item (Claude Code 2.1.336).
	RegisterFeatures(FeatureLocalCommands)
	// local_command_display: session.record_local_command {display:
	// "system"} records what Claude Code keeps as system local_command
	// messages (sent to the model without the caveat).
	RegisterFeatures(FeatureLocalCommandDisplay)
	// local_command_display_only: session.record_local_command {display:
	// "displayOnly", meta} records output shown only; the model reads meta
	// (Claude Code's /context).
	RegisterFeatures(FeatureLocalCommandDisplayOnly)
	// local_command_meta: session.record_local_command {meta} sends the
	// outcome's meta messages (Claude Code's metaMessages) to the model.
	// session_generate_name: session.generate_name names a session from
	// its conversation (Claude Code's /rename without a name).
	// session_name_unique: session.update {name, unique: true} gives a
	// name another live session holds a suffix (Claude Code's /rename).
	RegisterFeatures(FeatureLocalCommandMeta, FeatureSessionGenerateName, FeatureSessionNameUnique)
	// shell_async: session.shell {async: true} returns once the command
	// has started and runs it as the session's shell job (Claude Code's
	// `!` job of the agents view). overview_shell: session.overview
	// reports a session's latest user shell command (shell, with status
	// and activity following it). overview_stopped: status "stopped" for
	// a session whose latest run the user stopped. hub_holder: sessions
	// with metadata hub_holder are flagged in session.overview.
	// overview_result: the activity of a session whose latest turn
	// completed is that turn's final assistant text.
	RegisterFeatures(FeatureShellAsync, FeatureOverviewShell, FeatureOverviewStopped, FeatureHubHolder, FeatureOverviewResult, FeatureOverviewCleared)
	// overview_removed: session.update {merge_metadata: {hub_removed_at:
	// "1"}} records (with the daemon's clock) that the user removed the
	// session they were attached to from an agents view; session.overview
	// flags it removed until it runs a newer turn.
	RegisterFeatures(FeatureOverviewRemoved)
	// shell_terminal: a shell job (session.shell {async}) runs on a
	// pseudo terminal; session.shell_output reads its raw output and
	// session.shell_input writes to it (Claude Code's output view of a
	// `!` job, Enter in the agents view). A job that SIGINT or SIGQUIT
	// ended is stopped.
	RegisterFeatures(FeatureShellTerminal)
	// overview_intent: session.overview entries carry intent (the
	// session's first prompt) and a running turn that reports no activity
	// reads its prompt. session_auto_name: the daemon names the listed
	// sessions with the model (name_source "auto"; agents.auto_name).
	RegisterFeatures(FeatureOverviewIntent, FeatureSessionAutoName, FeatureAgentProgressSummary)
	// overview_shell_waiting: a running shell job that stopped at an
	// unfinished line for 2 s (a prompt) has shell.waiting and the
	// session's status is needs_input (Claude Code: a blocked job, under
	// Needs input).
	RegisterFeatures(FeatureOverviewShellWaiting)
	// overview_working: Claude Code's grouping of a session (status
	// working, job_state, busy, background_shells, the needs texts) and
	// turn.cancel {stop} (docs/protocol/agents.md §3.2b).
	RegisterFeatures(FeatureOverviewBackgroundJob)
	RegisterFeatures(FeatureOverviewWorking, FeatureOverviewStopWork, FeatureOverviewRespawn, FeatureHubCommands)
}

// Features of the agent hub's shell jobs (docs/protocol/workspace.md "Shell jobs", agents.md §3.5).
const (
	FeatureShellAsync      = "shell_async"
	FeatureOverviewShell   = "overview_shell"
	FeatureOverviewStopped = "overview_stopped"
	FeatureHubHolder       = "hub_holder"
	// FeatureOverviewCleared: session.overview entries carry cleared and
	// cleared_from (a /clear's old and new session), and session.create
	// {cleared_from} keeps the old session's configuration, background
	// processes and monitors (process.moved / monitor.moved).
	FeatureOverviewCleared = "overview_cleared"
	FeatureOverviewRemoved = "overview_removed"
	FeatureOverviewResult  = "overview_result"
	FeatureShellTerminal   = "shell_terminal"
	FeatureOverviewIntent  = "overview_intent"
	FeatureSessionAutoName = "session_auto_name"
	// FeatureAgentProgressSummary: subagent.summary and
	// OverviewEntry.summary (Claude Code's background agent labels).
	FeatureAgentProgressSummary = "agent_progress_summary"
	// FeatureOverviewShellWaiting: OverviewEntry.shell.waiting.
	FeatureOverviewShellWaiting = "overview_shell_waiting"
	// FeatureOverviewWorking: OverviewEntry status working, job_state,
	// busy and background_shells, and turn.cancel {stop}.
	FeatureOverviewWorking = "overview_working"
	// FeatureOverviewBackgroundJob: OverviewEntry.background_job.
	FeatureOverviewBackgroundJob = "overview_background_job"
	// FeatureOverviewStopWork: turn.cancel {stop} also stops the
	// session's background agents, shells, monitors and wake-ups.
	FeatureOverviewStopWork = "overview_stop_work"
	// FeatureOverviewRespawn: a turn lost in a crash waits
	// daemon.workers.respawnDelay (status working, activity `exit -1;
	// respawning`), then goes on after Claude Code's resume prompt; a
	// turn lost when the daemon stopped reads stopped, one a crash loop
	// gave up failed with its detail.
	FeatureOverviewRespawn = "overview_respawn"
	// FeatureHubCommands: session metadata hub_commands (the slash
	// commands replied to a session from an agents view, a JSON array)
	// makes the session need input (OverviewEntry.pending_command)
	// until a client that opens it runs them.
	FeatureHubCommands = "hub_commands"
)

// FeatureLocalCommands advertises session.record_local_command.
const FeatureLocalCommands = "local_commands"

// FeatureLocalCommandDisplay advertises session.record_local_command
// {display}.
const FeatureLocalCommandDisplay = "local_command_display"

// FeatureLocalCommandDisplayOnly advertises session.record_local_command
// {display: "displayOnly", meta}.
const FeatureLocalCommandDisplayOnly = "local_command_display_only"

// FeatureLocalCommandMeta advertises session.record_local_command {meta}.
const FeatureLocalCommandMeta = "local_command_meta"

// FeatureSessionGenerateName advertises session.generate_name.
const FeatureSessionGenerateName = "session_generate_name"

// FeatureSessionNameUnique advertises session.update {unique}.
const FeatureSessionNameUnique = "session_name_unique"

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
		return &dto.WorkspaceRoots{Primary: r.Primary, Roots: roots, Added: r.Added, Removed: r.Removed,
			Inside: r.Inside, Loads: r.Loads, Included: r.Included}
	}
	dirHandler := func(add bool) func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		return func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Path      string `json:"path"`
				Check     bool   `json:"check"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			if p.Path == "" {
				return nil, jsonrpc.InvalidParams("path is required")
			}
			var r application.RootsResult
			var err error
			if add && p.Check {
				r, err = app.SessionAddDirCheck(ctx, p.SessionID, p.Path)
			} else if add {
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
				// RespectGitignore false lists ignored files too.
				RespectGitignore *bool `json:"respect_gitignore"`
				// Mode "mention" or "path": Claude Code's "@" listings.
				Mode string `json:"mode"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			if p.Limit < 0 {
				return nil, jsonrpc.InvalidParams("limit must not be negative")
			}
			switch p.Mode {
			case "", workspace.ModeMention, workspace.ModePath:
			default:
				return nil, jsonrpc.InvalidParams(`mode must be "mention" or "path"`)
			}
			res, roots, err := app.WorkspaceFiles(ctx, p.SessionID, workspace.ListOptions{
				Query: p.Query, Limit: p.Limit, IncludeDirs: p.IncludeDirs, Cursor: p.Cursor,
				IncludeIgnored: p.RespectGitignore != nil && !*p.RespectGitignore, Mode: p.Mode,
			})
			if err != nil {
				return nil, MapError(err)
			}
			return dto.FromFileList(res, roots), nil
		}},
		{Method: methods.WorkspaceGitStatus, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				gitRepoParams
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			dir, repos, rerr := sessionGitRepo(ctx, app, p.SessionID, p.gitRepoParams)
			if rerr != nil {
				return nil, rerr
			}
			var res workspace.StatusResult
			var err error
			if dir == "" {
				res, err = app.WorkspaceGitStatus(ctx, p.SessionID)
			} else {
				core := func(ctx context.Context) (workspace.StatusResult, error) {
					return workspace.NewGit(dir).StatusEntries(ctx)
				}
				if f := application.ModsGitStatus; f != nil { // mods: vcs.status
					res, err = f(ctx, p.SessionID, dir, core)
				} else {
					res, err = core(ctx)
				}
			}
			if err != nil {
				return nil, MapError(err)
			}
			return struct {
				*dto.GitStatus
				gitRepoResult
			}{dto.FromGitStatus(res), repos}, nil
		}},
		{Method: methods.WorkspaceGitDiff, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Staged    bool   `json:"staged"`
				Path      string `json:"path"`
				StatOnly  bool   `json:"stat_only"`
				MaxBytes  int64  `json:"max_bytes"`
				Base      string `json:"base"`
				gitRepoParams
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			dir, repos, rerr := sessionGitRepo(ctx, app, p.SessionID, p.gitRepoParams)
			if rerr != nil {
				return nil, rerr
			}
			opts := workspace.DiffOptions{
				Staged: p.Staged, Path: p.Path, StatOnly: p.StatOnly, MaxBytes: p.MaxBytes,
				Branch: p.Base == "branch",
			}
			var res workspace.DiffResult
			var err error
			switch {
			case dir == "":
				res, err = app.WorkspaceGitDiff(ctx, p.SessionID, opts)
			case opts.MaxBytes < 0:
				return nil, jsonrpc.InvalidParams("max_bytes must not be negative")
			default:
				core := func(ctx context.Context) (workspace.DiffResult, error) {
					return workspace.NewGit(dir).DiffFull(ctx, opts)
				}
				if f := application.ModsGitDiff; f != nil { // mods: vcs.detect, vcs.diff
					res, err = f(ctx, p.SessionID, dir, opts, core)
				} else {
					res, err = core(ctx)
				}
				if err != nil && strings.Contains(err.Error(), "escapes workspace root") {
					return nil, jsonrpc.InvalidParams(fmt.Sprintf("path %q is outside the repository", p.Path))
				}
			}
			if err != nil {
				return nil, MapError(err)
			}
			return struct {
				*dto.GitDiff
				gitRepoResult
			}{dto.FromGitDiff(res), repos}, nil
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
				Untrusted string `json:"untrusted"` // as session.create
			}
			if rerr := DecodeParams(params, &p); rerr != nil {
				return nil, rerr
			}
			allow, rerr := allowUntrusted(ctx, p.Untrusted)
			if rerr != nil {
				return nil, rerr
			}
			sess, wt, _, err := app.SessionCreateWorktree(ctx, application.WorktreeOptions{
				Name: p.Name, WorkspacePath: p.WorkspacePath, IdempotencyKey: p.IdempotencyKey,
				WorktreeName: p.Worktree.Name, Branch: p.Worktree.Branch, Path: p.Worktree.Path,
				AllowUntrusted: allow,
			})
			if err != nil {
				return nil, MapError(err)
			}
			return &dto.WorktreeSession{Session: dto.FromSession(sess), Worktree: dto.FromWorktree(wt)}, nil
		}},
		// Concurrent: a command runs for up to 10 minutes and must not
		// hold the connection (session.shell_cancel, Esc, arrives on it).
		{Method: methods.SessionShell, Role: ctl, Session: SessionParam, Concurrent: true, Timeout: application.MaxShellTimeout + time.Minute, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID      string `json:"session_id"`
				Command        string `json:"command"`
				TimeoutMS      int64  `json:"timeout_ms"`
				IdempotencyKey string `json:"idempotency_key"`
				Respond        bool   `json:"respond"`
				// Async (feature shell_async): answer once the command
				// has started; it runs on as the session's shell job.
				Async bool `json:"async"`
				// Job (with async, feature shell_terminal): the session
				// was created for this command (metadata shell_job).
				Job bool `json:"job"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			if p.TimeoutMS < 0 || p.TimeoutMS > application.MaxShellTimeout.Milliseconds() {
				return nil, jsonrpc.InvalidParams("timeout_ms must be between 0 and 600000")
			}
			res, err := app.SessionShell(ctx, application.ShellOptions{
				SessionID: p.SessionID, Command: p.Command, Timeout: time.Duration(p.TimeoutMS) * time.Millisecond,
				IdempotencyKey: p.IdempotencyKey, By: ClientIDFrom(ctx), Respond: p.Respond, Async: p.Async, Job: p.Job,
			})
			if err != nil {
				return nil, MapError(err)
			}
			if res.Async {
				return &dto.ShellResult{ShellID: res.ShellID, Async: true}, nil
			}
			return &dto.ShellResult{
				ShellID: res.ShellID, ItemID: res.ItemID, ExitCode: res.ExitCode, Stdout: res.Stdout, Stderr: res.Stderr,
				Truncated: res.Truncated, TimedOut: res.TimedOut, DurationMS: res.DurationMS, Deferred: res.Deferred,
				Interrupted: res.Interrupted, ReplyTurnID: res.ReplyTurnID,
				Background: res.Background, ProcessID: res.ProcessID, OutputFile: res.OutputFile, OutputSize: res.OutputSize,
			}, nil
		}},
		{Method: methods.SessionShellCancel, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID      string `json:"session_id"`
				ShellID        string `json:"shell_id"`
				IdempotencyKey string `json:"idempotency_key"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			ok, err := app.SessionShellCancel(ctx, p.SessionID, p.ShellID, p.IdempotencyKey)
			if err != nil {
				return nil, MapError(err)
			}
			return map[string]any{"cancelled": ok}, nil
		}},
		{Method: methods.SessionShellBackground, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID      string `json:"session_id"`
				ShellID        string `json:"shell_id"`
				IdempotencyKey string `json:"idempotency_key"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			rec, err := app.SessionShellBackground(ctx, p.SessionID, p.ShellID, p.IdempotencyKey)
			if err != nil {
				return nil, e1Err(err) // procs.ErrLimit: conflict
			}
			if rec == nil {
				return map[string]any{"moved": false}, nil
			}
			return map[string]any{"moved": true, "process": dto.FromProcess(rec, time.Now())}, nil
		}},
		// Concurrent: the call may wait for output (wait_ms).
		{Method: methods.SessionShellOutput, Session: SessionParam, Concurrent: true, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				ShellID   string `json:"shell_id"`
				Offset    int64  `json:"offset"`
				WaitMS    int64  `json:"wait_ms"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			if p.WaitMS < 0 {
				return nil, jsonrpc.InvalidParams("wait_ms must not be negative")
			}
			out, err := app.SessionShellOutput(ctx, application.ShellOutputOptions{
				SessionID: p.SessionID, ShellID: p.ShellID, Offset: p.Offset, Wait: time.Duration(p.WaitMS) * time.Millisecond,
			})
			if err != nil {
				return nil, MapError(err)
			}
			return &dto.ShellOutput{ShellID: out.ShellID, State: out.State, ExitCode: out.ExitCode, Signal: out.Signal,
				Data: out.Data, Offset: out.Offset, NextOffset: out.Next}, nil
		}},
		{Method: methods.SessionShellInput, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				ShellID   string `json:"shell_id"`
				Input     string `json:"input"`
				Cols      int    `json:"cols"`
				Rows      int    `json:"rows"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			if err := app.SessionShellInput(ctx, application.ShellInputOptions{
				SessionID: p.SessionID, ShellID: p.ShellID, Input: p.Input, Cols: p.Cols, Rows: p.Rows,
			}); err != nil {
				return nil, MapError(err)
			}
			return map[string]any{"ok": true}, nil
		}},
		{Method: methods.SessionRecordLocalCommand, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID      string   `json:"session_id"`
				Command        string   `json:"command"`
				Args           string   `json:"args"`
				Stdout         *string  `json:"stdout"`
				Stderr         *string  `json:"stderr"`
				Display        string   `json:"display"`
				Meta           metaList `json:"meta"`
				IdempotencyKey string   `json:"idempotency_key"`
				Notice         string   `json:"notice"`
				Plain          bool     `json:"plain"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			res, err := app.SessionRecordLocalCommand(ctx, application.LocalCommandOptions{
				Plain:     p.Plain,
				SessionID: p.SessionID, Command: p.Command, Args: p.Args, Stdout: p.Stdout, Stderr: p.Stderr,
				Display: p.Display, Meta: []string(p.Meta), IdempotencyKey: p.IdempotencyKey, Notice: p.Notice,
			})
			if err != nil {
				return nil, MapError(err)
			}
			return res, nil
		}},
		{Method: methods.SessionGenerateName, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			name, err := app.SessionGenerateName(ctx, p.SessionID)
			if err != nil {
				return nil, MapError(err)
			}
			return map[string]any{"name": name}, nil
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
		{Method: methods.SessionTasks, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			id, list, err := app.TaskListOf(ctx, p.SessionID)
			if err != nil {
				return nil, MapError(err)
			}
			return map[string]any{"task_list_id": id, "tasks": application.TasksPayload(list)}, nil
		}},
	}
}

// FeatureShellRespond advertises session.shell {respond},
// session.shell_cancel and the merged output stream of user commands
// (docs/protocol/workspace.md "User shell").
const FeatureShellRespond = "shell_respond"

// FeatureShellBackground advertises session.shell_background, the
// background and output_file results of session.shell and Claude Code's
// output persistence for user commands (docs/protocol/workspace.md
// "User shell").
const FeatureShellBackground = "shell_background"

// metaList is session.record_local_command's meta: an array of strings,
// or one string (the first local_command_display_only clients).
type metaList []string

func (l *metaList) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		if s != "" {
			*l = metaList{s}
		}
		return nil
	}
	var a []string
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*l = a
	return nil
}

// FeatureWorkspaceGitRepos: workspace.git_status and workspace.git_diff
// accept `repo` (one of the session's repositories) and `repos: true`
// (the result then lists them), for Claude Code 2.1.352's /diff tabs:
// the start folder's repository, each added directory's, and, when the
// start folder is not in a repository, each repository directly inside
// it.
const FeatureWorkspaceGitRepos = "workspace_git_repos"

// gitRepoParams are the repository fields of the git methods' params.
type gitRepoParams struct {
	// Repo names one of the session's repositories by its path (or its
	// top folder); empty: the start folder.
	Repo string `json:"repo"`
	// Repos asks for the list of the session's repositories.
	Repos bool `json:"repos"`
}

// gitRepoResult are the repository fields of the git methods' results.
type gitRepoResult struct {
	Repo  string           `json:"repo,omitempty"`
	Repos []workspace.Repo `json:"repos,omitempty"`
}

// sessionGitRepo resolves the params: dir is where git runs ("" for the
// start folder, read through the application as before).
func sessionGitRepo(ctx context.Context, app *application.Services, sessionID string, p gitRepoParams) (dir string, out gitRepoResult, rerr *jsonrpc.Error) {
	if p.Repo == "" && !p.Repos {
		return "", out, nil
	}
	roots, err := app.WorkspaceRoots(ctx, sessionID)
	if err != nil {
		return "", out, MapError(err)
	}
	repos := workspace.SessionRepos(ctx, roots.Primary, roots.Roots)
	if p.Repos {
		out.Repos = repos
		if out.Repos == nil {
			out.Repos = []workspace.Repo{}
		}
	}
	if p.Repo == "" {
		return "", out, nil
	}
	r, ok := workspace.RepoAt(repos, p.Repo)
	if !ok {
		return "", out, jsonrpc.InvalidParams("repo is not a git repository of this session")
	}
	out.Repo = r.Path
	return r.Path, out, nil
}
