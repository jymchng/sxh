//go:build darwin

package server

import (
	"net"

	"golang.org/x/sys/unix"
)

// peerPID is the process at the other end of a Unix socket (0 when
// unknown).
func peerPID(c net.Conn) int {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0
	}
	pid := 0
	_ = raw.Control(func(fd uintptr) {
		if v, err := unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID); err == nil {
			pid = v
		}
	})
	return pid
}

// procParent is pid's parent (kern.proc.pid).
func procParent(pid int) (int, bool) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, false
	}
	return int(kp.Eproc.Ppid), true
}

// procHasSessionEnv: macOS does not show another process's environment
// without privileges; the ancestry check stands alone there.
func procHasSessionEnv(int) bool { return false }
