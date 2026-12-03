package event

// Events of the settings area (docs/protocol/settings.md).
const (
	// SettingsChanged reports that a settings file that applies to the
	// session's workspace changed (edited on disk, written by
	// settings.update, or the workspace's trust changed). It is ephemeral:
	// a client that missed it reads settings.get.
	// Payload: {session_id, workspace_path, scopes, files, keys, errors,
	// reason: file|update|trust, by?}.
	SettingsChanged = "settings.changed"
)

func init() { RegisterEphemeral(SettingsChanged) }
