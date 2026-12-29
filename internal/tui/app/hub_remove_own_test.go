package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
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

// Claude Code 2.1.358 (live): a background session opened from the
// agents view 20 s after its turn ended, with nobody attached meanwhile,
// asks for its recap at once and shows `※ recap: … (turn off recaps in
// /config)`; one opened 24 minutes after its turn asks nothing. sxh
// showed no recap on opening.
func TestOpeningAnUnwatchedSessionShowsItsRecap(t *testing.T) {
	for _, c := range []struct {
		ago  time.Duration
		want bool
	}{{20 * time.Second, true}, {24 * time.Minute, false}} {
		f := hubFixture(t, append(append([]string{}, tui5Features...), gateSidePurpose)...)
		all := append(hubEntries(), map[string]any{"session_id": "ses-7", "name": "parser job", "status": "idle", "turn_id": "t-7",
			"activity": "Done.", "last_activity_at": fixedNow.Add(-c.ago).Format(time.RFC3339), "created_at": fixedNow.Add(-time.Hour).Format(time.RFC3339)})
		f.route(router{
			"session.overview":   okv(map[string]any{"sessions": all}),
			"session.side_query": okv(map[string]any{"answer": "Fixed the parser; tests pass."}),
		})
		f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
			snap := state.Snapshot{Session: state.SessionInfo{ID: id, Name: "parser job", Status: "ACTIVE"}, Cursor: 9}
			snap.Items = []state.Item{*item("p1", "t-7", state.ItemUser, 1, map[string]any{"text": "fix the parser"}),
				*item("p2", "t-7", state.ItemAssistant, 2, map[string]any{"text": "Done."})}
			snap.Turns = []state.Turn{{ID: "t-7", SessionID: id, Status: state.TurnCompleted}}
			return snap, nil
		}
		f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
		f.m.openHub(false)
		f.advance(0)
		f.selectRow("ses-7")
		f.key("enter")
		f.advance(0)
		asked := false
		for _, call := range f.link.CallsTo("session.side_query") {
			if p, _ := call.Args[0].(map[string]any); p["purpose"] == "away_summary" && p["session_id"] == "ses-7" {
				asked = true
			}
		}
		if asked != c.want {
			t.Fatalf("turn ended %s ago: recap asked %v, want %v", c.ago, asked, c.want)
		}
		if c.want {
			f.has("※ recap: Fixed the parser; tests pass. (turn off recaps in /config)")
		}
	}
}

// Claude Code 2.1.358 (live): the agents view keeps its permission mode.
// After a session in auto mode was opened from a view in manual mode and
// left again, a task typed in the view still starts in manual mode. sxh
// took the mode of the session just left: the task started looser than
// the view.
func TestHubKeepsItsModeAcrossOpenedSessions(t *testing.T) {
	f := hubFixture(t)
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"permission_mode": "default"}, "by": "test"}))
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
		snap := state.Snapshot{Session: state.SessionInfo{ID: id, Name: "docs sweep", Status: "ACTIVE",
			Config: map[string]string{"permission_mode": "auto"}}, Cursor: 9}
		return snap, nil
	}
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	if got := f.hub().Options().Mode; got != "default" {
		t.Fatalf("the view's mode at first: %q", got)
	}
	f.selectRow("ses-3")
	f.key("enter")
	f.advance(0)
	if f.m.s.ID() != "ses-3" || f.m.s.PermissionMode() != "auto" {
		t.Fatalf("opened %s in %q", f.m.s.ID(), f.m.s.PermissionMode())
	}
	f.m.openHub(false)
	f.advance(0)
	if got := f.hub().Options().Mode; got != "default" {
		t.Fatalf("the view's mode after a visit to a session in auto mode: %q, want default", got)
	}
}
