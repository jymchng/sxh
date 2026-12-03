//go:build !unix

package fsperm

import "io/fs"

// Non-unix platforms are not supported by the daemon; ownership is not
// checked and nothing is tightened.
func ownedByUs(fs.FileInfo) bool { return false }
