package tui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// leftArrowOpensAgents (Claude Code's global setting, `/config`: "←
// opens agents"): by default one ← on an empty composer opens the agents
// view (Claude Code 2.1.341, HUB-01); two ← sent in one burst open
// nothing (a ← counts only when it is the only key of its read); with
// the setting false the key does nothing there, no hint shows, and /hub
// still opens the view.
func TestLeftArrowOpensAgentsSetting(t *testing.T) {
	const hint = "press ← again for the agent list" // sxh before 2.1.341 parity
	t.Run("default", func(t *testing.T) {
		f := newFixture(t)
		term := f.start(classic)
		term.Send(harness.KeyLeft)
		term.WaitFor(hubPlaceholder)
	})
	t.Run("burst", func(t *testing.T) {
		f := newFixture(t)
		term := f.start(classic)
		term.Send(harness.KeyLeft, harness.KeyLeft)
		term.Type("probe")
		scr := term.WaitFor("probe")
		if scr.Contains(hubPlaceholder) {
			t.Fatalf("a burst of ← opened the agents view:\n%s", scr)
		}
	})
	t.Run("off", func(t *testing.T) {
		f := newFixture(t)
		if err := os.WriteFile(filepath.Join(f.home, ".sxh.json"),
			[]byte(`{"hasCompletedOnboarding":true,"leftArrowOpensAgents":false}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		term := f.start(classic)
		term.Send(harness.KeyLeft)
		term.Send(harness.KeyLeft)
		// What is typed next lands in the conversation's composer: the
		// keys before it opened nothing and showed no hint.
		term.Type("probe")
		scr := term.WaitFor("probe")
		if scr.Contains(hint) || scr.Contains(hubPlaceholder) || scr.Contains("for agents") {
			t.Fatalf("← still leads to the agents view:\n%s", scr)
		}
		term.Checkpoint("left-arrow-off")
		for range "probe" {
			term.Send(harness.KeyBackspace)
		}
		term.Type("/hub")
		term.WaitFor("/hub")
		term.Send(harness.KeyEnter)
		term.WaitFor(hubPlaceholder)
	})
}
