package methods

// Profile area methods (docs/protocol/profiles.md).
const (
	// ProfilesList lists the settings profiles available to a session or
	// workspace.
	ProfilesList = "profiles.list"
	// ProfilesGet returns one profile: its content and the settings that
	// would result from activating it.
	ProfilesGet = "profiles.get"
	// ProfilesSave validates and writes a profile file.
	ProfilesSave = "profiles.save"
	// ProfilesDelete removes a profile file.
	ProfilesDelete = "profiles.delete"
)
