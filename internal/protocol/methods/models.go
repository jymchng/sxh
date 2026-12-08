package methods

// Models, effort and usage methods (docs/protocol/models.md).
const (
	// ModelList lists the configured and discovered models, the default
	// selection and (with session_id) a session's effective selection.
	ModelList = "model.list"
	// SessionUsage reports a session's token usage, cost and timing.
	SessionUsage = "session.usage"
	// SessionFastMode is /fast: fast mode on, off or toggled, with
	// Claude Code's message.
	SessionFastMode = "session.fast_mode"
	// RuntimeUsage reports daemon-wide usage totals.
	RuntimeUsage = "runtime.usage"
)
