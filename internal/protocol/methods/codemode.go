package methods

// Code Mode (docs/protocol/code-mode.md).
const (
	// SessionCodeMode decides whether a session runs in Code Mode and
	// answers the opt-in.
	SessionCodeMode = "session.code_mode"
	// SessionCodeModeScripts lists a session's running scripts.
	SessionCodeModeScripts = "session.code_mode.scripts"
	// SessionCodeModeStop stops one of them.
	SessionCodeModeStop = "session.code_mode.stop"
)
