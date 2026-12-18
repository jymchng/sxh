package main

import (
	"io"
	"os"
	"testing"
	"time"

	"github.com/creack/pty"
)

// Claude Code has no daemon to wait for: its trust dialog and welcome
// screen start on an empty first row (2.1.351, harness screens). The
// "Starting sxh-daemon…" row is erased once the daemon runs, on a
// terminal only.
func TestEraseProgressRows(t *testing.T) {
	ptm, tty, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	defer ptm.Close()
	defer tty.Close()
	eraseProgressRows(tty, 1)
	buf := make([]byte, 64)
	_ = ptm.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _ := ptm.Read(buf)
	if got := string(buf[:n]); got != "\x1b[1A\r\x1b[2K" {
		t.Fatalf("terminal: %q", got)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	eraseProgressRows(w, 1)
	w.Close()
	if b, _ := io.ReadAll(r); len(b) != 0 {
		t.Fatalf("a pipe gets nothing: %q", b)
	}
}
