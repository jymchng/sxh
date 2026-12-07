package methods

// Home store methods (docs/protocol/storage.md): the ~/.sxh directory
// the daemon keeps in Claude Code's layout.
const (
	// StorageStatus reports the directory, its files, the retention
	// (cleanupPeriodDays) and the last sweep; with session_id, the files
	// of that session.
	StorageStatus = "storage.status"
	// StorageCleanup runs the retention sweep now.
	StorageCleanup = "storage.cleanup"
)
