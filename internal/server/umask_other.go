//go:build !unix

package server

// Non-unix platforms are not supported by the daemon.
func restrictUmask() func() { return func() {} }
