//go:build !unix

package server

// Non-unix platforms are not supported by the daemon.
func restrictUmask() func() { return func() {} }

// ownedByMe: ownership is not checked on non-unix platforms.
func ownedByMe(interface{ Sys() any }) bool { return false }
