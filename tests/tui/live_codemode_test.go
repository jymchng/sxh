package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// TestLiveCodeMode (CODEMODE live check, OWN-067): a real model in Code
// Mode writes a REPL script that makes a Bash call, which asks in the
// default mode, and an Edit call. Opt-in as the other live tests
// (SXH_LIVE_OPENAI=1).
func TestLiveCodeMode(t *testing.T) {
	harness.Require(t)
	harness.TUIBinary(t)
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.LiveOpenAI(t),
		Rules:    []harness.Rule{harness.Ask("Bash")},
	})
	f.env = append(f.env, "SXH_EXPERIMENTAL_CODE_MODE=1")
	if err := os.WriteFile(filepath.Join(f.workspace, "notes.txt"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	term := f.open(normal)
	term.WaitFor("Yes, turn on Code Mode")
	term.Send(harness.KeyEnter)
	f.ready(term)
	term.WaitFor("Code Mode (experimental) is on")
	submit(term, "In one REPL call, write a script that first runs the shell command `printf live-cm-42 > cm-marker.txt` "+
		"with the Bash tool global, then calls the Edit tool global to replace alpha with beta in notes.txt. Then say done.")
	s := term.WaitFor(harness.All("cm-marker", "Do you want to proceed?"), liveTimeout)
	term.Checkpoint("live-inner-prompt")
	t.Logf("inner prompt (%s backend):\n%s", term.Backend(), s.Framed())
	term.Send(harness.KeyEnter)
	s = term.WaitFor(harness.All(hintShortcuts, harness.Not(hintInterrupt), harness.Not("Do you want to proceed?")), liveTimeout)
	term.Checkpoint("live-done")
	t.Logf("screen after the script (%s backend):\n%s", term.Backend(), s.Framed())
	if b, err := os.ReadFile(filepath.Join(f.workspace, "cm-marker.txt")); err != nil || string(b) != "live-cm-42" {
		t.Errorf("the Bash call did not run: %q %v", b, err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.workspace, "notes.txt")); strings.TrimSpace(string(b)) != "beta" {
		t.Errorf("the Edit call did not run: notes.txt = %q", b)
	}
	term.Send(harness.KeyCtrlO)
	s = term.WaitFor("Code(", liveTimeout)
	term.Checkpoint("live-code-row")
	t.Logf("ctrl+o:\n%s", s.Framed())
}
