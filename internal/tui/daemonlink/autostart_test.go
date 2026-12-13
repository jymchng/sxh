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

// A spawned daemon whose process is still alive past Wait is still
// starting: the launcher says so once and waits on, up to startCap; one
// that exits fails at once (harness report: the 5 s limit failed twice
// on a loaded machine).
func TestAutostartWaitsForAliveDaemon(t *testing.T) {
	old := startCap
	startCap = 1200 * time.Millisecond
	defer func() { startCap = old }()
	dir, err := os.MkdirTemp("", "sxa")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	script := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	sock := filepath.Join(dir, "s.sock")

	var progress []string
	begin := time.Now()
	err = EnsureDaemon(context.Background(), AutostartOptions{Socket: sock, ClientID: "t", DataDir: dir,
		Binary: script("slow", "exec sleep 30"), Wait: 200 * time.Millisecond,
		Progress: func(m string) { progress = append(progress, m) }})
	took := time.Since(begin)
	if err == nil || !strings.Contains(err.Error(), "within 1.2s") || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("slow daemon: %v", err)
	}
	if took < time.Second {
		t.Fatalf("gave up after %s, before the cap", took)
	}
	if len(progress) != 2 || !strings.Contains(progress[1], "still starting") {
		t.Fatalf("progress = %q", progress)
	}

	begin = time.Now()
	err = EnsureDaemon(context.Background(), AutostartOptions{Socket: sock, ClientID: "t", DataDir: dir,
		Binary: script("dies", "exit 1"), Wait: 200 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "exited during start-up") || time.Since(begin) > time.Second {
		t.Fatalf("exiting daemon: %v after %s", err, time.Since(begin))
	}
}

// OWN-040: sxh-daemon is started under the corporate launcher
// (processWrapper setting, CLAUDE_CODE_PROCESS_WRAPPER); a launcher that
// cannot be used refuses the start instead of running it unwrapped.
func TestSpawnUnderProcessWrapper(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "argv")
	launcher := filepath.Join(dir, "launch")
	// The launcher records its arguments and does not start the daemon.
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > "+out+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SXH_PROCESS_WRAPPER", "")
	t.Setenv("CLAUDE_CODE_PROCESS_WRAPPER", "")
	sock := filepath.Join(dir, "s.sock")
	o := AutostartOptions{Socket: sock, ClientID: "t", Binary: "/opt/sxh/sxh-daemon", Wait: 200 * time.Millisecond,
		ProcessWrapper: launcher + " --zone bg"}
	err := EnsureDaemon(context.Background(), o)
	if err == nil {
		t.Fatal("the fake launcher started no daemon, yet EnsureDaemon succeeded")
	}
	deadline := time.Now().Add(10 * time.Second)
	var got []byte
	for time.Now().Before(deadline) {
		if got, _ = os.ReadFile(out); len(got) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if want := "--zone\nbg\n/opt/sxh/sxh-daemon\n-socket\n" + sock + "\n"; string(got) != want {
		t.Fatalf("launcher arguments:\n%s\nwant:\n%s", got, want)
	}

	// A launcher that is gone: sxh-daemon is not started unwrapped.
	if err := os.Remove(launcher); err != nil {
		t.Fatal(err)
	}
	err = EnsureDaemon(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), "CLAUDE_CODE_PROCESS_WRAPPER: launcher `"+launcher+"` was deleted or is not executable — restore it (or fix the setting); background sessions are not started unwrapped") {
		t.Fatalf("missing launcher: %v", err)
	}
}
