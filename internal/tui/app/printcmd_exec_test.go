package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// TestCommandRunHandsTheTerminalToTheEditor (OWN-053): a command that
// runs an editor (/keybindings) stops with Exec set; RunExec runs the
// editor (a fake EDITOR script here) and ExecDone finishes the command
// as the terminal UI does, with its record.
func TestCommandRunHandsTheTerminalToTheEditor(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "editor.log")
	script := filepath.Join(dir, "fake-editor")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$1\" >> "+log+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", script)
	fake := daemonlink.NewFake()
	fake.Caps = daemonlink.CapabilitiesFrom("0.0.0-fake", nil, []string{"durable_events", "local_commands"})
	fake.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1", Status: "ACTIVE"}}
	fake.Respond("session.record_local_command", map[string]any{"item_id": "lc1"})
	keys := filepath.Join(dir, "keybindings.json")
	o := Options{Link: fake, Caps: fake.Caps, Role: daemonlink.RoleController, Snapshot: fake.Snap,
		Term: term.Caps{Glyphs: term.Unicode}, KeysPath: keys, Linear: true}
	r, out := StartCommand(context.Background(), o, "keybindings", "")
	defer r.Close()
	if !out.Exec || out.Recorded {
		t.Fatalf("outcome before the editor %+v", out)
	}
	if err := r.RunExec(nil, io.Discard, io.Discard); err != nil {
		t.Fatalf("editor: %v", err)
	}
	if b, _ := os.ReadFile(log); strings.TrimSpace(string(b)) != keys {
		t.Fatalf("the editor got %q, want %q", b, keys)
	}
	out = r.ExecDone(nil)
	if out.Exec || !out.Recorded || !strings.Contains(out.Output, "Opened in your editor") {
		t.Fatalf("outcome after the editor %+v", out)
	}
	if rec := fake.CallsTo("session.record_local_command"); len(rec) != 1 || rec[0].Args[0].(map[string]any)["command"] != "keybindings" {
		t.Fatalf("records %v", rec)
	}
}
