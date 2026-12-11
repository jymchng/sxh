package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// leftArrowOpensAgents=false turns the ← gesture and its footer hints
// off (Claude Code 2.1.337: `leftArrowOpensAgents: !disableAgentView &&
// getGlobalConfig().leftArrowOpensAgents !== false`); /hub still opens
// the agents view.
func TestLeftArrowOpensAgentsOff(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	if !f.m.leftOpensAgents() {
		t.Fatal("← is off by default")
	}
	if r := f.m.leftPressed(); !r.Handled || f.m.hub() == nil {
		t.Fatal("← does nothing by default")
	}
	f.m.dlg.Remove(hub.ID)
	f.m.prefs = f.m.prefs.With(prefs.LeftArrowAgents, false)
	if r := f.m.leftPressed(); r.Handled || r.Toast != "" {
		t.Fatalf("← still leads to the agents view: %+v", r)
	}
	fs := foot(f.m)
	fs.needYou, fs.others, fs.showUntil = 2, 3, f.m.now.Add(3*time.Second)
	for _, k := range []string{hub.ValNeedYou, hub.ValForAgents} {
		if v := f.m.statusValue(k); v != "" {
			t.Fatalf("%s = %q with leftArrowOpensAgents off", k, v)
		}
	}
	f.m.openHub(false)
	if f.m.hub() == nil {
		t.Fatal("/hub is closed by leftArrowOpensAgents")
	}
}

// The grouping is Claude Code's fleetViewGroupMode in the global file:
// read when the agents view opens, written by its switch-views key.
func TestHubGroupModeIsFleetViewGroupMode(t *testing.T) {
	f := hubFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.prefs = f.m.prefs.With(prefs.FleetViewGroupMode, "directory")
	f.m.openHub(false)
	f.advance(0)
	if got := f.hub().Prefs().GroupBy; got != hub.GroupByWorkspace {
		t.Fatalf("fleetViewGroupMode directory opened as %q", got)
	}
	f.key("ctrl+s")
	f.advance(0)
	if got := f.m.prefs.String(prefs.FleetViewGroupMode); got != "state" {
		t.Fatalf("after the switch fleetViewGroupMode = %q, want state", got)
	}
	f.key("ctrl+s")
	f.advance(0)
	if got := f.m.prefs.String(prefs.FleetViewGroupMode); got != "directory" {
		t.Fatalf("after the second switch fleetViewGroupMode = %q, want directory", got)
	}
	// Claude Code's "group" mode opens as "state" where there are no
	// custom groups.
	f.key("esc")
	f.m.prefs = f.m.prefs.With(prefs.FleetViewGroupMode, "group")
	f.m.openHub(false)
	f.advance(0)
	if got := f.hub().Prefs().GroupBy; got != "" {
		t.Fatalf("fleetViewGroupMode group opened as %q", got)
	}
}

// With client_prefs the hub's pins, order and markers are the daemon's
// per-principal document (HUB-18): read when the hub opens, written on
// each change, read again on client.prefs.changed.
func TestHubPrefsInTheDaemon(t *testing.T) {
	f := hubFixture(t, append(append([]string{}, tui5Features...), "client_prefs")...)
	stored := map[string]any{"pinned": []any{"ses-2"}}
	revision := 3
	var sets []map[string]any
	r := router{
		"session.overview": okv(map[string]any{"sessions": hubEntries()}),
		"client.prefs.get": func(p map[string]any) (any, error) {
			if p["key"] != "hub" {
				t.Errorf("client.prefs.get key %v", p["key"])
			}
			return map[string]any{"key": "hub", "value": stored, "revision": revision}, nil
		},
		"client.prefs.set": func(p map[string]any) (any, error) {
			sets = append(sets, p)
			return map[string]any{"key": "hub", "revision": revision + 1}, nil
		},
	}
	f.route(r)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.advance(0)
	if got := f.hub().Prefs().Pinned; len(got) != 1 || got[0] != "ses-2" {
		t.Fatalf("the daemon's document was not applied: %+v", f.hub().Prefs())
	}
	f.has("  Pinned")
	// A change goes to the daemon.
	f.selectKey("ses-4")
	f.key("ctrl+t")
	f.advance(0)
	f.advance(0)
	if len(sets) == 0 {
		t.Fatalf("no client.prefs.set; calls: %+v", f.link.Calls())
	}
	last := sets[len(sets)-1]
	raw, _ := json.Marshal(last["value"])
	var sent hub.Prefs
	if err := json.Unmarshal(raw, &sent); err != nil || last["key"] != "hub" || len(sent.Pinned) != 2 {
		t.Fatalf("client.prefs.set %s (%v)", raw, err)
	}
	// Another client changed the document.
	stored = map[string]any{"pinned": []any{"ses-3"}}
	revision = 9
	f.send(hubPrefsChangedMsg{key: "hub"})
	f.advance(0)
	f.advance(0)
	if got := f.hub().Prefs().Pinned; len(got) != 1 || got[0] != "ses-3" {
		t.Fatalf("the changed document was not read again: %+v", f.hub().Prefs())
	}
}

// Without a stored document the local choices are sent up once.
func TestHubPrefsLocalCopyGoesUp(t *testing.T) {
	f := hubFixture(t, append(append([]string{}, tui5Features...), "client_prefs")...)
	var sets int
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": hubEntries()}),
		"client.prefs.get": okv(map[string]any{"key": "hub", "value": nil, "revision": 0}),
		"client.prefs.set": func(p map[string]any) (any, error) { sets++; return map[string]any{"revision": 1}, nil },
	})
	hubUI(f.m).prefs = hub.Prefs{Pinned: []string{"ses-1"}}
	f.m.writeHubPrefsFile(hubUI(f.m).prefs)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.advance(0)
	f.advance(0)
	if sets != 1 {
		t.Fatalf("client.prefs.set calls = %d, want 1", sets)
	}
}

// The agents view's notifications (HUB-17): a listed session that starts
// to wait or ends raises a terminal notification (preferredNotifChannel)
// and the daemon's Notification hooks (hooks.notify) for the session
// that holds the view.
func TestHubNotifications(t *testing.T) {
	f := hubFixture(t, append(append([]string{}, tui5Features...), "agent_view_notifications")...)
	entries := hubEntries()
	var calls []map[string]any
	f.route(router{
		"session.overview": func(map[string]any) (any, error) { return map[string]any{"sessions": entries}, nil },
		"hooks.notify": func(p map[string]any) (any, error) {
			calls = append(calls, p)
			return map[string]any{"hooks": 1}, nil
		},
	})
	f.m.o.TurnNotify = term.NotifyBell
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	if len(calls) != 0 {
		t.Fatalf("the first overview notified: %+v", calls)
	}
	// The running session ends its turn.
	var ran map[string]any
	for _, e := range entries {
		if e["status"] == "running" {
			ran = e
			break
		}
	}
	if ran == nil {
		t.Fatal("the fixture has no running session")
	}
	ran["status"], ran["turn_status"] = "idle", "COMPLETED"
	hubUI(f.m).pollAt = f.m.now
	f.advance(0)
	f.advance(0)
	if len(calls) != 1 || calls[0]["notification_type"] != "agent_completed" || calls[0]["session_id"] != f.m.s.ID() ||
		!strings.HasSuffix(calls[0]["message"].(string), " finished") {
		t.Fatalf("hooks.notify calls: %+v", calls)
	}
}
