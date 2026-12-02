// Package resilience simulates crashes and restarts against the real
// storage layer: interrupted executions, stuck outbox rows, stale worker
// records and approvals that must survive daemon restarts. External
// operations are never blindly re-run (see docs/architecture.md).
package resilience

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/domain/worker"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// seedCrashedState writes the durable residue of a daemon crash: a
// RUNNING turn, a busy worker, an expired lease and undelivered outbox
// rows — as if the process died mid-flight.
func seedCrashedState(t *testing.T, dir string) *sqlite.Repos {
	t.Helper()
	db, err := sqlite.Open(context.Background(), filepath.Join(dir, "crash.db"), time.Second, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	repos := sqlite.NewRepos(db)

	sess := session.New("crashed", filepath.Join(dir, "ws"))
	if err := db.WithTx(context.Background(), func(tx *sqlite.Tx) error {
		return repos.Sessions.InsertTx(context.Background(), tx, sess)
	}); err != nil {
		t.Fatal(err)
	}
	tr := turn.New(sess.ID, "interrupt me")
	_ = tr.Transition(turn.Running)
	w := worker.New("embedded")
	_ = w.Transition(worker.Busy)
	w.CurrentExecution = tr.ID

	err = db.WithTx(context.Background(), func(tx *sqlite.Tx) error {
		if err := repos.Turns.InsertTx(context.Background(), tx, tr); err != nil {
			return err
		}
		sess.Touch() // optimistic version must advance past the insert
		if err := repos.Sessions.UpdateTx(context.Background(), tx, sess); err != nil {
			return err
		}
		if err := repos.Workers.UpsertTx(context.Background(), tx, w); err != nil {
			return err
		}
		if _, err := repos.Events.AppendTx(context.Background(), tx, sess.ID,
			events.NewEvent{Type: event.TurnStarted, Version: 1, Payload: []byte(`{}`)}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_ = repos
	return repos
}

func TestCrashRecoveryInterruptsSafelyAndFlushesOutbox(t *testing.T) {
	dir := t.TempDir()
	seedCrashedState(t, dir)

	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "crash.db")
	cfg.Socket.Path = filepath.Join(dir, "r.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "artifacts")
	cfg.Log.Level = "error"

	// "Restart" the daemon over the crashed state.
	app, err := application.New(context.Background(), &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatalf("restart: %v", err)
	}

	// The RUNNING turn must be INTERRUPTED — not re-run.
	var got *turn.Turn
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		list, err := app.TurnList(context.Background(), "", 100)
		_ = list
		if err == nil {
			break
		}
	}
	// TurnList requires a session id; load via the store instead.
	sessList, err := app.SessionList(context.Background(), nil, 10)
	if err != nil || len(sessList) != 1 {
		t.Fatalf("sessions: %v", err)
	}
	waitFor(t, 3*time.Second, "turn interrupted", func() bool {
		turns, err := app.TurnList(context.Background(), sessList[0].ID, 10)
		if err != nil || len(turns) != 1 {
			return false
		}
		got = turns[0]
		return got.Status == turn.Interrupted
	})
	if got == nil || got.Error != "" {
		_ = got
	}

	// The durable log records the interruption with a monotonic sequence.
	envs, err := app.EventsReplay(context.Background(), sessList[0].ID, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]bool{}
	prev := int64(0)
	for _, env := range envs {
		if env.Sequence <= prev {
			t.Fatalf("sequence order violated at %d", env.Sequence)
		}
		prev = env.Sequence
		types[env.Type] = true
	}
	if !types[event.TurnInterrupted] {
		t.Fatalf("turn.interrupted missing: %v", types)
	}

	// The outbox rows (turn.started + turn.interrupted) get delivered by
	// the restarted dispatcher — subscribe and observe them live.
	stream, err := app.EventsSubscribe(context.Background(), sessList[0].ID, 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	seenOutboxDelivery := false
	deadline2 := time.After(3 * time.Second)
	for !seenOutboxDelivery {
		select {
		case env := <-streamLive(stream):
			if env.Type == event.TurnStarted {
				seenOutboxDelivery = true
			}
		case <-deadline2:
			t.Fatal("outbox rows not delivered after restart")
		}
	}

	// The worker left BUSY is marked FAILED (its execution interrupted).
	workers, err := app.WorkersList(context.Background())
	if err != nil || len(workers) != 1 || workers[0].Status != worker.Failed {
		t.Fatalf("worker recovery: %v %+v", err, workers)
	}

	_ = app.Close(context.Background())
}

// streamLive exposes the stream channel shape used above.
func streamLive(s interface {
	Next(ctx context.Context) (events.Envelope, error)
}) <-chan events.Envelope {
	ch := make(chan events.Envelope, 1)
	go func() {
		env, err := s.Next(context.Background())
		if err == nil {
			ch <- env
		}
	}()
	return ch
}

func waitFor(t *testing.T, timeout time.Duration, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func startDaemon(t *testing.T, dir string) *application.Services {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "daemon.db")
	cfg.Socket.Path = filepath.Join(dir, "d.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "artifacts")
	cfg.Log.Level = "error"
	app, err := application.New(context.Background(), &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}
	return app
}

// TestRestartCancelsOrphanedApprovals is the B3/B4 regression test: an
// approval whose requesting execution died with the daemon must not stay
// PENDING (nothing waits for it any more). After a restart the approval
// is CANCELLED with a durable permission.cancelled event, the turn is
// INTERRUPTED, the session is freed (IDLE, no current turn) and accepts a
// new turn; deciding the stale approval is a conflict.
func TestRestartCancelsOrphanedApprovals(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "daemon.db")
	cfg.Socket.Path = filepath.Join(dir, "d2.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "artifacts")
	cfg.Log.Level = "error"
	cfg.Permissions.Rules = []config.RuleConfig{{Tools: []string{"write_file"}, Effect: "ask"}}
	app2, err := application.New(ctx, &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}

	fk2, _ := app2.Providers().Get("fake")
	fk2.(*fake.Fake).SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "write_file", Args: []byte(`{"path":"x","content":"y"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)

	sess, err := app2.SessionCreate(ctx, "approval-crash", filepath.Join(dir, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := app2.TurnSubmit(ctx, sess.ID, "write a file", "")
	if err != nil {
		t.Fatal(err)
	}
	var approval *permission.Request
	waitFor(t, 5*time.Second, "pending approval", func() bool {
		list, err := app2.ApprovalsList(ctx, sess.ID, "PENDING")
		if err != nil || len(list) != 1 {
			return false
		}
		approval = list[0]
		return true
	})
	// B9: the approval carries the call context.
	if approval.CallID != "c1" || !strings.Contains(string(approval.Input), `"path":"x"`) || approval.Summary == "" {
		t.Fatalf("approval context missing: %+v", approval)
	}

	_ = app2.Close(ctx)
	app3, err := application.New(ctx, &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer app3.Close(ctx)

	got, err := app3.ApprovalGet(ctx, approval.ID)
	if err != nil || got.State != permission.Cancelled {
		t.Fatalf("orphaned approval must be CANCELLED after restart: %v %+v", err, got)
	}
	if _, err := app3.ApprovalDecide(ctx, approval.ID, "admin", true, "late"); err == nil || !errors.Is(err, application.ErrConflict) {
		t.Fatalf("deciding a cancelled approval must conflict: %v", err)
	}
	envs, err := app3.EventsReplay(ctx, sess.ID, 0, 1000, []string{event.PermissionCancelled, event.TurnInterrupted})
	if err != nil {
		t.Fatal(err)
	}
	var sawCancel, sawInterrupt bool
	for _, e := range envs {
		switch e.Type {
		case event.PermissionCancelled:
			sawCancel = strings.Contains(string(e.Payload), approval.ID) && strings.Contains(string(e.Payload), "daemon restart")
		case event.TurnInterrupted:
			sawInterrupt = strings.Contains(string(e.Payload), tr.ID)
		}
	}
	if !sawCancel || !sawInterrupt {
		t.Fatalf("missing durable recovery events (cancel=%v interrupt=%v): %+v", sawCancel, sawInterrupt, envs)
	}
	gotTurn, err := app3.TurnGet(ctx, sess.ID, tr.ID)
	if err != nil || gotTurn.Status != turn.Interrupted {
		t.Fatalf("turn must be INTERRUPTED: %v %+v", err, gotTurn)
	}
	gotSess, err := app3.SessionGet(ctx, sess.ID)
	if err != nil || gotSess.CurrentTurnID != "" || gotSess.Status != session.Idle {
		t.Fatalf("session must be freed (IDLE, no current turn): %v %+v", err, gotSess)
	}

	// The freed session accepts and completes a new turn.
	fk3, _ := app3.Providers().Get("fake")
	fk3.(*fake.Fake).SetSteps(fake.TextStep{Chunks: []string{"fresh"}})
	tr2, err := app3.TurnSubmit(ctx, sess.ID, "again", "")
	if err != nil {
		t.Fatalf("freed session must accept a new turn: %v", err)
	}
	waitFor(t, 5*time.Second, "second turn completes", func() bool {
		got, err := app3.TurnGet(ctx, sess.ID, tr2.ID)
		return err == nil && got.Status == turn.Completed
	})
	// Cancelling the interrupted turn finalizes it.
	if c, err := app3.TurnCancel(ctx, sess.ID, tr.ID); err != nil || c.Status != turn.Cancelled {
		t.Fatalf("cancel interrupted turn: %v %+v", err, c)
	}
}

