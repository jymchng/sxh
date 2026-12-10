package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// CMD-74: /auto-mode-setup as Claude Code 2.1.339: the consent form, the
// scan as a background task, the review of the proposal, the write to
// the user settings and the review of the permissions.allow rules that
// skip checks. The proposal comes from the session's model (the fake
// provider's "automode_setup" rule).
func TestAutoModeSetupWizard(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		f := newFixture(t, harness.DaemonOptions{
			Rules:        []harness.Rule{harness.Ask("Bash")},
			UserSettings: map[string]any{"permissions": map[string]any{"allow": []string{"Bash(*)", "Read"}}},
		})
		term := f.start(sz)
		term.Type("/auto-mode-setup")
		term.WaitFor(promptGlyph + " /auto-mode-setup")
		term.Send(harness.KeyEnter)
		s := term.WaitFor(harness.All("Teach auto mode about your environment?", "Also scan your other repos", "Continue"))
		dump(t, "consent", s)
		if !s.Contains(promptGlyph+" Also scan shell history     on") || !s.Contains("How you use sxh here        Mixed") {
			t.Fatalf("consent form:\n%s", s.Framed())
		}
		term.Send(harness.KeyUp)
		s = term.WaitFor("‹ Mixed ›")
		dump(t, "posture", s)
		term.Send(harness.KeyRight)
		term.WaitFor("‹ Work ›")
		term.Send(harness.KeyDown, harness.KeyDown, harness.KeyDown)
		term.WaitFor("enter to continue")
		term.Send(harness.KeyEnter)
		s = term.WaitFor(harness.All("Review proposed auto-mode setup", "Looks good — save it"))
		dump(t, "review", s)
		if !s.Contains("Gathering data and drafting your auto-mode setup; back soon") ||
			!s.Contains("· Never delete the prod-backups bucket") || s.Contains("$defaults") {
			t.Fatalf("review:\n%s", s.Framed())
		}
		term.Send(harness.KeyEnter)
		s = term.WaitFor(harness.All("Review rules that skip checks", "Remove them all"))
		dump(t, "flagged", s)
		term.Send(harness.KeyDown, harness.KeyEnter)
		s = term.WaitFor("Pick which to remove")
		term.Send(harness.KeySpace)
		s = term.WaitFor("[✔] Bash(*)")
		dump(t, "pick", s)
		term.Send(harness.KeyDown)
		term.WaitFor("enter to confirm")
		term.Send(harness.KeyEnter)
		s = term.WaitFlat("removed 1 permissions.allow entry). Run `sxh auto-mode config` to see the effective result.")
		dump(t, "saved", s)
		raw, err := os.ReadFile(filepath.Join(f.d.Dir, "home", ".sxh", "settings.json"))
		if err != nil {
			t.Fatal(err)
		}
		got := string(raw)
		if strings.Contains(got, `"Bash(*)"`) || !strings.Contains(got, `"Read"`) || !strings.Contains(got, "Never delete the prod-backups bucket") ||
			!strings.Contains(got, `"environment"`) || strings.Contains(got, `"soft_deny"`) {
			t.Fatalf("settings.json:\n%s", got)
		}
		if len(f.turnStatuses(f.sessionID())) != 0 {
			t.Fatal("the setup started a turn")
		}
	})
}

func dump(t *testing.T, name string, s harness.Screen) {
	if os.Getenv("SXH_E2E_DUMP") != "" {
		t.Logf("--- %s\n%s", name, s.String())
	}
}
