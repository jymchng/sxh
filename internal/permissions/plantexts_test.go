package permissions

import (
	"os"
	"testing"
)

// The plan-mode texts are Claude Code 2.1.346's (the enter text from
// docs/cc-parity/captures/cc-2.1.346/planmode), first captured for 2.1.337
// (docs/cc-parity/captures/prompts/080, 106 and 126; the plan file path
// replaced by PLANFILE).
func TestPlanModeTextsMatchClaudeCode(t *testing.T) {
	golden := func(name string) string {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, c := range []struct{ name, got string }{
		{"plan-mode-enter.txt", PlanModeInstructions("PLANFILE", false)},
		{"plan-mode-exit.txt", PlanModeExit("PLANFILE", true)},
		{"plan-mode-reentry.txt", PlanModeReentry("PLANFILE") + "\n\n" + PlanModeInstructions("PLANFILE", true)},
	} {
		if want := golden(c.name); c.got != want {
			t.Errorf("%s drifted from Claude Code:\n got: %q\nwant: %q", c.name, c.got, want)
		}
	}
	if got, want := PlanModeSparse("P", false), "Plan mode still active (see full instructions earlier in conversation). Read-only except plan file (P). End turns with AskUserQuestion (for clarifications) or ExitPlanMode (for plan approval). Never ask about plan approval via text or AskUserQuestion."; got != want {
		t.Errorf("sparse: %q", got)
	}
}
