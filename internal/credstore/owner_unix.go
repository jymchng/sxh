//go:build unix

package credstore

import (
	"os"
	"syscall"
)

// ownedBy reports whether the file of fi belongs to uid.
func ownedBy(fi os.FileInfo, uid int) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}
