package sqlite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// PERF-DMN-01: the per-connection statement cache.

// rawConn runs fn on one pooled connection's cachedConn.
func rawConn(t *testing.T, conn *sql.Conn, fn func(c *cachedConn)) {
	t.Helper()
	if err := conn.Raw(func(dc any) error {
		fn(dc.(*cachedConn))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func openFileDB(t *testing.T, conns int) *DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "sxh.db"), 5*time.Second, conns)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.inner.ExecContext(context.Background(), `CREATE TABLE kv (k TEXT PRIMARY KEY, v TEXT)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestStatementCacheReusesPreparedStatements(t *testing.T) {
	db := openFileDB(t, 1)
	ctx := context.Background()
	conn, err := db.inner.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var before int
	rawConn(t, conn, func(c *cachedConn) { before = c.misses })
	for i := 0; i < 5; i++ {
		var n int
		if err := conn.QueryRowContext(ctx, `SELECT ? + 1`, i).Scan(&n); err != nil || n != i+1 {
			t.Fatalf("query %d = %d, %v", i, n, err)
		}
		if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS sc_t (v INTEGER)`); err != nil {
			t.Fatal(err)
		}
	}
	rawConn(t, conn, func(c *cachedConn) {
		if got := c.misses - before; got != 2 {
			t.Fatalf("prepared %d statements, want 2 (one per text)", got)
		}
		if c.hits < 8 {
			t.Fatalf("cache hits = %d, want >= 8", c.hits)
		}
	})
}

