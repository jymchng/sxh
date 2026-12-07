package tui

import (
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// HUB-22 (owner report 2026-12-04: "in claude agents, ctrl+r renames the
// session; in sxh that is missing"). Ctrl+R in the hub turns the
// selected row's name cell into an editor holding the name, as Claude
// Code 2.1.336 does; the footer says "enter to save · esc to cancel"; Esc
// cancels; Enter saves it in sxh-daemon (session.update) and the row
// shows the new name at once (`current session` until then, HUB-33).
func TestHubRenameCtrlR(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	id := f.sessionID()
	term.Type("/hub")
	term.WaitFor("/hub")
	term.Send(harness.KeyEnter)
	term.WaitFor(hubPlaceholder)
	term.WaitFor("❯ ✻ current session") // the overview has selected the session the hub came from

	// Esc cancels.
	term.Send(harness.KeyCtrlR)
	term.WaitFor("enter to save · esc to cancel")
	term.Type("zzz")
	term.WaitFor("zzz")
	term.Send(harness.KeyEsc)
	term.WaitGone("enter to save")
	if s := term.Screen(); s.Contains("zzz") {
		t.Fatalf("esc kept the edit:\n%s", s.Framed())
	}

	// Enter saves.
	term.Send(harness.KeyCtrlR)
	term.WaitFor("enter to save · esc to cancel")
	term.Checkpoint("hub-rename-editing")
	term.Send(harness.Ctrl('u'))
	term.Type("renamed-by-ctrl-r")
	term.WaitFor("d-by-ctrl-r") // the field is the name column wide: it scrolls, "…d-by-ctrl-r"
	term.Send(harness.KeyEnter)
	term.WaitFor("❯ ✻ renamed-by-ctrl-r") // it never got a prompt: still under Needs input
	term.WaitFor("? for shortcuts")
	if s := term.Screen(); s.Contains("renamed ·") || s.Contains("renaming…") {
		t.Fatalf("a rename notice shows (Claude Code shows none):\n%s", s.Framed())
	}
	term.Checkpoint("hub-rename-saved")
	eventually(t, "the name in sxh-daemon", func() bool {
		for _, s := range f.sessions() {
			if s["id"] == id {
				return s["name"] == "renamed-by-ctrl-r"
			}
		}
		return false
	})
}
