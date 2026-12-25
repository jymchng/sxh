package sqlite

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/scheduler"
)

func e1Session(t *testing.T, db *DB) string {
	t.Helper()
	s := session.New("demo", "/tmp/ws")
	if err := db.WithTx(context.Background(), func(tx *Tx) error {
		return SessionRepo{}.InsertTx(context.Background(), tx, s)
	}); err != nil {
		t.Fatal(err)
	}
	return s.ID
}

func TestProcessRepoRoundTrip(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	sid, other := e1Session(t, db), e1Session(t, db)
	repo := ProcessRepo{}
	now := time.Now().UTC().Truncate(time.Microsecond)
	p := &procs.Process{
		ID: "prc_1", SessionID: sid, TurnID: "trn_1", CallID: "call_1", Name: "build", Command: "make all", Cwd: "/tmp/ws",
		StartedBy: procs.StartedByAgent, PID: 4242, PGID: 4242, StartTicks: 987654321, Status: procs.StatusRunning,
		NotifyOnExit: true, Promoted: true, LogPath: "/data/procs/prc_1.log", StartedAt: now,
	}
	q := &procs.Process{ID: "prc_2", SessionID: other, Command: "sleep 1", Cwd: "/", StartedBy: procs.StartedByUser,
		PID: 1, PGID: 1, Status: procs.StatusRunning, LogPath: "x", StartedAt: now.Add(time.Second)}
	for _, x := range []*procs.Process{p, q} {
		if err := repo.InsertTx(ctx, db.SQL(), x); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.GetTx(ctx, db.SQL(), "prc_1")
	if err != nil || !reflect.DeepEqual(got, p) {
		t.Fatalf("round trip:\n got %+v\nwant %+v (%v)", got, p, err)
	}
	if running, _ := repo.RunningTx(ctx, db.SQL()); len(running) != 2 || running[0].ID != "prc_1" {
		t.Fatalf("running: %+v", running)
	}
	code, end := 137, now.Add(time.Minute)
	p.Status, p.ExitCode, p.Signal, p.Detail, p.OutputBytes, p.EndedAt = procs.StatusKilled, &code, "KILL", "stop requested", 12345, &end
	if err := repo.UpdateTx(ctx, db.SQL(), p); err != nil {
		t.Fatal(err)
	}
	if got, _ = repo.GetTx(ctx, db.SQL(), "prc_1"); !reflect.DeepEqual(got, p) {
		t.Fatalf("after update:\n got %+v\nwant %+v", got, p)
	}
	if running, _ := repo.RunningTx(ctx, db.SQL()); len(running) != 1 {
		t.Fatalf("running after exit: %+v", running)
	}
	if list, _ := repo.ListTx(ctx, db.SQL(), sid, 0); len(list) != 1 || list[0].ID != "prc_1" {
		t.Fatalf("session list: %+v", list)
	}
	if list, _ := repo.ListTx(ctx, db.SQL(), "", 0); len(list) != 2 || list[0].ID != "prc_2" {
		t.Fatalf("global list must be newest first: %+v", list)
	}
	if list, _ := repo.ListTx(ctx, db.SQL(), "", 1); len(list) != 1 {
		t.Fatalf("limit: %+v", list)
	}
	if _, err := repo.GetTx(ctx, db.SQL(), "prc_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if err := repo.UpdateTx(ctx, db.SQL(), &procs.Process{ID: "prc_missing"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing: %v", err)
	}
	// A process must belong to an existing session.
	if err := repo.InsertTx(ctx, db.SQL(), &procs.Process{ID: "prc_3", SessionID: "ses_missing", Command: "x", Cwd: "/", StartedBy: "user", Status: procs.StatusRunning, LogPath: "x", StartedAt: now}); err == nil {
		t.Fatal("want a foreign key error")
	}
}

