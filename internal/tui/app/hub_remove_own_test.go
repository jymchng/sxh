package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// HUB-12, Claude Code 2.1.341 (live, captures slash-a-l/hub-remove-own.txt):
// Ctrl+X twice on the session the agents view came from removes it from
// the view without deleting it (session.update merge_metadata
// hub_removed_at, then this client detaches); Esc then leaves sxh, and
// the exit line names the session to resume.
func TestHubRemoveAttachedSession(t *testing.T) {
	f := hubFixture(t, append(append([]string{}, tui5Features...), "overview_removed", "session_merge_metadata")...)
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": hubEntries()}),
		"session.update":   okv(map[string]any{"id": "ses-1"}),
	})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-1")
	f.key("ctrl+x")
	f.has("ctrl+x again to remove")
	f.key("ctrl+x")
	p := f.lastCall("session.update")
	if md, _ := p["merge_metadata"].(map[string]string); p["session_id"] != "ses-1" || md["hub_removed_at"] == "" {
		t.Fatalf("session.update %+v", p)
	}
	if len(f.link.CallsTo("session.delete"))+len(f.link.CallsTo("session.archive")) != 0 {
		t.Fatal("the attached session was archived or deleted")
	}
	detached := false
	for _, c := range f.link.CallsTo("session.detach") {
		detached = detached || c.Args[0] == "ses-1"
	}
	if !detached {
		t.Fatal("the client stayed attached to the removed session")
	}
	if got := f.hub().Gone(); got != "ses-1" {
		t.Fatalf("hub gone = %q", got)
	}
	f.advance(0) // a later overview still listing it does not bring it back
	if strings.Contains(f.screen(), "enter to return") {
		t.Fatalf("the removed session is still listed:\n%s", f.screen())
	}
	f.key("esc")
	if info := f.m.Exit(); !info.Removed || info.SessionID != "ses-1" {
		t.Fatalf("exit info %+v", info)
	}
}

// Without overview_removed the daemon cannot hide the attached session:
// the second press says so and nothing changes.
func TestHubRemoveAttachedSessionOldDaemon(t *testing.T) {
	f := hubFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-1")
	f.key("ctrl+x")
	f.key("ctrl+x")
	f.has("cannot remove the session you are attached to")
	if len(f.link.CallsTo("session.update")) != 0 {
		t.Fatal("session.update without overview_removed")
	}
}

// Claude Code 2.1.358 (live): Ctrl+X twice on the header of a group
// removes its sessions, the one the view was opened from included
// (`ctrl+x to remove all` on a `Needs input` group that holds only it).
// sxh lets that session go as Ctrl+X twice on its own row does: kept,
// detached, hidden from the view. It left it in place before.
func TestHubRemoveAllTakesTheAttachedSession(t *testing.T) {
	f := hubFixture(t, append(append([]string{}, tui5Features...), "overview_removed", "session_merge_metadata")...)
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": hubEntries()}),
		"session.update":   okv(map[string]any{"id": "ses-1"}),
		"session.delete":   okv(map[string]any{}),
	})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-1")
	for i := 0; i < 12 && !strings.Contains(f.screen(), "to remove all"); i++ {
		f.key("up")
	}
	f.has("ctrl+x to remove all")
	f.key("ctrl+x")
	f.has("ctrl+x to confirm")
	if len(f.link.CallsTo("session.update")) != 0 {
		t.Fatal("the first press already removed")
	}
	f.key("ctrl+x")
	p := f.lastCall("session.update")
	if md, _ := p["merge_metadata"].(map[string]string); p["session_id"] != "ses-1" || md["hub_removed_at"] == "" {
		t.Fatalf("session.update %+v", p)
	}
	for _, c := range f.link.CallsTo("session.delete") {
		if len(c.Args) > 0 && c.Args[0] == "ses-1" {
			t.Fatal("the attached session was deleted")
		}
	}
	if got := f.hub().Gone(); got != "ses-1" {
		t.Fatalf("hub gone = %q", got)
	}
}
