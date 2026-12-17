package permissions

import (
	"os"
	"strings"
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

// TestPlanModeTextsWithoutExitPlanMode: a session not offered
// ExitPlanMode ("sxh -p" without a prompt tool) is told to give the plan
// in its reply, as Claude Code 2.1.347 tells it (D347-36; golden: the
// live 2.1.351 -p capture, docs/cc-parity/captures/cc-2.1.351/r2-probe-dmn/plan-p-cc.txt).
func TestPlanModeTextsWithoutExitPlanMode(t *testing.T) {
	b, err := os.ReadFile("testdata/plan-mode-enter-print.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := PlanModeInstructionsFor("PLANFILE", false, "", false); got != string(b) {
		t.Errorf("-p plan text drifted from Claude Code:\n got: %q\nwant: %q", got, string(b))
	}
	if got := PlanModeInstructionsFor("PLANFILE", false, "", true); got != PlanModeInstructions("PLANFILE", false) {
		t.Errorf("exitOffered must keep the ExitPlanMode text")
	}
	if got, want := PlanModeSparseFor("P", false), "Plan mode still active (see full instructions earlier in conversation). Read-only except plan file (P). When the plan is final, give it in your reply. Only the user can end plan mode, by changing the session's permission mode."; got != want {
		t.Errorf("sparse: %q", got)
	}
	if got := PlanModeInstructionsFor("PLANFILE", false, "my steps", false); !strings.Contains(got, "my steps\n\n### End Your Turn\n") || strings.Contains(got, "ExitPlanMode") {
		t.Errorf("custom workflow: %q", got)
	}
}