func TestMonitorRepoRoundTrip(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	sid := e1Session(t, db)
	repo := MonitorRepo{}
	now := time.Now().UTC().Truncate(time.Microsecond)
	deadline := now.Add(time.Hour)
	m := &procs.Monitor{
		ID: "mon_1", SessionID: sid, TurnID: "trn_1", ProcessID: "prc_1", Command: "tail -f log", Description: "errors",
		Pattern: "^ERROR", DeadlineAt: &deadline, State: procs.MonitorActive, CreatedAt: now,
	}
	if err := repo.InsertTx(ctx, db.SQL(), m); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetTx(ctx, db.SQL(), "mon_1")
	if err != nil || !reflect.DeepEqual(got, m) {
		t.Fatalf("round trip:\n got %+v\nwant %+v (%v)", got, m, err)
	}
	if act, _ := repo.ActiveTx(ctx, db.SQL()); len(act) != 1 {
		t.Fatalf("active: %+v", act)
	}
	end := now.Add(time.Minute)
	m.State, m.EndReason, m.EndDetail, m.FiredCount, m.LineCount, m.EndedAt = procs.MonitorExpired, procs.ReasonExpired, "deadline", 3, 17, &end
	if err := repo.UpdateTx(ctx, db.SQL(), m); err != nil {
		t.Fatal(err)
	}
	if got, _ = repo.GetTx(ctx, db.SQL(), "mon_1"); !reflect.DeepEqual(got, m) {
		t.Fatalf("after update:\n got %+v\nwant %+v", got, m)
	}
	if act, _ := repo.ActiveTx(ctx, db.SQL()); len(act) != 0 {
		t.Fatalf("active after end: %+v", act)
	}
	if list, _ := repo.ListTx(ctx, db.SQL(), sid, 0); len(list) != 1 {
		t.Fatalf("list: %+v", list)
	}
	if _, err := repo.GetTx(ctx, db.SQL(), "mon_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestScheduleRepo(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	sid := e1Session(t, db)
	repo := ScheduleRepo{}
	now := time.Now().UTC().Truncate(time.Microsecond)
	next, exp := now.Add(time.Minute), now.Add(30*24*time.Hour)
	s := &scheduler.Schedule{
		ID: "sch_1", SessionID: sid, Prompt: "check", Kind: scheduler.KindRecurring, IntervalMS: 60000, NextRunAt: &next,
		Enabled: true, CreatedBy: scheduler.CreatedByUser, ExpiresAt: &exp, MaxRuns: 5, Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	if err := repo.InsertTx(ctx, db.SQL(), s); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetTx(ctx, db.SQL(), "sch_1")
	if err != nil || !reflect.DeepEqual(got, s) {
		t.Fatalf("round trip:\n got %+v\nwant %+v (%v)", got, s, err)
	}
	// Due: not before next_run_at, yes at it.
	if due, _ := repo.DueTx(ctx, db.SQL(), now); len(due) != 0 {
		t.Fatalf("due early: %+v", due)
	}
	if due, _ := repo.DueTx(ctx, db.SQL(), next); len(due) != 1 {
		t.Fatalf("due at next_run_at: %+v", due)
	}
	// Compare-and-swap: a stale copy loses.
	stale := *got
	last := now.Add(time.Minute)
	s.RunCount, s.LastRunAt, s.LastTurnID, s.SkippedCount = 1, &last, "trn_9", 2
	if err := repo.UpdateTx(ctx, db.SQL(), s); err != nil || s.Version != 2 {
		t.Fatalf("update: %v version=%d", err, s.Version)
	}
	stale.Enabled = false
	if err := repo.UpdateTx(ctx, db.SQL(), &stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale update: %v", err)
	}
	if got, _ = repo.GetTx(ctx, db.SQL(), "sch_1"); !reflect.DeepEqual(got, s) || !got.Enabled {
		t.Fatalf("after CAS:\n got %+v\nwant %+v", got, s)
	}
	// A paused schedule is not due, but one past its expiry is (so it
	// can be ended).
	s.Enabled = false
	if err := repo.UpdateTx(ctx, db.SQL(), s); err != nil {
		t.Fatal(err)
	}
	if due, _ := repo.DueTx(ctx, db.SQL(), next.Add(time.Hour)); len(due) != 0 {
		t.Fatalf("paused schedule due: %+v", due)
	}
	if due, _ := repo.DueTx(ctx, db.SQL(), exp); len(due) != 1 {
		t.Fatalf("expired paused schedule must be due: %+v", due)
	}
	// Ended schedules are never due and get pruned after the cutoff.
	ended := now.Add(2 * time.Minute)
	s.EndReason, s.EndedAt, s.NextRunAt = scheduler.EndExpired, &ended, nil
	if err := repo.UpdateTx(ctx, db.SQL(), s); err != nil {
		t.Fatal(err)
	}
	if due, _ := repo.DueTx(ctx, db.SQL(), exp.Add(time.Hour)); len(due) != 0 {
		t.Fatalf("ended schedule due: %+v", due)
	}
	if n, _ := repo.PruneEndedTx(ctx, db.SQL(), ended); n != 0 {
		t.Fatalf("pruned %d before the cutoff", n)
	}
	if list, _ := repo.ListTx(ctx, db.SQL(), sid); len(list) != 1 {
		t.Fatalf("list: %+v", list)
	}
	if n, _ := repo.PruneEndedTx(ctx, db.SQL(), ended.Add(time.Second)); n != 1 {
		t.Fatalf("pruned %d, want 1", n)
	}
	if err := repo.UpdateTx(ctx, db.SQL(), s); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update of a deleted row: %v", err)
	}
	if err := repo.DeleteTx(ctx, db.SQL(), "sch_1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing: %v", err)
	}
	if list, _ := repo.ListTx(ctx, db.SQL(), ""); len(list) != 0 {
		t.Fatalf("list all: %+v", list)
	}
}

