package sqlite

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/domain/worker"
	"github.com/sxh-io/sxh/internal/events"
)

// openTestDB opens a unique shared-cache in-memory database with the
// schema applied.
func openTestDB(t *testing.T) *DB {
	t.Helper()
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	dsn := fmt.Sprintf("file:sxh_t_%s?mode=memory&cache=shared", hex.EncodeToString(b[:]))
	db, err := Open(context.Background(), dsn, time.Second, 4)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := Migrate(context.Background(), db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestMigrationsIdempotent(t *testing.T) {
	ctx := context.Background()
	var b [6]byte
	_, _ = rand.Read(b[:])
	db, err := Open(ctx, fmt.Sprintf("file:sxh_m_%s?mode=memory&cache=shared", hex.EncodeToString(b[:])), time.Second, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	all, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	n1, err := Migrate(ctx, db)
	if err != nil || n1 != len(all) {
		t.Fatalf("first migrate = %d, %v (want %d)", n1, err, len(all))
	}
	n2, err := Migrate(ctx, db)
	if err != nil || n2 != 0 {
		t.Fatalf("second migrate = %d, %v (must be idempotent)", n2, err)
	}
	v, err := SchemaVersion(ctx, db)
	if err != nil || v != all[len(all)-1].version {
		t.Fatalf("schema version = %d, %v", v, err)
	}
}

func TestForeignKeysEnforced(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	tr := turn.New("ses_doesnotexist000000000000", "task")
	err := db.WithTx(ctx, func(tx *Tx) error { return TurnRepo{}.InsertTx(ctx, tx, tr) })
	if err == nil {
		t.Fatal("FK violation must be rejected")
	}
}

func TestSessionCRUDAndOptimisticVersioning(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := SessionRepo{}
	s := session.New("demo", "/tmp/ws")
	s.Metadata["team"] = "core"
	err := db.WithTx(ctx, func(tx *Tx) error { return repo.InsertTx(ctx, tx, s) })
	if err != nil {
		t.Fatal(err)
	}

	got, err := repo.GetTx(ctx, db.inner, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "demo" || got.Metadata["team"] != "core" || got.Version != 1 {
		t.Fatalf("round trip wrong: %+v", got)
	}

	// Transition under the expected version.
	if err := got.Transition(session.Active); err != nil {
		t.Fatal(err)
	}
	err = db.WithTx(ctx, func(tx *Tx) error { return repo.UpdateTx(ctx, tx, got) })
	if err != nil {
		t.Fatalf("update v1->v2: %v", err)
	}

	// Stale writer (same version) loses.
	stale, _ := repo.GetTx(ctx, db.inner, s.ID)
	stale.Version = 1
	stale.Name = "hijack"
	err = db.WithTx(ctx, func(tx *Tx) error { return repo.UpdateTx(ctx, tx, stale) })
	if (err == nil) || !isConflict(err) {
		t.Fatalf("stale update must conflict, got %v", err)
	}
	final, _ := repo.GetTx(ctx, db.inner, s.ID)
	if final.Name == "hijack" {
		t.Fatal("lost writer must not persist")
	}

	list, err := repo.ListTx(ctx, db.inner, []string{"ACTIVE"}, 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v (%d)", err, len(list))
	}
	if counts, _ := repo.CountByStatusTx(ctx, db.inner); counts["ACTIVE"] != 1 {
		t.Fatalf("counts wrong: %v", counts)
	}
	if err := db.WithTx(ctx, func(tx *Tx) error { return repo.DeleteTx(ctx, tx, s.ID) }); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetTx(ctx, db.inner, s.ID); err == nil {
		t.Fatal("deleted session must 404")
	}
	if _, err := repo.GetTx(ctx, db.inner, "ses_missing000000000000000"); err == nil {
		t.Fatal("missing session must 404")
	}
}

func isConflict(err error) bool {
	for e := err; e != nil; {
		if e == ErrConflict {
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := e.(unwrapper)
		if !ok {
			return false
		}
		e = u.Unwrap()
	}
	return false
}

func TestTurnPersistence(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := session.New("demo", "/tmp/ws")
	_ = db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.InsertTx(ctx, tx, s) })
	repo := TurnRepo{}
	tr := turn.New(s.ID, "fix bug")
	_ = db.WithTx(ctx, func(tx *Tx) error { return repo.InsertTx(ctx, tx, tr) })

	got, err := repo.GetTx(ctx, db.inner, tr.ID)
	if err != nil || got.Status != turn.Pending {
		t.Fatalf("get: %v %+v", err, got)
	}
	_ = got.Transition(turn.Running)
	_ = got.Transition(turn.Completed)
	got.Result = "done"
	_ = db.WithTx(ctx, func(tx *Tx) error { return repo.UpdateTx(ctx, tx, got) })

	active, err := repo.ActiveTx(ctx, db.inner)
	if err != nil || len(active) != 0 {
		t.Fatalf("active turns: %v %d", err, len(active))
	}
	bySession, err := repo.ListBySessionTx(ctx, db.inner, s.ID, 10)
	if err != nil || len(bySession) != 1 || bySession[0].Status != turn.Completed {
		t.Fatalf("by session: %v %+v", err, bySession[0])
	}
	tr2 := turn.New(s.ID, "second")
	_ = db.WithTx(ctx, func(tx *Tx) error { return repo.InsertTx(ctx, tx, tr2) })
	if active, _ = repo.ActiveTx(ctx, db.inner); len(active) != 1 || active[0].ID != tr2.ID {
		t.Fatalf("active: %+v", active)
	}
}

func TestConversationSequenceAndPagination(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := session.New("demo", "/tmp/ws")
	_ = db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.InsertTx(ctx, tx, s) })
	repo := ItemRepo{}
	for i := 0; i < 10; i++ {
		it, _ := conversation.NewUserMessage(s.ID, "trn_x", fmt.Sprintf("m%d", i))
		_ = db.WithTx(ctx, func(tx *Tx) error { return repo.AppendTx(ctx, tx, it) })
	}
	last, _ := repo.LatestSeqTx(ctx, db.inner, s.ID)
	if last != 10 {
		t.Fatalf("latest seq = %d", last)
	}
	page, err := repo.ListBySessionTx(ctx, db.inner, s.ID, 5, 3)
	if err != nil || len(page) != 3 || page[0].Seq != 6 || page[2].Seq != 8 {
		t.Fatalf("pagination wrong: %v %+v", err, page)
	}
	one, err := repo.GetTx(ctx, db.inner, page[0].ID)
	if err != nil || one.ID != page[0].ID {
		t.Fatalf("get item: %v", err)
	}
}

func TestConcurrentEventSequencesAreUnique(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := session.New("demo", "/tmp/ws")
	_ = db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.InsertTx(ctx, tx, s) })

	const n = 32
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := db.WithTx(ctx, func(tx *Tx) error {
				_, err := EventRepo{}.AppendTx(ctx, tx, s.ID, events.NewEvent{Type: "turn.started", Version: 1})
				return err
			})
			if err != nil {
				t.Errorf("append: %v", err)
			}
		}()
	}
	wg.Wait()
	evs, err := NewEventStore(db).Replay(ctx, s.ID, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != n {
		t.Fatalf("replayed %d, want %d", len(evs), n)
	}
	seen := map[int64]bool{}
	for i, ev := range evs {
		if ev.Sequence != int64(i+1) {
			t.Fatalf("sequence %d at position %d (order violated)", ev.Sequence, i)
		}
		if seen[ev.Sequence] {
			t.Fatalf("duplicate sequence %d", ev.Sequence)
		}
		seen[ev.Sequence] = true
	}
	seq, ok, err := NewEventStore(db).Latest(ctx, s.ID)
	if err != nil || !ok || seq != n {
		t.Fatalf("latest: %d %v %v", seq, ok, err)
	}
	// Outbox mirrors every append exactly once.
	st, err := NewOutboxStore(db).Stats(ctx)
	if err != nil || st.Pending != n {
		t.Fatalf("outbox pending = %d (%v)", st.Pending, err)
	}
}

