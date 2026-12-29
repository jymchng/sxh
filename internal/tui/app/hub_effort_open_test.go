package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// OWN-129: a session opened from the agents view less than 10 s after
// it started shows the effort notice for the rest of that time (Claude
// Code 2.1.358, live, captures cc-2.1.358/session-marks: a task opened
// a moment after it was sent has `◐ medium · /effort` over the rule,
// one opened 38 s into its turn has not). sxh showed none.
func TestOpeningAYoungSessionShowsItsEffortNotice(t *testing.T) {
	for _, c := range []struct {
		age  time.Duration
		want bool
	}{{3 * time.Second, true}, {38 * time.Second, false}} {
		f := modelFixture(t)
		f.m.o.Caps = daemonlink.CapabilitiesFrom("0.1.0", tui5Methods,
			append([]string{"durable_events", "ephemeral_events", "replay", "replay_to_live", "multi_client", "approvals", "tools", "model_switch", "turn_effort"}, tui5Features...))
		f.link.Caps = f.m.o.Caps
		f.advance(0)
		f.advance(11 * time.Second) // the notice of the start is over
		if got := f.toastText(); got != "" {
			t.Fatalf("a notice is still up: %q", got)
		}
		all := append(hubEntries(), map[string]any{"session_id": "ses-7", "name": "parser job", "status": "running", "turn_id": "t-7",
			"activity": "Reading", "last_activity_at": f.m.now.Format(time.RFC3339Nano), "created_at": f.m.now.Add(-c.age).Format(time.RFC3339Nano)})
		f.link.Respond("session.overview", map[string]any{"sessions": all})
		f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
			snap := state.Snapshot{Session: state.SessionInfo{ID: id, Name: "parser job", Status: "ACTIVE"}, Cursor: 9}
			snap.Items = []state.Item{*item("p1", "t-7", state.ItemUser, 1, map[string]any{"text": "fix the parser"})}
			snap.Turns = []state.Turn{{ID: "t-7", SessionID: id, Status: state.TurnRunning}}
			return snap, nil
		}
		f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
		f.m.openHub(false)
		f.advance(0)
		f.selectRow("ses-7")
		f.key("enter")
		f.advance(0)
		if f.m.s.ID() != "ses-7" {
			t.Fatalf("opened %s:\n%s", f.m.s.ID(), f.screen())
		}
		got := f.toastText()
		if c.want != strings.HasSuffix(got, " · /effort") {
			t.Fatalf("opened %s after its start: notice %q, want one: %v\n%s", c.age, got, c.want, f.screen())
		}
		if c.want {
			// For what is left of the 10 s, not 10 s more.
			f.advance(effortNoticeFor - c.age + time.Second)
			if got := f.toastText(); got != "" {
				t.Fatalf("the notice outlived the session's first 10 s: %q", got)
			}
		}
	}
}

// The same for the session the agents view was opened from, reopened a
// moment after it moved to the background (captures
// cc-2.1.358/session-marks/moved-reopened.txt).
func TestReopeningTheMovedSessionShowsItsEffortNotice(t *testing.T) {
	f := modelFixture(t)
	f.m.o.Caps = daemonlink.CapabilitiesFrom("0.1.0", tui5Methods,
		append([]string{"durable_events", "ephemeral_events", "replay", "replay_to_live", "multi_client", "approvals", "tools", "model_switch", "turn_effort"}, tui5Features...))
	f.link.Caps = f.m.o.Caps
	f.advance(0)
	f.userPrompt("p1", "t1", 1, "hello")
	f.assistantReply("a1", "t1", 2, 5)
	f.completeTurn("t1")
	f.advance(11 * time.Second)
	if got := f.toastText(); strings.Contains(got, "/effort") {
		t.Fatalf("a notice is still up: %q", got)
	}
	own := f.m.s.ID()
	f.link.Respond("session.overview", map[string]any{"sessions": hubEntries()})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(2 * time.Second)
	if hubUI(f.m).movedAt[own].IsZero() {
		t.Fatalf("the session did not move to the background:\n%s", f.screen())
	}
	f.run(f.m.attachFromHub(own), 0)
	f.advance(0)
	if got := f.toastText(); !strings.HasSuffix(got, " · /effort") {
		t.Fatalf("reopened 2 s after the move: notice %q\n%s", got, f.screen())
	}
	f.advance(9 * time.Second)
	if got := f.toastText(); strings.Contains(got, "/effort") {
		t.Fatalf("the notice outlived the 10 s after the move: %q", got)
	}
}
