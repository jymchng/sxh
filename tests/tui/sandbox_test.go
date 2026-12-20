package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/sandbox"
	"github.com/sxh-io/sxh/tests/tui/harness"
)

// sandboxFixture starts a daemon whose Bash calls run in the command
// sandbox without a prompt (sandbox.auto_allow). The scenarios need the
// sandbox of this machine (bubblewrap on Linux).
func sandboxFixture(t *testing.T) *fixture {
	t.Helper()
	if b := sandbox.New(context.Background(), sandbox.Options{}); !b.Available() {
		t.Skipf("no command sandbox on this machine: %v", b.Status().Errors)
	}
	return newFixture(t, harness.DaemonOptions{
		Rules:  []harness.Rule{harness.Ask("Bash")},
		Config: map[string]any{"sandbox": map[string]any{"enabled": true, "autoAllowBashIfSandboxed": true}},
	})
}

// sandboxWait bounds the waits on a sandboxed command: bubblewrap and
// the proxy start with it, which takes seconds on a loaded machine.
const sandboxWait = 30 * time.Second

// Claude Code 2.1.349 (D349-43; the card's layout is inferred from the
// 2.1.351 string table, not captured): a sandboxed command that tries a
// host nobody allowed fails at once, with no question mid-command; the
// notice "⧈ Sandbox blocked 1 operation" shows, and after the turn a
// card above the prompt asks "Allow network request" with the host and
// "Do you want to allow this connection?". Ctrl+X O allows the host for
// the session, Ctrl+X Y always (Claude Code's WebFetch(domain:<host>)
// rule in the project's local settings); Claude is told and goes on.
func TestSandboxHostPrompt(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	run := func(t *testing.T, key rune, toast string) *fixture {
		f := sandboxFixture(t)
		// "Always" writes the project's local settings, which count in a
		// trusted folder only.
		f.do("workspace.trust.set", map[string]any{"path": f.workspace, "trusted": true})
		term := f.start(normal)
		submit(term, "e2e sandbox net")
		term.WaitFor("⧈ Sandbox blocked 1 operation · ctrl+o for details · /sandbox to disable", sandboxWait)
		term.WaitFlat("Sandbox-net-follow-up-marker.", sandboxWait)
		s := term.WaitFor(harness.All("Allow network request", "Host: 127.0.0.1", "Do you want to allow this connection?",
			"ctrl+x o allow for this session · ctrl+x y always allow in this project"), sandboxWait)
		if s.Contains("Network request outside of sandbox") {
			t.Fatalf("asked mid-command:\n%s", s.Framed())
		}
		term.Checkpoint("sandbox-network-card")
		term.Send(harness.KeyCtrlX)
		term.Type(string(key))
		term.WaitFor(toast, sandboxWait)
		term.WaitFlat("Sandbox-net-retried-marker.", sandboxWait)
		if s := waitIdle(term); s.Contains("Do you want to allow this connection?") {
			t.Fatalf("the card stayed after the answer:\n%s", s.Framed())
		}
		return f
	}
	t.Run("session", func(t *testing.T) { run(t, 'o', "Allowed for this session.") })
	t.Run("always", func(t *testing.T) {
		f := run(t, 'y', "Saved a rule for this project.")
		raw, err := os.ReadFile(filepath.Join(f.workspace, ".sxh", "settings.local.json"))
		if err != nil || !strings.Contains(string(raw), `"WebFetch(domain:127.0.0.1)"`) {
			t.Fatalf("settings.local.json: %s %v", raw, err)
		}
	})
}

// A file write the sandbox refuses shows the command's own error, and no
// "Sandbox blocked" notice: Claude Code 2.1.351's Linux sandbox reports
// no refused file operation (live, TUI: docs/cc-parity/captures/
// cc-2.1.351/sandbox/NOTES.md). The monitor of refused writes keeps
// them for sandbox.status.
func TestSandboxRefusedWriteNotice(t *testing.T) {
	f := sandboxFixture(t)
	term := f.start(normal)
	submit(term, "e2e sandbox write")
	s := term.WaitFlat("Sandbox-write-follow-up-marker.", sandboxWait)
	if s.Contains("Sandbox blocked") {
		t.Fatalf("a refused write is announced:\n%s", s.Framed())
	}
	waitIdle(term)
	if s := term.Screen(); s.Contains("Sandbox blocked") {
		t.Fatalf("a refused write is announced:\n%s", s.Framed())
	}
}
