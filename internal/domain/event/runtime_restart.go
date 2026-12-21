package event

// Events of the daemon's own restarts (docs/protocol/transport.md,
// "Automatic restarts").
const (
	// RuntimeRestarting reports that sxh-daemon restarts itself (feature
	// daemon_auto_restart, OWN-101): a daemon-level setting changed, a
	// first provider key appeared, or its binary was replaced. It is
	// sent to every live session; ephemeral.
	// Payload: {session_id, reason: settings|provider|binary,
	// phase: pending|restarting|invalid|failed, keys, version?, message}.
	RuntimeRestarting = "runtime.restarting"
)

func init() { RegisterEphemeral(RuntimeRestarting) }
