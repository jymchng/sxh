package extensions

import (
	"path/filepath"
	"syscall"
)

// autofsMagic is the statfs type of an autofs mount (Claude Code's
// A=391).
const autofsMagic = 0x187

// autofsMapRoot reports a top-level folder ("/net", "/home" under an
// automounter) that is an autofs map root: Claude Code 2.1.337 (`pq`)
// never looks for project folders there, which could mount a network
// share.
func autofsMapRoot(dir string) bool {
	if dir == "/" || filepath.Dir(dir) != "/" {
		return false
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return false
	}
	return int64(st.Type) == autofsMagic
}
