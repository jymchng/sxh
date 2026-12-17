package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"sync"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
)

// Row caches (PERF-DMN-02, PERF-DMN-05). The daemon owns its database
// (sxh.db.lock) and every write of the sessions and workspace_trust
// tables goes through SessionRepo and TrustRepo, so this process can keep
// the rows it read in memory and drop them when it writes them:
//
//   - A pool read (Runner = DB.SQL()) of a session row or a trust record
//     is answered from the cache; the cache keeps deep copies and hands
//     out deep copies, so callers may change what they get.
//   - A read inside a transaction (Runner = *Tx) always reads the
//     database: it must see the transaction's own writes.
//   - A write marks the row as being written and drops it; the mark is
//     removed, and the row dropped again, when the transaction ends
//     (committed or rolled back: Tx.AfterEnd). While a row is being
//     written no read stores it, and a read that started before a write
//     (it may hold the old row) stores nothing either (generation
//     check), so no stale row is ever kept: after a write, the same or
//     another goroutine reads the new row (or, after a rollback, the
//     unchanged one) from the database.
//
// Writes through any other Runner (a raw *sql.Tx) drop the row in every
// open database but cannot see the commit; there are none in the daemon.

// maxCachedSessions bounds the session cache; past it the cache starts
// over (the daemon has a few live sessions).
const maxCachedSessions = 4096

type rowCaches struct {
	mu  sync.Mutex
	gen uint64 // bumped by every write and every write's end

	sessions       map[string]*session.Session
	sessionWriters map[string]int

	trust        map[string]TrustRecord // nil: not loaded
	trustWriters int

	// schedNext is the earliest time a live schedule needs attention
	// (DueTx), valid when schedKnown; schedWriters counts open writes.
	schedNext    int64
	schedKnown   bool
	schedWriters int

	// lists caches small per-session lists of the approvals and
	// interactions tables (table -> key -> rows), which the session
	// sockets poll for their registry status; listWriters counts open
	// writes per table.
	lists       map[string]map[string]any
	listWriters map[string]int
	// attGen is the generation of the attachments lists: bumped by the
	// writes of that table alone, which change nothing a call scope
	// derives (RowsGen), so they neither move gen nor keep the other
	// caches from storing a read (PERF-DMN-20).
	attGen uint64

	// histGen counts changes of conversation items other than appends
	// (rewind, unrewind, content rewrites, deleted or copied sessions),
	// at the write and at its end.
	histGen uint64

	// hist keeps each session's visible history as last read, with the
	// newest sequence read and the histGen it was read under (VisibleTx).
	hist map[string]*histEntry
}

type histEntry struct {
	items []conversation.Item
	last  int64
	gen   uint64
}

// maxCachedHistories bounds the history cache (live sessions).
const maxCachedHistories = 64

func newRowCaches() *rowCaches {
	return &rowCaches{sessions: map[string]*session.Session{}, sessionWriters: map[string]int{},
		lists: map[string]map[string]any{}, listWriters: map[string]int{}, hist: map[string]*histEntry{}}
}

// dbs maps each open pool to its DB, so a repository given DB.SQL() as
// its Runner finds the caches.
var dbs sync.Map // *sql.DB -> *DB

func register(d *DB)   { dbs.Store(d.inner, d) }
func unregister(d *DB) { dbs.Delete(d.inner) }

// cachesOf returns the caches behind a Runner and whether r is a
// transaction of that database (nil for an unknown Runner).
func cachesOf(r Runner) (c *rowCaches, inTx bool) {
	switch v := r.(type) {
	case *Tx:
		if v.db != nil {
			return v.db.caches, true
		}
	case *sql.DB:
		if d, ok := dbs.Load(v); ok {
			return d.(*DB).caches, false
		}
	}
	return nil, false
}

// writing marks a write through r of the rows selected by mark and
// returns the function to call once the statement ran (for a write
// outside a transaction; a transaction's mark ends with it).
func writing(r Runner, begin, end func(c *rowCaches)) (done func()) {
	c, inTx := cachesOf(r)
	if c == nil {
		// Unknown Runner: drop the rows everywhere.
		dbs.Range(func(_, v any) bool {
			cc := v.(*DB).caches
			begin(cc)
			end(cc)
			return true
		})
		return func() {}
	}
	begin(c)
	if inTx {
		r.(*Tx).AfterEnd(func() { end(c) })
		return func() {}
	}
	return func() { end(c) }
}

