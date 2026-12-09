package server_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/pkg/client"
)

// Review C item 16: Claude Code's Bash variables are read from the
// session's environment (the settings' env): BASH_MAX_OUTPUT_LENGTH is
// the output limit while bashOutputMaxChars is not set,
// BASH_DEFAULT_TIMEOUT_MS the default timeout, and
// CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR puts the working directory
// back after every command.
func TestBashEnvVariables(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	configure := func(settings map[string]any) {
		t.Helper()
		if _, err := e.c.SessionAttach(ctx, e.sid, "approver"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Settings: settings}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.c.SessionAttach(ctx, e.sid, "controller"); err != nil {
			t.Fatal(err)
		}
	}
	if out := e.run("seq 1 2000"); strings.Contains(out, "<persisted-output>") {
		t.Fatalf("default limit saved %d characters", len(out))
	}
	configure(map[string]any{"env": map[string]any{"BASH_MAX_OUTPUT_LENGTH": "5000"}})
	if out := e.run("seq 1 2000"); !strings.HasPrefix(out, "\n<persisted-output>\nOutput too large (") {
		t.Fatalf("8893 characters were not saved under BASH_MAX_OUTPUT_LENGTH=5000: %.120q", out)
	}
	// The setting replaces the variable.
	configure(map[string]any{"bashOutputMaxChars": 20000, "env": map[string]any{"BASH_MAX_OUTPUT_LENGTH": "5000"}})
	if out := e.run("seq 1 2000"); strings.Contains(out, "<persisted-output>") {
		t.Fatalf("bashOutputMaxChars 20000 did not replace the variable: %.120q", out)
	}

	configure(map[string]any{"env": map[string]any{"BASH_DEFAULT_TIMEOUT_MS": "700", "BASH_MAX_TIMEOUT_MS": "100"}})
	if out := e.run("sleep 5; echo late"); strings.Contains(out, "late") || !strings.Contains(out, "timed out") {
		t.Fatalf("BASH_DEFAULT_TIMEOUT_MS=700 did not stop sleep 5: %q", out)
	}

	configure(map[string]any{"env": map[string]any{"CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR": "1"}})
	home := strings.TrimSpace(e.run("pwd"))
	if out := e.run("mkdir -p sub && cd sub && pwd"); !strings.Contains(out, "/sub") {
		t.Fatalf("cd sub: %q", out)
	}
	if out := strings.TrimSpace(e.run("pwd")); out != home {
		t.Fatalf("the working directory stayed at %q, want the project %q", out, home)
	}
}
