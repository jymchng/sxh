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

const goalRowsScript = "testdata/scripts/goal_rows.json"

var goalAchievedRow = regexp.MustCompile(`✔ Goal achieved \(\d+s · 2 turns · [\d.]+k? tokens\) \(ctrl\+o to expand\)`)

// BG-31: the /goal status rows read as Claude Code 2.1.337's. A goal
// that is not met after its first turn shows `◯ Goal not yet met…
// continuing`, the continuation prompt stays hidden, and the run ends
// with `✔ Goal achieved (<elapsed> · 2 turns · <tokens> tokens)` above
// its one summary row. The detailed transcript (ctrl+o) adds the
// condition and the evaluator's reasons.
func TestGoalStatusRows(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		if !harness.FakeScriptsSupported() {
			t.Skip("this checkout's fake provider has no JSON scripts")
		}
		f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(goalRowsScript)})
		term := f.start(sz)
		submit(term, "/goal the e2e marker file exists")
		term.WaitFlat("Goal-work-second-marker.")
		term.WaitFlat("Goal achieved")
		s := term.WaitFor(harness.Not("/goal active"))
		term.Checkpoint("goal-rows")
		notMet := s.Row("◯ Goal not yet met… continuing")
		if notMet < 0 {
			t.Fatalf("no not-met row:\n%s", s.Framed())
		}
		// Claude Code's fullscreen renderer (sxh's only one) shows no
		// expand hint on the row.
		if s.Contains("(ctrl+o to expand)") {
			t.Errorf("expand hint on a goal row:\n%s", s.Framed())
		}
		if !goalAchievedRow.MatchString(s.String()) {
			t.Errorf("achieved row differs:\n%s", s.Framed())
		}
		if first, second := s.Row("Goal-work-first-marker."), s.Row("Goal-work-second-marker."); !(first < notMet && notMet < second) {
			t.Errorf("not-met row on row %d, answers on rows %d and %d:\n%s", notMet, first, second, s.Framed())
		}
		if met, sum := s.Row("✔ Goal achieved"), s.LastRow("✻ "); sum != met+2 || s.Count("✻ ") != 1 {
			t.Errorf("achieved row on row %d, summary row on row %d (%d summary rows): want one, two rows below:\n%s", met, sum, s.Count("✻ "), s.Framed())
		}
		for _, not := range []string{"Continuing toward the goal", "Continue toward the goal", "goal-judge-not-yet", "not met yet"} {
			if s.Contains(not) {
				t.Errorf("%q on screen:\n%s", not, s.Framed())
			}
		}

		term.Send(harness.Ctrl('o'))
		s = term.WaitFor(func(s harness.Screen) bool { return s.Contains("Reason: goal-judge-met") })
		term.Checkpoint("goal-rows-detailed")
		for _, want := range []string{"◯ Goal not yet met… continuing", "  Goal: the e2e marker file exists", "  Reason: goal-judge-not-yet", "  Reason: goal-judge-met"} {
			if !s.Contains(want) {
				t.Errorf("no %q in the detailed transcript:\n%s", want, s.Framed())
			}
		}
		if s.Contains("continuing (ctrl+o to expand)") {
			t.Errorf("expand hint in the detailed transcript:\n%s", s.Framed())
		}
	})
}