func TestEventReplayFilterAndPagination(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := session.New("demo", "/tmp/ws")
	_ = db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.InsertTx(ctx, tx, s) })
	repo := EventRepo{}
	_ = db.WithTx(ctx, func(tx *Tx) error {
		_, err := repo.AppendTx(ctx, tx, s.ID,
			events.NewEvent{Type: "turn.started", Version: 1, Payload: []byte(`{"a":1}`)},
			events.NewEvent{Type: "message.created", Version: 1},
			events.NewEvent{Type: "turn.started", Version: 1},
			events.NewEvent{Type: "turn.completed", Version: 1},
			events.NewEvent{Type: "turn.started", Version: 1},
		)
		return err
	})
	store := NewEventStore(db)
	filtered, err := store.Replay(ctx, s.ID, 0, 0, []string{"turn.started"})
	if err != nil || len(filtered) != 3 {
		t.Fatalf("filtered replay: %v %d", err, len(filtered))
	}
	page, err := store.Replay(ctx, s.ID, 2, 2, nil)
	if err != nil || len(page) != 2 || page[0].Sequence != 3 || page[1].Sequence != 4 {
		t.Fatalf("page: %v %+v", err, page)
	}
}

func TestOutboxPendingRetryDeadAndRecovery(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := session.New("demo", "/tmp/ws")
	s2 := session.New("other", "/tmp/ws2")
	_ = db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.InsertTx(ctx, tx, s) })
	_ = db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.InsertTx(ctx, tx, s2) })
	for i := 0; i < 3; i++ {
		_ = db.WithTx(ctx, func(tx *Tx) error {
			_, err := EventRepo{}.AppendTx(ctx, tx, s.ID, events.NewEvent{Type: "turn.started", Version: 1})
			return err
		})
	}
	_ = db.WithTx(ctx, func(tx *Tx) error {
		_, err := EventRepo{}.AppendTx(ctx, tx, s2.ID, events.NewEvent{Type: "turn.started", Version: 1})
		return err
	})

	ob := NewOutboxStore(db)
	frozen := time.Now().UTC().Add(time.Hour)

	// Discovery: both sessions, with their highest pending sequence.
	ps, err := ob.PendingSessions(ctx, frozen)
	if err != nil || len(ps) != 2 || ps[s.ID] != 3 || ps[s2.ID] != 1 {
		t.Fatalf("pending sessions: %v %v", ps, err)
	}
	// Per-session read, in sequence order, no claim (reading twice
	// returns the same rows).
	ds, err := ob.Pending(ctx, s.ID, -1, 10)
	if err != nil || len(ds) != 3 {
		t.Fatalf("pending: %v %d", err, len(ds))
	}
	for i, dl := range ds {
		if dl.Envelope.Sequence != int64(i+1) || dl.Envelope.SessionID != s.ID || dl.Attempts != 0 {
			t.Fatalf("row %d: %+v", i, dl)
		}
	}
	if again, _ := ob.Pending(ctx, s.ID, -1, 10); len(again) != 3 {
		t.Fatalf("read claimed rows: %d", len(again))
	}
	if after, _ := ob.Pending(ctx, s.ID, 1, 1); len(after) != 1 || after[0].Envelope.Sequence != 2 {
		t.Fatalf("after/limit: %+v", after)
	}

	// Delivered: the first row leaves the pending set; a reader starting
	// at the first pending entry begins at sequence 2.
	if err := ob.MarkDelivered(ctx, []string{ds[0].Envelope.ID}, frozen); err != nil {
		t.Fatal(err)
	}
	if rest, _ := ob.Pending(ctx, s.ID, -1, 10); len(rest) != 2 || rest[0].Envelope.Sequence != 2 {
		t.Fatalf("after delivered: %+v", rest)
	}

	// Failed with a future retry: still pending (in order), not due for
	// discovery before its time.
	retryAt := frozen.Add(time.Hour)
	if err := ob.MarkFailed(ctx, ds[1].Envelope.ID, 1, retryAt, "boom"); err != nil {
		t.Fatal(err)
	}
	rest, _ := ob.Pending(ctx, s.ID, -1, 10)
	if len(rest) != 2 || rest[0].Attempts != 1 || !rest[0].NotBefore.Equal(retryAt) {
		t.Fatalf("after failed: %+v", rest)
	}
	// The third row is still due, so the session is discovered.
	if ps, _ := ob.PendingSessions(ctx, frozen); ps[s.ID] != 3 {
		t.Fatalf("discovery with a retry pending: %v", ps)
	}

	// Dead: the entry leaves the pending set for good.
	if err := ob.MarkDead(ctx, ds[1].Envelope.ID, 2, "terminal"); err != nil {
		t.Fatal(err)
	}
	if st, _ := ob.Stats(ctx); st.Dead != 1 || st.Delivered != 1 || st.Pending != 2 {
		t.Fatalf("stats: %+v", st)
	}

	// Legacy rows in delivering are re-queued at startup.
	if _, err := db.inner.ExecContext(ctx, `UPDATE outbox SET status='delivering' WHERE event_id=?`, ds[2].Envelope.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := ob.ResetDelivering(ctx); err != nil || n != 1 {
		t.Fatalf("reset: %v %d", err, n)
	}
	if st, _ := ob.Stats(ctx); st.Pending != 2 || st.Delivering != 0 {
		t.Fatalf("stats after reset: %+v", st)
	}
}

