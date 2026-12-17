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
	// Since Claude Code 2.1.349 a leading sleep is no longer stopped:
	// it moves to the background at the timeout like any command.
	if out := e.run("sleep 5; echo late"); strings.Contains(out, "late") || !strings.Contains(out, "did not complete within its 1s timeout and was moved to the background") {
		t.Fatalf("BASH_DEFAULT_TIMEOUT_MS=700 did not end the wait for sleep 5: %q", out)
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

// CFG-01 (stored keys): crossSessionInbound of the receiving session.
// refuse turns a message from another session away; hold queues it
// without waking the model; unset delivers as before.
func TestCrossSessionInbound(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	other, err := e.c.SessionCreate(ctx, "peer", e.ws, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionAttach(ctx, other["id"].(string), "controller"); err != nil {
		t.Fatal(err)
	}
	configure := func(settings map[string]any) {
		t.Helper()
		if _, err := e.c.SessionAttach(ctx, e.sid, "approver"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Settings: settings}); err != nil {
			t.Fatal(err)
		}
	}
	wake := true
	send := func(text string) (*client.SendMessageResult, error) {
		return e.c.SendMessage(ctx, e.sid, text, client.SendMessageOptions{FromSessionID: other["id"].(string), Wake: &wake})
	}
	configure(map[string]any{"crossSessionInbound": "refuse"})
	if _, err := send("one"); err == nil || !strings.Contains(err.Error(), "crossSessionInbound: refuse") {
		t.Fatalf("refuse: %v", err)
	}
	configure(map[string]any{"crossSessionInbound": "hold"})
	res, err := send("two")
	if err != nil || res.Outcome != "queued" || res.TurnID != "" {
		t.Fatalf("hold: %+v, %v", res, err)
	}
}
