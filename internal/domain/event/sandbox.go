package event

const (
	// SandboxViolation reports one operation the command sandbox
	// refused for a session: a host the proxy turned away or a file
	// write its mounts refused (docs/protocol/sandbox.md). Payload:
	// {line, at, total, command?}.
	SandboxViolation = "sandbox.violation"
)

func init() { RegisterEphemeral(SandboxViolation) }
