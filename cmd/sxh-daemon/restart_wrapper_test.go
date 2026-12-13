package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// OWN-040: the successor of a restarting daemon starts under the
// corporate launcher; a launcher that cannot be used refuses the
// restart with Claude Code's text, and the daemon keeps serving.
func TestSuccessorUnderProcessWrapper(t *testing.T) {
	launcher := filepath.Join(t.TempDir(), "launch")
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\nexec \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SXH_PROCESS_WRAPPER", "")
	t.Setenv("CLAUDE_CODE_PROCESS_WRAPPER", "")
	args := []string{"-socket", "/run/s.sock"}
	if got, err := successorArgv("/opt/sxh-daemon", args); err != nil || !reflect.DeepEqual(got, []string{"/opt/sxh-daemon", "-socket", "/run/s.sock"}) {
		t.Fatalf("no launcher: %q, %v", got, err)
	}
	t.Setenv("CLAUDE_CODE_PROCESS_WRAPPER", `["`+launcher+`", "--zone", "bg"]`)
	if got, err := successorArgv("/opt/sxh-daemon", args); err != nil || !reflect.DeepEqual(got, []string{launcher, "--zone", "bg", "/opt/sxh-daemon", "-socket", "/run/s.sock"}) {
		t.Fatalf("under the launcher: %q, %v", got, err)
	}
	if err := os.Remove(launcher); err != nil {
		t.Fatal(err)
	}
	want := "CLAUDE_CODE_PROCESS_WRAPPER: launcher `" + launcher + "` was deleted or is not executable — restore it (or fix the setting), then retry; this session was left running"
	if _, err := successorArgv("/opt/sxh-daemon", args); err == nil || err.Error() != want {
		t.Fatalf("deleted launcher: %v", err)
	}
}
