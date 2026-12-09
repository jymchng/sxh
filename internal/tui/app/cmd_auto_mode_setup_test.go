package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
)

func setupFixture(t *testing.T, status map[string]any) *fixture {
	t.Helper()
	return newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("permission.auto_mode.setup.status", status)
		l.Respond("permission.auto_mode.setup.propose", map[string]any{"ok": true, "proposal": map[string]any{
			"environment": []string{"Source control: github.com/example-org"},
			"allow":       []string{"$defaults", "Deploys via make deploy-staging are routine"},
			"soft_deny":   []string{}, "hard_deny": []string{},
			"remove_from_permissions_allow": []string{}, "notes": []string{}}})
		l.Respond("permission.auto_mode.setup.write", map[string]any{"ok": true, "config_command": "sxh auto-mode config",
			"result": map[string]any{"filePath": "/home/dev/.sxh/settings.json", "autoModeKeysWritten": []string{"environment", "allow"},
				"environmentEntriesPreserved": 2}})
	}), append([]string{string(GateAutoModeSetup), string(daemonlink.GateAutoMode)}, recFeatures...)...)
}

// CMD-56: arguments are refused with Claude Code's text; nothing reaches
// the daemon.
func TestAutoModeSetupArgs(t *testing.T) {
	f := setupFixture(t, map[string]any{"available": true})
	before := len(f.link.Calls())
	f.command("/auto-mode-setup now")
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	if !strings.HasPrefix(p.out(), "/auto-mode-setup doesn’t take arguments — run it on its own to open the setup dialog.") {
		t.Fatalf("recorded %q", p.out())
	}
	if n := len(f.link.CallsTo("permission.auto_mode.setup.status")); n != 0 || len(f.link.Calls()) == before {
		t.Fatalf("status calls = %d", n)
	}
}

// CMD-56: existing entries ask "add to them, or start fresh"; Esc on
// the consent form records nothing; the accepted proposal is written in
// the chosen mode and the saved line counts the kept entries.
func TestAutoModeSetupFlow(t *testing.T) {
	f := setupFixture(t, map[string]any{"available": true, "has_existing": true})
	f.command("/auto-mode-setup")
	if f.topID() != dialogs.SetupExistingID {
		t.Fatalf("top = %q", f.topID())
	}
	f.key("down")
	f.key("enter") // start fresh
	if f.topID() != dialogs.SetupConsentID {
		t.Fatalf("top = %q", f.topID())
	}
	f.key("down")
	f.key("down")
	f.key("enter") // Continue
	var p struct {
		Posture string `json:"posture"`
		Depth   string `json:"depth"`
	}
	lastParams(t, f.link, "permission.auto_mode.setup.propose", &p)
	if p.Posture != "mixed" || p.Depth != "shell" {
		t.Fatalf("propose = %+v", p)
	}
	if f.topID() != dialogs.SetupReviewID {
		t.Fatalf("top = %q\n%s", f.topID(), f.screen())
	}
	var rec recParams
	lastParams(t, f.link, "session.record_local_command", &rec)
	if rec.out() != "Gathering data and drafting your auto-mode setup; back soon" {
		t.Fatalf("recorded %q", rec.out())
	}
	f.mustContain("Allow carve-outs", "· Deploys via make deploy-staging are routine")
	f.mustNotContain("$defaults")
	f.key("enter")
	var w struct {
		Mode     string         `json:"mode"`
		AutoMode map[string]any `json:"autoMode"`
	}
	lastParams(t, f.link, "permission.auto_mode.setup.write", &w)
	if w.Mode != "replace" || w.AutoMode["soft_deny"] != nil || w.AutoMode["allow"] == nil {
		t.Fatalf("write = %+v", w)
	}
	scr := strings.Join(strings.Fields(f.screen()), " ")
	if !strings.Contains(scr, "∷ Saved to /home/dev/.sxh/settings.json (environment, allow; kept 2 existing environment entries). Run `sxh auto-mode config` to see the effective result.") {
		t.Fatalf("saved line:\n%s", f.screen())
	}
	// A second run cancelled on the consent form says nothing.
	f.link.Respond("permission.auto_mode.setup.status", map[string]any{"available": true})
	f.command("/auto-mode-setup")
	f.key("esc")
	if f.topID() != "" || strings.Count(f.screen(), "/auto-mode-setup") != 1 {
		t.Fatalf("cancel:\n%s", f.screen())
	}
}

// CMD-56: Esc on the review discards the proposal with Claude Code's
// notice.
func TestAutoModeSetupDiscard(t *testing.T) {
	f := setupFixture(t, map[string]any{"available": true})
	f.command("/auto-mode-setup")
	f.key("down")
	f.key("down")
	f.key("enter") // Continue
	if f.topID() != dialogs.SetupReviewID {
		t.Fatalf("no review:\n%s", f.screen())
	}
	f.key("esc")
	if scr := strings.Join(strings.Fields(f.screen()), " "); !strings.Contains(scr, "∷ Auto-mode proposal discarded — nothing was saved. Re-run /auto-mode-setup anytime.") {
		t.Fatalf("no notice:\n%s", f.screen())
	}
	if n := len(f.link.CallsTo("permission.auto_mode.setup.write")); n != 0 {
		t.Fatalf("writes = %d", n)
	}
}
