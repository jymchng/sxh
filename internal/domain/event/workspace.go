package event

// Durable events of the workspace area: roots, the user "!" shell,
// instruction files, the todo list and memory. Payloads are documented in
// docs/protocol/workspace.md and docs/protocol/memory.md.
//
// The live output of a user shell command uses the core ephemeral
// [ProcessOutput] event with a shell_id field.
const (
	// WorkspaceRootsChanged reports a change of a session's additional
	// workspace roots (session.add_dir, session.remove_dir).
	// Payload: {session_id, roots, added?, removed?, by}.
	WorkspaceRootsChanged = "workspace.roots_changed"

	// WorkspaceMoved reports that a session's primary workspace root
	// moved: EnterWorktree took it into a git worktree, ExitWorktree
	// took it back. A shell.cwd_changed for the same move follows.
	// Payload: {session_id, action: "enter"|"exit", workspace_path,
	// previous, cwd, worktree_path, worktree_branch?, by}.
	WorkspaceMoved = "workspace.moved"

	// UserShellDeferred reports a user shell command that ended while a
	// turn was active. Its user_shell item is held durably and appended
	// (with message.created) when that turn is over.
	// Payload: {shell_id, item_id, turn_id, command, exit_code}.
	UserShellDeferred = "user_shell.deferred"

	// LocalCommandDeferred reports a local command record
	// (session.record_local_command) made while a turn was active. Its
	// local_command item is held durably and appended (with
	// message.created) when that turn is over.
	// Payload: {item_id, turn_id, command, args}.
	LocalCommandDeferred = "local_command.deferred"

	// InstructionsLoaded reports the instruction files in the system
	// prompt: the whole bundle at the start of a turn (trigger
	// "turn_start") or the files activated by a touched path (trigger
	// "path", with touched).
	// Payload: {turn_id, trigger, files: [{path, scope, bytes}], touched?}.
	InstructionsLoaded = "instructions.loaded"

	// TodoUpdated reports the session's new todo list (TodoWrite).
	// Payload: {turn_id, item_id, todos: [{id, content, active_form, status}]}.
	TodoUpdated = "todo.updated"

	// TasksUpdated reports the session's task list after a change
	// (TaskCreate, TaskUpdate, or another session sharing the list).
	// Payload: {task_list_id, tasks: [{id, subject, description,
	// active_form?, status, owner?, blocks, blocked_by}]}.
	TasksUpdated = "tasks.updated"

	// MemoryUpdated reports a changed memory file.
	// Payload: {scope, path, op, by, turn_id?, from_scope?, from_path?}.
	MemoryUpdated = "memory.updated"
)
