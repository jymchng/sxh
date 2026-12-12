package application

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
)

// A turn that progressed and stalled again between two checks records
// session.unstalled before the second session.stalled: the two events
// alternate, one session.stalled per stall (docs/protocol/agents.md).
func TestCheckStallsAlternates(t *testing.T) {
	// The agents module is registered by internal/agents/module, which
	// this package cannot import: register it for this test only.
	moduleMu.Lock()
	moduleFactories[AgentsModuleName] = NewAgentsModule
	moduleMu.Unlock()
	t.Cleanup(func() {
		moduleMu.Lock()
		delete(moduleFactories, AgentsModuleName)
		moduleMu.Unlock()
	})
	s := svcForActors(t)
	ctx := context.Background()
	m := s.Agents()
	if m == nil {
		t.Fatal("no agents module")
	}
	sess, err := s.SessionCreate(ctx, "stall", filepath.Join(t.TempDir(), "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	after := s.cfg.Agents.StallAfter()
	// Every time is in the past, so the daemon's own check loop (which
	// uses the wall clock) decides as the last call here did.
	t0 := time.Now().Add(-10 * after)
	if _, err := s.db.SQL().ExecContext(ctx, `INSERT INTO turns (id, session_id, input, status, created_at, updated_at) VALUES(?,?,?,?,?,?)`,
		"trn_stall", sess.ID, "work", turn.Running.String(), t0.UnixNano(), t0.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.SQL().ExecContext(ctx, `UPDATE sessions SET status=?, current_turn_id=? WHERE id=?`,
		session.Active.String(), "trn_stall", sess.ID); err != nil {
		t.Fatal(err)
	}
	// The session's durable events (session.created) are older than t0.
	if _, err := s.db.SQL().ExecContext(ctx, `UPDATE events SET occurred_at=? WHERE session_id=?`, t0.Add(-time.Hour).UnixNano(), sess.ID); err != nil {
		t.Fatal(err)
	}
	progress := func(at time.Time) {
		m.mu.Lock()
		m.progressAt[sess.ID] = at
		m.mu.Unlock()
	}
	types := func() []string {
		t.Helper()
		rows, err := s.db.SQL().QueryContext(ctx, `SELECT type FROM events WHERE session_id=?
			AND type IN ('session.stalled','session.unstalled') ORDER BY sequence`, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var typ string
			if err := rows.Scan(&typ); err != nil {
				t.Fatal(err)
			}
			out = append(out, typ)
		}
		return out
	}
	want := func(step string, exp ...string) {
		t.Helper()
		got := types()
		if len(got) != len(exp) {
			t.Fatalf("%s: events %v, want %v", step, got, exp)
		}
		for i := range exp {
			if got[i] != exp[i] {
				t.Fatalf("%s: events %v, want %v", step, got, exp)
			}
		}
	}

	progress(t0)
	m.checkStalls(ctx, t0.Add(after/2))
	want("under the threshold")
	m.checkStalls(ctx, t0.Add(2*after))
	want("first stall", "session.stalled")
	m.checkStalls(ctx, t0.Add(3*after))
	want("the same stall checked again", "session.stalled")

	// Progress and a second stall, with no check in between.
	progress(t0.Add(4 * after))
	m.checkStalls(ctx, t0.Add(6*after))
	want("stalled again between two checks", "session.stalled", "session.unstalled", "session.stalled")

	// Progress seen by a check: the usual unstalled.
	progress(t0.Add(7 * after))
	m.checkStalls(ctx, t0.Add(7*after+time.Second))
	want("progress", "session.stalled", "session.unstalled", "session.stalled", "session.unstalled")
}
