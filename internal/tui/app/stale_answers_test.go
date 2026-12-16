package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Stale fetched answers (the modsUI.live pattern, MOD-102), for the other
// lists an event also changes: an answer the daemon computed before an
// event that the TUI applied first is dropped and the list read again.

// A process.list answer read while the process ran, applied after its
// process.exited, would bring the process back to running.
func TestStaleProcessListIsReadAgain(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	running := map[string]any{"processes": []any{map[string]any{"id": "p1", "session_id": "ses-1", "command": "sleep 9", "status": "running"}}}
	exited := map[string]any{"processes": []any{map[string]any{"id": "p1", "session_id": "ses-1", "command": "sleep 9", "status": "exited", "exit_code": 0}}}
	f.link.Respond("process.list", running)
	read := seedProcesses(f.m)
	stale := read() // the daemon answered while p1 ran
	code := 0
	f.emit(f.ev("process.exited", map[string]any{"process_id": "p1", "exit_code": code, "reason": "exited"}))
	f.link.Respond("process.list", exited)
	n := len(f.link.CallsTo("process.list"))
	f.send(stale)
	if got := len(f.link.CallsTo("process.list")) - n; got != 1 {
		t.Fatalf("process.list reads after the overtaken answer = %d, want 1", got)
	}
	if p := f.m.s.Background().Process("p1"); p == nil || p.Status != "exited" {
		t.Fatalf("p1 = %+v, want exited", p)
	}
	// An answer no event overtook applies as it is.
	f.link.Respond("process.list", running)
	f.run(seedProcesses(f.m), 0)
	if p := f.m.s.Background().Process("p1"); p.Status != "running" {
		t.Fatalf("a current answer was not applied: %+v", p)
	}
}

// session.goal.get answered before goal.cleared must not bring the goal
// back.
func TestStaleGoalIsReadAgain(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.link.Respond("session.goal.get", map[string]any{"goal": map[string]any{"condition": "tests pass"}})
	stale := seedGoal(f.m)()
	f.emit(f.ev("goal.cleared", map[string]any{}))
	f.link.Respond("session.goal.get", map[string]any{"goal": nil})
	f.send(stale)
	if g := f.m.s.Background().Goal(); g != nil {
		t.Fatalf("goal after an overtaken answer = %+v, want none", g)
	}
}

// Each list's area counts its own events; frequent progress events do
// not (they would read the list again for as long as a child streams).
func TestLiveAreasCountTheirEvents(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	cases := []struct {
		typ  string
		area string
		bump bool
	}{
		{"process.started", state.LiveProcesses, true},
		{"process.output", state.LiveProcesses, false},
		{"monitor.ended", state.LiveMonitors, true},
		{"schedule.deleted", state.LiveSchedules, true},
		{"goal.set", state.LiveGoal, true},
		{"usage.recorded", state.LiveGoal, true},
		{"subagent.completed", state.LiveTree, true},
		{"message.sent", state.LiveTree, true},
		{"subagent.progress", state.LiveTree, false},
		{"workflow.ended", state.LiveWorkflows, true},
		{"workflow.progress", state.LiveWorkflows, false},
	}
	for _, c := range cases {
		before := f.m.s.LiveGen(c.area)
		f.emit(f.eph(c.typ, map[string]any{"session_id": "ses-1"}))
		if moved := f.m.s.LiveGen(c.area) != before; moved != c.bump {
			t.Errorf("%s moved %s = %v, want %v", c.typ, c.area, moved, c.bump)
		}
	}
}

// A session.send_message answer carries the child's absolute queued
// count; its own message.sent event adds one. Whichever comes first,
// the count is the daemon's.
func TestSendAnswerAndMessageSentCountOnce(t *testing.T) {
	for _, eventFirst := range []bool{false, true} {
		f := newFixture(t, daemonlink.RoleApprover)
		s := f.m.s
		f.emit(f.eph("subagent.started", map[string]any{"child_session_id": "c1", "call_id": "call-1"}))
		live := s.LiveGen(state.LiveTree)
		sent := f.eph("message.sent", map[string]any{"message_id": "m1", "to_session_id": "c1", "outcome": "queued"})
		if eventFirst {
			f.emit(sent)
			s.SentQueued("c1", "m1", 1, live)
		} else {
			s.SentQueued("c1", "m1", 1, live)
			f.emit(sent)
		}
		if q := s.Agents().Get("c1").Queued; q != 1 {
			t.Fatalf("eventFirst=%v: queued = %d, want 1", eventFirst, q)
		}
	}
}

// A settings read answered before this client's own write would put the
// old value back: it is read again.
func TestStalePrefsReadIsReadAgain(t *testing.T) {
	f := cfgFixture(t, nil, nil)
	stale := f.m.reloadPrefs()() // read before the write
	f.run(f.m.setPref(prefs.AwaySummary, false), 0)
	if f.m.prefs.Bool(prefs.AwaySummary, true) {
		t.Fatal("the write did not apply")
	}
	f.send(stale)
	if f.m.prefs.Bool(prefs.AwaySummary, true) {
		t.Fatal("an overtaken settings read put the old value back")
	}
	// Two reads: the older answer, arriving last, is dropped.
	first := f.m.reloadPrefs()
	second := f.m.reloadPrefs()
	f.run(second, 0)
	f.send(first())
	if f.m.prefs.Bool(prefs.AwaySummary, true) {
		t.Fatal("a dropped read changed the value")
	}
}

// An extension change while /mcp's list is on its way: the dialog's
// baseline is the revision before the request, so it reads the list
// again instead of showing the older answer as current.
func TestExtDialogBaselineBeforeTheRequest(t *testing.T) {
	f := mcpFixture(t)
	open := f.m.mcpOpen("")
	answer := open() // read before the change
	f.emit(f.eph("extensions.reloaded", map[string]any{"session_id": "ses-1"}))
	n := len(f.link.CallsTo("mcp.list"))
	f.send(answer)
	f.send(nil)
	if got := len(f.link.CallsTo("mcp.list")) - n; got != 1 {
		t.Fatalf("mcp.list reads after an answer older than the change = %d, want 1", got)
	}
	// No change meanwhile: no extra read.
	f.key("esc")
	f.run(f.m.mcpOpen(""), 0)
	n = len(f.link.CallsTo("mcp.list"))
	f.send(nil)
	if got := len(f.link.CallsTo("mcp.list")) - n; got != 0 {
		t.Fatalf("mcp.list reads with no change = %d, want 0", got)
	}
}
