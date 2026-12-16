package sqlite

import (
	"container/list"
	"context"
	"database/sql/driver"
	"errors"
	"reflect"
	"sync/atomic"
)

// The statement cache (PERF-DMN-01). modernc.org/sqlite parses and plans
// a statement on every ExecContext/QueryContext of a connection, and
// database/sql keeps no prepared statements of its own: parsing was a
// fifth of the daemon's CPU (docs/perf/research/daemon.md §2.3). Each
// pooled connection therefore keeps the statements it ran, prepared, in
// a bounded LRU keyed by the SQL text; the repositories keep passing SQL
// text through Runner and see no difference.
//
// Correctness:
//   - A statement belongs to its connection, so the cache is per
//     connection: database/sql never runs two calls on one connection at
//     once, and a transaction runs on its connection's cache like any
//     other call (SQLite statements are not bound to a transaction).
//   - A statement whose rows are still open (a query nested inside the
//     iteration of the same query) is busy: the nested call runs
//     unprepared, as before, rather than resetting the open cursor.
//   - Statements leave the cache reset, so none holds a read
//     transaction or a lock between calls.
//   - SQLite re-prepares a statement whose schema changed (migrations)
//     by itself (sqlite3_prepare_v3).
//   - Evicted statements are finalized at once (or when their rows
//     close), and every cached statement is finalized before its
//     connection closes (DB.Close closes the pool's connections).

// stmtCacheSize bounds the statements kept per connection. The daemon
// runs a few hundred distinct statements; dynamic ones (IN lists of
// varying length) churn through the tail of the LRU.
const stmtCacheSize = 256

// Observer sees every statement a database runs and every transaction it
// begins (measurement and tests: the PERF-GUARD-02 counting test). Its
// methods are called on the calling goroutine, concurrently from several
// connections: they must be safe for concurrent use and fast.
type Observer interface {
	// Statement is called once per statement executed (query or exec),
	// with its SQL text, whether or not it was prepared before.
	Statement(query string)
	// Begin is called once per transaction begun.
	Begin()
}

// cachingConnector opens connections of the base driver wrapped in a
// statement cache.
type cachingConnector struct {
	drv  driver.Driver
	dsn  string
	size int
	obs  *atomic.Pointer[observerBox]
}

type observerBox struct{ o Observer }

func (c *cachingConnector) Connect(context.Context) (driver.Conn, error) {
	cn, err := c.drv.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &cachedConn{inner: cn, size: c.size, obs: c.obs, index: map[string]*list.Element{}}, nil
}

func (c *cachingConnector) Driver() driver.Driver { return c.drv }

// cachedConn is a driver connection with its prepared statements.
type cachedConn struct {
	inner driver.Conn
	size  int
	obs   *atomic.Pointer[observerBox]
	lru   list.List // of *cachedStmt, most recently used first
	index map[string]*list.Element
	// hits and misses count cache lookups (tests).
	hits, misses int
}

// cachedStmt is one prepared statement of a connection.
type cachedStmt struct {
	query string
	stmt  driver.Stmt
	// busy: rows of this statement are open.
	busy bool
	// evicted: left the cache while busy; finalized when released.
	evicted bool
}

var (
	_ driver.Conn               = (*cachedConn)(nil)
	_ driver.ExecerContext      = (*cachedConn)(nil)
	_ driver.QueryerContext     = (*cachedConn)(nil)
	_ driver.ConnPrepareContext = (*cachedConn)(nil)
	_ driver.ConnBeginTx        = (*cachedConn)(nil)
	_ driver.Pinger             = (*cachedConn)(nil)
	_ driver.SessionResetter    = (*cachedConn)(nil)
	_ driver.Validator          = (*cachedConn)(nil)
)

func (c *cachedConn) observe(query string) {
	if b := c.obs.Load(); b != nil {
		b.o.Statement(query)
	}
}

// acquire returns the connection's prepared statement for query, marked
// busy, or nil when it is busy already (the caller runs the statement
// unprepared). A preparation error is returned as is: it is the error
// the statement would have had.
func (c *cachedConn) acquire(ctx context.Context, query string) (*cachedStmt, error) {
	if e, ok := c.index[query]; ok {
		cs := e.Value.(*cachedStmt)
		if cs.busy {
			return nil, nil
		}
		c.hits++
		c.lru.MoveToFront(e)
		cs.busy = true
		return cs, nil
	}
	c.misses++
	var st driver.Stmt
	var err error
	if p, ok := c.inner.(driver.ConnPrepareContext); ok {
		st, err = p.PrepareContext(ctx, query)
	} else {
		st, err = c.inner.Prepare(query)
	}
	if err != nil {
		return nil, err
	}
	cs := &cachedStmt{query: query, stmt: st, busy: true}
	c.index[query] = c.lru.PushFront(cs)
	for c.lru.Len() > c.size {
		c.evict(c.lru.Back())
	}
	return cs, nil
}

func (c *cachedConn) evict(e *list.Element) {
	cs := e.Value.(*cachedStmt)
	c.lru.Remove(e)
	delete(c.index, cs.query)
	if cs.busy {
		cs.evicted = true
		return
	}
	_ = cs.stmt.Close()
}

// release ends a use of cs.
func (c *cachedConn) release(cs *cachedStmt) {
	cs.busy = false
	if cs.evicted {
		_ = cs.stmt.Close()
	}
}

// drop removes cs from the cache after a failure that may have left it
// unusable; it is finalized.
func (c *cachedConn) drop(cs *cachedStmt) {
	if e, ok := c.index[cs.query]; ok && e.Value.(*cachedStmt) == cs {
		c.lru.Remove(e)
		delete(c.index, cs.query)
	}
	cs.busy = false
	_ = cs.stmt.Close()
}

