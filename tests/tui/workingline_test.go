package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const workinglineScript = "testdata/scripts/workingline.json"

// REND-24, REND-10, REND-14: the working line as Claude Code 2.1.339
// draws it while a described command runs (captures in
// docs/cc-parity/captures/working-line/one.frames.txt): the group row
// says what the call does, in the running form of its description, with
// no "…" and no "(ctrl+o to expand)"; the spinner row has no "running
// Bash" phrase. (The elapsed time and the background hint are checked
// against a fake clock: transcript TestRunningTailAndTimeout,
// TestBackgroundHintAfterThreeSeconds.)
// Done, the row counts the call: "Ran 1 shell command".
func TestWorkingLineDescribesTheRunningCall(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.FakeScript(workinglineScript),
		Rules:    []harness.Rule{harness.Allow("Bash")},
	})
	term := f.start(classic)
	submit(term, "e2e workingline")
	s := term.WaitFor(func(s harness.Screen) bool {
		return s.Contains("Verifying live with no warning, then clean up") && s.Contains("$ sleep 6")
	})
	term.Checkpoint("running")
	for _, bad := range []string{"(ctrl+o to expand)", "running Bash", "Running 1 shell command", "clean up…"} {
		if s.Contains(bad) {
			t.Fatalf("the running screen shows %q:\n%s", bad, s.Framed())
		}
	}
	s = term.WaitFlat("Workingline-done-marker.")
	s = waitIdle(term)
	term.Checkpoint("done")
	row := s.Row("Ran 1 shell command")
	if row < 0 || strings.Contains(strings.Split(s.String(), "\n")[row], "ctrl+o") || s.Contains("Verifying") {
		t.Fatalf("done row:\n%s", s.Framed())
	}
}
