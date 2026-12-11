//go:build linux

package server

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"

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
		if cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED); err == nil {
			pid = int(cred.Pid)
		}
	})
	return pid
}

// readProc reads /proc/<pid>: stat (parent, start time, name), the
// owner, and environ (the environment the process started with).
func readProc(pid int) (procInfo, error) {
	var p procInfo
	dir := fmt.Sprintf("/proc/%d", pid)
	fi, err := os.Stat(dir)
	if err != nil {
		return p, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return p, errors.New("no owner")
	}
	p.uid = int(st.Uid)
	b, err := os.ReadFile(dir + "/stat")
	if err != nil {
		return p, err
	}
	// pid (comm) state ppid ... starttime(22nd); comm may hold spaces
	// and parentheses.
	open, i := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
	if open < 0 || i < open {
		return p, errors.New("bad stat")
	}
	p.comm = string(b[open+1 : i])
	f := strings.Fields(string(b[i+1:]))
	if len(f) < 20 {
		return p, errors.New("bad stat")
	}
	if p.ppid, err = strconv.Atoi(f[1]); err != nil {
		return p, err
	}
	if p.start, err = strconv.ParseUint(f[19], 10, 64); err != nil {
		return p, err
	}
	// tty_nr (the 7th field): 0 without a controlling terminal.
	p.tty = f[4] != "0"
	env, err := os.ReadFile(dir + "/environ")
	if err == nil {
		p.envKnown = true
		for _, kv := range bytes.Split(env, []byte{0}) {
			if bytes.HasPrefix(kv, []byte("SXH_SESSION_ID=")) && len(kv) > len("SXH_SESSION_ID=") || bytes.Equal(kv, []byte("SXHCODE=1")) {
				p.sessionEnv = true
			}
		}
	}
	return p, nil
}
