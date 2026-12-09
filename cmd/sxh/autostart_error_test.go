package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ARCH-09: with no sxh-daemon listening and --no-autostart, sxh prints an
// actionable error (the socket path, how to start sxh-daemon) and exits 1
// before it takes the terminal (nothing but the message is written).
func TestNoAutostartErrorExitsBeforeTheTerminal(t *testing.T) {
	if os.Getenv("SXH_LAUNCH_HELPER") == "1" {
		os.Exit(run(strings.Split(os.Getenv("SXH_LAUNCH_ARGS"), "\x1f")))
	}
	dir := t.TempDir()
	socket := filepath.Join(dir, "none.sock")
	cmd := exec.Command(os.Args[0], "-test.run=^TestNoAutostartErrorExitsBeforeTheTerminal$")
	cmd.Env = append(os.Environ(), "SXH_LAUNCH_HELPER=1", "HOME="+dir, "SXH_CONFIG_DIR="+filepath.Join(dir, ".sxh"),
		"SXH_LAUNCH_ARGS="+strings.Join([]string{"--no-autostart", "--socket", socket}, "\x1f"))
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	ee, ok := err.(*exec.ExitError)
	if !ok || ee.ExitCode() != exitError {
		t.Fatalf("exit: %v\nstderr: %s", err, stderr.String())
	}
	msg := stderr.String()
	for _, want := range []string{"sxh: sxh-daemon is not running (" + socket + ")", "Start it with `sxh daemon start`, or drop --no-autostart."} {
		if !strings.Contains(msg, want) {
			t.Errorf("stderr lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(stdout.String()+msg, "\x1b[") {
		t.Errorf("the terminal was touched:\n%q\n%q", stdout.String(), msg)
	}
}
