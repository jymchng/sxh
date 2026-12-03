//go:build linux

package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// A Unix socket is reachable by path from inside the sandbox: a network
// namespace isolates TCP and abstract sockets, not sockets in the file
// system, and connecting needs no write access to the mount. Through one
// a command could leave the sandbox (the Docker socket, the user's
// systemd or D-Bus session, an SSH agent). So, like Claude Code on Linux,
// sandboxed commands cannot create AF_UNIX sockets: a seccomp filter,
// installed by this binary re-executed inside the sandbox right before
// the command, refuses socket(AF_UNIX, ...) with EPERM. It also refuses
// ptrace, process_vm_writev (the command must not take over the network
// bridge, which holds the proxy connection) and io_uring_setup (io_uring
// can create sockets without the socket system call). socketpair stays
// allowed: it creates no reachable endpoint.
//
//	<this binary> __sxh_sandbox_seccomp__ -- <command...>
const seccompArg = "__sxh_sandbox_seccomp__"

func init() {
	if len(os.Args) >= 4 && os.Args[1] == seccompArg && os.Args[2] == "--" {
		os.Exit(runSeccomp(os.Args[3:]))
	}
}

// seccompArch describes the filter for this architecture (ok false: no
// filter is known for it).
type seccompArch struct {
	audit uint32
	// x32 is set on amd64: system calls with bit 30 set belong to the
	// x32 ABI and are refused as a whole.
	x32     bool
	socket  uint32
	blocked []uint32 // refused whatever their arguments
}

func archFilter() (seccompArch, bool) {
	switch runtime.GOARCH {
	case "amd64":
		return seccompArch{audit: unix.AUDIT_ARCH_X86_64, x32: true, socket: 41, blocked: []uint32{101, 311, 425}}, true
	case "arm64":
		return seccompArch{audit: unix.AUDIT_ARCH_AARCH64, socket: 198, blocked: []uint32{117, 271, 425}}, true
	}
	return seccompArch{}, false
}

// SeccompSupported reports whether this architecture has the filter.
func SeccompSupported() bool {
	_, ok := archFilter()
	return ok
}

// seccompProgram builds the classic BPF program.
func seccompProgram(a seccompArch) []unix.SockFilter {
	const (
		ldAbs = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
		jeq   = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
		jge   = unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K
		ret   = unix.BPF_RET | unix.BPF_K
		allow = unix.SECCOMP_RET_ALLOW
		deny  = unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)
		// offsets in struct seccomp_data
		offNr   = 0
		offArch = 4
		offArg0 = 16 // low 32 bits of args[0] (little endian)
	)
	// Jumps to the two final instructions are patched once the length is
	// known: toAllow and toDeny hold the indexes of jumps to resolve, in
	// their jt (true) or jf (false) field.
	type patch struct {
		at    int
		isJt  bool
		allow bool
	}
	var p []unix.SockFilter
	var patches []patch
	jump := func(code uint16, k uint32, jtTo, jfTo int) {
		// jtTo / jfTo: 0 = next instruction, 1 = allow, 2 = deny.
		i := len(p)
		p = append(p, unix.SockFilter{Code: code, K: k})
		if jtTo != 0 {
			patches = append(patches, patch{i, true, jtTo == 1})
		}
		if jfTo != 0 {
			patches = append(patches, patch{i, false, jfTo == 1})
		}
	}
	p = append(p, unix.SockFilter{Code: ldAbs, K: offArch})
	jump(jeq, a.audit, 0, 2) // another ABI (i386 on amd64): refused
	p = append(p, unix.SockFilter{Code: ldAbs, K: offNr})
	if a.x32 {
		jump(jge, 0x40000000, 2, 0)
	}
	for _, nr := range a.blocked {
		jump(jeq, nr, 2, 0)
	}
	jump(jeq, a.socket, 0, 1)
	p = append(p, unix.SockFilter{Code: ldAbs, K: offArg0})
	jump(jeq, unix.AF_UNIX, 2, 1)
	allowAt := len(p)
	p = append(p, unix.SockFilter{Code: ret, K: allow})
	denyAt := len(p)
	p = append(p, unix.SockFilter{Code: ret, K: deny})
	for _, pt := range patches {
		to := denyAt
		if pt.allow {
			to = allowAt
		}
		off := uint8(to - pt.at - 1)
		if pt.isJt {
			p[pt.at].Jt = off
		} else {
			p[pt.at].Jf = off
		}
	}
	return p
}

// installSeccomp applies the filter to every thread of this process; it
// is inherited by everything the process executes.
func installSeccomp() error {
	a, ok := archFilter()
	if !ok {
		return fmt.Errorf("no seccomp filter for %s", runtime.GOARCH)
	}
	prog := seccompProgram(a)
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no_new_privs: %w", err)
	}
	fprog := unix.SockFprog{Len: uint16(len(prog)), Filter: &prog[0]}
	if _, _, e := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC,
		uintptr(unsafe.Pointer(&fprog))); e != 0 {
		return fmt.Errorf("seccomp: %w", e)
	}
	return nil
}

func runSeccomp(argv []string) int {
	if err := installSeccomp(); err != nil {
		fmt.Fprintln(os.Stderr, "sxh sandbox:", err)
		return 125
	}
	path, err := exec.LookPath(argv[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "sxh sandbox:", err)
		return 127
	}
	err = syscall.Exec(path, argv, os.Environ())
	fmt.Fprintln(os.Stderr, "sxh sandbox:", err)
	return 126
}
