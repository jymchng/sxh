package tui

import (
	"regexp"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const goalScript = "testdata/scripts/goal.json"

var goalElapsed = regexp.MustCompile(`◎ /goal active \(\d+s\)`)

// BG-26: while a goal is set the footer shows `◎ /goal active
// (<elapsed>)`; the elapsed time ticks without any other activity, and
// the indicator leaves when the goal is achieved.
func TestGoalIndicator(t *testing.T) {
	atSizes(t, []size{normal, classic}, func(t *testing.T, sz size) {
		if !harness.FakeScriptsSupported() {
			t.Skip("this checkout's fake provider has no JSON scripts")
		}
		f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(goalScript)})
		term := f.start(sz)
		if s := term.Screen(); s.Contains("/goal active") {
			t.Fatalf("indicator without a goal:\n%s", s.Framed())
		}

		submit(term, "/goal the e2e marker file exists")
		// The goal turn is held mid-stream: the goal stays active.
		f.d.WaitHeld("goal")
		term.WaitFlat("Goal-work-started.")
		term.WaitFor("◎ /goal active")
		// Nothing else happens on screen: the indicator's own clock
		// brings in the elapsed time.
		s := term.WaitFor(func(s harness.Screen) bool { return goalElapsed.MatchString(s.String()) })
		// Claude Code 2.1.336: on the notifications row, right above the
		// composer's top rule (the prompt row is two below it).
		if row, prompt := s.LastRow("◎ /goal active"), s.LastRow("❯"); row != prompt-2 {
			t.Errorf("indicator on row %d, prompt on row %d: want the row above the composer:\n%s", row, prompt, s.Framed())
		}
		term.Checkpoint("goal-active")

		f.d.Release("goal")
		term.WaitFlat("Goal-work-done-marker.")
		term.WaitFlat("Goal achieved")
		s = term.WaitFor(harness.Not("/goal active"))
		term.Checkpoint("goal-achieved")
		if s.Contains("/goal paused") {
			t.Errorf("paused indicator after the goal ended:\n%s", s.Framed())
		}
	})
}
