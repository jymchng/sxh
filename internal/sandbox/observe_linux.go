//go:build linux

package sandbox

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The monitor of refused file writes (Claude Code 2.1.337's "Linux
// seccomp violation monitor": its seccomp helper reports
// {"syscall","pid","path"} lines over a Unix socket, and the runtime
// keeps those the sandbox refuses as "deny <syscall> <path>").
//
// A sandboxed command runs below an observer: this binary, re-executed
// inside the sandbox,
//
//	<this binary> __sxh_sandbox_observe__ <socket> <tag> -- <command...>
//
// It starts the command through a second re-execution that installs a
// seccomp filter on itself before the command: the system calls that
// create, change or remove a file by path are handed to the observer
// (SECCOMP_RET_USER_NOTIF), which reads the path, lets the call go on
// unchanged (SECCOMP_USER_NOTIF_FLAG_CONTINUE) and, when the path lies on
// a file system the sandbox mounted read-only, writes one line to the
// daemon's socket. Opening a file for reading is not handed over: the
// filter looks at the flags. The observer decides nothing; the mounts
// refuse the write.
//
// Without the kernel support (user notifications that continue, Linux
// 5.5), or where the filter cannot be installed, the command runs
// unobserved.
const (
	observeArg  = "__sxh_sandbox_observe__"
	observedArg = "__sxh_sandbox_observed__"
	// observeFD is the descriptor on which the command's side hands the
	// filter's listener to the observer.
	observeFD = 3
)

func init() {
	if len(os.Args) >= 6 && os.Args[1] == observeArg && os.Args[4] == "--" {
		os.Exit(runObserve(os.Args[2], os.Args[3], os.Args[5:]))
	}
	if len(os.Args) >= 4 && os.Args[1] == observedArg && os.Args[2] == "--" {
		os.Exit(runObserved(os.Args[3:]))
	}
}

// observedCall is one system call handed to the observer.
type observedCall struct {
	nr   uint32
	name string
	// path is the index of the argument holding the path the call
	// creates, changes or removes; dirfd the index of the directory
	// descriptor it is relative to (-1: the working directory).
	path, dirfd int
	// flags is the index of the open flags (-1: none): the call is
	// handed over only when they ask for writing.
	flags int
	// entry: the call changes the directory entry (create, remove,
	// rename), so the directory decides; else the file itself does when
	// it exists.
	entry bool
}

// writeFlags are the open flags that ask for writing.
const writeFlags = unix.O_WRONLY | unix.O_RDWR | unix.O_CREAT | unix.O_TRUNC | unix.O_APPEND

// ObserveSupported reports whether refused file writes can be observed
// on this machine: a known architecture and a kernel whose seccomp user
// notifications can let a call continue (Linux 5.5).
func ObserveSupported() bool {
	if _, ok := archFilter(); !ok || len(observedCalls) == 0 {
		return false
	}
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return false
	}
	rel := unix.ByteSliceToString(u.Release[:])
	parts := strings.SplitN(rel, ".", 3)
	if len(parts) < 2 {
		return false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(strings.TrimFunc(parts[1], func(r rune) bool { return r < '0' || r > '9' }))
	if err1 != nil || err2 != nil {
		return false
	}
	return major > 5 || (major == 5 && minor >= 5)
}

// observeProgram builds the classic BPF program: the observed calls
// return SECCOMP_RET_USER_NOTIF, everything else is allowed (the
// sandbox's own filter, installed after it, refuses what it refuses).
func observeProgram(a seccompArch) []unix.SockFilter {
	const (
		ldAbs  = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
		jeq    = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
		jge    = unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K
		jset   = unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K
		ja     = unix.BPF_JMP | unix.BPF_JA
		ret    = unix.BPF_RET | unix.BPF_K
		offNr  = 0
		offArc = 4
		offArg = 16 // args[0], low 32 bits (little endian); 8 bytes each
	)
	var plain, flagged []observedCall
	for _, c := range observedCalls {
		if c.flags >= 0 {
			flagged = append(flagged, c)
		} else {
			plain = append(plain, c)
		}
	}
	// Layout: header, one comparison per call, a jump to allow, one
	// two-instruction block per flagged call, allow, notify.
	header := 3
	if a.x32 {
		header++
	}
	cmp := len(plain) + len(flagged)
	jaAt := header + cmp
	blockAt := func(i int) int { return jaAt + 1 + 2*i }
	allowAt := blockAt(len(flagged))
	notifyAt := allowAt + 1
	p := make([]unix.SockFilter, 0, notifyAt+1)
	to := func(target int) uint8 { return uint8(target - len(p) - 1) }
	p = append(p, unix.SockFilter{Code: ldAbs, K: offArc})
	p = append(p, unix.SockFilter{Code: jeq, K: a.audit, Jt: 0, Jf: to(allowAt)})
	p = append(p, unix.SockFilter{Code: ldAbs, K: offNr})
	if a.x32 {
		p = append(p, unix.SockFilter{Code: jge, K: 0x40000000, Jt: to(allowAt), Jf: 0})
	}
	for _, c := range plain {
		p = append(p, unix.SockFilter{Code: jeq, K: c.nr, Jt: to(notifyAt), Jf: 0})
	}
	for i, c := range flagged {
		p = append(p, unix.SockFilter{Code: jeq, K: c.nr, Jt: to(blockAt(i)), Jf: 0})
	}
	p = append(p, unix.SockFilter{Code: ja, K: uint32(allowAt - len(p) - 1)})
	for _, c := range flagged {
		p = append(p, unix.SockFilter{Code: ldAbs, K: uint32(offArg + 8*c.flags)})
		p = append(p, unix.SockFilter{Code: jset, K: writeFlags, Jt: to(notifyAt), Jf: to(allowAt)})
	}
	p = append(p, unix.SockFilter{Code: ret, K: unix.SECCOMP_RET_ALLOW})
	p = append(p, unix.SockFilter{Code: ret, K: unix.SECCOMP_RET_USER_NOTIF})
	return p
}

// runObserved is the command's side: it installs the filter on this
// thread, hands the listener to the observer and becomes the command.
// The thread stays locked: the filter belongs to it, and the command is
// executed from it.
func runObserved(argv []string) int {
	runtime.LockOSThread()
	path, err := exec.LookPath(argv[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "sxh sandbox:", err)
		return 127
	}
	listener, err := installObserveFilter()
	if err != nil {
		// Unobserved: the observer is told and the command runs.
		_, _ = unix.Write(observeFD, []byte("E"+err.Error()))
	} else {
		if err := unix.Sendmsg(observeFD, []byte("F"), unix.UnixRights(listener), nil, 0); err == nil {
			// The observer answers once it holds the listener: from
			// here every observed call waits for it.
			var ack [1]byte
			_, _ = unix.Read(observeFD, ack[:])
		}
		_ = unix.Close(listener)
	}
	_ = unix.Close(observeFD)
	err = syscall.Exec(path, argv, os.Environ())
	fmt.Fprintln(os.Stderr, "sxh sandbox:", err)
	return 126
}

// installObserveFilter installs the filter on the calling thread and
// returns its listener.
func installObserveFilter() (int, error) {
	a, ok := archFilter()
	if !ok {
		return -1, fmt.Errorf("no seccomp filter for %s", runtime.GOARCH)
	}
	prog := observeProgram(a)
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return -1, fmt.Errorf("no_new_privs: %w", err)
	}
	fprog := unix.SockFprog{Len: uint16(len(prog)), Filter: &prog[0]}
	fd, _, e := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_NEW_LISTENER,
		uintptr(unsafe.Pointer(&fprog)))
	if e != 0 {
		return -1, fmt.Errorf("seccomp listener: %w", e)
	}
	return int(fd), nil
}

