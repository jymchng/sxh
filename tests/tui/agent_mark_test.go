package tui

import (
	"testing"
)

// OWN-129: `sxh --agent <name>` in the terminal. The header names the
// agent before the folder and the prompt's rule ends with it until the
// session has a name (Claude Code 2.1.358, live, captures
// cc-2.1.358/session-marks: `@Explore · <folder>`, `──── Explore ─`); a
// name no agent has is refused at the launch, as under -p, and leaves
// no session behind.
func TestAgentFlagMarksTheSession(t *testing.T) {
	t.Run("known", func(t *testing.T) {
		f := newFixture(t)
		term := f.start(classic, "--agent", "Explore")
		scr := term.WaitFor("@Explore · ")
		if !scr.Contains("─ Explore ─") {
			t.Fatalf("the prompt's rule does not name the agent:\n%s", scr)
		}
		term.Checkpoint("agent-mark")
	})
	t.Run("unknown", func(t *testing.T) {
		f := newFixture(t)
		term := f.open(classic, "--agent", "nosuch")
		scr := term.WaitFor("--agent 'nosuch' not found. Available agents: ")
		if code := term.WaitExit(); code != 1 {
			t.Fatalf("exit %d, want 1:\n%s", code, scr)
		}
		if n := len(f.sessions()); n != 0 {
			t.Fatalf("the refused launch left %d session(s) behind", n)
		}
	})
}