func TestLeasesFencing(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	leases := LeaseRepo{}

	tok1, err := leases.AcquireTx(ctx, db.inner, "exe_1", "wrk_a", time.Minute)
	if err != nil || tok1 != 1 {
		t.Fatalf("first acquire: %v %d", err, tok1)
	}
	ok, err := leases.ValidTx(ctx, db.inner, "exe_1", tok1)
	if err != nil || !ok {
		t.Fatalf("valid: %v %v", ok, err)
	}
	// Another worker cannot take a live lease.
	if _, err := leases.AcquireTx(ctx, db.inner, "exe_1", "wrk_b", time.Minute); err == nil {
		t.Fatal("takeover of live lease must fail")
	}
	// Same worker renews: token increments, old token becomes stale.
	tok2, err := leases.AcquireTx(ctx, db.inner, "exe_1", "wrk_a", time.Minute)
	if err != nil || tok2 != 2 {
		t.Fatalf("renew acquire: %v %d", err, tok2)
	}
	if ok, _ := leases.ValidTx(ctx, db.inner, "exe_1", tok1); ok {
		t.Fatal("superseded token must be invalid")
	}
	// Renewal extends.
	renewed, err := leases.RenewTx(ctx, db.inner, "exe_1", tok2, time.Hour)
	if err != nil || !renewed {
		t.Fatalf("renew: %v %v", renewed, err)
	}
	// Expiry: frozen clock past expiry.
	frozen := time.Now().UTC().Add(2 * time.Hour)
	old := now
	now = func() time.Time { return frozen }
	if ok, _ := leases.ValidTx(ctx, db.inner, "exe_1", tok2); ok {
		t.Fatal("expired lease must be invalid")
	}
	expired, err := leases.ExpiredTx(ctx, db.inner)
	if err != nil || len(expired) != 1 || expired[0] != "exe_1" {
		t.Fatalf("expired list: %v %v", expired, err)
	}
	// Takeover after expiry succeeds with a higher token.
	tok3, err := leases.AcquireTx(ctx, db.inner, "exe_1", "wrk_b", time.Minute)
	if err != nil || tok3 != 3 {
		t.Fatalf("takeover: %v %d", err, tok3)
	}
	now = old
	// Stale token can never release a newer lease.
	if released, _ := leases.ReleaseTx(ctx, db.inner, "exe_1", tok1); released {
		t.Fatal("stale token must not release")
	}
	if ok, _ := leases.ValidTx(ctx, db.inner, "exe_1", tok3); !ok {
		t.Fatal("current token must remain valid")
	}
	if n, _ := leases.CountTx(ctx, db.inner); n != 1 {
		t.Fatalf("count = %d", n)
	}
}