// runObserve is the observer: it starts the command's side, serves the
// filter's notifications until the command ends, and ends as it did.
func runObserve(sock, tag string, argv []string) int {
	direct := func() int {
		path, err := exec.LookPath(argv[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, "sxh sandbox:", err)
			return 127
		}
		err = syscall.Exec(path, argv, os.Environ())
		fmt.Fprintln(os.Stderr, "sxh sandbox:", err)
		return 126
	}
	self, err := os.Executable()
	if err != nil || !ObserveSupported() {
		return direct()
	}
	conn, err := net.Dial("unix", sock)
	if err != nil {
		return direct()
	}
	out := bufio.NewWriter(conn)
	hello, _ := json.Marshal(map[string]string{"tag": tag})
	_, _ = out.Write(append(hello, '\n'))
	_ = out.Flush()

	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		_ = conn.Close()
		return direct()
	}
	mine, theirs := pair[0], os.NewFile(uintptr(pair[1]), "observe")
	cmd := exec.Command(self, append([]string{observedArg, "--"}, argv...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.ExtraFiles = []*os.File{theirs} // descriptor 3 = observeFD
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "sxh sandbox:", err)
		return 127
	}
	_ = theirs.Close()
	// Signals aimed at the observer belong to the command.
	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	go func() {
		for s := range sigs {
			_ = cmd.Process.Signal(s)
		}
	}()
	if listener, err := receiveListener(mine); err != nil {
		line, _ := json.Marshal(map[string]string{"observe_init_error": err.Error()})
		_, _ = out.Write(append(line, '\n'))
		_ = out.Flush()
	} else {
		go observeLoop(listener, out)
		_, _ = unix.Write(mine, []byte("k"))
	}
	_ = unix.Close(mine)
	err = cmd.Wait()
	_ = conn.Close()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	return 126
}

