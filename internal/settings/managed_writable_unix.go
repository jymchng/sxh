//go:build unix

package settings

import (
	"os"
	"syscall"
)

// canWrite reports whether the current account may write path by its
// permission bits: as owner, through one of its groups, or as anyone. A
// path that cannot be examined counts as not writable (it may not
// exist).
func canWrite(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	mode := fi.Mode().Perm()
	if mode&0o002 != 0 {
		// A sticky world-writable folder (/tmp) lets nobody replace
		// another account's entry.
		return !(fi.IsDir() && fi.Mode()&os.ModeSticky != 0)
	}
	if int(st.Uid) == os.Geteuid() {
		return mode&0o200 != 0
	}
	if mode&0o020 == 0 {
		return false
	}
	if int(st.Gid) == os.Getegid() {
		return true
	}
	groups, _ := os.Getgroups()
	for _, g := range groups {
		if g == int(st.Gid) {
			return true
		}
	}
	return false
}
