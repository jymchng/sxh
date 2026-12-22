package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
)

// startStuckDaemon starts this test binary as a daemon whose stop hangs
// (a module's Close never returns) and waits until it is ready. Its log
// is a file, read while it runs.
func startStuckDaemon(t *testing.T, shutdownTimeout string) (*exec.Cmd, *daemonEnv, func() string) {
	t.Helper()
	e := newDaemonEnv(t, "info")
	d := e.command(os.Args[0], stuckCloseEnv+"=1", "SXH_SHUTDOWN_TIMEOUT="+shutdownTimeout)
	logPath := filepath.Join(e.dir, "d.log")
	f, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	d.Stdout, d.Stderr = f, f
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	log := func() string {
		raw, _ := os.ReadFile(logPath)
		return string(raw)
	}
	waitFor(t, d, log, "daemon ready", func() bool { return exists(config.PIDPath(e.sock)) })
	return d, e, log
}

// forcedStop checks the log and exit of a stop the daemon had to end:
// exit status 1, "shutdown did not finish" with cause and the stuck
// goroutine, no "sxh daemon stopped", the pid file removed.
func forcedStop(t *testing.T, err error, e *daemonEnv, log, cause string) {
	t.Helper()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Errorf("exit: %v, want status 1\n%s", err, log)
	}
	at := strings.Index(log, `"msg":"shutdown did not finish; exiting"`)
	if at < 0 {
		t.Fatalf("no forced stop in the log:\n%s", log)
	}
	line := log[at:]
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	for _, want := range []string{`"reason":"signal"`, `"cause":"` + cause, `stuckCloseModule`} {
		if !strings.Contains(line, want) {
			t.Errorf("the forced stop's log line lacks %s:\n%s", want, line)
		}
	}
	if strings.Contains(log, `"msg":"sxh daemon stopped"`) {
		t.Errorf("a forced stop logged a clean one:\n%s", log)
	}
	if exists(config.PIDPath(e.sock)) {
		t.Error("the pid file is left")
	}
}

// doc.go: a stop is bounded by shutdown_timeout. A stop step that does
// not honour its deadline (here a module's Close) no longer keeps the
// daemon running: it exits shutdown_timeout + stopGrace after SIGTERM.
func TestStopBoundedWhenShutdownHangs(t *testing.T) {
	d, e, log := startStuckDaemon(t, "1s")
	start := time.Now()
	_ = d.Process.Signal(syscall.SIGTERM)
	err := waitExit(t, d, log, "", 30*time.Second)
	if took := time.Since(start); took < time.Second+stopGrace-500*time.Millisecond {
		t.Errorf("forced after %s, before shutdown_timeout + stopGrace", took)
	}
	forcedStop(t, err, e, log(), "timeout")
}

// A second SIGTERM during a stop that hangs ends the daemon at once
// (the first one, taken by the stop, used to leave it running: SIGTERM
// then did nothing).
func TestSecondSignalEndsAHungStop(t *testing.T) {
	d, e, log := startStuckDaemon(t, "60s")
	_ = d.Process.Signal(syscall.SIGTERM)
	// Not at "shutting down": the steps before the stuck Close still run
	// then, and the forced stop would name one of them.
	waitFor(t, d, log, "stop hung", func() bool { return strings.Contains(log(), stuckCloseMark) })
	_ = d.Process.Signal(syscall.SIGTERM)
	err := waitExit(t, d, log, "", 20*time.Second)
	forcedStop(t, err, e, log(), "second signal")
}
