package methods

// Workspace area methods (docs/protocol/workspace.md).
const (
	// WorkspaceFiles lists files under the session's roots (fuzzy ranked,
	// paged).
	WorkspaceFiles = "workspace.files"
	// WorkspaceGitStatus returns branch, upstream, ahead/behind and entries.
	WorkspaceGitStatus = "workspace.git_status"
	// WorkspaceGitDiff returns the uncommitted changes, untracked files
	// included as additions.
	WorkspaceGitDiff = "workspace.git_diff"
	// WorkspaceRoots lists the primary and additional roots.
	WorkspaceRoots = "workspace.roots"
	// SessionAddDir and SessionRemoveDir change the additional roots
	// ("/add-dir").
	SessionAddDir    = "session.add_dir"
	SessionRemoveDir = "session.remove_dir"
	// SessionCreateWorktree creates a git worktree and a session in it
	// ("--worktree").
	SessionCreateWorktree = "session.create_worktree"
	// SessionShell runs a user "!" command in the workspace.
	SessionShell = "session.shell"
	// SessionShellCancel stops a running user "!" command.
	SessionShellCancel = "session.shell_cancel"
	// SessionShellBackground moves a running user "!" command to the
	// background (Ctrl+B).
	SessionShellBackground = "session.shell_background"
	// SessionShellOutput reads the terminal output of the session's
	// shell job; SessionShellInput writes input to its terminal and
	// sizes it (feature shell_terminal).
	SessionShellOutput = "session.shell_output"
	SessionShellInput  = "session.shell_input"
	// SessionRecordLocalCommand records a slash command that ran in the
	// client, and its output, in the conversation (feature
	// local_commands).
	SessionRecordLocalCommand = "session.record_local_command"
	// SessionTodos returns the session's latest todo list.
	SessionTodos = "session.todos"
	// SessionTasks returns the session's task list (TaskCreate, ...).
	SessionTasks = "session.tasks"
	// InstructionsList resolves the session's instruction files.
	InstructionsList = "instructions.list"
	// InstructionsInitPrompt returns the "/init" prompt.
	InstructionsInitPrompt = "instructions.init_prompt"
	// OutputStyleList lists the output styles available to a session.
	OutputStyleList = "output_style.list"
)

// Memory methods (docs/protocol/memory.md).
const (
	MemoryList     = "memory.list"
	MemoryGet      = "memory.get"
	MemoryPut      = "memory.put"
	MemoryDelete   = "memory.delete"
	MemoryRemember = "memory.remember"
)
