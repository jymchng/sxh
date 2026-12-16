package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/fsperm"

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
	// gate queues this process's write transactions in arrival order
	// (blocked channel senders are served FIFO). SQLite's busy handler
	// polls with sleeps of up to 100 ms and favours whichever writer
	// happens to retry first, so under a flood of writes from one session
	// another session's single commit waited seconds (EVT-LANE-1). The
	// gate is held from BEGIN to COMMIT; waiting for it is bounded by
	// gateWait, after which the transaction proceeds and SQLite's own
	// locking decides (a nested WithTx, another process).
	gate     chan struct{}
	gateWait time.Duration
	// obs is the statement observer (SetObserver), shared with the
	// pool's connections.
	obs *atomic.Pointer[observerBox]
	// caches holds the in-process row caches (rowcache.go).
	caches *rowCaches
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
	// The database holds every conversation: its files are private to the
	// daemon's user. SQLite gives the WAL and SHM files the mode of the
	// main file, so the main file is created 0600 before SQLite opens it;
	// files of an older daemon (0644) are tightened after the open.
	file := diskFile(path)
	if file != "" {
		if err := fsperm.CreateFile(file); err != nil {
			return nil, fmt.Errorf("sqlite: create %s: %w", file, err)
		}
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	// _txlock=immediate: every transaction takes the write lock at BEGIN,
	// where SQLite honours busy_timeout. A deferred transaction that reads
	// first and then writes (outbox claims, event appends) cannot wait when
	// its read lock must be upgraded while another connection writes:
	// SQLite answers SQLITE_BUSY at once, without the busy handler, which
	// produced "outbox claim failed: database is locked" with two parallel
	// subagents (B9). Writers are serialised by SQLite anyway; plain reads
	// through the pool are unaffected.
	dsn := fmt.Sprintf("file:%s%s_txlock=immediate&_pragma=foreign_keys(1)&_pragma=busy_timeout(%d)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)",
		path, sep, busyTimeout.Milliseconds())
	base, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlite: open %s: %w", path, err)
	}
	// The pool runs the registered driver (base.Driver(): measurement
	// builds swap it) through the per-connection statement cache
	// (stmtcache.go, PERF-DMN-01).
	obs := &atomic.Pointer[observerBox]{}
	inner := sql.OpenDB(&cachingConnector{drv: base.Driver(), dsn: dsn, size: stmtCacheSize, obs: obs})
	_ = base.Close()
	inner.SetMaxOpenConns(maxConns)
	inner.SetMaxIdleConns(maxConns)
	if err := inner.PingContext(ctx); err != nil {
		_ = inner.Close()
		return nil, fmt.Errorf("sqlite: ping %s: %w", path, err)
	}
	if file != "" {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err := fsperm.TightenFile(file + suffix); err != nil {
				_ = inner.Close()
				return nil, fmt.Errorf("sqlite: chmod %s: %w", file+suffix, err)
			}
		}
	}
	d := &DB{inner: inner, path: path, gate: make(chan struct{}, 1), gateWait: busyTimeout, obs: obs, caches: newRowCaches()}
	register(d)
	return d, nil
}

// SetObserver makes o see every statement and transaction of the
// database from now on (nil stops it). For measurement and tests.
func (d *DB) SetObserver(o Observer) {
	if o == nil {
		d.obs.Store(nil)
		return
	}
	d.obs.Store(&observerBox{o: o})
}

// diskFile returns the file behind a database path, or "" for in-memory
// databases and URI names.
func diskFile(path string) string {
	if strings.HasPrefix(path, "file:") || strings.Contains(path, ":memory:") || strings.Contains(path, "mode=memory") {
		return ""
	}
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	return path
}

// Path returns the configured database path.
func (d *DB) Path() string { return d.path }

// Ping verifies database health.
func (d *DB) Ping(ctx context.Context) error { return d.inner.PingContext(ctx) }

// Close releases the pool. Callers must ensure in-flight transactions have
// finished first (graceful shutdown sequencing).
func (d *DB) Close() error {
	unregister(d)
	return d.inner.Close()
}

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

// enter takes the write gate; the returned func releases it. It returns
// a no-op release when the gate could not be taken within gateWait.
func (d *DB) enter(ctx context.Context) (func(), error) {
	if d.gate == nil {
		return func() {}, nil
	}
	select {
	case d.gate <- struct{}{}:
		return d.leave, nil
	default:
	}
	t := time.NewTimer(d.gateWait)
	defer t.Stop()
	select {
	case d.gate <- struct{}{}:
		return d.leave, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
		return func() {}, nil
	}
}

func (d *DB) leave() { <-d.gate }

func (d *DB) withTxOnce(ctx context.Context, fn func(tx *Tx) error) (err error) {
	release, err := d.enter(ctx)
	if err != nil {
		return err
	}
	defer release()
	sqlTx, err := d.inner.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: begin: %w", err)
	}
	tx := &Tx{Tx: sqlTx, db: d}
	// Whatever the outcome, the row caches drop what the transaction
	// wrote once it has ended (rowcache.go).
	defer tx.ended()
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
	db *DB
	// ends run after the transaction ended (commit or rollback).
	ends []func()
}

// AfterEnd runs fn once the transaction has ended, committed or rolled
// back (cache invalidation).
func (t *Tx) AfterEnd(fn func()) { t.ends = append(t.ends, fn) }

func (t *Tx) ended() {
	for _, fn := range t.ends {
		fn()
	}
	t.ends = nil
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
