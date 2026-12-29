package client

import (
	"context"
	"time"
)

// Typed helpers for the workspace area (docs/protocol/workspace.md) and
// memory (docs/protocol/memory.md). Check the feature strings in
// runtime.capabilities first: workspace_files, workspace_git,
// workspace_roots, worktree_sessions, user_shell, todos, instructions,
// output_styles, memory.

// ---- files ----

// FilesOptions are the optional workspace.files params.
type FilesOptions struct {
	Query       string `json:"query,omitempty"`
	Limit       int    `json:"limit,omitempty"` // default 200, at most 1000
	IncludeDirs bool   `json:"include_dirs,omitempty"`
	Cursor      string `json:"cursor,omitempty"` // NextCursor of the previous page
}

// FileEntry is one listed file or directory (Kind "file" or "dir").
type FileEntry struct {
	Path  string `json:"path"`
	Kind  string `json:"kind"`
	Size  *int64 `json:"size,omitempty"`
	Score int    `json:"score,omitempty"`
}

// FilesPage is one page of workspace.files.
type FilesPage struct {
	Files []FileEntry `json:"files"`
	// NextCursor is set when more matches follow.
	NextCursor string `json:"next_cursor,omitempty"`
	// Truncated means the listing itself was cut (walk cap or time
	// budget): matches may be missing regardless of paging.
	Truncated bool     `json:"truncated"`
	Total     int      `json:"total"`
	Roots     []string `json:"roots"`
}