func TestWorkerPersistence(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := WorkerRepo{}
	w := worker.New("embedded")
	if err := db.WithTx(ctx, func(tx *Tx) error { return repo.UpsertTx(ctx, tx, w) }); err != nil {
		t.Fatal(err)
	}
	_ = w.Transition(worker.Idle)
	w.Heartbeat()
	if err := db.WithTx(ctx, func(tx *Tx) error { return repo.UpsertTx(ctx, tx, w) }); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetTx(ctx, db.inner, w.ID)
	if err != nil || got.Status != worker.Idle || got.LastHeartbeat == nil {
		t.Fatalf("get worker: %v %+v", err, got)
	}
	all, err := repo.ListTx(ctx, db.inner)
	if err != nil || len(all) != 1 {
		t.Fatalf("list: %v %d", err, len(all))
	}
}

func TestApprovalsExpiryFlow(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := ApprovalRepo{}
	p := permission.NewRequest(newSessionIDForTest(), newTurnIDForTest(), "execute_shell", "execute", "ls", "agent", -time.Second)
	if err := db.WithTx(ctx, func(tx *Tx) error { return repo.InsertTx(ctx, tx, p) }); err != nil {
		t.Fatal(err)
	}
	// Not expired by wall clock yet (expiry uses the injectable now()).
	frozen := p.ExpiresAt.Add(time.Second)
	old := now
	now = func() time.Time { return frozen }
	expired, err := repo.ExpireStaleTx(ctx, db.inner)
	if err != nil || len(expired) != 1 {
		t.Fatalf("expire stale: %v %d", err, len(expired))
	}
	got, err := repo.GetTx(ctx, db.inner, p.ID)
	if err != nil || got.State != permission.Expired {
		t.Fatalf("get: %v %s", err, got.State)
	}
	if pending, _ := repo.PendingTx(ctx, db.inner); len(pending) != 0 {
		t.Fatalf("pending after expiry: %d", len(pending))
	}
	p2 := permission.NewRequest(newSessionIDForTest(), newTurnIDForTest(), "write_file", "write", "/x", "agent", time.Hour)
	_ = db.WithTx(ctx, func(tx *Tx) error { return repo.InsertTx(ctx, tx, p2) })
	if list, _ := repo.ListBySessionTx(ctx, db.inner, p2.SessionID, ""); len(list) != 1 {
		t.Fatal("list by session failed")
	}
	if list, _ := repo.ListBySessionTx(ctx, db.inner, p2.SessionID, "PENDING"); len(list) != 1 {
		t.Fatal("filter by state failed")
	}
	now = old
}

