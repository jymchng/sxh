//go:build !unix

package runtimedir

import "io/fs"

// Non-unix platforms are not supported by the daemon: ownership is
// unknown there and is not checked.
func owner(fs.FileInfo) (uid, gid int) { return -1, -1 }

func osUID() int { return -1 }
func osGID() int { return -1 }