func TestGoalRepo(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	sid := e1Session(t, db)
	repo := GoalRepo{}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if _, err := repo.GetTx(ctx, db.SQL(), sid); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no goal: %v", err)
	}
	g := &goals.Goal{SessionID: sid, Condition: "tests pass", MaxIterations: 20, SetBy: "cli_1", SetAt: now, UpdatedAt: now}
	if err := repo.PutTx(ctx, db.SQL(), g); err != nil {
		t.Fatal(err)
	}
	g.Iterations, g.Evaluations, g.LastReason, g.PendingTurnID, g.UpdatedAt = 2, 3, "still failing", "trn_5", now.Add(time.Second)
	if err := repo.PutTx(ctx, db.SQL(), g); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetTx(ctx, db.SQL(), sid)
	if err != nil || !reflect.DeepEqual(got, g) {
		t.Fatalf("round trip:\n got %+v\nwant %+v (%v)", got, g, err)
	}
	// OWN-120: who paused the goal and its deferral state are stored
	// (a daemon restart keeps them), and the goals with deferral state
	// can be listed.
	if list, err := repo.ListDeferredTx(ctx, db.SQL()); err != nil || len(list) != 0 {
		t.Fatalf("deferred before any: %+v, %v", list, err)
	}
	g.PausedAt, g.PausedReason, g.PausedBy = &now, "waiting on a review", goals.PausedModel
	g.State = &goals.DeferralState{Since: now.Add(-time.Hour), Checkins: 2, LastPass: now.Add(-time.Minute), IdleCheckins: 1}
	if err := repo.PutTx(ctx, db.SQL(), g); err != nil {
		t.Fatal(err)
	}
	if got, err = repo.GetTx(ctx, db.SQL(), sid); err != nil || !reflect.DeepEqual(got, g) {
		t.Fatalf("round trip with state:\n got %+v %+v\nwant %+v %+v (%v)", got, got.State, g, g.State, err)
	}
	if list, err := repo.ListDeferredTx(ctx, db.SQL()); err != nil || len(list) != 1 || !reflect.DeepEqual(list[0], g) {
		t.Fatalf("deferred: %+v, %v", list, err)
	}
	g.State = nil
	if err := repo.PutTx(ctx, db.SQL(), g); err != nil {
		t.Fatal(err)
	}
	if list, err := repo.ListDeferredTx(ctx, db.SQL()); err != nil || len(list) != 0 {
		t.Fatalf("deferred after the run: %+v, %v", list, err)
	}
	if err := repo.DeleteTx(ctx, db.SQL(), sid); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteTx(ctx, db.SQL(), sid); err != nil {
		t.Fatalf("deleting an absent goal is not an error: %v", err)
	}
	if _, err := repo.GetTx(ctx, db.SQL(), sid); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestNoticeRepoTakeOnce(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	sid, other := e1Session(t, db), e1Session(t, db)
	repo := NoticeRepo{}
	now := time.Now().UTC()
	for _, n := range []struct{ sid, text string }{{sid, "first"}, {other, "elsewhere"}, {sid, "second"}} {
		if err := repo.AddTx(ctx, db.SQL(), n.sid, procs.NoticeLost, n.text, now); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := repo.CountHeldTx(ctx, db.SQL(), sid); err != nil || n != 2 {
		t.Fatalf("held = %d, %v", n, err)
	}
	var got []string
	if err := db.WithTx(ctx, func(tx *Tx) error {
		var err error
		got, err = repo.TakeTx(ctx, tx, sid, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"first", "second"}) {
		t.Fatalf("take = %v", got)
	}
	again, err := repo.TakeTx(ctx, db.SQL(), sid, now)
	if err != nil || len(again) != 0 {
		t.Fatalf("second take = %v, %v", again, err)
	}
	if n, _ := repo.CountHeldTx(ctx, db.SQL(), other); n != 1 {
		t.Fatalf("other session's notice was taken")
	}
}

func TestE1RowsCascadeWithSession(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	sid := e1Session(t, db)
	now := time.Now().UTC()
	if err := db.WithTx(ctx, func(tx *Tx) error {
		if err := (ProcessRepo{}).InsertTx(ctx, tx, &procs.Process{ID: "prc_c", SessionID: sid, Command: "true", Cwd: "/",
			StartedBy: procs.StartedByUser, Status: procs.StatusExited, LogPath: "x", StartedAt: now}); err != nil {
			return err
		}
		if err := (MonitorRepo{}).InsertTx(ctx, tx, &procs.Monitor{ID: "mon_c", SessionID: sid, ProcessID: "prc_c",
			Description: "d", State: procs.MonitorEnded, CreatedAt: now}); err != nil {
			return err
		}
		if err := (ScheduleRepo{}).InsertTx(ctx, tx, &scheduler.Schedule{ID: "sch_c", SessionID: sid, Prompt: "p",
			Kind: scheduler.KindRecurring, IntervalMS: 60000, Enabled: true, CreatedBy: scheduler.CreatedByUser,
			CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := (GoalRepo{}).PutTx(ctx, tx, &goals.Goal{SessionID: sid, Condition: "c", MaxIterations: 1, SetAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := (NoticeRepo{}).AddTx(ctx, tx, sid, procs.NoticeStopped, "n", now); err != nil {
			return err
		}
		return SessionRepo{}.DeleteTx(ctx, tx, sid)
	}); err != nil {
		t.Fatalf("deleting a session with BE-E1 rows: %v", err)
	}
	for _, table := range []string{"processes", "monitors", "schedules", "goals", "agent_notices"} {
		var n int
		if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s: %d rows left (%v)", table, n, err)
		}
	}
}