func (c *cachedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.observe(query)
	cs, err := c.acquire(ctx, query)
	if err != nil {
		return nil, err
	}
	if cs == nil {
		return c.inner.(driver.ExecerContext).ExecContext(ctx, query, args)
	}
	res, err := cs.stmt.(driver.StmtExecContext).ExecContext(ctx, args)
	if errors.Is(err, driver.ErrBadConn) {
		c.drop(cs)
		return res, err
	}
	c.release(cs)
	return res, err
}

func (c *cachedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.observe(query)
	cs, err := c.acquire(ctx, query)
	if err != nil {
		return nil, err
	}
	if cs == nil {
		return c.inner.(driver.QueryerContext).QueryContext(ctx, query, args)
	}
	rows, err := cs.stmt.(driver.StmtQueryContext).QueryContext(ctx, args)
	if err != nil {
		if errors.Is(err, driver.ErrBadConn) {
			c.drop(cs)
		} else {
			c.release(cs)
		}
		return nil, err
	}
	return &cachedRows{inner: rows, conn: c, stmt: cs}, nil
}

func (c *cachedConn) Prepare(query string) (driver.Stmt, error) { return c.inner.Prepare(query) }

func (c *cachedConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if p, ok := c.inner.(driver.ConnPrepareContext); ok {
		return p.PrepareContext(ctx, query)
	}
	return c.inner.Prepare(query)
}

// Close finalizes the cached statements, then closes the connection.
func (c *cachedConn) Close() error {
	for e := c.lru.Front(); e != nil; e = e.Next() {
		_ = e.Value.(*cachedStmt).stmt.Close()
	}
	c.lru.Init()
	c.index = map[string]*list.Element{}
	return c.inner.Close()
}

//nolint:staticcheck // driver.Conn requires Begin.
func (c *cachedConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *cachedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if b := c.obs.Load(); b != nil {
		b.o.Begin()
	}
	if bt, ok := c.inner.(driver.ConnBeginTx); ok {
		return bt.BeginTx(ctx, opts)
	}
	return c.inner.Begin() //nolint:staticcheck // fallback of a driver without BeginTx
}

func (c *cachedConn) Ping(ctx context.Context) error {
	if p, ok := c.inner.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

func (c *cachedConn) ResetSession(ctx context.Context) error {
	if r, ok := c.inner.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

func (c *cachedConn) IsValid() bool {
	if v, ok := c.inner.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

// cachedRows releases its statement when closed. It forwards every
// optional interface modernc's rows implement (Go 1.27's
// RowsColumnScanner first: database/sql then scans columns without
// boxing them, exactly as without the cache).
type cachedRows struct {
	inner driver.Rows
	conn  *cachedConn
	stmt  *cachedStmt
}

var (
	_ driver.RowsColumnScanner              = (*cachedRows)(nil)
	_ driver.RowsColumnTypeDatabaseTypeName = (*cachedRows)(nil)
	_ driver.RowsColumnTypeLength           = (*cachedRows)(nil)
	_ driver.RowsColumnTypeNullable         = (*cachedRows)(nil)
	_ driver.RowsColumnTypePrecisionScale   = (*cachedRows)(nil)
	_ driver.RowsColumnTypeScanType         = (*cachedRows)(nil)
)

func (r *cachedRows) Columns() []string              { return r.inner.Columns() }
func (r *cachedRows) Next(dest []driver.Value) error { return r.inner.Next(dest) }

func (r *cachedRows) Close() error {
	err := r.inner.Close()
	if r.stmt != nil {
		if errors.Is(err, driver.ErrBadConn) {
			r.conn.drop(r.stmt)
		} else {
			r.conn.release(r.stmt)
		}
		r.stmt = nil
	}
	return err
}

func (r *cachedRows) NextRow() error {
	if s, ok := r.inner.(driver.RowsColumnScanner); ok {
		return s.NextRow()
	}
	return errors.New("sqlite: driver rows cannot scan columns")
}

func (r *cachedRows) ScanColumn(ctx driver.ScanContext, index int, dest any) error {
	if s, ok := r.inner.(driver.RowsColumnScanner); ok {
		return s.ScanColumn(ctx, index, dest)
	}
	return errors.New("sqlite: driver rows cannot scan columns")
}

func (r *cachedRows) ColumnTypeDatabaseTypeName(index int) string {
	if t, ok := r.inner.(driver.RowsColumnTypeDatabaseTypeName); ok {
		return t.ColumnTypeDatabaseTypeName(index)
	}
	return ""
}

func (r *cachedRows) ColumnTypeLength(index int) (int64, bool) {
	if t, ok := r.inner.(driver.RowsColumnTypeLength); ok {
		return t.ColumnTypeLength(index)
	}
	return 0, false
}

func (r *cachedRows) ColumnTypeNullable(index int) (bool, bool) {
	if t, ok := r.inner.(driver.RowsColumnTypeNullable); ok {
		return t.ColumnTypeNullable(index)
	}
	return false, false
}

func (r *cachedRows) ColumnTypePrecisionScale(index int) (int64, int64, bool) {
	if t, ok := r.inner.(driver.RowsColumnTypePrecisionScale); ok {
		return t.ColumnTypePrecisionScale(index)
	}
	return 0, 0, false
}

func (r *cachedRows) ColumnTypeScanType(index int) reflect.Type {
	if t, ok := r.inner.(driver.RowsColumnTypeScanType); ok {
		return t.ColumnTypeScanType(index)
	}
	return reflect.TypeFor[any]()
}
