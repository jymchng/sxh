package sqlite

// Benchmarks of the storage hot paths a turn takes (OWN-070,
// docs/perf/research/daemon.md). They run only with -bench:
//
//	go test ./internal/storage/sqlite -run '^$' -bench . -benchmem

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
)

// openBenchDB opens a file database (WAL, synchronous=NORMAL, as the
// daemon does) with the schema applied.
func openBenchDB(b *testing.B) *DB {
	b.Helper()
	db, err := Open(context.Background(), filepath.Join(b.TempDir(), "sxh.db"), 5*time.Second, 8)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = db.Close() })
	if _, err := Migrate(context.Background(), db); err != nil {
		b.Fatal(err)
	}
	return db
}

func benchSession(b *testing.B, db *DB) *session.Session {
	b.Helper()
	s := session.New("bench", "/tmp/ws")
	s.Config = map[string]string{"model": "perf/perf-model", "permission_mode": "default", "effort": "high"}
	if err := (SessionRepo{}).InsertTx(context.Background(), db.inner, s); err != nil {
		b.Fatal(err)
	}
	return s
}

// BenchmarkSessionGet is one SessionRepo.GetTx through the pool: the call
// Services.SessionGet makes, thousands of times per turn.
func BenchmarkSessionGet(b *testing.B) {
	db := openBenchDB(b)
	s := benchSession(b, db)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := (SessionRepo{}).GetTx(ctx, db.inner, s.ID); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkSessionGetUncached is the database read behind a session
// cache miss (PERF-DMN-01: prepared by the statement cache).
func BenchmarkSessionGetUncached(b *testing.B) {
	db := openBenchDB(b)
	s := benchSession(b, db)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := getSession(ctx, db.inner, s.ID); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkSessionGetPrepared is the same query through a prepared
// statement: the part of SessionGet that is SQL parsing.
func BenchmarkSessionGetPrepared(b *testing.B) {
	db := openBenchDB(b)
	s := benchSession(b, db)
	ctx := context.Background()
	st, err := db.inner.PrepareContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = ?`)
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := scanSession(st.QueryRowContext(ctx, s.ID)); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkDurableEvent is one EventService.Durable: its own write
// transaction with a sequence bump, the event row and the outbox row.
func BenchmarkDurableEvent(b *testing.B) {
	db := openBenchDB(b)
	s := benchSession(b, db)
	repo := newEventRepo()
	ctx := context.Background()
	payload := []byte(`{"turn_id":"trn_x","tool":"Read","call_id":"call_1","iteration":3}`)
	b.ReportAllocs()
	for b.Loop() {
		err := db.WithTx(ctx, func(tx *Tx) error {
			_, err := repo.AppendTx(ctx, tx, s.ID, events.NewEvent{Type: "tool.execution.completed", Version: 1, Payload: payload})
			return err
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkDurableEventBatch10 appends ten events in one transaction:
// the cost per event when a tool call's facts are written together.
func BenchmarkDurableEventBatch10(b *testing.B) {
	db := openBenchDB(b)
	s := benchSession(b, db)
	repo := newEventRepo()
	ctx := context.Background()
	payload := []byte(`{"turn_id":"trn_x","tool":"Read","call_id":"call_1","iteration":3}`)
	evs := make([]events.NewEvent, 10)
	for i := range evs {
		evs[i] = events.NewEvent{Type: "tool.execution.completed", Version: 1, Payload: payload}
	}
	b.ReportAllocs()
	for b.Loop() {
		err := db.WithTx(ctx, func(tx *Tx) error {
			_, err := repo.AppendTx(ctx, tx, s.ID, evs...)
			return err
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

func fillHistory(b *testing.B, db *DB, sessionID string, n, size int) {
	b.Helper()
	ctx := context.Background()
	text := strings.Repeat("x", size)
	turnID := domain.NewTurnID()
	err := db.WithTx(ctx, func(tx *Tx) error {
		for i := 0; i < n; i++ {
			it, err := conversation.NewUserMessage(sessionID, turnID, fmt.Sprintf("%d %s", i, text))
			if err != nil {
				return err
			}
			if err := (ItemRepo{}).AppendTx(ctx, tx, it); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
}

// BenchmarkVisibleHistory loads a session's whole visible history, as
// every turn start, Preview and compaction check do.
func BenchmarkVisibleHistory(b *testing.B) {
	for _, n := range []int{500, 2000, 8000} {
		b.Run(fmt.Sprintf("items=%d", n), func(b *testing.B) {
			db := openBenchDB(b)
			s := benchSession(b, db)
			fillHistory(b, db, s.ID, n, 2000)
			ctx := context.Background()
			b.ReportAllocs()
			for b.Loop() {
				items, err := (HistoryRepo{}).VisibleTx(ctx, db.inner, s.ID)
				if err != nil || len(items) != n {
					b.Fatalf("%d items, %v", len(items), err)
				}
			}
		})
	}
}
