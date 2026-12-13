package application

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/autofixpr"
)

// OWN-040: the pull-request watcher is a process of sxh's own, so it
// starts under the corporate launcher, and is not started when the
// launcher cannot be used.
func TestAutofixWatcherUnderProcessWrapper(t *testing.T) {
	launcher := filepath.Join(t.TempDir(), "launch")
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\nexec \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CODE_PROCESS_WRAPPER", "")
	t.Setenv("SXH_PROCESS_WRAPPER", "")
	plain, err := autofixWatcherArgv("o/r", 7)
	if err != nil || plain[0] != exe || plain[1] != autofixpr.Command {
		t.Fatalf("no launcher: %q, %v", plain, err)
	}
	t.Setenv("CLAUDE_CODE_PROCESS_WRAPPER", launcher+" --zone bg")
	got, err := autofixWatcherArgv("o/r", 7)
	if err != nil || len(got) != len(plain)+3 || got[0] != launcher || got[1] != "--zone" || got[2] != "bg" || got[3] != exe || got[4] != autofixpr.Command {
		t.Fatalf("under the launcher: %q, %v", got, err)
	}
	t.Setenv("CLAUDE_CODE_PROCESS_WRAPPER", "launch")
	if _, err := autofixWatcherArgv("o/r", 7); err == nil || err.Error() != "CLAUDE_CODE_PROCESS_WRAPPER: the launcher must be an absolute path, not a bare name resolved via PATH" {
		t.Fatalf("misconfigured: %v", err)
	}
}
