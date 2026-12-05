//go:build !linux

package runtimedir

// uidCollapsed is a Linux user-namespace condition; elsewhere ownership
// reads normally.
func uidCollapsed() bool { return false }
