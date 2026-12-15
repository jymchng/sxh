package event

// Code Mode events (docs/protocol/code-mode.md).
const (
	// CodeModeScript is a background script's state:
	// {eval, state: "running"|"ended", snippet, description, call_id,
	// turn_id, outcome?}.
	CodeModeScript = "code_mode.script"
)
