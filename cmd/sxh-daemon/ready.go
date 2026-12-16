package main

import (
	"os"
	"strconv"
	"syscall"
)

// readyFDEnv names the descriptor of the readiness pipe a client that
// starts the daemon passes (internal/tui/daemonlink/autostart.go,
// PERF-BOOT-04): the daemon writes one byte to it once its control
// socket listens, so the client does not poll the socket. A daemon that
// fails closes it unwritten (it exits). Without the variable nothing
// changes: the client falls back to polling.
const readyFDEnv = "SXH_DAEMON_READY_FD"

// takeReadyPipe returns the readiness pipe, or nil. The variable is
// removed and the descriptor marked close-on-exec at once, so no process
// the daemon starts (MCP servers, shells, its own restart) holds it.
func takeReadyPipe() *os.File {
	v, ok := os.LookupEnv(readyFDEnv)
	if !ok {
		return nil
	}
	_ = os.Unsetenv(readyFDEnv)
	fd, err := strconv.Atoi(v)
	if err != nil || fd < 3 {
		return nil
	}
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFIFO {
		return nil // not a pipe: not ours to write
	}
	syscall.CloseOnExec(fd)
	return os.NewFile(uintptr(fd), "ready")
}

// signalReady reports the daemon ready on the pipe and closes it.
func signalReady(f *os.File) {
	if f == nil {
		return
	}
	_, _ = f.Write([]byte{'1'})
	_ = f.Close()
}
