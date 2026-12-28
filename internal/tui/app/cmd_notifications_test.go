package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
)

// /notifications exists only with SXH_HEADER_EFFORT (Claude Code's
// tengu_eager_garden): its panel, empty, as Claude Code 2.1.358 draws it
// (live, captures/cc-2.1.358/flags/notifications.txt).
func TestNotificationsPanel(t *testing.T) {
	listed := func(f *fixture) bool {
		for _, e := range f.m.commandEntries() {
			if e.Command.Name == "notifications" {
				return e.Command.Description == "Show this session's notifications"
			}
		}
		return false
	}
	t.Setenv(envHeaderEffort, "")
	f := newTUI4Fixture(t, nil)
	if listed(f) {
		t.Fatal("/notifications is listed without the switch")
	}
	f.command("/notifications")
	f.mustContain("∷ Unknown command: /notifications")

	t.Setenv(envHeaderEffort, "1")
	f = newTUI4Fixture(t, nil)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	if !listed(f) {
		t.Fatal("/notifications is not listed with the switch")
	}
	f.command("/notifications some words")
	if f.topID() != notificationsID {
		t.Fatalf("top dialog %q", f.topID())
	}
	f.mustContain(strings.Repeat("▔", 100) + "\n  Notifications\n\n  No notifications\n\n  s to open settings · esc to close")
	// Enter, the arrows and other keys do nothing.
	for _, k := range []string{"enter", "down", "up", "q"} {
		f.key(k)
		if f.topID() != notificationsID {
			t.Fatalf("%s closed the panel", k)
		}
	}
	f.key("esc")
	if f.topID() != "" {
		t.Fatalf("esc left %q open", f.topID())
	}
	f.mustNotContain("/notifications", "No notifications") // no record

	// "s": Settings, the Config tab, the Local notifications row alone.
	f.command("/notifications")
	f.key("s")
	if f.topID() != cfgdlg.ID {
		t.Fatalf("s opened %q", f.topID())
	}
	f.mustContain("Search settings…", "Local notifications")
	f.mustNotContain("No notifications", "Theme", "Verbose output")
}
