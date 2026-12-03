//go:build unix

package runtimedir

import (
	"io/fs"
	"os"
	"syscall"
)

func owner(fi fs.FileInfo) (uid, gid int) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid), int(st.Gid)
	}
	return -1, -1
}

func osUID() int { return os.Geteuid() }
func osGID() int { return os.Getegid() }
