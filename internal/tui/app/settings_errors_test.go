package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// The Settings Error dialog of an interactive start (CONF-80): Claude
// Code's InvalidSettingsDialog over settings.get validation_errors.

func scriptSettingsErrors(errs []obj) func(l *daemonlink.FakeLink) {
	return func(l *daemonlink.FakeLink) {
		l.Respond("settings.get", obj{"validation_errors": errs})
	}
}

var fatalSettingsErrors = []obj{
	{"file": "/home/dev/.sxh/settings.json", "path": "permissions.allow", "severity": "warning",
		"message": `Invalid permission rule "Bash(ls" was skipped: Malformed Tool(content) rule. Rules take the form Tool or Tool(content) and must end at the closing ")"; parentheses inside the content are literal`},
	{"file": "/home/dev/.sxh/settings.json", "path": "cleanupPeriodDays", "severity": "fatal", "message": "Expected number, but received string"},
	{"file": "/home/dev/.sxh/settings.json", "path": "permissions.defaultMode", "severity": "fatal",
		"message":    `Invalid value. Expected one of: "acceptEdits", "auto", "bypassPermissions", "default", "dontAsk", "plan"`,
		"suggestion": `Valid modes: "acceptEdits" (auto-accept file edits), "plan" (analysis only), "bypassPermissions" (auto-accept all), or "default" (standard behavior)`,
		"doc_link":   "https://code.claude.com/docs/en/iam#permission-modes"},
	{"file": "/home/dev/src/calc/.sxh/settings.json", "path": "", "severity": "fatal", "message": "Invalid or malformed JSON", "line": 1, "column": 11},
}

func TestSettingsErrorDialogAtStart(t *testing.T) {
	f := newTUI4Fixture(t, scriptSettingsErrors(fatalSettingsErrors), "settings")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	if f.topID() != settingsErrorsID {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Settings Error",
		"/home/dev/src/calc/.sxh/settings.json", "└ Invalid or malformed JSON (line 1, column 11)",
		"/home/dev/.sxh/settings.json", "├ cleanupPeriodDays: Expected number, but received string",
		`├ permissions.allow: Invalid permission rule "Bash(ls" was skipped`,
		`└ permissions.defaultMode: Invalid value. Expected one of:`,
		`Valid modes: "acceptEdits" (auto-accept file edits)`, "Learn more: https://code.claude.com/docs/en/iam#permission-modes",
		"Files with errors are skipped entirely, not just the invalid settings.",
		"❯ 1. Fix with sxh", "2. Exit and fix manually", "3. Continue without these settings", "Enter to confirm · Esc to cancel")
	s := f.screen()
	if strings.Index(s, "/home/dev/.sxh/settings.json") > strings.Index(s, "/home/dev/src/calc/.sxh/settings.json") {
		t.Fatalf("files are not sorted by path:\n%s", s)
	}
	// "Continue without these settings" closes the dialog.
	f.key("3")
	if f.topID() == settingsErrorsID {
		t.Fatalf("dialog still open:\n%s", f.screen())
	}
}

func TestSettingsErrorDialogFixSendsPrompt(t *testing.T) {
	f := newTUI4Fixture(t, scriptSettingsErrors(fatalSettingsErrors), "settings")
	f.key("enter")
	if f.topID() == settingsErrorsID {
		t.Fatal("dialog still open")
	}
	var text string
	for _, c := range f.link.CallsTo("turn.submit") {
		if len(c.Args) > 1 {
			text, _ = c.Args[1].(string)
		}
	}
	for _, want := range []string{"Help me fix these sxh settings issues.", "- Settings (/home/dev/.sxh/settings.json › cleanupPeriodDays): Expected number, but received string",
		"Suggested fix: Valid modes:", "- Settings (/home/dev/src/calc/.sxh/settings.json): Invalid or malformed JSON"} {
		if !strings.Contains(text, want) {
			t.Fatalf("prompt lacks %q:\n%s\ncalls %v", want, text, f.link.Calls())
		}
	}
}

func TestSettingsErrorDialogEscExits(t *testing.T) {
	f := newTUI4Fixture(t, scriptSettingsErrors(fatalSettingsErrors), "settings")
	d := f.m.dlg.Get(settingsErrorsID).(*settingsErrorsDialog)
	_, cmd := d.HandleAction(f.m.env(), "select:cancel", "esc")
	if msg := cmd(); msg != (settingsErrorsAnswer{value: "exit"}) {
		t.Fatalf("esc after an error: %#v", msg)
	}
}

func TestSettingsWarningDialog(t *testing.T) {
	f := newTUI4Fixture(t, scriptSettingsErrors(fatalSettingsErrors[:1]), "settings")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.mustContain("Settings Warning", "The values listed above were skipped; the rest of the file is in effect.",
		"❯ 1. Continue", "2. Fix with sxh", "3. Exit and fix manually")
	d := f.m.dlg.Get(settingsErrorsID).(*settingsErrorsDialog)
	_, cmd := d.HandleAction(f.m.env(), "select:cancel", "esc")
	if msg := cmd(); msg != (settingsErrorsAnswer{value: "continue"}) {
		t.Fatalf("esc after a warning: %#v", msg)
	}
}

func TestSettingsErrorDialogNotShown(t *testing.T) {
	// No problems, or a daemon without the settings feature: no dialog.
	for _, f := range []*fixture{
		newTUI4Fixture(t, scriptSettingsErrors(nil), "settings"),
		newTUI4Fixture(t, scriptSettingsErrors(fatalSettingsErrors)),
	} {
		if f.topID() == settingsErrorsID {
			t.Fatal("dialog shown")
		}
	}
}

// /doctor lists the settings problems as Claude Code's "Invalid settings"
// section (CONF-80).
func TestDoctorInvalidSettings(t *testing.T) {
	f := newTUI4Fixture(t, scriptSettingsErrors(fatalSettingsErrors), "settings")
	f.key("3") // continue past the start dialog
	// A client that may submit runs the checkup turn; an observer gets
	// the local report as a pane (CONF-136).
	f.m.o.Role = daemonlink.RoleObserver
	f.send(tea.WindowSizeMsg{Width: 200, Height: 80})
	f.command("/doctor")
	if f.topID() != "doctor" {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("✘ Invalid settings",
		"- /home/dev/.sxh/settings.json › cleanupPeriodDays: Expected number, but received string",
		`  Suggested fix: Valid modes: "acceptEdits"`,
		"- /home/dev/src/calc/.sxh/settings.json: Invalid or malformed JSON",
		"Files with errors are skipped entirely, not just the invalid settings.")
}
