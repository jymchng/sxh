package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/scheduler"
)

// PERF-DMN-02 / PERF-DMN-05: the session-row and trust-record caches.

func sessionReads(o *queryCounter) int64 {
	return o.count(`SELECT ` + sessionColumns + ` FROM sessions WHERE id = ?`)
}

type queryCounter struct {
	mu sync.Mutex
	n  map[string]int64
}

func (q *queryCounter) Statement(s string) {
	q.mu.Lock()
	if q.n == nil {
		q.n = map[string]int64{}
	}
	q.n[s]++
	q.mu.Unlock()
}
func (q *queryCounter) Begin() {}
func (q *queryCounter) count(s string) int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.n[s]
}

func insertSession(t *testing.T, db *DB, name string) *session.Session {
	t.Helper()
	s := session.New(name, "/tmp/ws")
	s.Config["model"] = "m1"
	if err := db.WithTx(context.Background(), func(tx *Tx) error { return SessionRepo{}.InsertTx(context.Background(), tx, s) }); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSessionCacheServesRepeatReads(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := insertSession(t, db, "a")
	var q queryCounter
	db.SetObserver(&q)
	for i := 0; i < 10; i++ {
		got, err := SessionRepo{}.GetTx(ctx, db.SQL(), s.ID)
		if err != nil || got.Config["model"] != "m1" {
			t.Fatalf("read %d: %+v %v", i, got, err)
		}
		// Callers may change what they get: the cache keeps its copy.
		got.Config["model"] = "changed"
		got.Metadata["x"] = "y"
		got.Name = "changed"
	}
	if n := sessionReads(&q); n != 1 {
		t.Fatalf("session reads from SQLite = %d, want 1", n)
	}
	// Inside a transaction the database is read.
	_ = db.WithTx(ctx, func(tx *Tx) error {
		_, err := SessionRepo{}.GetTx(ctx, tx, s.ID)
		return err
	})
	if n := sessionReads(&q); n != 2 {
		t.Fatalf("session reads = %d, want 2 (the transaction's)", n)
	}
	// Missing rows are not cached.
	for i := 0; i < 2; i++ {
		if _, err := (SessionRepo{}).GetTx(ctx, db.SQL(), "ses_missing000000000000000"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing: %v", err)
		}
	}
	if n := sessionReads(&q); n != 4 {
		t.Fatalf("session reads = %d, want 4", n)
	}
}

func update(t *testing.T, db *DB, id string, fn func(s *session.Session)) error {
	t.Helper()
	ctx := context.Background()
	return db.WithTx(ctx, func(tx *Tx) error {
		s, err := SessionRepo{}.GetTx(ctx, tx, id)
		if err != nil {
			return err
		}
		fn(s)
		s.Version++
		return SessionRepo{}.UpdateTx(ctx, tx, s)
	})
}

func TestSessionCacheWriteInvalidates(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := insertSession(t, db, "a")
	get := func() *session.Session {
		got, err := SessionRepo{}.GetTx(ctx, db.SQL(), s.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if get().Name != "a" {
		t.Fatal("first read")
	}
	if err := update(t, db, s.ID, func(s *session.Session) { s.Name = "b"; s.Config["model"] = "m2" }); err != nil {
		t.Fatal(err)
	}
	if g := get(); g.Name != "b" || g.Config["model"] != "m2" {
		t.Fatalf("after commit: %+v", g)
	}
	// A rolled-back write leaves the committed row.
	boom := errors.New("boom")
	err := db.WithTx(ctx, func(tx *Tx) error {
		cur, _ := SessionRepo{}.GetTx(ctx, tx, s.ID)
		cur.Name = "rolled-back"
		cur.Version++
		if err := (SessionRepo{}).UpdateTx(ctx, tx, cur); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if g := get(); g.Name != "b" {
		t.Fatalf("after rollback: %q", g.Name)
	}
	// A write through the pool (no transaction).
	cur := get()
	cur.Name = "c"
	cur.Version++
	if err := (SessionRepo{}).UpdateTx(ctx, db.SQL(), cur); err != nil {
		t.Fatal(err)
	}
	if g := get(); g.Name != "c" {
		t.Fatalf("after pool write: %q", g.Name)
	}
	if err := db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.DeleteTx(ctx, tx, s.ID) }); err != nil {
		t.Fatal(err)
	}
	if _, err := (SessionRepo{}).GetTx(ctx, db.SQL(), s.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted: %v", err)
	}
}

// A read that runs while another goroutine's write transaction is open
// sees the committed row and does not keep it: after the commit every
// reader sees the new row.
func TestSessionCacheNoStaleReadAcrossGoroutines(t *testing.T) {
	db := openFileDB(t, 4)
	ctx := context.Background()
	s := insertSession(t, db, "v0")
	written := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- db.WithTx(ctx, func(tx *Tx) error {
			cur, err := SessionRepo{}.GetTx(ctx, tx, s.ID)
			if err != nil {
				return err
			}
			cur.Name = "v1"
			cur.Version++
			if err := (SessionRepo{}).UpdateTx(ctx, tx, cur); err != nil {
				return err
			}
			close(written)
			<-release
			return nil
		})
	}()
	<-written
	// Uncommitted: readers on other connections see v0 (and must not
	// cache it past the commit).
	for i := 0; i < 3; i++ {
		g, err := SessionRepo{}.GetTx(ctx, db.SQL(), s.ID)
		if err != nil || g.Name != "v0" {
			t.Fatalf("during the write: %+v %v", g, err)
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	g, err := SessionRepo{}.GetTx(ctx, db.SQL(), s.ID)
	if err != nil || g.Name != "v1" {
		t.Fatalf("after the commit: %+v %v", g, err)
	}
}

// Concurrent readers and writers: the last read after all writes is the
// database's row.
func TestSessionCacheConcurrent(t *testing.T) {
	db := openFileDB(t, 4)
	ctx := context.Background()
	s := insertSession(t, db, "n0")
	var wg sync.WaitGroup
	for w := 0; w < 3; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				for {
					err := update(t, db, s.ID, func(s *session.Session) { s.Metadata["w"] = fmt.Sprint(w, "-", i) })
					if err == nil {
						break
					}
					if !isConflict(err) {
						t.Error(err)
						return
					}
				}
			}
		}(w)
	}
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				if _, err := (SessionRepo{}).GetTx(ctx, db.SQL(), s.ID); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	var truth *session.Session
	_ = db.WithTx(ctx, func(tx *Tx) (err error) { truth, err = SessionRepo{}.GetTx(ctx, tx, s.ID); return })
	got, err := SessionRepo{}.GetTx(ctx, db.SQL(), s.ID)
	if err != nil || got.Version != truth.Version || got.Metadata["w"] != truth.Metadata["w"] {
		t.Fatalf("cached %+v, database %+v (%v)", got, truth, err)
	}
	if got.Version != 61 {
		t.Fatalf("version = %d, want 61", got.Version)
	}
}

func TestTrustCache(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	var q queryCounter
	db.SetObserver(&q)
	repo := TrustRepo{}
	for i := 0; i < 5; i++ {
		if _, err := repo.GetTx(ctx, db.SQL(), "/a/b"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("empty: %v", err)
		}
	}
	all := `SELECT path, trusted, decided_by, decided_at FROM workspace_trust`
	if n := q.count(all); n != 1 {
		t.Fatalf("table reads = %d, want 1", n)
	}
	if err := db.WithTx(ctx, func(tx *Tx) error {
		return repo.SetTx(ctx, tx, &TrustRecord{Path: "/a/b", Trusted: true, DecidedBy: "t"})
	}); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetTx(ctx, db.SQL(), "/a/b")
	if err != nil || !got.Trusted || got.DecidedBy != "t" {
		t.Fatalf("after set: %+v %v", got, err)
	}
	got.Trusted = false // a copy
	if again, _ := repo.GetTx(ctx, db.SQL(), "/a/b"); !again.Trusted {
		t.Fatal("cache changed through a returned record")
	}
	if err := db.WithTx(ctx, func(tx *Tx) error { return repo.DeleteTx(ctx, tx, "/a/b") }); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetTx(ctx, db.SQL(), "/a/b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if n := q.count(all); n != 3 {
		t.Fatalf("table reads = %d, want 3", n)
	}
}

// The scheduler's due check reads nothing while no schedule is due, and
// sees every write at once.
func TestScheduleDueCache(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := insertSession(t, db, "sched")
	var q queryCounter
	db.SetObserver(&q)
	statements := func() int64 {
		q.mu.Lock()
		defer q.mu.Unlock()
		var n int64
		for _, v := range q.n {
			n += v
		}
		return n
	}
	repo := ScheduleRepo{}
	now := time.Now().UTC()
	for i := 0; i < 5; i++ {
		if due, err := repo.DueTx(ctx, db.SQL(), now); err != nil || len(due) != 0 {
			t.Fatalf("empty: %v %v", due, err)
		}
	}
	if n := statements(); n != 1 {
		t.Fatalf("statements = %d, want 1 (the next due time, once)", n)
	}
	at := now.Add(time.Minute)
	sch := &scheduler.Schedule{ID: "sch_1", SessionID: s.ID, Prompt: "p", Kind: "interval", IntervalMS: 60000,
		NextRunAt: &at, Enabled: true, CreatedAt: now, UpdatedAt: now}
	if err := db.WithTx(ctx, func(tx *Tx) error { return repo.InsertTx(ctx, tx, sch) }); err != nil {
		t.Fatal(err)
	}
	before := statements()
	for i := 0; i < 5; i++ {
		if due, _ := repo.DueTx(ctx, db.SQL(), now.Add(time.Duration(i)*time.Second)); len(due) != 0 {
			t.Fatal("not due yet")
		}
	}
	if n := statements() - before; n != 1 {
		t.Fatalf("statements = %d, want 1", n)
	}
	if due, _ := repo.DueTx(ctx, db.SQL(), at); len(due) != 1 || due[0].ID != "sch_1" {
		t.Fatalf("due at its time: %v", due)
	}
	// An update moving it earlier is seen at once.
	earlier := now.Add(time.Second)
	sch.NextRunAt = &earlier
	if err := db.WithTx(ctx, func(tx *Tx) error { return repo.UpdateTx(ctx, tx, sch) }); err != nil {
		t.Fatal(err)
	}
	if due, _ := repo.DueTx(ctx, db.SQL(), earlier); len(due) != 1 {
		t.Fatalf("after the update: %v", due)
	}
	// Disabled: only its expiry counts.
	sch.Enabled = false
	exp := now.Add(time.Hour)
	sch.ExpiresAt = &exp
	if err := db.WithTx(ctx, func(tx *Tx) error { return repo.UpdateTx(ctx, tx, sch) }); err != nil {
		t.Fatal(err)
	}
	if due, _ := repo.DueTx(ctx, db.SQL(), earlier); len(due) != 0 {
		t.Fatalf("disabled: %v", due)
	}
	if due, _ := repo.DueTx(ctx, db.SQL(), exp); len(due) != 1 {
		t.Fatalf("expired: %v", due)
	}
	if err := db.WithTx(ctx, func(tx *Tx) error { return repo.DeleteTx(ctx, tx, sch.ID) }); err != nil {
		t.Fatal(err)
	}
	if due, _ := repo.DueTx(ctx, db.SQL(), exp); len(due) != 0 {
		t.Fatalf("deleted: %v", due)
	}
}

// The scheduler's prune of ended schedules changes no cached row: the
// rows generation (a key of every session's request preview,
// PERF-DMN-10) stays, and the due cache stays exact. It changed at
// every prune before, the first scheduler tick included, so a session's
// cached session.context was built again for nothing
// (TestContextCachedEqualsFresh's "no hit" flake).
func TestSchedulePruneKeepsRowsGen(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := insertSession(t, db, "prune")
	repo := ScheduleRepo{}
	now := time.Now().UTC()
	at := now.Add(time.Minute)
	ended := now.Add(-time.Hour)
	live := &scheduler.Schedule{ID: "sch_live", SessionID: s.ID, Prompt: "p", Kind: "interval", IntervalMS: 60000,
		NextRunAt: &at, Enabled: true, CreatedAt: now, UpdatedAt: now}
	old := &scheduler.Schedule{ID: "sch_old", SessionID: s.ID, Prompt: "p", Kind: "interval", IntervalMS: 60000,
		Enabled: true, CreatedAt: now, UpdatedAt: now, EndReason: scheduler.EndExpired, EndedAt: &ended}
	if err := db.WithTx(ctx, func(tx *Tx) error {
		if err := repo.InsertTx(ctx, tx, live); err != nil {
			return err
		}
		return repo.InsertTx(ctx, tx, old)
	}); err != nil {
		t.Fatal(err)
	}
	if due, err := repo.DueTx(ctx, db.SQL(), now); err != nil || len(due) != 0 {
		t.Fatalf("before: %v %v", due, err)
	}
	gen := db.RowsGen()
	for _, want := range []int{1, 0} { // one ended schedule, then none
		var n int
		err := db.WithTx(ctx, func(tx *Tx) error {
			var err error
			n, err = repo.PruneEndedTx(ctx, tx, now)
			return err
		})
		if err != nil || n != want {
			t.Fatalf("pruned %d (%v), want %d", n, err, want)
		}
		if g := db.RowsGen(); g != gen {
			t.Fatalf("prune of %d ended schedules changed RowsGen %d -> %d", want, gen, g)
		}
	}
	if list, _ := repo.ListTx(ctx, db.SQL(), s.ID); len(list) != 1 || list[0].ID != "sch_live" {
		t.Fatalf("after the prune: %+v", list)
	}
	if due, _ := repo.DueTx(ctx, db.SQL(), at); len(due) != 1 || due[0].ID != "sch_live" {
		t.Fatalf("due at its time after the prune: %+v", due)
	}
}

// The session sockets' polled lists (pending approvals and interactions
// of a session) are read once and follow every write, rollbacks and the
// session's deletion included.
func TestPendingListCaches(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := insertSession(t, db, "lists")
	var q queryCounter
	db.SetObserver(&q)
	statements := func() int64 {
		q.mu.Lock()
		defer q.mu.Unlock()
		var n int64
		for _, v := range q.n {
			n += v
		}
		return n
	}
	approvals := func() int {
		t.Helper()
		list, err := ApprovalRepo{}.ListBySessionTx(ctx, db.SQL(), s.ID, "PENDING")
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	interactions := func() int {
		t.Helper()
		list, err := InteractionRepo{}.ListTx(ctx, db.SQL(), s.ID, InteractionPending)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	before := statements()
	for i := 0; i < 5; i++ {
		if approvals() != 0 || interactions() != 0 {
			t.Fatal("empty lists")
		}
	}
	if n := statements() - before; n != 2 {
		t.Fatalf("statements = %d, want 2", n)
	}
	now := time.Now().UTC()
	p := &permission.Request{ID: "ap_1", SessionID: s.ID, TurnID: "t", Tool: "Bash", State: permission.Pending,
		CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour), Input: json.RawMessage(`{"command":"ls"}`)}
	in := &Interaction{ID: "in_1", SessionID: s.ID, Kind: "question", Payload: json.RawMessage(`{}`), State: InteractionPending, CreatedAt: now}
	// A rolled back insert leaves the lists as they were.
	_ = db.WithTx(ctx, func(tx *Tx) error {
		if err := (ApprovalRepo{}).InsertTx(ctx, tx, p); err != nil {
			return err
		}
		return errors.New("roll back")
	})
	if approvals() != 0 {
		t.Fatal("a rolled back approval is listed")
	}
	if err := db.WithTx(ctx, func(tx *Tx) error {
		if err := (ApprovalRepo{}).InsertTx(ctx, tx, p); err != nil {
			return err
		}
		return InteractionRepo{}.InsertTx(ctx, tx, in)
	}); err != nil {
		t.Fatal(err)
	}
	if approvals() != 1 || interactions() != 1 {
		t.Fatal("committed rows are not listed")
	}
	// The caller may change what it gets.
	list, _ := ApprovalRepo{}.ListBySessionTx(ctx, db.SQL(), s.ID, "PENDING")
	list[0].Input[0] = 'X'
	list[0].Tool = "changed"
	if again, _ := (ApprovalRepo{}).ListBySessionTx(ctx, db.SQL(), s.ID, "PENDING"); again[0].Tool != "Bash" || again[0].Input[0] != '{' {
		t.Fatalf("the cache was changed through a returned row: %+v", again[0])
	}
	if err := p.Resolve(permission.Approved, "me", ""); err != nil {
		t.Fatal(err)
	}
	in.State = InteractionAnswered
	in.Answer = json.RawMessage(`{"a":1}`)
	if err := db.WithTx(ctx, func(tx *Tx) error {
		if err := (ApprovalRepo{}).UpdateTx(ctx, tx, p); err != nil {
			return err
		}
		return InteractionRepo{}.ResolveTx(ctx, tx, in)
	}); err != nil {
		t.Fatal(err)
	}
	if approvals() != 0 || interactions() != 0 {
		t.Fatal("resolved rows still pending")
	}
	in2 := &Interaction{ID: "in_2", SessionID: s.ID, Kind: "plan", Payload: json.RawMessage(`{}`), State: InteractionPending, CreatedAt: now}
	if err := db.WithTx(ctx, func(tx *Tx) error { return InteractionRepo{}.InsertTx(ctx, tx, in2) }); err != nil {
		t.Fatal(err)
	}
	if interactions() != 1 {
		t.Fatal("new interaction not listed")
	}
	if err := db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.DeleteTx(ctx, tx, s.ID) }); err != nil {
		t.Fatal(err)
	}
	if interactions() != 0 {
		t.Fatal("a deleted session's interactions are listed")
	}
}

