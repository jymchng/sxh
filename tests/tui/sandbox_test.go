package tui

import (
	"context"
	"maps"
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
func sandboxFixture(t *testing.T) *fixture { return sandboxFixtureWith(t, nil) }

// sandboxFixtureWith adds members to the sandbox's configuration.
func sandboxFixtureWith(t *testing.T, more map[string]any) *fixture {
	t.Helper()
	conf := map[string]any{"enabled": true, "autoAllowBashIfSandboxed": true}
	maps.Copy(conf, more)
	if b := sandbox.New(context.Background(), sandbox.Options{}); !b.Available() {
		t.Skipf("no command sandbox on this machine: %v", b.Status().Errors)
	}
	return newFixture(t, harness.DaemonOptions{
		Rules:  []harness.Rule{harness.Ask("Bash")},
		Config: map[string]any{"sandbox": conf},
	})
}

// sandboxWait bounds the waits on a sandboxed command: bubblewrap and
// the proxy start with it, which takes seconds on a loaded machine.
const sandboxWait = 30 * time.Second

// Claude Code 2.1.353 (D353-100; live: docs/cc-parity/captures/
// cc-2.1.353/sandbox-site-prompt): a sandboxed command that tries a site
// nobody allowed fails at once, with no question mid-command and no line
// above the input (2.1.354 dropped it), and after the turn the rows
// under the call ask "Allow <site> in the sandbox?". Ctrl+X O
// allows the site for the session, Ctrl+X Y always (the rule
// SandboxNetworkAccess(domain:<site>) in the project's local settings),
// and Claude is told and goes on; Ctrl+X D leaves it blocked.
func TestSandboxHostPrompt(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	run := func(t *testing.T, key rune, answered string) (*fixture, string) {
		f := sandboxFixture(t)
		// "Always" writes the project's local settings, which count in a
		// trusted folder only.
		f.do("workspace.trust.set", map[string]any{"path": f.workspace, "trusted": true})
		term := f.start(normal)
		submit(term, "e2e sandbox net")
		if s := term.WaitFlat("Sandbox-net-follow-up-marker.", sandboxWait); s.Contains("Sandbox blocked") {
			t.Fatalf("a line about the block shows:\n%s", s.Framed())
		}
		// Claude Code 2.1.353 asks under the call, after the turn
		// (D353-100; docs/cc-parity/captures/cc-2.1.353/sandbox-site-prompt).
		s := term.WaitFor(harness.All("Allow 127.0.0.1 in the sandbox?",
			"ctrl+x y always · ctrl+x o this session · ctrl+x d deny"), sandboxWait)
		if s.Contains("Network request outside of sandbox") || s.Contains("Sandbox blocked") {
			t.Fatalf("asked mid-command:\n%s", s.Framed())
		}
		term.Checkpoint("sandbox-site-prompt")
		term.Send(harness.KeyCtrlX)
		term.Type(string(key))
		if answered != "" {
			term.WaitFor(answered, sandboxWait)
			term.WaitFlat("Sandbox-net-retried-marker.", sandboxWait)
		} else {
			term.WaitFor("Blocked 127.0.0.1", sandboxWait)
		}
		end := waitIdle(term)
		if end.Contains("in the sandbox?") {
			t.Fatalf("the question stayed after the answer:\n%s", end.Framed())
		}
		return f, end.Framed()
	}
	t.Run("session", func(t *testing.T) { run(t, 'o', "✔ Allowed for this session") })
	t.Run("always", func(t *testing.T) {
		f, _ := run(t, 'y', "✔ Always allowed in this project")
		raw, err := os.ReadFile(filepath.Join(f.workspace, ".sxh", "settings.local.json"))
		if err != nil || !strings.Contains(string(raw), `"SandboxNetworkAccess(domain:127.0.0.1)"`) {
			t.Fatalf("settings.local.json: %s %v", raw, err)
		}
	})
	// ctrl+x d: the site stays blocked, nothing is sent to the model.
	t.Run("deny", func(t *testing.T) {
		if _, scr := run(t, 'd', ""); !strings.Contains(scr, "Blocked 127.0.0.1") || strings.Contains(scr, "Sandbox-net-retried-marker.") {
			t.Fatalf("after deny:\n%s", scr)
		}
	})
}

// Claude Code 2.1.354 (D354-140; live: docs/cc-parity/captures/
// cc-2.1.354/sandbox-ask): the notice that a background command ended
// says how many sites the sandbox blocked for it.
func TestSandboxBackgroundNotice(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	f := sandboxFixtureWith(t, map[string]any{"network": map[string]any{"deniedDomains": []string{"*.denied.invalid"}}})
	term := f.start(normal)
	submit(term, "e2e sandbox background")
	term.WaitFlat(`Background command "Fetch things" completed (exit code 0); the sandbox blocked 2 sites`, sandboxWait)
	if end := waitIdle(term); end.Contains("Sandbox blocked") || end.Contains("in the sandbox?") {
		t.Fatalf("more than the notice shows:\n%s", end.Framed())
	}
}

// Claude Code 2.1.354 (D354-19; live: docs/cc-parity/captures/
// cc-2.1.354/sandbox-ask): a path of sandbox.filesystem.ask is asked about
// under the call. A no leaves it closed and a rerun asks again; a yes for
// the session opens it.
func TestSandboxPathPrompt(t *testing.T) {
	f := sandboxFixture(t)
	closed := filepath.Join(f.workspace, "closed")
	for path, text := range map[string]string{
		filepath.Join(closed, "f"):                          "SECRET\n",
		filepath.Join(f.workspace, ".sxh", "settings.json"): `{"sandbox": {"filesystem": {"ask": ["closed"]}}}`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.do("workspace.trust.set", map[string]any{"path": f.workspace, "trusted": true})
	term := f.start(normal)
	made := func() bool { _, err := os.Stat(filepath.Join(closed, "new")); return err == nil }
	question := harness.All("Allow ", "in the sandbox?", "ctrl+x o this session · ctrl+x d deny")

	submit(term, "e2e sandbox path")
	term.WaitFlat("Sandbox-path-first-marker.", sandboxWait)
	if s := term.WaitFor(question, sandboxWait); s.Contains("ctrl+x y always") {
		t.Fatalf("a project's entry offers always:\n%s", s.Framed())
	}
	term.Send(harness.KeyCtrlX)
	term.Type("d")
	term.WaitFor(harness.Not("in the sandbox?"), sandboxWait)
	if s := waitIdle(term); s.Contains("Blocked ") || made() {
		t.Fatalf("after deny (made: %v):\n%s", made(), s.Framed())
	}
	submit(term, "e2e sandbox path")
	term.WaitFor(question, sandboxWait)
	if made() {
		t.Fatal("the closed folder was written before the answer")
	}
	term.Send(harness.KeyCtrlX)
	term.Type("o")
	term.WaitFor("✔ Allowed for this session", sandboxWait)
	term.WaitFlat("Sandbox-path-retried-marker.", sandboxWait)
	if s := waitIdle(term); s.Contains("in the sandbox?") || !made() {
		t.Fatalf("after the yes (made: %v):\n%s", made(), s.Framed())
	}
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