func TestAttachmentsLifecycle(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := session.New("demo", "/tmp/ws")
	_ = db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.InsertTx(ctx, tx, s) })
	repo := AttachmentRepo{}
	a1, _ := attachment.New(s.ID, "c1", attachment.Controller)
	a2, _ := attachment.New(s.ID, "c2", attachment.Observer)
	_ = db.WithTx(ctx, func(tx *Tx) error { return repo.AttachTx(ctx, tx, a1) })
	_ = db.WithTx(ctx, func(tx *Tx) error { return repo.AttachTx(ctx, tx, a2) })
	if act, _ := repo.ActiveBySessionTx(ctx, db.inner, s.ID); len(act) != 2 {
		t.Fatalf("active = %d", len(act))
	}
	// Re-attach with a new role replaces the old attachment.
	a3, _ := attachment.New(s.ID, "c1", attachment.Approver)
	_ = db.WithTx(ctx, func(tx *Tx) error { return repo.AttachTx(ctx, tx, a3) })
	act, _ := repo.ActiveBySessionTx(ctx, db.inner, s.ID)
	if len(act) != 2 || act[0].ClientID != "c1" && act[1].ClientID != "c1" {
		t.Fatalf("replace attach wrong: %+v", act)
	}
	roles := map[string]string{}
	for _, x := range act {
		roles[x.ClientID] = string(x.Role)
	}
	if roles["c1"] != "approver" {
		t.Fatalf("c1 role = %s", roles["c1"])
	}
	if byClient, _ := repo.ActiveByClientTx(ctx, db.inner, "c1"); len(byClient) != 1 {
		t.Fatal("by client failed")
	}
	if changed, err := repo.DetachClientTx(ctx, db.inner, s.ID, "c1"); err != nil || !changed {
		t.Fatalf("detach: %v %v", changed, err)
	}
	if act, _ = repo.ActiveBySessionTx(ctx, db.inner, s.ID); len(act) != 1 || act[0].ClientID != "c2" {
		t.Fatalf("after detach: %+v", act)
	}
}

