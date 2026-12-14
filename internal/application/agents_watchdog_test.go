package application

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Knowledge 16:42: the stall time of a background agent is
// CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS (1 to 2147483647 ms), else the
// stream idle time (at least 300 s) plus 300 s (Claude Code 2.1.337,
// yia).
func TestAsyncAgentStallTimeout(t *testing.T) {
	env := map[string]string{}
	lookup := func(name string) (string, bool) { v, ok := env[name]; return v, ok }
	check := func(want time.Duration) {
		t.Helper()
		if got := asyncAgentStallTimeout(lookup); got != want {
			t.Fatalf("%v: %s, want %s", env, got, want)
		}
	}
	check(600 * time.Second)
	env["CLAUDE_STREAM_IDLE_TIMEOUT_MS"] = "1000" // under the floor of 300 s
	check(600 * time.Second)
	env["CLAUDE_STREAM_IDLE_TIMEOUT_MS"] = "900000"
	check(1200 * time.Second)
	env["CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS"] = "0" // under 1: ignored
	check(1200 * time.Second)
	env["CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS"] = "abc"
	check(1200 * time.Second)
	env["CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS"] = "2500"
	check(2500 * time.Millisecond)
	env["CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS"] = "99999999999" // over the bound: the bound
	check(2147483647 * time.Millisecond)
	delete(env, "CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS")
	env["SXH_ASYNC_AGENT_STALL_TIMEOUT_MS"] = "4000" // the SXH_ name of the pair
	check(4 * time.Second)
	if got := AsyncAgentStallText(2500 * time.Millisecond); got != "Agent stalled: no progress for 3s (stream watchdog did not recover)" {
		t.Fatal(got)
	}
	if got := AsyncAgentStallText(600 * time.Second); got != "Agent stalled: no progress for 600s (stream watchdog did not recover)" {
		t.Fatal(got)
	}
}

// The watchdog ends a background agent that made no progress for the
// stall time: its run fails with Claude Code's text. A tool call in
// flight starts the time again; a foreground agent is left alone.
func TestAsyncAgentStallWatchdog(t *testing.T) {
	moduleMu.Lock()
	moduleFactories[AgentsModuleName] = NewAgentsModule
	moduleMu.Unlock()
	t.Cleanup(func() {
		moduleMu.Lock()
		delete(moduleFactories, AgentsModuleName)
		moduleMu.Unlock()
	})
	t.Setenv("CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS", "2000")
	// This test is the clock: the module's real-time loop stays out.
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
	// The clock starts now: events the module writes itself (session.stalled)
	// carry the real time, and the last progress is the latest of those and
	// the times set below, so a clock in the past could never stall.
	t0 := time.Now()
	spawn := func(name string, background bool) (childID, turnID string) {
		t.Helper()
		child, err := s.SessionCreateWith(ctx, CreateOptions{
			Name: name, WorkspacePath: ws,
			Lineage: session.Lineage{Kind: session.KindSubagent, ParentSessionID: parent.ID, ParentTurnID: "trn_p", ParentCallID: "call_" + name},
		})
		if err != nil {
			t.Fatal(err)
		}
		turnID = "trn_" + name
		if _, err := s.db.SQL().ExecContext(ctx, `INSERT INTO turns (id, session_id, input, status, created_at, updated_at) VALUES(?,?,?,?,?,?)`,
			turnID, child.ID, "work", turn.Running.String(), t0.UnixNano(), t0.UnixNano()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.SQL().ExecContext(ctx, `UPDATE sessions SET status=?, current_turn_id=? WHERE id=?`,
			session.Active.String(), turnID, child.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.SQL().ExecContext(ctx, `UPDATE events SET occurred_at=? WHERE session_id=?`, t0.Add(-time.Hour).UnixNano(), child.ID); err != nil {
			t.Fatal(err)
		}
		if err := m.runs.InsertRunTx(ctx, s.db.SQL(), &sqlite.SubagentRun{
			ChildSessionID: child.ID, ParentSessionID: parent.ID, ParentTurnID: "trn_p", ParentCallID: "call_" + name,
			ChildTurnID: turnID, Description: name, SubagentType: "general-purpose", Background: background, StartedAt: t0,
		}); err != nil {
			t.Fatal(err)
		}
		return child.ID, turnID
	}
	bg, bgTurn := spawn("bg", true)
	fg, _ := spawn("fg", false)
	progress := func(id string, at time.Time, phase string) {
		m.mu.Lock()
		m.progressAt[id] = at
		a := m.activity[id]
		a.phase, a.at = phase, at
		m.activity[id] = a
		m.mu.Unlock()
	}
	fired := func(id string) bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		_, ok := m.watchdogFired[id]
		return ok
	}
	progress(bg, t0, "responding")
	progress(fg, t0, "responding")
	m.checkStalls(ctx, t0.Add(time.Second))
	if fired(bg) {
		t.Fatal("fired before the stall time")
	}
	// A tool call in flight: the time starts again.
	progress(bg, t0, "tool_call")
	m.checkStalls(ctx, t0.Add(3*time.Second))
	if fired(bg) {
		t.Fatal("fired with a tool call in flight")
	}
	progress(bg, t0, "responding")
	// Well past the 2 s stall time, so events written meanwhile (real time,
	// a little after t0) still leave a stall.
	m.checkStalls(ctx, t0.Add(10*time.Second))
	// The watchdog cancels the turn on its own goroutine, and the run's end
	// takes the mark (takeWatchdog): a fast cancel can end the run with the
	// watchdog's text before this check, which is a firing too.
	endedByWatchdog := func() bool {
		run, err := m.runs.GetRunTx(ctx, s.db.SQL(), bg)
		return err == nil && run.Status == sqlite.RunFailed && strings.HasPrefix(run.Error, "Agent stalled:")
	}
	if !fired(bg) && !endedByWatchdog() {
		t.Fatal("the watchdog did not fire after 3 s without progress (time 2 s)")
	}
	if fired(fg) {
		t.Fatal("the watchdog ended a foreground agent")
	}
	// The abort ends the turn; the run then fails with the watchdog's
	// text. (The turn row was written by hand, so it is ended by hand
	// when the session's actor does not know it.)
	want := "Agent stalled: no progress for 2s (stream watchdog did not recover)"
	deadline := time.Now().Add(20 * time.Second)
	for {
		run, err := m.runs.GetRunTx(ctx, s.db.SQL(), bg)
		if err == nil && run.Status == sqlite.RunFailed {
			if run.Error != want {
				t.Fatalf("run error %q, want %q", run.Error, want)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run not failed: %+v %v", run, err)
		}
		if tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), bgTurn); err == nil && !tr.Status.Terminal() && time.Since(deadline.Add(-20*time.Second)) > time.Second {
			if _, err := s.db.SQL().ExecContext(ctx, `UPDATE turns SET status=?, error='cancelled' WHERE id=?`, turn.Cancelled.String(), bgTurn); err != nil {
				t.Fatal(err)
			}
		}
		m.finishRun(ctx, bg, bgTurn, false)
		time.Sleep(50 * time.Millisecond)
	}
	if run, _ := m.runs.GetRunTx(ctx, s.db.SQL(), fg); run == nil || run.Status != sqlite.RunRunning {
		t.Fatalf("foreground run: %+v", run)
	}
}
