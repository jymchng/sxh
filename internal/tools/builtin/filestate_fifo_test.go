//go:build unix

package builtin

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A command that read a named pipe or a device to a point is not
// followed by a read of the same path: nobody writes into the pipe any
// more, and the device has no end. The call never ended (OWN-122, found
// with `cat p` of a pipe).
func TestShellReadLeavesPipesAndDevicesAlone(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "p"), 0o600); err != nil {
		t.Skip(err)
	}
	done := make(chan struct{})
	go func() {
		noteShellRead("ses_fifo", "cat p", dir)
		noteShellRead("ses_fifo", "head -5 /dev/zero", dir)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still reading")
	}
}
