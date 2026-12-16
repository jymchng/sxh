package sqlite

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
)

func countRows(t *testing.T, db *DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.inner.QueryRowContext(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// PERF-DMN-16: a delivered outbox entry is removed; the statistics count
// it as before (also across a restart: the count is stored), replay
// still reads every event, a session's pending entries are untouched,
// and a deleted session takes its count with it, as it took its rows.
func TestOutboxDeliveredRowsArePruned(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s, s2 := session.New("demo", "/tmp/ws"), session.New("other", "/tmp/ws2")
	for _, ss := range []*session.Session{s, s2} {
		if err := db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.InsertTx(ctx, tx, ss) }); err != nil {
			t.Fatal(err)
		}
	}
	var envs []events.Envelope
	for i := 0; i < 5; i++ {
		for _, ss := range []*session.Session{s, s2} {
			_ = db.WithTx(ctx, func(tx *Tx) error {
				out, err := EventRepo{}.AppendTx(ctx, tx, ss.ID, events.NewEvent{Type: "turn.started", Version: 1})
				envs = append(envs, out...)
				return err
			})
		}
	}
	ob := NewOutboxStore(db)
	var ids []string
	for _, e := range envs[:7] { // s: 1..4, s2: 1..3
		ids = append(ids, e.ID)
	}
	if err := ob.MarkDelivered(ctx, ids, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Marking again (an at-least-once retry) counts nothing twice.
	if err := ob.MarkDelivered(ctx, ids[:2], time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM outbox`); n != 3 {
		t.Fatalf("outbox rows = %d, want the 3 pending ones", n)
	}
	if st, err := ob.Stats(ctx); err != nil || st.Delivered != 7 || st.Pending != 3 {
		t.Fatalf("stats = %+v, %v", st, err)
	}
	// Replay reads the events table: every event is still there.
	store := NewEventStore(db)
	if got, err := store.Replay(ctx, s.ID, 0, 0, nil); err != nil || len(got) != 5 {
		t.Fatalf("replay = %d events, %v", len(got), err)
	}
	// The pending entries are read in order, after the delivered ones.
	if p, err := ob.Pending(ctx, s.ID, -1, 10); err != nil || len(p) != 1 || p[0].Envelope.Sequence != 5 {
		t.Fatalf("pending of s = %+v, %v", p, err)
	}
	if p, err := ob.Pending(ctx, s2.ID, 0, 10); err != nil || len(p) != 2 || p[0].Envelope.Sequence != 4 {
		t.Fatalf("pending of s2 = %+v, %v", p, err)
	}
	if ps, err := ob.PendingSessions(ctx, time.Now().Add(time.Hour)); err != nil || ps[s.ID] != 5 || ps[s2.ID] != 5 {
		t.Fatalf("pending sessions = %v, %v", ps, err)
	}
	// A deleted session takes its count with it.
	if err := db.WithTx(ctx, func(tx *Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM outbox WHERE session_id=?`, s2.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM events WHERE session_id=?`, s2.ID); err != nil {
			return err
		}
		return SessionRepo{}.DeleteTx(ctx, tx, s2.ID)
	}); err != nil {
		t.Fatal(err)
	}
	if st, _ := ob.Stats(ctx); st.Delivered != 4 || st.Pending != 1 {
		t.Fatalf("stats after the delete = %+v", st)
	}
}

// PERF-DMN-16: migration 0060 moves the delivered rows of an existing
// database into the count, so the statistics read the same before and
// after it.
func TestOutboxRetentionMigration(t *testing.T) {
	ctx := context.Background()
	var b [6]byte
	_, _ = rand.Read(b[:])
	db, err := Open(ctx, fmt.Sprintf("file:sxh_r_%s?mode=memory&cache=shared", hex.EncodeToString(b[:])), time.Second, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	all, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	var before, rest []migration
	for _, m := range all {
		if strings.HasPrefix(m.name, "0060_") || strings.HasPrefix(m.name, "0061_") {
			rest = append(rest, m)
		} else {
			before = append(before, m)
		}
	}
	if len(rest) != 2 {
		t.Fatalf("migrations 0060 and 0061 not found: %v", rest)
	}
	if _, err := migrateWith(ctx, db, before); err != nil {
		t.Fatal(err)
	}
	s := session.New("demo", "/tmp/ws")
	if err := db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.InsertTx(ctx, tx, s) }); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		_ = db.WithTx(ctx, func(tx *Tx) error {
			_, err := EventRepo{}.AppendTx(ctx, tx, s.ID, events.NewEvent{Type: "turn.started", Version: 1})
			return err
		})
	}
	// Three delivered the old way, one pending.
	if _, err := db.inner.ExecContext(ctx, `UPDATE outbox SET status='delivered' WHERE rowid IN (SELECT rowid FROM outbox ORDER BY rowid LIMIT 3)`); err != nil {
		t.Fatal(err)
	}
	// Checkpoints of two turns, the old way (no pruning).
	for i := 0; i < 5; i++ {
		for _, turn := range []string{"trn_a", "trn_b"} {
			stage := "model"
			if turn == "trn_a" && i == 1 {
				stage = checkpointStageTurnLimit
			}
			if _, err := db.inner.ExecContext(ctx, `INSERT INTO checkpoints (id, session_id, turn_id, stage, state, created_at) VALUES (?,?,?,?,?,?)`,
				fmt.Sprintf("cp_%s_%d", turn, i), s.ID, turn, stage, "{}", i); err != nil {
				t.Fatal(err)
			}
		}
	}
	ob := NewOutboxStore(db)
	beforeStats := func() (int64, int64) {
		var d, p int64
		_ = db.inner.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE status='delivered'`).Scan(&d)
		_ = db.inner.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE status='pending'`).Scan(&p)
		return d, p
	}
	d0, p0 := beforeStats()
	if n, err := migrateWith(ctx, db, all); err != nil || n != 2 {
		t.Fatalf("migrate = %d, %v", n, err)
	}
	st, err := ob.Stats(ctx)
	if err != nil || st.Delivered != d0 || st.Pending != p0 || d0 != 3 {
		t.Fatalf("stats after the migration = %+v (before: %d delivered, %d pending), %v", st, d0, p0, err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM outbox`); n != 1 {
		t.Fatalf("outbox rows after the migration = %d", n)
	}
	// Each turn keeps its newest checkpoint, and trn_a its turn_limit one.
	var kept []string
	rows, err := db.inner.QueryContext(ctx, `SELECT id FROM checkpoints ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		kept = append(kept, id)
	}
	_ = rows.Close()
	if strings.Join(kept, ",") != "cp_trn_a_1,cp_trn_a_4,cp_trn_b_4" {
		t.Fatalf("checkpoints kept = %v", kept)
	}
}

// PERF-DMN-16: a turn's checkpoints are bounded while it runs: its
// newest and its turn_limit checkpoint stay, the reads of a turn's
// checkpoints (newest first, turn_limit) answer as before.
func TestCheckpointsAreBounded(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := session.New("demo", "/tmp/ws")
	if err := db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.InsertTx(ctx, tx, s) }); err != nil {
		t.Fatal(err)
	}
	repo := CheckpointRepo{}
	turn := "trn_bounded"
	base := time.Unix(1000, 0)
	for i := 0; i < 100; i++ {
		stage := "model"
		if i == 3 {
			stage = checkpointStageTurnLimit
		}
		cp := &Checkpoint{SessionID: s.ID, TurnID: turn, Stage: stage, State: fmt.Sprintf(`{"i":%d}`, i), CreatedAt: base.Add(time.Duration(i) * time.Second)}
		if err := db.WithTx(ctx, func(tx *Tx) error { return repo.SaveTx(ctx, tx, cp) }); err != nil {
			t.Fatal(err)
		}
		if n := countRows(t, db, `SELECT COUNT(*) FROM checkpoints WHERE turn_id=?`, turn); n > checkpointPruneEvery+1 {
			t.Fatalf("after %d saves the turn holds %d checkpoints", i+1, n)
		}
	}
	latest, err := repo.LatestForTurnTx(ctx, db.inner, turn)
	if err != nil || latest.State != `{"i":99}` {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
	list, err := repo.ListForTurnTx(ctx, db.inner, turn)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, cp := range list {
		found = found || cp.Stage == checkpointStageTurnLimit && cp.State == `{"i":3}`
	}
	if !found || list[0].State != `{"i":99}` {
		t.Fatalf("checkpoints of the turn: %d, turn_limit kept %v, newest %s", len(list), found, list[0].State)
	}
}
