package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// OWN-122, Claude Code 2.1.358 (live): `claude attach <id>` with no
// background service running starts it and opens the session. `sxh
// attach` starts sxh-daemon before it looks the session up; before, it
// answered `No session matching` whenever no daemon ran. --no-autostart
// keeps the daemon off.
func TestAttachStartsTheDaemon(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sock := filepath.Join(t.TempDir(), "d.sock")
	var got []daemonlink.AutostartOptions
	old := ensureDaemon
	ensureDaemon = func(_ context.Context, o daemonlink.AutostartOptions) error { got = append(got, o); return nil }
	defer func() { ensureDaemon = old }()

	startDaemonForAttach(&options{socket: sock})
	if len(got) != 1 || got[0].Socket != sock || got[0].Disabled || !got[0].Upgrade || got[0].DataDir == "" {
		t.Fatalf("daemon start: %+v", got)
	}
	startDaemonForAttach(&options{socket: sock, noAutostart: true})
	if len(got) != 1 {
		t.Fatalf("--no-autostart started a daemon: %+v", got)
	}
}