// Short session lists are read once and follow every session write.
func TestSessionListCache(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	var q queryCounter
	db.SetObserver(&q)
	statements := func() int64 {
		q.mu.Lock()
		defer q.mu.Unlock()
		var n int64
		for _, v := range q.n {
			n += v
		}
		return n
	}
	active := func() []string {
		t.Helper()
		list, err := SessionRepo{}.ListFilteredTx(ctx, db.SQL(), SessionFilter{Statuses: []string{session.Active.String()}})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, s := range list {
			ids = append(ids, s.ID)
		}
		return ids
	}
	s := insertSession(t, db, "one")
	before := statements()
	for i := 0; i < 4; i++ {
		if got := active(); len(got) != 0 {
			t.Fatalf("active = %v", got)
		}
	}
	if n := statements() - before; n != 1 {
		t.Fatalf("statements = %d, want 1", n)
	}
	s.Status = session.Active
	s.Version++
	if err := db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.UpdateTx(ctx, tx, s) }); err != nil {
		t.Fatal(err)
	}
	if got := active(); len(got) != 1 || got[0] != s.ID {
		t.Fatalf("after activation: %v", got)
	}
	list, _ := SessionRepo{}.ListFilteredTx(ctx, db.SQL(), SessionFilter{Statuses: []string{session.Active.String()}})
	list[0].Config["model"] = "changed"
	if again, _ := (SessionRepo{}).ListFilteredTx(ctx, db.SQL(), SessionFilter{Statuses: []string{session.Active.String()}}); again[0].Config["model"] != "m1" {
		t.Fatal("the cache was changed through a returned session")
	}
	if err := db.WithTx(ctx, func(tx *Tx) error { return SessionRepo{}.DeleteTx(ctx, tx, s.ID) }); err != nil {
		t.Fatal(err)
	}
	if got := active(); len(got) != 0 {
		t.Fatalf("after delete: %v", got)
	}
}

