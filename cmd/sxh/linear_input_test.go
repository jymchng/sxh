//go:build unix

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// TestLinearInputPausesForTheEditor (OWN-053): on a terminal the input
// reader stops reading while paused (the editor gets the keys) and reads
// again after Resume.
func TestLinearInputPausesForTheEditor(t *testing.T) {
	ptm, tty, err := pty.Open()
	if err != nil {
		t.Skipf("pty: %v", err)
	}
	defer ptm.Close()
	defer tty.Close()
	in, ok := linearInput(tty).(inputPauser)
	if !ok {
		t.Fatal("a terminal is not read through a pausable reader")
	}
	defer in.Close()
	got := make(chan string, 4)
	go func() {
		b := make([]byte, 64)
		for {
			n, err := in.Read(b)
			if n > 0 {
				got <- string(b[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	_, _ = io.WriteString(ptm, "one\n")
	if s := <-got; s != "one\n" {
		t.Fatalf("read %q", s)
	}
	in.Pause()
	_, _ = io.WriteString(ptm, "for the editor\n")
	select {
	case s := <-got:
		t.Fatalf("read %q while paused", s)
	case <-time.After(300 * time.Millisecond):
	}
	// The editor reads the terminal itself, blocking.
	b := make([]byte, 64)
	n, _ := in.Terminal().Read(b)
	if string(b[:n]) != "for the editor\n" {
		t.Fatalf("the editor read %q", b[:n])
	}
	in.Resume()
	_, _ = io.WriteString(ptm, "two\n")
	select {
	case s := <-got:
		if s != "two\n" {
			t.Fatalf("read %q after Resume", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing read after Resume")
	}
}

// TestLinearKeybindingsOpensTheEditor (OWN-053): /keybindings runs the
// editor on keybindings.json, as Claude Code's screen-reader mode does,
// and records what the terminal UI records once it exits.
func TestLinearKeybindingsOpensTheEditor(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(dir, "cfg"))
	log := filepath.Join(dir, "editor.log")
	script := filepath.Join(dir, "fake-editor")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$1\" >> "+log+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", script)
	fake := daemonlink.NewFake()
	fake.Caps = daemonlink.CapabilitiesFrom("0.0.0-fake", nil, []string{"durable_events", "local_commands"})
	fake.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1", Name: "keys", Status: "ACTIVE"}}
	fake.Respond("session.record_local_command", map[string]any{"item_id": "lc1"})
	in, typing := io.Pipe()
	out := &syncBuf{}
	code := make(chan int, 1)
	go func() {
		code <- runLinearWith(t.Context(), fake, "ses-1", daemonlink.RoleApprover, term.Caps{Linear: true, LinearReason: "pipe"}, in, out, nil)
	}()
	waitFor(t, "stream", fake.Streaming)
	_, _ = io.WriteString(typing, "/keybindings\n")
	deadline := time.Now().Add(20 * time.Second)
	for len(fake.CallsTo("session.record_local_command")) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("no record:\n%s", out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	want := filepath.Join(dir, "cfg", "keybindings.json")
	if b, _ := os.ReadFile(log); strings.TrimSpace(string(b)) != want {
		t.Fatalf("the editor got %q, want %q", b, want)
	}
	rec := fake.CallsTo("session.record_local_command")[0].Args[0].(map[string]any)
	if rec["command"] != "keybindings" || !strings.Contains(rec["stdout"].(string), "Opened in your editor") {
		t.Fatalf("record %v", rec)
	}
	if !strings.Contains(out.String(), "status: the editor has the terminal") || strings.Contains(out.String(), "isn't available in linear mode") {
		t.Fatalf("output:\n%s", out.String())
	}
	_ = typing.Close()
	select {
	case <-code:
	case <-time.After(20 * time.Second):
		t.Fatalf("linear mode did not exit:\n%s", out.String())
	}
}
