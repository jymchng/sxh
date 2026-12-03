//go:build unix

package server

import "syscall"

// restrictUmask sets a umask under which new files are accessible to
// their owner only, and returns the function that restores the previous
// one.
func restrictUmask() func() {
	old := syscall.Umask(0o177)
	return func() { syscall.Umask(old) }
}
