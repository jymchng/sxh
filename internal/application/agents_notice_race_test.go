package application

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// D346-09 race: a background child waits on its monitor; a monitor
// notice turn (T2) continues its run; while T2 runs, the monitor's end
// notice (T3) is queued and the monitor ends. When T2 ends, no
// background work is left, but T3, the notice of that work, is still to
// come: the run stays open and T3 continues it (one subagent.started,
// one completion), whichever of T2's end and T3's start is handled
// first. The order is the test's: it calls the module's handlers
// itself (no monitor manager runs, so the monitor reads as ended).
func TestNoticeQueuedAtTurnEndContinuesTheRun(t *testing.T) {
	moduleMu.Lock()
	moduleFactories[AgentsModuleName] = NewAgentsModule
	moduleMu.Unlock()
	t.Cleanup(func() {
		moduleMu.Lock()
		delete(moduleFactories, AgentsModuleName)
		moduleMu.Unlock()
	})
	stallLoopPaused.Store(true)
	t.Cleanup(func() { stallLoopPaused.Store(false) })
	s := svcForActors(t)
	ctx := context.Background()
	m := s.Agents()
	if m == nil {
		t.Fatal("no agents module")
	}
	ws := filepath.Join(t.TempDir(), "ws")
	parent, err := s.SessionCreate(ctx, "parent", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	addTurn := func(id, sessionID string, st turn.Status, result string, at time.Time) {
		t.Helper()
		tr := &turn.Turn{
			ID: id, SessionID: sessionID, Input: "<summary>Monitor", Status: st, Result: result,
			CreatedAt: at, UpdatedAt: at, Metadata: map[string]string{"source": SourceMonitor},
		}
		if turnEnded(st) {
			tr.StartedAt, tr.CompletedAt = &at, &at
		}
		if err := s.repos.Turns.InsertTx(ctx, s.db.SQL(), tr); err != nil {
			t.Fatal(err)
		}
	}
	// spawn makes a background child whose run is bound to its ended
	// monitor-notice turn T2 and that has the end notice T3 in state t3.
	spawn := func(name string, t3 turn.Status) (childID, t2, t3ID string) {
		t.Helper()
		child, err := s.SessionCreateWith(ctx, CreateOptions{
			Name: name, WorkspacePath: ws,
			Lineage: session.Lineage{Kind: session.KindSubagent, ParentSessionID: parent.ID, ParentTurnID: "trn_p", ParentCallID: "call_" + name},
		})
		if err != nil {
			t.Fatal(err)
		}
		t2, t3ID = "trn_"+name+"_2", "trn_"+name+"_3"
		addTurn(t2, child.ID, turn.Completed, "monitor reported", now)
		addTurn(t3ID, child.ID, t3, "", now.Add(time.Millisecond))
		if err := m.runs.InsertRunTx(ctx, s.db.SQL(), &sqlite.SubagentRun{
			ChildSessionID: child.ID, ParentSessionID: parent.ID, ParentTurnID: "trn_p", ParentCallID: "call_" + name,
			ChildTurnID: t2, Description: name, SubagentType: "general-purpose", Background: true,
			Status: sqlite.RunRunning, Runs: 1, StartedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		return child.ID, t2, t3ID
	}
	starts := func(childID string) int {
		t.Helper()
		evs, err := s.EventsReplay(ctx, parent.ID, 0, 10000, []string{event.SubagentStarted})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range evs {
			var p map[string]any
			if json.Unmarshal(e.Payload, &p) == nil && p["child_session_id"] == childID {
				n++
			}
		}
		return n
	}
	continued := func(what, childID, t3 string) {
		t.Helper()
		run, err := m.runs.GetRunTx(ctx, s.db.SQL(), childID)
		if err != nil {
			t.Fatal(err)
		}
		if run.Status != sqlite.RunRunning || run.ChildTurnID != t3 || run.Runs != 1 {
			t.Errorf("%s: the end notice did not continue the run: status %s turn %s runs %d", what, run.Status, run.ChildTurnID, run.Runs)
		}
		if n := starts(childID); n != 0 {
			t.Errorf("%s: %d subagent.started, want none (the notice continues run 1)", what, n)
		}
	}

	// Each ordering is checked even when the other fails.
	// T2's end is handled first, T3 still queued.
	a, a2, a3 := spawn("ended_first", turn.Queued)
	m.finishRun(ctx, a, a2, false)
	if run, _ := m.runs.GetRunTx(ctx, s.db.SQL(), a); run == nil || run.Status != sqlite.RunRunning {
		t.Errorf("turn end first: the run finished with its end notice queued: %+v", run)
	}
	if _, err := m.onTurnStart(ctx, TurnStart{SessionID: a, TurnID: a3, Source: SourceMonitor}); err != nil {
		t.Fatal(err)
	}
	continued("turn end first", a, a3)

	// T3 starts before T2's end is handled.
	b, _, b3 := spawn("started_first", turn.Running)
	if _, err := m.onTurnStart(ctx, TurnStart{SessionID: b, TurnID: b3, Source: SourceMonitor}); err != nil {
		t.Fatal(err)
	}
	continued("notice start first", b, b3)
}