// sessionWrite marks a write of session id.
func sessionWrite(r Runner, id string) func() {
	return writing(r, func(c *rowCaches) {
		c.mu.Lock()
		c.sessionWriters[id]++
		delete(c.sessions, id)
		c.listWriters[tableSessions]++
		delete(c.lists, tableSessions)
		c.gen++
		c.mu.Unlock()
	}, func(c *rowCaches) {
		c.mu.Lock()
		if c.sessionWriters[id]--; c.sessionWriters[id] <= 0 {
			delete(c.sessionWriters, id)
		}
		delete(c.sessions, id)
		if c.listWriters[tableSessions]--; c.listWriters[tableSessions] <= 0 {
			delete(c.listWriters, tableSessions)
		}
		delete(c.lists, tableSessions)
		c.gen++
		c.mu.Unlock()
	})
}

// trustWrite marks a write of the workspace_trust table.
func trustWrite(r Runner) func() {
	return writing(r, func(c *rowCaches) {
		c.mu.Lock()
		c.trustWriters++
		c.trust = nil
		c.gen++
		c.mu.Unlock()
	}, func(c *rowCaches) {
		c.mu.Lock()
		c.trustWriters--
		c.trust = nil
		c.gen++
		c.mu.Unlock()
	})
}

// scheduleWrite marks a write of the schedules table.
func scheduleWrite(r Runner) func() {
	return writing(r, func(c *rowCaches) {
		c.mu.Lock()
		c.schedWriters++
		c.schedKnown = false
		c.gen++
		c.mu.Unlock()
	}, func(c *rowCaches) {
		c.mu.Lock()
		c.schedWriters--
		c.schedKnown = false
		c.gen++
		c.mu.Unlock()
	})
}

// Tables whose small per-session lists are cached (cachedList).
const (
	tableSessions     = "sessions"
	tableApprovals    = "approvals"
	tableInteractions = "interactions"
	tableAttachments  = "attachments"
)

// tablesWrite marks a write of whole tables (their cached lists).
func tablesWrite(r Runner, tables ...string) func() {
	bump := func(c *rowCaches) {
		for _, t := range tables {
			if t == tableAttachments {
				c.attGen++
			} else {
				c.gen++
			}
		}
	}
	return writing(r, func(c *rowCaches) {
		c.mu.Lock()
		for _, t := range tables {
			c.listWriters[t]++
			delete(c.lists, t)
		}
		bump(c)
		c.mu.Unlock()
	}, func(c *rowCaches) {
		c.mu.Lock()
		for _, t := range tables {
			if c.listWriters[t]--; c.listWriters[t] <= 0 {
				delete(c.listWriters, t)
			}
			delete(c.lists, t)
		}
		bump(c)
		c.mu.Unlock()
	})
}

// listGen is the generation a cached list of table is checked against.
func (c *rowCaches) listGen(table string) uint64 {
	if table == tableAttachments {
		return c.attGen
	}
	return c.gen
}

// maxCachedListRows and maxCachedLists bound the list cache: a list
// longer than that is not kept, and past that many lists of a table the
// table's cache starts over.
const (
	maxCachedListRows = 64
	maxCachedLists    = 1024
)

