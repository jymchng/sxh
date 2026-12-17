//go:build unix

package server

import (
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// dupListener duplicates a listening socket's descriptor (close-on-exec)
// for a successor daemon to inherit, leaving it non-blocking.
//
// ul.File() would not do: the file it returns puts the descriptor in
// blocking mode once its Fd method is called, and os.StartProcess calls
// Fd on every file passed to the successor. O_NONBLOCK belongs to the
// open file description, which the duplicate shares with this daemon's
// listener, so the listener became blocking too: its accept goroutine,
// woken for a connection the successor accepted first, then blocked in
// accept(2) for good, and closing the listener at the end of the
// handover waited for that accept forever: the daemon never exited, and
// SIGTERM, received after its stop had begun, did not end it either.
// A file from os.NewFile keeps a non-blocking descriptor as it is.
func dupListener(ul *net.UnixListener, name string) (*os.File, error) {
	rc, err := ul.SyscallConn()
	if err != nil {
		return nil, err
	}
	fd, derr := -1, error(nil)
	if err := rc.Control(func(s uintptr) {
		fd, derr = unix.FcntlInt(s, unix.F_DUPFD_CLOEXEC, 0)
	}); err != nil {
		return nil, err
	}
	if derr != nil {
		return nil, os.NewSyscallError("fcntl", derr)
	}
	return os.NewFile(uintptr(fd), name), nil
}