// WorkspaceFiles lists (and fuzzy-ranks) files under the session's roots.
func (c *Client) WorkspaceFiles(ctx context.Context, sessionID string, opts FilesOptions) (*FilesPage, error) {
	params := struct {
		SessionID string `json:"session_id"`
		FilesOptions
	}{sessionID, opts}
	var out FilesPage
	if err := c.Do(ctx, "workspace.files", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- git ----

// GitStatusEntry is one changed path. Index and Worktree are porcelain
// letters ("." unchanged, "M", "A", "D", "R", "C", "T", "U", "?").
type GitStatusEntry struct {
	Path      string `json:"path"`
	OrigPath  string `json:"orig_path,omitempty"`
	Index     string `json:"index"`
	Worktree  string `json:"worktree"`
	Untracked bool   `json:"untracked,omitempty"`
	Unmerged  bool   `json:"unmerged,omitempty"`
}

// GitStatus is the result of workspace.git_status. Ahead and Behind are
// nil when the branch has no upstream.
type GitStatus struct {
	IsRepo    bool             `json:"is_repo"`
	Reason    string           `json:"reason,omitempty"`
	Branch    string           `json:"branch,omitempty"`
	Detached  bool             `json:"detached,omitempty"`
	Head      string           `json:"head,omitempty"`
	Upstream  string           `json:"upstream,omitempty"`
	Ahead     *int             `json:"ahead,omitempty"`
	Behind    *int             `json:"behind,omitempty"`
	Entries   []GitStatusEntry `json:"entries"`
	Truncated bool             `json:"truncated"`
}

// WorkspaceGitStatus returns the structured git status of the primary
// root. A non-git workspace is a normal result with IsRepo false.
func (c *Client) WorkspaceGitStatus(ctx context.Context, sessionID string) (*GitStatus, error) {
	var out GitStatus
	if err := c.Do(ctx, "workspace.git_status", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DiffOptions are the optional workspace.git_diff params.
type DiffOptions struct {
	Staged   bool   `json:"staged,omitempty"`
	Path     string `json:"path,omitempty"`
	StatOnly bool   `json:"stat_only,omitempty"`
	MaxBytes int64  `json:"max_bytes,omitempty"`
}

// GitDiffFile is the per-file summary of a diff.
type GitDiffFile struct {
	Path      string `json:"path"`
	OrigPath  string `json:"orig_path,omitempty"`
	Added     int    `json:"added"`
	Removed   int    `json:"removed"`
	Binary    bool   `json:"binary,omitempty"`
	Untracked bool   `json:"untracked,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// GitDiff is the result of workspace.git_diff.
type GitDiff struct {
	IsRepo    bool          `json:"is_repo"`
	Reason    string        `json:"reason,omitempty"`
	Base      string        `json:"base,omitempty"`
	Diff      string        `json:"diff"`
	Files     []GitDiffFile `json:"files"`
	Truncated bool          `json:"truncated"`
}

// WorkspaceGitDiff returns the uncommitted changes; without Staged,
// untracked files are included as additions.
func (c *Client) WorkspaceGitDiff(ctx context.Context, sessionID string, opts DiffOptions) (*GitDiff, error) {
	params := struct {
		SessionID string `json:"session_id"`
		DiffOptions
	}{sessionID, opts}
	var out GitDiff
	if err := c.Do(ctx, "workspace.git_diff", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- roots and worktrees ----

// WorkspaceRoots lists a session's roots; Roots are the additional ones.
// Added/Removed are set by SessionAddDir/SessionRemoveDir when the list
// changed.
type WorkspaceRoots struct {
	Primary string   `json:"primary"`
	Roots   []string `json:"roots"`
	Added   string   `json:"added,omitempty"`
	Removed string   `json:"removed,omitempty"`
	// Inside, Loads and Included answer session.add_dir of a folder
	// inside the working directory: the folder, what loads from it
	// ("skills", "agents") and whether it was already loaded.
	Inside   string   `json:"inside,omitempty"`
	Loads    []string `json:"loads,omitempty"`
	Included bool     `json:"included,omitempty"`
}

// WorkspaceRoots returns the session's roots.
func (c *Client) WorkspaceRoots(ctx context.Context, sessionID string) (*WorkspaceRoots, error) {
	var out WorkspaceRoots
	if err := c.Do(ctx, "workspace.roots", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SessionAddDir adds an additional workspace root ("/add-dir"; controller
// role). path must be an absolute directory.
func (c *Client) SessionAddDir(ctx context.Context, sessionID, path string) (*WorkspaceRoots, error) {
	var out WorkspaceRoots
	if err := c.Do(ctx, "session.add_dir", map[string]any{"session_id": sessionID, "path": path}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SessionRemoveDir removes an additional workspace root (controller role).
func (c *Client) SessionRemoveDir(ctx context.Context, sessionID, path string) (*WorkspaceRoots, error) {
	var out WorkspaceRoots
	if err := c.Do(ctx, "session.remove_dir", map[string]any{"session_id": sessionID, "path": path}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// WorktreeOptions are the optional session.create_worktree fields.
type WorktreeOptions struct {
	Name           string `json:"name,omitempty"`   // worktree label
	Branch         string `json:"branch,omitempty"` // default sxh/<name>
	Path           string `json:"path,omitempty"`   // absolute; default under the data dir
	IdempotencyKey string `json:"-"`
	// Untrusted "allow": see CreateOptions.Untrusted.
	Untrusted string `json:"-"`
}

// Worktree describes a session's git worktree.
type Worktree struct {
	Path          string `json:"path"`
	Name          string `json:"name"`
	Branch        string `json:"branch"`
	RepoRoot      string `json:"repo_root"`
	CreatedBranch bool   `json:"created_branch"`
}

// WorktreeSession is the result of session.create_worktree.
type WorktreeSession struct {
	Session
	Worktree Worktree `json:"worktree"`
}

// SessionCreateWorktree creates a linked git worktree of the repository
// containing workspacePath and a session in it (controller transport).
func (c *Client) SessionCreateWorktree(ctx context.Context, name, workspacePath string, opts WorktreeOptions) (*WorktreeSession, error) {
	params := map[string]any{"name": name, "workspace_path": workspacePath, "worktree": opts}
	if opts.IdempotencyKey != "" {
		params["idempotency_key"] = opts.IdempotencyKey
	}
	if opts.Untrusted != "" {
		params["untrusted"] = opts.Untrusted
	}
	var out WorktreeSession
	if err := c.Do(ctx, "session.create_worktree", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- user shell ----

// ShellOptions are the optional session.shell params.
type ShellOptions struct {
	Timeout        time.Duration // 0 = the daemon default; at most 10 minutes
	IdempotencyKey string
	// Respond starts the model turn that answers the command (feature
	// shell_respond).
	Respond bool
	// Async returns once the command has started (ShellResult.Async,
	// feature shell_async): it runs on as the session's shell job, with
	// no timeout unless Timeout is set; session.overview reports it and
	// SessionShellCancel stops it.
	Async bool
	// Job (with Async, feature shell_terminal) marks the session as a
	// shell job session (session.overview shell_job).
	Job bool
}

// ShellResult is the outcome of a user shell command. Deferred reports
// that a turn was active: the user_shell item is appended when it ends.
type ShellResult struct {
	ShellID    string `json:"shell_id"`
	ItemID     string `json:"item_id"`
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Truncated  bool   `json:"truncated"`
	TimedOut   bool   `json:"timed_out"`
	DurationMS int64  `json:"duration_ms"`
	Deferred   bool   `json:"deferred"`
	// Interrupted: stopped by session.shell_cancel; nothing was recorded.
	Interrupted bool `json:"interrupted"`
	// ReplyTurnID is the model turn answering the command (Respond).
	ReplyTurnID string `json:"reply_turn_id"`
	// Background ("user" | "timeout", feature shell_background): the
	// command was moved to the background and runs on as ProcessID.
	Background string `json:"background,omitempty"`
	ProcessID  string `json:"process_id,omitempty"`
	// OutputFile: the output was too large to send inline and is saved
	// there (OutputSize UTF-16 units); Stdout is its preview.
	OutputFile string `json:"output_file,omitempty"`
	OutputSize int64  `json:"output_size,omitempty"`
	// Async: the command was started with ShellOptions.Async and still
	// runs; only ShellID is set.
	Async bool `json:"async,omitempty"`
}

// SessionShell runs a user "!" command in the session's workspace
// (controller role, no approval) and returns when it has ended. Live
// output arrives as ephemeral process.output events with the shell_id.
func (c *Client) SessionShell(ctx context.Context, sessionID, command string, opts ShellOptions) (*ShellResult, error) {
	params := map[string]any{"session_id": sessionID, "command": command}
	if opts.Timeout > 0 {
		params["timeout_ms"] = opts.Timeout.Milliseconds()
	}
	if opts.IdempotencyKey != "" {
		params["idempotency_key"] = opts.IdempotencyKey
	}
	if opts.Respond {
		params["respond"] = true
	}
	if opts.Async {
		params["async"] = true
	}
	if opts.Job {
		params["job"] = true
	}
	var out ShellResult
	if err := c.Do(ctx, "session.shell", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SessionShellCancel stops a running user command, named by its shell id
// or by the idempotency key of its session.shell call (feature
// shell_respond). It reports whether a running command was found.
func (c *Client) SessionShellCancel(ctx context.Context, sessionID, shellID, idempotencyKey string) (bool, error) {
	params := map[string]any{"session_id": sessionID}
	if shellID != "" {
		params["shell_id"] = shellID
	}
	if idempotencyKey != "" {
		params["idempotency_key"] = idempotencyKey
	}
	var out struct {
		Cancelled bool `json:"cancelled"`
	}
	if err := c.Do(ctx, "session.shell_cancel", params, &out); err != nil {
		return false, err
	}
	return out.Cancelled, nil
}

// SessionShellBackground moves a running user command to the background
// (Ctrl+B; feature shell_background), named by its shell id or by the
// idempotency key of its session.shell call. It returns the managed
// process, or nil when no running command was found.
func (c *Client) SessionShellBackground(ctx context.Context, sessionID, shellID, idempotencyKey string) (*Process, error) {
	params := map[string]any{"session_id": sessionID}
	if shellID != "" {
		params["shell_id"] = shellID
	}
	if idempotencyKey != "" {
		params["idempotency_key"] = idempotencyKey
	}
	var out struct {
		Moved   bool     `json:"moved"`
		Process *Process `json:"process"`
	}
	if err := c.Do(ctx, "session.shell_background", params, &out); err != nil {
		return nil, err
	}
	if !out.Moved {
		return nil, nil
	}
	return out.Process, nil
}

// ---- todos ----

// TodoItem is one todo entry; Status is pending, in_progress or
// completed.
type TodoItem struct {
	ID         string `json:"id"`
	Content    string `json:"content"`
	ActiveForm string `json:"active_form"`
	Status     string `json:"status"`
}

// SessionTodos is a session's latest todo list (empty Todos and zero
// fields when it never wrote one).
type SessionTodos struct {
	Todos     []TodoItem `json:"todos"`
	ItemID    string     `json:"item_id,omitempty"`
	TurnID    string     `json:"turn_id,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

// SessionTodos returns the session's latest todo list.
func (c *Client) SessionTodos(ctx context.Context, sessionID string) (*SessionTodos, error) {
	var out SessionTodos
	if err := c.Do(ctx, "session.todos", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Task is one task of a session's task list (TaskCreate, TaskUpdate).
type Task struct {
	ID          string         `json:"id"`
	Subject     string         `json:"subject"`
	Description string         `json:"description"`
	ActiveForm  string         `json:"active_form,omitempty"`
	Owner       string         `json:"owner,omitempty"`
	Status      string         `json:"status"`
	Blocks      []string       `json:"blocks"`
	BlockedBy   []string       `json:"blocked_by"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

// SessionTasks is the task list a session works on.
type SessionTasks struct {
	TaskListID string `json:"task_list_id"`
	Tasks      []Task `json:"tasks"`
}

// SessionTasks returns the task list of a session (session.tasks).
func (c *Client) SessionTasks(ctx context.Context, sessionID string) (*SessionTasks, error) {
	var out SessionTasks
	if err := c.Do(ctx, "session.tasks", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- instructions and output styles ----

// InstructionFile is one instruction file. Loaded is false for an
// on-demand rule that has not been activated.
type InstructionFile struct {
	Path       string   `json:"path"`
	Scope      string   `json:"scope"`
	Bytes      int      `json:"bytes"`
	Loaded     bool     `json:"loaded"`
	ImportedBy string   `json:"imported_by,omitempty"`
	Globs      []string `json:"globs,omitempty"`
	OnDemand   bool     `json:"on_demand,omitempty"`
	Truncated  bool     `json:"truncated,omitempty"`
}

// InstructionDiagnostic reports a skipped or cut file.
type InstructionDiagnostic struct {
	Path       string `json:"path"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	ImportedBy string `json:"imported_by,omitempty"`
}

// Instructions is the result of instructions.list.
type Instructions struct {
	Files       []InstructionFile       `json:"files"`
	Diagnostics []InstructionDiagnostic `json:"diagnostics"`
	TotalBytes  int                     `json:"total_bytes"`
	// BudgetBytes caps TotalBytes; BudgetSource is "context_window",
	// "config" or "default".
	BudgetBytes  int    `json:"budget_bytes"`
	BudgetSource string `json:"budget_source,omitempty"`
}

// InstructionsList resolves the session's instruction files.
func (c *Client) InstructionsList(ctx context.Context, sessionID string) (*Instructions, error) {
	var out Instructions
	if err := c.Do(ctx, "instructions.list", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// InitPrompt is the "/init" prompt; submit Prompt as a normal turn.
type InitPrompt struct {
	Prompt string `json:"prompt"`
	Target string `json:"target"`
	Exists bool   `json:"exists"`
}

// InstructionsInitPrompt returns the "/init" prompt for the session.
func (c *Client) InstructionsInitPrompt(ctx context.Context, sessionID string) (*InitPrompt, error) {
	var out InitPrompt
	if err := c.Do(ctx, "instructions.init_prompt", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// OutputStyle is one available style (Source builtin, project or user).
type OutputStyle struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Path        string `json:"path,omitempty"`
	// Plugin is the providing plugin (source "plugin").
	Plugin string `json:"plugin,omitempty"`
	// KeepCodingInstructions: the style keeps the coding-agent identity.
	KeepCodingInstructions bool `json:"keep_coding_instructions"`
}

// OutputStyleProblem is a style file that was skipped.
type OutputStyleProblem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// OutputStyles is the result of output_style.list.
type OutputStyles struct {
	Styles         []OutputStyle `json:"styles"`
	Current        string        `json:"current"`
	CurrentMissing bool          `json:"current_missing,omitempty"`
	// CurrentAsked is the current style's name as the session or the
	// settings file wrote it ("terse" for the style "Terse"); empty
	// when neither names one.
	CurrentAsked string               `json:"current_asked,omitempty"`
	Problems     []OutputStyleProblem `json:"problems"`
}

// OutputStyleList lists the styles available to the session.
func (c *Client) OutputStyleList(ctx context.Context, sessionID string) (*OutputStyles, error) {
	var out OutputStyles
	if err := c.Do(ctx, "output_style.list", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetOutputStyle sets the session's output style through
// session.configure (controller role); "" or "default" clears it.
func (c *Client) SetOutputStyle(ctx context.Context, sessionID, style string) (*Session, error) {
	var out Session
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sessionID, "output_style": style}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- memory ----

// MemoryEntry describes one memory file (Scope project or user).
type MemoryEntry struct {
	Scope      string    `json:"scope"`
	Path       string    `json:"path"`
	Bytes      int64     `json:"bytes"`
	ModifiedAt time.Time `json:"modified_at"`
}

// MemoryList is the result of memory.list.
type MemoryList struct {
	Entries   []MemoryEntry     `json:"entries"`
	Roots     map[string]string `json:"roots"`
	IndexFile string            `json:"index_file"`
}

// MemoryList lists the memory files visible to the session.
func (c *Client) MemoryList(ctx context.Context, sessionID string) (*MemoryList, error) {
	var out MemoryList
	if err := c.Do(ctx, "memory.list", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MemoryFile is one memory file with its content.
type MemoryFile struct {
	Scope      string    `json:"scope"`
	Path       string    `json:"path"`
	Content    string    `json:"content"`
	Bytes      int64     `json:"bytes"`
	ModifiedAt time.Time `json:"modified_at"`
}

// MemoryGet reads one memory file.
func (c *Client) MemoryGet(ctx context.Context, sessionID, scope, path string) (*MemoryFile, error) {
	var out MemoryFile
	if err := c.Do(ctx, "memory.get", map[string]any{"session_id": sessionID, "scope": scope, "path": path}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MemoryPutResult is the result of memory.put.
type MemoryPutResult struct {
	Entry   MemoryEntry `json:"entry"`
	Created bool        `json:"created"`
}

// MemoryPut writes a whole memory file (controller role). With createOnly
// an existing file fails with a conflict error.
func (c *Client) MemoryPut(ctx context.Context, sessionID, scope, path, content string, createOnly bool) (*MemoryPutResult, error) {
	params := map[string]any{"session_id": sessionID, "scope": scope, "path": path, "content": content}
	if createOnly {
		params["create_only"] = true
	}
	var out MemoryPutResult
	if err := c.Do(ctx, "memory.put", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MemoryDelete deletes a memory file or directory (controller role) and
// returns the paths of the removed files.
func (c *Client) MemoryDelete(ctx context.Context, sessionID, scope, path string) ([]string, error) {
	var out struct {
		Deleted []string `json:"deleted"`
	}
	if err := c.Do(ctx, "memory.delete", map[string]any{"session_id": sessionID, "scope": scope, "path": path}, &out); err != nil {
		return nil, err
	}
	return out.Deleted, nil
}

// MemoryRememberResult is the result of memory.remember.
type MemoryRememberResult struct {
	Scope          string      `json:"scope"`
	Path           string      `json:"path"`
	Line           string      `json:"line"`
	Entry          MemoryEntry `json:"entry"`
	Saved          bool        `json:"saved"`
	NearDuplicates []string    `json:"near_duplicates"`
}

// MemoryRememberOptions are the optional memory.remember params.
type MemoryRememberOptions struct {
	Scope string // "" = project
	Type  string // user | feedback | project | reference ("" = untyped)
	Check bool   // report near-duplicates without saving
}

// MemoryRememberWith is MemoryRemember with a type and a check mode.
func (c *Client) MemoryRememberWith(ctx context.Context, sessionID, text string, o MemoryRememberOptions) (*MemoryRememberResult, error) {
	params := map[string]any{"session_id": sessionID, "text": text}
	if o.Scope != "" {
		params["scope"] = o.Scope
	}
	if o.Type != "" {
		params["type"] = o.Type
	}
	if o.Check {
		params["check"] = true
	}
	var out MemoryRememberResult
	if err := c.Do(ctx, "memory.remember", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MemoryRemember appends a note to the scope's MEMORY.md ("/remember";
// controller role). scope "" means project.
func (c *Client) MemoryRemember(ctx context.Context, sessionID, text, scope string) (*MemoryRememberResult, error) {
	params := map[string]any{"session_id": sessionID, "text": text}
	if scope != "" {
		params["scope"] = scope
	}
	var out MemoryRememberResult
	if err := c.Do(ctx, "memory.remember", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// LocalCommandResult is the result of session.record_local_command.
type LocalCommandResult struct {
	ItemID   string `json:"item_id"`
	Deferred bool   `json:"deferred"`
}

// SessionRecordLocalCommand records a slash command that ran in the
// client, and its output, in the conversation (feature local_commands).
// Set stream to "stdout" or "stderr".
func (c *Client) SessionRecordLocalCommand(ctx context.Context, sessionID, command, args, stream, output, idempotencyKey string) (*LocalCommandResult, error) {
	params := map[string]any{"session_id": sessionID, "command": command, "args": args, stream: output}
	if idempotencyKey != "" {
		params["idempotency_key"] = idempotencyKey
	}
	var out LocalCommandResult
	if err := c.Do(ctx, "session.record_local_command", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ShellOutput is a part of the terminal output of a shell job
// (session.shell_output, feature shell_terminal).
type ShellOutput struct {
	ShellID string `json:"shell_id"`
	// State is running, done, failed or stopped.
	State    string `json:"state"`
	ExitCode int    `json:"exit_code"`
	Signal   string `json:"signal,omitempty"`
	// Data is the raw output from Offset on; NextOffset is the offset to
	// ask for next. Offset is past the asked offset when older output is
	// no longer kept.
	Data       []byte `json:"data"`
	Offset     int64  `json:"offset"`
	NextOffset int64  `json:"next_offset"`
}

// SessionShellOutput reads the terminal output of the session's shell job
// from offset (feature shell_terminal); shellID "" names its latest job.
// With wait the call waits that long for output past offset or for the
// job's end (the daemon caps it at 10 s). A job whose output is no longer
// kept (stopped, ended more than five minutes ago, an earlier daemon) is
// a not-found error.
func (c *Client) SessionShellOutput(ctx context.Context, sessionID, shellID string, offset int64, wait time.Duration) (*ShellOutput, error) {
	params := map[string]any{"session_id": sessionID, "offset": offset}
	if shellID != "" {
		params["shell_id"] = shellID
	}
	if wait > 0 {
		params["wait_ms"] = wait.Milliseconds()
	}
	var out ShellOutput
	if err := c.Do(ctx, "session.shell_output", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SessionShellInput writes input to the terminal of the session's running
// shell job, as typed ("\r" ends a line, "\x03" interrupts the job), and
// with cols and rows sizes the terminal first (feature shell_terminal).
// A session without a running job is a conflict error.
func (c *Client) SessionShellInput(ctx context.Context, sessionID, shellID, input string, cols, rows int) error {
	params := map[string]any{"session_id": sessionID}
	if shellID != "" {
		params["shell_id"] = shellID
	}
	if input != "" {
		params["input"] = input
	}
	if cols > 0 || rows > 0 {
		params["cols"], params["rows"] = cols, rows
	}
	return c.Do(ctx, "session.shell_input", params, nil)
}
