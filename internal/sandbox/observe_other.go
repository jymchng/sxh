//go:build !linux

package sandbox

// ObserveSupported reports whether refused file writes can be observed:
// only the Linux backend has the monitor.
func ObserveSupported() bool { return false }
