//go:build unix

package fsperm

import (
	"io/fs"
	"os"
	"syscall"
)

// ownedByUs reports whether the file belongs to the daemon's effective
// user.
func ownedByUs(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}
