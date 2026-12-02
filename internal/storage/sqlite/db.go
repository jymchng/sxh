// Package sqlite implements the sxh durable control plane on SQLite via
// the pure-Go modernc.org/sqlite driver. Foreign keys, WAL journaling and
// busy timeouts are configured per connection through DSN pragmas so every
// pooled connection is correctly initialised.
//
// Transaction discipline (normative): a domain state transition and its
// durable event (plus outbox entry) commit atomically inside WithTx.
// Repositories accept a Runner (either the pool or the transaction); no
// package outside this one touches database internals. Transactions are
// never held open across network calls or tool execution.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	// Pure-Go SQLite driver; registered as "sqlite".
	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("storage: not found")

// ErrConflict is returned when an optimistic concurrency check fails.
var ErrConflict = errors.New("storage: version conflict")

// ErrBusy is returned when a write could not acquire the database lock in
// time even after the busy timeout.
var ErrBusy = errors.New("storage: database busy")

// Runner abstracts *sql.DB and *sql.Tx for repository methods.
type Runner interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// DB wraps the SQLite connection pool.
type DB struct {
	inner *sql.DB
	path  string
}

// Open opens (creating if needed) the SQLite database at path and applies
// the connection pragmas. For tests, path may be a shared-cache memory
// DSN such as "file:sxh_test1?mode=memory&cache=shared".
func Open(ctx context.Context, path string, busyTimeout time.Duration, maxConns int) (*DB, error) {
	if path == "" {
		return nil, fmt.Errorf("sqlite: database path is required")
	}
	if maxConns <= 0 {
		maxConns = 8
	}
	if busyTimeout <= 0 {
		busyTimeout = 5 * time.Second
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	dsn := fmt.Sprintf("file:%s%s_pragma=foreign_keys(1)&_pragma=busy_timeout(%d)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)",
		path, sep, busyTimeout.Milliseconds())
	inner, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlite: open %s: %w", path, err)
	}
	inner.SetMaxOpenConns(maxConns)
	inner.SetMaxIdleConns(maxConns)
	if err := inner.PingContext(ctx); err != nil {
		_ = inner.Close()
		return nil, fmt.Errorf("sqlite: ping %s: %w", path, err)
	}
	return &DB{inner: inner, path: path}, nil
}

// Path returns the configured database path.
func (d *DB) Path() string { return d.path }

// Ping verifies database health.
func (d *DB) Ping(ctx context.Context) error { return d.inner.PingContext(ctx) }

// Close releases the pool. Callers must ensure in-flight transactions have
// finished first (graceful shutdown sequencing).
func (d *DB) Close() error { return d.inner.Close() }

// WithTx runs fn inside one database transaction, committing on success
// and rolling back on error or panic. SQLITE_BUSY/SQLITE_LOCKED are
// retried with short backoff (on top of the busy_timeout pragma). Nested
// transactions are not supported by design; pass the Tx down as Runner.
func (d *DB) WithTx(ctx context.Context, fn func(tx *Tx) error) (err error) {
	const attempts = 6
	for i := 0; ; i++ {
		err = d.withTxOnce(ctx, fn)
		if err == nil || !isBusy(err) || i == attempts-1 {
			return err
		}
		delay := time.Duration(20<<i) * time.Millisecond // 20ms..640ms
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

func isBusy(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "database table is locked") ||
		strings.Contains(msg, "database is busy")
}

func (d *DB) withTxOnce(ctx context.Context, fn func(tx *Tx) error) (err error) {
	sqlTx, err := d.inner.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: begin: %w", err)
	}
	tx := &Tx{sqlTx}
	defer func() {
		if p := recover(); p != nil {
			_ = sqlTx.Rollback()
			panic(p)
		}
	}()
	if err := fn(tx); err != nil {
		_ = sqlTx.Rollback()
		return err
	}
	if err := sqlTx.Commit(); err != nil {
		return fmt.Errorf("sqlite: commit: %w", err)
	}
	return nil
}

// Tx is a transaction bound Runner. Embedding satisfies Runner.
type Tx struct {
	*sql.Tx
}

// SQL exposes the raw handle for the few places that need statement
// preparation; prefer Runner methods.
func (d *DB) SQL() *sql.DB { return d.inner }

var now = func() time.Time { return time.Now().UTC() }

func nano(t time.Time) int64     { return t.UTC().UnixNano() }
func fromNano(n int64) time.Time { return time.Unix(0, n).UTC() }

func nullNano(p *time.Time) any {
	if p == nil {
		return nil
	}
	return nano(*p)
}

func timeFromNullNano(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := fromNano(n.Int64)
	return &t
}

func mustRowsAffect(res sql.Result, want int64, what string) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("sqlite: rows affected for %s: %w", what, err)
	}
	if n != want {
		return fmt.Errorf("sqlite: %s affected %d rows, want %d", what, n, want)
	}
	return nil
}
