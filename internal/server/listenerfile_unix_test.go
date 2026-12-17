//go:build unix

package server

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// listenerNonblocking reports whether the listener's descriptor is in
// non-blocking mode (O_NONBLOCK, a flag of the open file description its
// duplicates share).
func listenerNonblocking(t *testing.T, ul *net.UnixListener) bool {
	t.Helper()
	rc, err := ul.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var flags int
	var ferr error
	if err := rc.Control(func(fd uintptr) { flags, ferr = unix.FcntlInt(fd, unix.F_GETFL, 0) }); err != nil {
		t.Fatal(err)
	}
	if ferr != nil {
		t.Fatal(ferr)
	}
	return flags&unix.O_NONBLOCK != 0
}

// A restart hands the control socket's listener to the successor as
// ListenerFile's file, and os.StartProcess calls its Fd. That must not
// put this daemon's listener in blocking mode: its accept goroutine
// would block in accept(2) once the successor took a connection it was
// woken for, and Handoff, closing the listener, would wait for it
// forever (the old daemon never exited, SIGTERM or not).
func TestListenerFileKeepsListenerNonblocking(t *testing.T) {
	dir, err := os.MkdirTemp("", "lf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "d.sock")
	ul, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	tr := NewUnixTransport(nil, path)
	if err := tr.StartListener(ul); err != nil {
		t.Fatal(err)
	}
	if !listenerNonblocking(t, ul) {
		t.Fatal("the listener is blocking before the handover")
	}
	f, err := tr.ListenerFile()
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Fd() // as os.StartProcess does for ExtraFiles
	if !listenerNonblocking(t, ul) {
		t.Error("the listener became blocking once the handed-over file's Fd was taken")
	}
	// The duplicate is usable as the successor uses it.
	ln, err := net.FileListener(f)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	_ = ln.Close()

	done := make(chan error, 1)
	go func() { done <- tr.Handoff(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Handoff did not return")
	}
}