// receiveListener reads what the command's side sent: the listener, or
// why there is none.
func receiveListener(fd int) (int, error) {
	buf := make([]byte, 512)
	oob := make([]byte, unix.CmsgSpace(4))
	for {
		n, oobn, _, _, err := unix.Recvmsg(fd, buf, oob, unix.MSG_CMSG_CLOEXEC)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return -1, err
		}
		if n == 0 {
			return -1, errors.New("the command's side sent no listener")
		}
		if buf[0] == 'E' {
			return -1, errors.New(string(buf[1:n]))
		}
		msgs, err := unix.ParseSocketControlMessage(oob[:oobn])
		if err != nil || len(msgs) == 0 {
			return -1, errors.New("no descriptor in the listener message")
		}
		fds, err := unix.ParseUnixRights(&msgs[0])
		if err != nil || len(fds) == 0 {
			return -1, errors.New("no descriptor in the listener message")
		}
		return fds[0], nil
	}
}

// seccompNotif and seccompNotifResp are struct seccomp_notif and struct
// seccomp_notif_resp.
type seccompNotif struct {
	id    uint64
	pid   uint32
	flags uint32
	nr    int32
	arch  uint32
	ip    uint64
	args  [6]uint64
}

type seccompNotifResp struct {
	id    uint64
	val   int64
	err   int32
	flags uint32
}

// seccompIoctlNotifIDValid is SECCOMP_IOCTL_NOTIF_ID_VALID.
const seccompIoctlNotifIDValid = 0x40082102

// observeLoop answers every notification with "continue" and reports
// the calls the sandbox's mounts refuse.
func observeLoop(listener int, out *bufio.Writer) {
	calls := map[uint32]observedCall{}
	for _, c := range observedCalls {
		calls[c.nr] = c
	}
	for {
		var req seccompNotif
		if _, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(listener), unix.SECCOMP_IOCTL_NOTIF_RECV, uintptr(unsafe.Pointer(&req))); e != 0 {
			if e == unix.EINTR || e == unix.ENOENT {
				continue
			}
			return
		}
		func() {
			defer func() { _ = recover() }()
			c, ok := calls[uint32(req.nr)]
			if !ok {
				return
			}
			path := observedPath(c, &req)
			if path == "" || !readOnlyAt(path, c.entry) {
				return
			}
			// The task may have ended while its memory was read.
			id := req.id
			if _, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(listener), seccompIoctlNotifIDValid, uintptr(unsafe.Pointer(&id))); e != 0 {
				return
			}
			line, _ := json.Marshal(map[string]any{"syscall": c.name, "pid": req.pid, "path": path})
			_, _ = out.Write(append(line, '\n'))
			_ = out.Flush()
		}()
		resp := seccompNotifResp{id: req.id, flags: unix.SECCOMP_USER_NOTIF_FLAG_CONTINUE}
		_, _, _ = unix.Syscall(unix.SYS_IOCTL, uintptr(listener), unix.SECCOMP_IOCTL_NOTIF_SEND, uintptr(unsafe.Pointer(&resp)))
	}
}

// observedPath is the absolute path a call names ("" when it cannot be
// read).
func observedPath(c observedCall, req *seccompNotif) string {
	pid := strconv.Itoa(int(req.pid))
	p := readString(pid, req.args[c.path])
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) {
		base := "/proc/" + pid + "/cwd"
		if c.dirfd >= 0 {
			if fd := int32(req.args[c.dirfd]); fd != unix.AT_FDCWD {
				base = "/proc/" + pid + "/fd/" + strconv.Itoa(int(fd))
			}
		}
		dir, err := os.Readlink(base)
		if err != nil || !filepath.IsAbs(dir) {
			return ""
		}
		p = filepath.Join(dir, p)
	}
	return filepath.Clean(p)
}

// readString reads a NUL-terminated string of a task's memory.
func readString(pid string, addr uint64) string {
	if addr == 0 {
		return ""
	}
	f, err := os.Open("/proc/" + pid + "/mem")
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, 0, 256)
	chunk := make([]byte, 256)
	for len(buf) < unix.PathMax {
		// Read up to the end of the page: the next one may be unmapped.
		n := len(chunk)
		if room := 4096 - int((addr+uint64(len(buf)))%4096); room < n {
			n = room
		}
		got, err := f.ReadAt(chunk[:n], int64(addr)+int64(len(buf)))
		if got <= 0 {
			return ""
		}
		for i := 0; i < got; i++ {
			if chunk[i] == 0 {
				return string(append(buf, chunk[:i]...))
			}
		}
		buf = append(buf, chunk[:got]...)
		if err != nil {
			return ""
		}
	}
	return ""
}

// readOnlyAt reports whether a write to path is refused by a read-only
// mount: the file's own when it exists and the call writes the file,
// else that of the nearest existing directory above it.
func readOnlyAt(path string, entry bool) bool {
	p := path
	if entry {
		p = filepath.Dir(p)
	}
	for {
		var st unix.Statfs_t
		err := unix.Statfs(p, &st)
		if err == nil {
			return st.Flags&unix.ST_RDONLY != 0
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}
}
