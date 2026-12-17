package sqlite

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/events"
)

// PERF-DMN-19: a sequence costs one statement, and stays per scope,
// gap-free and monotonic, and rolls back with its transaction.
func TestNextSequenceOneStatement(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	var q queryCounter
	db.SetObserver(&q)
	next := func(scope string) int64 {
		t.Helper()
		var seq int64
		if err := db.WithTx(ctx, func(tx *Tx) error {
			var err error
			seq, err = nextSequence(ctx, tx, scope)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return seq
	}
	for i, want := range []int64{1, 2, 3} {
		if got := next("evt:a"); got != want {
			t.Fatalf("evt:a call %d = %d, want %d", i, got, want)
		}
	}
	if got := next("evt:b"); got != 1 {
		t.Fatalf("a new scope starts at %d, want 1", got)
	}
	total := int64(0)
	q.mu.Lock()
	for _, n := range q.n {
		total += n
	}
	q.mu.Unlock()
	if total != 4 {
		t.Fatalf("4 sequences ran %d statements, want 4: %v", total, q.n)
	}
	// A rolled-back transaction takes its number with it.
	_ = db.WithTx(ctx, func(tx *Tx) error {
		if _, err := nextSequence(ctx, tx, "evt:a"); err != nil {
			return err
		}
		return context.Canceled
	})
	if got := next("evt:a"); got != 4 {
		t.Fatalf("after a rollback = %d, want 4", got)
	}
	// Event appends number each session's events from 1.
	s := insertSession(t, db, "seq")
	var envs []events.Envelope
	if err := db.WithTx(ctx, func(tx *Tx) error {
		var err error
		envs, err = EventRepo{}.AppendTx(ctx, tx, s.ID, events.NewEvent{Type: "x", Version: 1}, events.NewEvent{Type: "y", Version: 1})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(envs) != 2 || envs[0].Sequence != 1 || envs[1].Sequence != 2 {
		t.Fatalf("event sequences = %+v", envs)
	}
}

// PERF-DMN-20: a session's active attachments are read once until the
// table is written; every write (attach, re-attach, detach, the
// session's deletion) is seen by the next read.
func TestActiveAttachmentsCached(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := insertSession(t, db, "att")
	repo := AttachmentRepo{}
	const listQ = `SELECT id, session_id, client_id, role, attached_at, detached_at
		FROM attachments WHERE session_id=? AND detached_at IS NULL ORDER BY attached_at`
	var q queryCounter
	db.SetObserver(&q)
	active := func() []*attachment.Attachment {
		t.Helper()
		got, err := repo.ActiveBySessionTx(ctx, db.SQL(), s.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	attach := func(client string, role attachment.Role) *attachment.Attachment {
		t.Helper()
		a, err := attachment.New(s.ID, client, role)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.WithTx(ctx, func(tx *Tx) error { return repo.AttachTx(ctx, tx, a) }); err != nil {
			t.Fatal(err)
		}
		return a
	}
	if got := active(); len(got) != 0 {
		t.Fatalf("no attachment yet: %+v", got)
	}
	a := attach("c1", attachment.Approver)
	for i := 0; i < 5; i++ {
		got := active()
		if len(got) != 1 || got[0].ID != a.ID || got[0].Role != attachment.Approver || !got[0].AttachedAt.Equal(a.AttachedAt) {
			t.Fatalf("read %d: %+v", i, got)
		}
		got[0].Role = attachment.Observer // callers may change what they get
	}
	if n := q.count(listQ); n != 2 {
		t.Fatalf("list reads = %d, want 2 (before and after the attach)", n)
	}
	// Re-attaching replaces the role.
	attach("c1", attachment.Observer)
	if got := active(); len(got) != 1 || got[0].Role != attachment.Observer {
		t.Fatalf("after a re-attach: %+v", got)
	}
	// A detach through the pool.
	if _, err := repo.DetachClientTx(ctx, db.SQL(), s.ID, "c1"); err != nil {
		t.Fatal(err)
	}
	if got := active(); len(got) != 0 {
		t.Fatalf("after the detach: %+v", got)
	}
	// A rolled-back attach leaves nothing behind in the cache.
	b, _ := attachment.New(s.ID, "c2", attachment.Controller)
	_ = db.WithTx(ctx, func(tx *Tx) error {
		if err := repo.AttachTx(ctx, tx, b); err != nil {
			return err
		}
		return context.Canceled
	})
	if got := active(); len(got) != 0 {
		t.Fatalf("after a rolled-back attach: %+v", got)
	}
	// The session's deletion (its rows deleted in the same transaction).
	attach("c3", attachment.Controller)
	if got := active(); len(got) != 1 {
		t.Fatalf("before the deletion: %+v", got)
	}
	if err := db.WithTx(ctx, func(tx *Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM attachments WHERE session_id=?`, s.ID); err != nil {
			return err
		}
		return SessionRepo{}.DeleteTx(ctx, tx, s.ID)
	}); err != nil {
		t.Fatal(err)
	}
	if got := active(); len(got) != 0 {
		t.Fatalf("after the deletion: %+v", got)
	}
}
