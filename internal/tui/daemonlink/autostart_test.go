package daemonlink

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A daemon that accepts the connection but answers slowly is busy, not
// unreachable: the launcher says so instead of blaming the socket path
// (seen live at load 90, where the old 2s budget covered dial and answer).
func TestPingBusyDaemonIsNotUnreachable(t *testing.T) {
	old := pingAnswer
	pingAnswer = 200 * time.Millisecond
	defer func() { pingAnswer = old }()

	dir, err := os.MkdirTemp("", "sxp") // short: unix socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(io.Discard, c) }() // reads, never answers
		}
	}()

	if err := ping(context.Background(), sock, "t"); !errors.Is(err, ErrDaemonBusy) {
		t.Fatalf("ping = %v, want ErrDaemonBusy", err)
	}
	err = EnsureDaemon(context.Background(), AutostartOptions{Socket: sock, ClientID: "t", Disabled: true, DataDir: dir})
	var se *StartError
	if !errors.As(err, &se) || !strings.Contains(err.Error(), "not answering") || strings.Contains(err.Error(), "permissions") {
		t.Fatalf("EnsureDaemon = %v", err)
	}
}

func TestVersionLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.1.0", "0.2.0", true}, {"0.2.0", "0.1.9", false}, {"1.2.3", "1.2.3", false},
		{"v1.2.3", "1.2.4-rc1", true}, {"dev", "0.2.0", false}, {"0.2.0", "", false}, {"1.10.0", "1.9.0", false},
	} {
		if got := versionLess(c.a, c.b); got != c.want {
			t.Errorf("versionLess(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
