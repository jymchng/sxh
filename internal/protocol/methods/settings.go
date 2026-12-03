package methods

// Settings area methods (docs/protocol/settings.md).
const (
	// SettingsGet returns the effective settings of a workspace or
	// session: every key with its value, the scope and file it comes
	// from, the scope files and their diagnostics.
	SettingsGet = "settings.get"
	// SettingsUpdate writes one key of a scope file (set, unset, add,
	// remove) through a session of the workspace.
	SettingsUpdate = "settings.update"
)
