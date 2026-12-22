package event

const (
	// SandboxViolation reports one operation the command sandbox
	// refused for a session: a host the proxy turned away or a file
	// write its mounts refused (docs/protocol/sandbox.md). Payload:
	// {line, at, total, command?}.
	SandboxViolation = "sandbox.violation"
	// SandboxNetworkBlocked reports a host a sandboxed command could not
	// reach because nobody had allowed it, refused at once instead of
	// asking mid-command (Claude Code 2.1.349): clients offer to allow
	// it after the turn (docs/protocol/sandbox.md). Payload: {host,
	// port, turn_id, call_id}.
	SandboxNetworkBlocked = "sandbox.network_blocked"
	// SandboxPathBlocked reports a path of sandbox.filesystem.ask that a
	// sandboxed command was about (Claude Code 2.1.354): clients offer to
	// allow it after the turn (docs/protocol/sandbox.md). Payload: {path,
	// turn_id, call_id, always, write, reason?}.
	SandboxPathBlocked = "sandbox.path_blocked"
)

func init() {
	RegisterEphemeral(SandboxViolation)
	RegisterEphemeral(SandboxNetworkBlocked)
	RegisterEphemeral(SandboxPathBlocked)
}