// A query run again while the rows of the same text are open on the same
// connection (a transaction iterating and querying) runs unprepared.
func TestStatementCacheNestedSameQuery(t *testing.T) {
	db := openFileDB(t, 2)
	ctx := context.Background()
	err := db.WithTx(ctx, func(tx *Tx) error {
		for i := 0; i < 3; i++ {
			if _, err := tx.ExecContext(ctx, `INSERT INTO kv (k, v) VALUES (?, ?)`, fmt.Sprint("k", i), "v"); err != nil {
				return err
			}
		}
		rows, err := tx.QueryContext(ctx, `SELECT k FROM kv WHERE k LIKE ? ORDER BY k`, "k%")
		if err != nil {
			return err
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				return err
			}
			// The same text, nested: must not reset the outer cursor.
			var c int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM kv WHERE k LIKE ?`, k).Scan(&c); err != nil {
				return err
			}
			inner, err := tx.QueryContext(ctx, `SELECT k FROM kv WHERE k LIKE ? ORDER BY k`, k)
			if err != nil {
				return err
			}
			m := 0
			for inner.Next() {
				m++
			}
			inner.Close()
			if c != 1 || m != 1 {
				return fmt.Errorf("nested count %d/%d for %s", c, m, k)
			}
			n++
		}
		if n != 3 {
			return fmt.Errorf("outer rows = %d, want 3", n)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStatementCacheTransactionsCommitAndRollback(t *testing.T) {
	db := openFileDB(t, 4)
	ctx := context.Background()
	ins := `INSERT INTO kv (k, v) VALUES (?, ?)`
	if err := db.WithTx(ctx, func(tx *Tx) error {
		_, err := tx.ExecContext(ctx, ins, "a", "1")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	if err := db.WithTx(ctx, func(tx *Tx) error {
		if _, err := tx.ExecContext(ctx, ins, "b", "2"); err != nil {
			return err
		}
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("rollback err = %v", err)
	}
	// The same prepared text outside a transaction.
	if _, err := db.inner.ExecContext(ctx, ins, "c", "3"); err != nil {
		t.Fatal(err)
	}
	var keys []string
	rows, err := db.inner.QueryContext(ctx, `SELECT k FROM kv ORDER BY k`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k string
		_ = rows.Scan(&k)
		keys = append(keys, k)
	}
	rows.Close()
	if fmt.Sprint(keys) != "[a c]" {
		t.Fatalf("keys = %v, want [a c] (b rolled back)", keys)
	}
	// A failing statement (constraint) leaves the cached statement usable.
	if _, err := db.inner.ExecContext(ctx, ins, "a", "dup"); err == nil {
		t.Fatal("duplicate key must fail")
	}
	if _, err := db.inner.ExecContext(ctx, ins, "d", "4"); err != nil {
		t.Fatalf("after a failure: %v", err)
	}
}

// Prepared statements survive a schema change (SQLite re-prepares them).
func TestStatementCacheSchemaChange(t *testing.T) {
	db := openFileDB(t, 1)
	ctx := context.Background()
	if _, err := db.inner.ExecContext(ctx, `CREATE TABLE sc (a INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.inner.ExecContext(ctx, `INSERT INTO sc (a) VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	q := `SELECT * FROM sc`
	cols := func() int {
		rows, err := db.inner.QueryContext(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		c, _ := rows.Columns()
		return len(c)
	}
	if n := cols(); n != 1 {
		t.Fatalf("columns = %d", n)
	}
	if _, err := db.inner.ExecContext(ctx, `ALTER TABLE sc ADD COLUMN b TEXT`); err != nil {
		t.Fatal(err)
	}
	if n := cols(); n != 2 {
		t.Fatalf("columns after ALTER = %d, want 2", n)
	}
}

// Observer sees every statement, prepared or not, and every BEGIN.
func TestStatementCacheObserver(t *testing.T) {
	db := openFileDB(t, 2)
	ctx := context.Background()
	var o countingObserver
	db.SetObserver(&o)
	for i := 0; i < 3; i++ {
		var n int
		_ = db.inner.QueryRowContext(ctx, `SELECT 1`).Scan(&n)
	}
	_ = db.WithTx(ctx, func(tx *Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO kv (k, v) VALUES ('x','y')`)
		return err
	})
	db.SetObserver(nil)
	var n int
	_ = db.inner.QueryRowContext(ctx, `SELECT 1`).Scan(&n)
	if s, b := o.statements.Load(), o.begins.Load(); s != 4 || b != 1 {
		t.Fatalf("observed %d statements, %d begins; want 4, 1", s, b)
	}
}

type countingObserver struct{ statements, begins atomic.Int64 }

func (o *countingObserver) Statement(string) { o.statements.Add(1) }
func (o *countingObserver) Begin()           { o.begins.Add(1) }

// Many goroutines through a small pool, reads and writes interleaved.
func TestStatementCacheConcurrentPool(t *testing.T) {
	db := openFileDB(t, 3)
	ctx := context.Background()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				k := fmt.Sprintf("g%d-%d", g, i)
				if err := db.WithTx(ctx, func(tx *Tx) error {
					_, err := tx.ExecContext(ctx, `INSERT INTO kv (k, v) VALUES (?, ?)`, k, "v")
					return err
				}); err != nil {
					t.Error(err)
					return
				}
				var v string
				if err := db.inner.QueryRowContext(ctx, `SELECT v FROM kv WHERE k = ?`, k).Scan(&v); err != nil || v != "v" {
					t.Errorf("read %s = %q, %v", k, v, err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	var n int
	if err := db.inner.QueryRowContext(ctx, `SELECT COUNT(*) FROM kv WHERE k LIKE 'g%'`).Scan(&n); err != nil || n != 320 {
		t.Fatalf("rows = %d, %v", n, err)
	}
}

// The LRU is bounded and finalizes what it evicts; closing the
// connection finalizes the rest (fake driver: counts Close calls).
func TestStatementCacheBoundAndClose(t *testing.T) {
	fd := &fakeDriver{}
	conn, err := (&cachingConnector{drv: fd, size: 4, obs: &atomic.Pointer[observerBox]{}}).Connect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c := conn.(*cachedConn)
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		if _, err := c.ExecContext(ctx, fmt.Sprint("Q", i), nil); err != nil {
			t.Fatal(err)
		}
	}
	if c.lru.Len() != 4 || fd.prepared.Load() != 10 || fd.closed.Load() != 6 {
		t.Fatalf("lru %d, prepared %d, closed %d; want 4, 10, 6", c.lru.Len(), fd.prepared.Load(), fd.closed.Load())
	}
	// A busy statement evicted is finalized only when its rows close.
	rows, err := c.QueryContext(ctx, "Q9", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 10; i < 14; i++ {
		_, _ = c.ExecContext(ctx, fmt.Sprint("Q", i), nil)
	}
	if fd.closed.Load() != 9 {
		t.Fatalf("closed %d, want 9 (Q9 busy)", fd.closed.Load())
	}
	_ = rows.Close()
	if fd.closed.Load() != 10 {
		t.Fatalf("closed %d after rows close, want 10", fd.closed.Load())
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if fd.closed.Load() != 14 || !fd.connClosed.Load() {
		t.Fatalf("after Close: closed %d (want 14), conn closed %v", fd.closed.Load(), fd.connClosed.Load())
	}
}

type fakeDriver struct {
	prepared, closed atomic.Int64
	connClosed       atomic.Bool
}

func (d *fakeDriver) Open(string) (driver.Conn, error) { return &fakeConn{d: d}, nil }

type fakeConn struct{ d *fakeDriver }

func (c *fakeConn) Prepare(q string) (driver.Stmt, error) {
	c.d.prepared.Add(1)
	return &fakeStmt{d: c.d}, nil
}
func (c *fakeConn) Close() error              { c.d.connClosed.Store(true); return nil }
func (c *fakeConn) Begin() (driver.Tx, error) { return nil, errors.New("no tx") }

type fakeStmt struct{ d *fakeDriver }

func (s *fakeStmt) Close() error  { s.d.closed.Add(1); return nil }
func (s *fakeStmt) NumInput() int { return -1 }
func (s *fakeStmt) Exec([]driver.Value) (driver.Result, error) {
	return driver.RowsAffected(0), nil
}
func (s *fakeStmt) Query([]driver.Value) (driver.Rows, error) { return &fakeRows{}, nil }
func (s *fakeStmt) ExecContext(context.Context, []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(0), nil
}
func (s *fakeStmt) QueryContext(context.Context, []driver.NamedValue) (driver.Rows, error) {
	return &fakeRows{}, nil
}

type fakeRows struct{}

func (*fakeRows) Columns() []string         { return nil }
func (*fakeRows) Close() error              { return nil }
func (*fakeRows) Next([]driver.Value) error { return io.EOF }
