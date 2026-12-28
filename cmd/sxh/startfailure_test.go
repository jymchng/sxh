package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// A daemon that refused its settings while starting: the user is told
// the daemon's reason, not only where its log is.
func TestStartFailureNamesTheDaemonsReason(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "daemon.log")
	old := "sxh-daemon: an older failure\n"
	now := `{"level":"INFO","msg":"starting"}` + "\nsxh-daemon: config: /h/.sxh/settings.json: sandbox.enabled: must be true or false, not a string\n"
	if err := os.WriteFile(log, []byte(old+now), 0o600); err != nil {
		t.Fatal(err)
	}
	se := &daemonlink.StartError{Err: errors.New("sxh-daemon exited during start-up"), Hint: "See " + log, Log: log}
	got := startFailure(se, int64(len(old)))
	want := "sxh-daemon exited during start-up:\nconfig: /h/.sxh/settings.json: sandbox.enabled: must be true or false, not a string\nSee " + log
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	// Nothing written by this start: the error as it was.
	if got := startFailure(se, int64(len(old+now))); got != se.Error() {
		t.Fatalf("got %q", got)
	}
	if got := startFailure(errors.New("x"), 0); got != "x" {
		t.Fatalf("got %q", got)
	}
	if strings.Contains(startFailure(se, 1<<20), "older") == false {
		t.Fatal("a replaced log is read from its start")
	}
}
