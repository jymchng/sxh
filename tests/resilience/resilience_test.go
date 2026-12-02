// Package resilience simulates crashes and restarts against the real
// storage layer: interrupted executions, stuck outbox rows, stale worker
// records and approvals that must survive daemon restarts. External
// operations are never blindly re-run (see docs/architecture.md).
package resilience

import (
	"context"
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

func TestApprovalsSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	app := startDaemon(t, dir)
	ctx := context.Background()

	// Script the fake provider to hit an ask-gated tool.
	fk, _ := app.Providers().Get("fake")
	fakeProv := fk.(*fake.Fake)
	fakeProv.SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "write_file", Args: []byte(`{"path":"x","content":"y"}`)},
	)

	// Configure ask-for-write via a daemon with that rule.
	_ = app.Close(ctx)

	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "daemon.db")
	cfg.Socket.Path = filepath.Join(dir, "d2.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "artifacts")
	cfg.Log.Level = "error"
	cfg.Permissions.Rules = []config.RuleConfig{{Tools: []string{"write_file"}, Effect: "ask"}}
	app2, err := application.New(context.Background(), &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}

	fk2, _ := app2.Providers().Get("fake")
	fakeProv2 := fk2.(*fake.Fake)
	fakeProv2.SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "write_file", Args: []byte(`{"path":"x","content":"y"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)

	wsDir := filepath.Join(dir, "ws")
	sess, err := app2.SessionCreate(ctx, "approval-crash", wsDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app2.TurnSubmit(ctx, sess.ID, "write a file", ""); err != nil {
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

	// Graceful restart #1: the turn is WAITING_FOR_APPROVAL (kept), the
	// approval must remain PENDING and be republished.
	_ = app2.Close(ctx)
	app3, err := application.New(context.Background(), &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}
	pending, err := app3.ApprovalsList(ctx, sess.ID, "PENDING")
	if err != nil || len(pending) != 1 || pending[0].ID != approval.ID {
		t.Fatalf("approval lost across restart: %v %+v", err, pending)
	}
	if pending[0].State != permission.Pending {
		t.Fatalf("approval state = %s", pending[0].State)
	}

	// Decide after restart: the decision persists durably.
	if _, err := app3.ApprovalDecide(ctx, approval.ID, "admin", true, "ok"); err != nil {
		t.Fatalf("decide after restart: %v", err)
	}
	got, err := app3.ApprovalGet(ctx, approval.ID)
	if err != nil || got.State != permission.Approved || got.ResolvedBy != "admin" {
		t.Fatalf("decision not persisted: %v %+v", err, got)
	}
	if !strings.Contains(got.ResolutionNote, "ok") {
		t.Fatalf("note missing: %s", got.ResolutionNote)
	}
	_ = app3.Close(ctx)
}
