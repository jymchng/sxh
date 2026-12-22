package methods

// Shell area methods (docs/protocol/shell.md).
const (
	// ShellStatus reports the shell commands run in, the shell snapshot,
	// the timeouts and, for a session, its working directory and launch
	// environment.
	ShellStatus = "shell.status"
	// ShellSnapshotRefresh captures the shell snapshot again.
	ShellSnapshotRefresh = "shell.snapshot.refresh"
	// SessionEnvSet replaces the session's launch environment (approver).
	SessionEnvSet = "session.env.set"
	// SandboxStatus reports the command sandbox: configuration,
	// availability, dependencies, blocked hosts (docs/protocol/sandbox.md).
	SandboxStatus = "sandbox.status"
	// SandboxUpdate changes the sandbox mode, the unsandboxed fallback
	// or the excluded commands (/sandbox), in the user settings and in
	// force (approver).
	SandboxUpdate = "sandbox.update"
	// SandboxNetworkAllow answers the after-turn card of a host a
	// sandboxed command could not reach (sandbox.network_blocked): for
	// the session or always (approver).
	SandboxNetworkAllow = "sandbox.network.allow"
	// SandboxPathAllow answers the question about a path of
	// sandbox.filesystem.ask (sandbox.path_blocked): for the session or
	// always (approver).
	SandboxPathAllow = "sandbox.path.allow"
	// SessionCwdSet moves the working directory of the session's shell
	// commands ("/cd").
	SessionCwdSet = "session.cwd.set"
	// SessionMove moves the whole session (primary root and working
	// directory) to a directory, as Claude Code's /cd (approver).
	SessionMove = "session.move"
	// SessionChildEnv returns the variables a session gives the child
	// processes it starts at a place (bash, hook, mcp, statusline): the
	// terminal UI sets them for its statusLine command.
	SessionChildEnv = "session.child_env"
)