func TestCheckpointsAndIdempotency(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	cp := CheckpointRepo{}
	c := &Checkpoint{SessionID: newSessionIDForTest(), TurnID: newTurnIDForTest(), Stage: "tools", State: `{"i":1}`}
	if err := db.WithTx(ctx, func(tx *Tx) error { return cp.SaveTx(ctx, tx, c) }); err != nil {
		t.Fatal(err)
	}
	c2 := &Checkpoint{SessionID: c.SessionID, TurnID: c.TurnID, Stage: "model", State: `{}`}
	_ = db.WithTx(ctx, func(tx *Tx) error { return cp.SaveTx(ctx, tx, c2) })
	latest, err := cp.LatestForTurnTx(ctx, db.inner, c.TurnID)
	if err != nil || latest.Stage != "model" {
		t.Fatalf("latest checkpoint: %v %+v", err, latest)
	}
	if list, _ := cp.ListForTurnTx(ctx, db.inner, c.TurnID); len(list) != 2 {
		t.Fatal("checkpoint list wrong")
	}

	idem := IdempotencyRepo{}
	var res string
	var found bool
	_ = db.WithTx(ctx, func(tx *Tx) error {
		var err error
		res, found, err = idem.GetResultTx(ctx, tx, "turn.submit", "k1")
		return err
	})
	if found {
		t.Fatal("unknown key must miss")
	}
	_ = db.WithTx(ctx, func(tx *Tx) error { return idem.PutTx(ctx, tx, "turn.submit", "k1", `{"turn_id":"trn_1"}`, time.Hour) })
	_ = db.WithTx(ctx, func(tx *Tx) error {
		var err error
		res, found, err = idem.GetResultTx(ctx, tx, "turn.submit", "k1")
		return err
	})
	if !found || res != `{"turn_id":"trn_1"}` {
		t.Fatalf("idempotent get: %v %s", found, res)
	}
	// Expired records miss.
	frozen := time.Now().UTC().Add(2 * time.Hour)
	old := now
	now = func() time.Time { return frozen }
	_ = db.WithTx(ctx, func(tx *Tx) error {
		var err error
		_, found, err = idem.GetResultTx(ctx, tx, "turn.submit", "k1")
		return err
	})
	if found {
		t.Fatal("expired key must miss")
	}
	var removed int64
	_ = db.WithTx(ctx, func(tx *Tx) (err error) { removed, err = idem.DeleteExpiredTx(ctx, tx); return })
	if removed != 1 {
		t.Fatalf("cleanup removed %d", removed)
	}
	now = old
}

func TestTransactionRollback(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := session.New("demo", "/tmp/ws")
	srepo := SessionRepo{}
	err := db.WithTx(ctx, func(tx *Tx) error {
		if err := srepo.InsertTx(ctx, tx, s); err != nil {
			return err
		}
		return fmt.Errorf("boom")
	})
	if err == nil {
		t.Fatal("expected boom")
	}
	if _, err := srepo.GetTx(ctx, db.inner, s.ID); err == nil {
		t.Fatal("rolled-back insert must not persist")
	}
}

func TestActorsAndArtifacts(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	arepo := ActorRepo{}
	rec := &ActorRecord{ID: "system", Kind: "system", State: "RUNNING", Restarts: 2, LastError: ""}
	if err := db.WithTx(ctx, func(tx *Tx) error { return arepo.UpsertTx(ctx, tx, rec) }); err != nil {
		t.Fatal(err)
	}
	rec.Restarts = 3
	_ = db.WithTx(ctx, func(tx *Tx) error { return arepo.UpsertTx(ctx, tx, rec) })
	list, err := arepo.ListTx(ctx, db.inner)
	if err != nil || len(list) != 1 || list[0].Restarts != 3 {
		t.Fatalf("actors: %v %+v", err, list)
	}

	arepo2 := ArtifactRepo{}
	art := &ArtifactMeta{ID: domain.NewArtifactID(), SessionID: newSessionIDForTest(), SHA256: "abc", Size: 3, ContentType: "text/plain", Path: "/tmp/ab"}
	_ = db.WithTx(ctx, func(tx *Tx) error { return arepo2.InsertTx(ctx, tx, art) })
	got, err := arepo2.GetTx(ctx, db.inner, art.ID)
	if err != nil || got.SHA256 != "abc" {
		t.Fatalf("artifact get: %v %+v", err, got)
	}
	if dup, err := arepo2.GetBySHTx(ctx, db.inner, art.SessionID, "abc"); err != nil || dup.ID != art.ID {
		t.Fatalf("by sha: %v %+v", err, dup)
	}
	if l, _ := arepo2.ListBySessionTx(ctx, db.inner, art.SessionID, 10); len(l) != 1 {
		t.Fatal("artifact list wrong")
	}
	_ = domain.PrefixArtifact
}

func newSessionIDForTest() string { return domain.NewSessionID() }
func newTurnIDForTest() string    { return domain.NewTurnID() }
