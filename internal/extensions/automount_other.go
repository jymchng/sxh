//go:build !linux

package extensions

// autofsMapRoot: only Linux has autofs map roots (Claude Code checks
// them on Linux and WSL).
func autofsMapRoot(string) bool { return false }