// cachedList returns the list cached for key in table through pool
// Runner r (ok false: read the database, then storeList with gen).
func cachedList(r Runner, table, key string) (c *rowCaches, v any, gen uint64, ok bool) {
	c, inTx := cachesOf(r)
	if c == nil || inTx {
		return nil, nil, 0, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok = c.lists[table][key]
	return c, v, c.listGen(table), ok
}

// storeList keeps v for key in table, unless the table was written since
// gen or is being written.
func (c *rowCaches) storeList(table, key string, rows int, v any, gen uint64) {
	if c == nil || rows > maxCachedListRows {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listGen(table) != gen || c.listWriters[table] > 0 {
		return
	}
	m := c.lists[table]
	if m == nil || len(m) >= maxCachedLists {
		m = map[string]any{}
		c.lists[table] = m
	}
	m[key] = v
}

// historyChange marks a change of existing conversation items.
func historyChange(r Runner) func() {
	bump := func(c *rowCaches) {
		c.mu.Lock()
		c.histGen++
		c.mu.Unlock()
	}
	return writing(r, bump, bump)
}

// cachedHistory returns the cached visible history of a session (nil
// when there is none valid) and the generation a read must be tagged
// with.
func (c *rowCaches) cachedHistory(sessionID string) (*histEntry, uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.hist[sessionID]
	if e != nil && e.gen != c.histGen {
		e = nil
	}
	return e, c.histGen
}

func (c *rowCaches) storeHistory(sessionID string, e *histEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e.gen != c.histGen {
		return
	}
	if len(c.hist) >= maxCachedHistories && c.hist[sessionID] == nil {
		c.hist = map[string]*histEntry{}
	}
	c.hist[sessionID] = e
}

func cloneSession(s *session.Session) *session.Session {
	cp := *s
	cp.Config = maps.Clone(s.Config)
	cp.Metadata = maps.Clone(s.Metadata)
	return &cp
}

// cachedSession returns a copy of the cached row and the generation a
// miss must present to store its read.
func (c *rowCaches) cachedSession(id string) (*session.Session, uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.sessions[id]; ok {
		return cloneSession(s), 0
	}
	return nil, c.gen
}

func (c *rowCaches) storeSession(s *session.Session, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen || c.sessionWriters[s.ID] > 0 {
		return
	}
	if len(c.sessions) >= maxCachedSessions {
		c.sessions = map[string]*session.Session{}
	}
	c.sessions[s.ID] = cloneSession(s)
}

// forget drops every cached row (tests, and DB users that change the
// tables behind the repositories' backs).
func (c *rowCaches) forget() {
	c.mu.Lock()
	c.sessions = map[string]*session.Session{}
	c.trust = nil
	c.lists = map[string]map[string]any{}
	c.schedKnown = false
	c.hist = map[string]*histEntry{}
	c.histGen++
	c.gen++
	c.attGen++
	c.mu.Unlock()
}

// RowsGen is a number that changes whenever a cached row (a session,
// the trust records, a schedule, an approvals or interactions list) is
// written, at the write and at its end: what was derived from those rows
// under one value is still valid while it is unchanged
// (application.callScope, PERF-DMN-11).
func (d *DB) RowsGen() uint64 {
	d.caches.mu.Lock()
	defer d.caches.mu.Unlock()
	return d.caches.gen
}

// ForgetCachedRows drops the in-process row caches of the database. Only
// needed after changing the sessions or workspace_trust tables without
// the repositories (tests that write raw SQL).
func (d *DB) ForgetCachedRows() { d.caches.forget() }

// trustRecords returns the cached workspace_trust table, loading it
// through q when needed (nil when it cannot be cached right now).
func (c *rowCaches) trustRecords(ctx context.Context, q Runner) (map[string]TrustRecord, error) {
	c.mu.Lock()
	if c.trust != nil {
		t := c.trust
		c.mu.Unlock()
		return t, nil
	}
	gen := c.gen
	c.mu.Unlock()
	rows, err := q.QueryContext(ctx, `SELECT path, trusted, decided_by, decided_at FROM workspace_trust`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list trust: %w", err)
	}
	defer rows.Close()
	all := map[string]TrustRecord{}
	for rows.Next() {
		var (
			t       TrustRecord
			trusted int
			at      int64
		)
		if err := rows.Scan(&t.Path, &trusted, &t.DecidedBy, &at); err != nil {
			return nil, fmt.Errorf("sqlite: scan trust: %w", err)
		}
		t.Trusted = trusted != 0
		t.DecidedAt = fromNano(at)
		all[t.Path] = t
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: list trust: %w", err)
	}
	c.mu.Lock()
	if c.gen == gen && c.trustWriters == 0 {
		c.trust = all
	}
	c.mu.Unlock()
	return all, nil
}
