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

// The sandbox proxy asks about a host off the allow list, as Claude Code
// 2.1.339: "Network request outside of sandbox", the host, "Do you want
// to allow this connection?" and three answers. A refusal (Esc or
// "No") refuses the connection only: the command goes on with the
// connection refused, the turn too, and the notice "⧈ Sandbox blocked
// 1 operation · ctrl+o for details · /sandbox to disable" shows.
func TestSandboxHostPrompt(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	// ask runs the scenario up to the host prompt.
	ask := func(t *testing.T) (*fixture, *harness.Term, string) {
		f := sandboxFixture(t)
		// "Don't ask again" writes the project's local settings, which
		// count in a trusted folder only.
		f.do("workspace.trust.set", map[string]any{"path": f.workspace, "trusted": true})
		term := f.start(normal)
		submit(term, "e2e sandbox net")
		s := term.WaitFor(harness.All("Network request outside of sandbox", "Host: 127.0.0.1", "Do you want to allow this connection?",
			"❯ 1. Yes", "2. Yes, and don't ask again for 127.0.0.1", "3. No, and tell sxh what to do differently (esc)",
			"enter to confirm · esc to cancel"), sandboxWait)
		if s.Contains("SandboxNetworkAccess") || s.Contains("tab to amend") {
			t.Fatalf("the prompt names the synthetic tool or offers a comment:\n%s", s.Framed())
		}
		id := f.sessionID()
		f.pendingApproval(id)
		return f, term, id
	}
	// finish waits for the turn to go on and complete.
	finish := func(t *testing.T, f *fixture, term *harness.Term, id string) harness.Screen {
		term.WaitFlat("Sandbox-net-follow-up-marker.", sandboxWait)
		s := waitIdle(term)
		if s.Contains("Did not run") || s.Contains("Interrupted") {
			t.Fatalf("the answer stopped the command:\n%s", s.Framed())
		}
		eventually(t, "the turn to complete", func() bool {
			st := f.turnStatuses(id)
			return len(st) > 0 && st[len(st)-1] == "COMPLETED"
		})
		return s
	}
	// refuse answers with key (a harness.Key) or typed text.
	refuse := func(t *testing.T, key any) {
		f, term, id := ask(t)
		term.Checkpoint("sandbox-host-prompt")
		if k, ok := key.(harness.Key); ok {
			term.Send(k)
		} else {
			term.Type(key.(string))
		}
		term.WaitFor("⧈ Sandbox blocked 1 operation · ctrl+o for details · /sandbox to disable", sandboxWait)
		term.Checkpoint("sandbox-violation-notice")
		f.waitApprovalState(id, "DENIED")
		finish(t, f, term, id)
	}
	t.Run("esc", func(t *testing.T) { refuse(t, harness.KeyEsc) })
	t.Run("no", func(t *testing.T) { refuse(t, "3") })
	t.Run("yes", func(t *testing.T) {
		f, term, id := ask(t)
		term.Send(harness.KeyEnter) // "1. Yes" is preselected
		f.waitApprovalState(id, "APPROVED")
		if s := finish(t, f, term, id); s.Contains("Sandbox blocked") {
			t.Fatalf("an approved host was reported as blocked:\n%s", s.Framed())
		}
	})
	t.Run("dont-ask-again", func(t *testing.T) {
		f, term, id := ask(t)
		term.Type("2")
		f.waitApprovalState(id, "APPROVED")
		if s := finish(t, f, term, id); s.Contains("Sandbox blocked") {
			t.Fatalf("an approved host was reported as blocked:\n%s", s.Framed())
		}
		// Saved as Claude Code's WebFetch(domain:<host>) rule in the
		// project's local settings.
		raw, err := os.ReadFile(filepath.Join(f.workspace, ".sxh", "settings.local.json"))
		if err != nil || !strings.Contains(string(raw), `"WebFetch(domain:127.0.0.1)"`) {
			t.Fatalf("settings.local.json: %s %v", raw, err)
		}
	})
}

// A file write the sandbox refuses is reported in the footer (the Linux
// monitor of refused writes).
func TestSandboxRefusedWriteNotice(t *testing.T) {
	if !sandbox.ObserveSupported() {
		t.Skip("no monitor of refused writes on this machine")
	}
	f := sandboxFixture(t)
	term := f.start(normal)
	submit(term, "e2e sandbox write")
	term.WaitFor("⧈ Sandbox blocked 1 operation · ctrl+o for details · /sandbox to disable", sandboxWait)
	term.Checkpoint("sandbox-write-notice")
	term.WaitFlat("Sandbox-write-follow-up-marker.", sandboxWait)
	waitIdle(term)
}