// The visible history read through the pool is kept and extended with
// what was appended; rewinds, unrewinds, content rewrites and rolled
// back appends give exactly what a full read gives.
func TestVisibleHistoryCache(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	s := insertSession(t, db, "hist")
	h := HistoryRepo{}
	ids := func(items []conversation.Item) string {
		var b []string
		for _, it := range items {
			b = append(b, fmt.Sprintf("%d:%s:%s", it.Seq, it.ID, it.Content))
		}
		return fmt.Sprint(b)
	}
	check := func(step string) {
		t.Helper()
		got, err := h.VisibleTx(ctx, db.SQL(), s.ID)
		if err != nil {
			t.Fatal(err)
		}
		var full []conversation.Item
		if err := db.WithTx(ctx, func(tx *Tx) error {
			var err error
			full, err = h.VisibleTx(ctx, tx, s.ID) // inside a transaction: never cached
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if ids(got) != ids(full) {
			t.Fatalf("%s:\ncached %s\nfull   %s", step, ids(got), ids(full))
		}
	}
	appendN := func(n int, fail bool) {
		t.Helper()
		_ = db.WithTx(ctx, func(tx *Tx) error {
			for i := 0; i < n; i++ {
				it, _ := conversation.NewUserMessage(s.ID, "t", fmt.Sprint("m", i))
				if err := (ItemRepo{}).AppendTx(ctx, tx, it); err != nil {
					return err
				}
			}
			if fail {
				return errors.New("roll back")
			}
			return nil
		})
	}
	check("empty")
	appendN(3, false)
	check("three appended")
	var q queryCounter
	db.SetObserver(&q)
	got, _ := h.VisibleTx(ctx, db.SQL(), s.ID)
	got[0].ID = "changed by the caller"
	check("the caller's slice is its own")
	appendN(2, true)
	check("rolled back append")
	appendN(2, false)
	check("two more appended")
	var n int64
	if err := db.WithTx(ctx, func(tx *Tx) error {
		var err error
		n, err = h.RewindTx(ctx, tx, s.ID, 2, "rw1", time.Now())
		return err
	}); err != nil || n != 3 {
		t.Fatalf("rewind: %d %v", n, err)
	}
	check("rewound")
	appendN(1, false)
	check("appended after a rewind")
	if err := db.WithTx(ctx, func(tx *Tx) error { _, err := h.UnrewindTx(ctx, tx, s.ID, "rw1"); return err }); err != nil {
		t.Fatal(err)
	}
	check("unrewound")
	items, _ := h.VisibleTx(ctx, db.SQL(), s.ID)
	if err := db.WithTx(ctx, func(tx *Tx) error {
		return InteractionRepo{}.SetItemContentTx(ctx, tx, items[0].ID, json.RawMessage(`{"text":"rewritten"}`))
	}); err != nil {
		t.Fatal(err)
	}
	check("content rewritten")
	if err := db.WithTx(ctx, func(tx *Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM conversation_items WHERE session_id=?`, s.ID); err != nil {
			return err
		}
		return SessionRepo{}.DeleteTx(ctx, tx, s.ID)
	}); err != nil {
		t.Fatal(err)
	}
	check("session deleted")
}
