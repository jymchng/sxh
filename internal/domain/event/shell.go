package event

// Durable events of the shell area (docs/protocol/shell.md). Live command
// output uses the core ephemeral [ToolOutput] event.
const (
	// ShellCwdChanged reports a new working directory of the session's
	// shell commands: a command ended in another directory (cd), the
	// directory was reset to the primary root, or a client moved it
	// (session.cwd.set).
	// Payload: {session_id, cwd, previous, by, reset?, turn_id?, call_id?}.
	ShellCwdChanged = "shell.cwd_changed"

	// ShellEnvChanged reports a change of the session's launch
	// environment (session.env.set). It names the variables, never
	// their values.
	// Payload: {session_id, keys, by}.
	ShellEnvChanged = "shell.env_changed"
)
