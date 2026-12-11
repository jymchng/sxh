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

// readProc reads kern.proc.pid. macOS does not show another process's
// environment without privileges: the ancestry checks stand alone there
// (envKnown false).
func readProc(pid int) (procInfo, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return procInfo{}, err
	}
	if kp.Proc.P_pid != int32(pid) {
		return procInfo{}, unix.ESRCH
	}
	var comm []byte
	for _, c := range kp.Proc.P_comm {
		if c == 0 {
			break
		}
		comm = append(comm, byte(c))
	}
	start := uint64(kp.Proc.P_starttime.Sec)*1_000_000 + uint64(kp.Proc.P_starttime.Usec)
	// e_tdev is NODEV (-1) without a controlling terminal.
	tty := kp.Eproc.Tdev != -1 && kp.Eproc.Tdev != 0
	return procInfo{ppid: int(kp.Eproc.Ppid), uid: int(kp.Eproc.Ucred.Uid), start: start, comm: string(comm), tty: tty}, nil
}
