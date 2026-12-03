package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// TestReadThenWriteTxWaitsForWriter is the B9 regression: a transaction
// that reads first and then writes (the outbox claim) must wait for a
// concurrent writer under busy_timeout instead of failing with
// SQLITE_BUSY on the read-to-write lock upgrade, which SQLite answers at
// once without calling the busy handler. WithTx's own retries (about
// 1.3 s in total) are shorter than the writer here, so only an IMMEDIATE
// begin makes the second transaction succeed.
func TestReadThenWriteTxWaitsForWriter(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "busy.db"), 10*time.Second, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.inner.ExecContext(ctx, `CREATE TABLE kv (k TEXT PRIMARY KEY, v INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.inner.ExecContext(ctx, `INSERT INTO kv VALUES ('a', 0)`); err != nil {
		t.Fatal(err)
	}

	locked := make(chan struct{})
	writerDone := make(chan error, 1)
	go func() {
		writerDone <- db.WithTx(ctx, func(tx *Tx) error {
			if _, err := tx.ExecContext(ctx, `UPDATE kv SET v = v + 1 WHERE k = 'a'`); err != nil {
				return err
			}
			close(locked)
			time.Sleep(2 * time.Second)
			return nil
		})
	}()
	<-locked

	err = db.WithTx(ctx, func(tx *Tx) error {
		var v int
		if err := tx.QueryRowContext(ctx, `SELECT v FROM kv WHERE k = 'a'`).Scan(&v); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE kv SET v = ? WHERE k = 'a'`, v+10)
		return err
	})
	if err != nil {
		t.Fatalf("read-then-write transaction failed while another connection wrote: %v", err)
	}
	if err := <-writerDone; err != nil {
		t.Fatalf("writer: %v", err)
	}
	var v int
	if err := db.inner.QueryRowContext(ctx, `SELECT v FROM kv WHERE k = 'a'`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != 11 {
		t.Fatalf("v = %d, want 11 (the second transaction must see the first one's write)", v)
	}
}
