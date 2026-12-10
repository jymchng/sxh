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
// the elapsed time from 2 s, no "…" and no "(ctrl+o to expand)"; the
// background hint follows from 3 s; the spinner row has no "running
// Bash" phrase. The TUI runs with reduced motion here: the scenarios'
// motion "off" draws no elapsed time on the group row (its counters
// repaint only with other changes), while the hint shows with either.
// Done, the row counts the call: "Ran 1 shell command".
func TestWorkingLineDescribesTheRunningCall(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.FakeScript(workinglineScript),
		Rules:    []harness.Rule{harness.Allow("Bash")},
	})
	f.env = append(f.env, "SXH_TUI_MOTION=reduced")
	term := f.start(classic)
	submit(term, "e2e workingline")
	s := term.WaitFor(func(s harness.Screen) bool {
		return s.Contains("Verifying live with no warning, then clean up · ") && s.Contains("$ sleep 6") && s.Contains("run in background")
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

// With the scenarios' motion "off", the background hint of a running
// command still shows at 3 s: nothing else repaints the screen while
// `sleep 6` runs, so the TUI asks for that frame itself.
func TestWorkingLineHintWithMotionOff(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.FakeScript(workinglineScript),
		Rules:    []harness.Rule{harness.Allow("Bash")},
	})
	term := f.start(classic)
	submit(term, "e2e workingline")
	term.WaitFor(func(s harness.Screen) bool {
		return s.Contains("$ sleep 6") && s.Contains("run in background")
	})
	term.WaitFlat("Workingline-done-marker.")
}
