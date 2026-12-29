package dispatcher

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/outbox"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/observability"
)

// fakeOutbox is an in-memory outbox.Store keyed by event ID.
type fakeOutbox struct {
	mu        sync.Mutex
	rows      map[string]*row   // by event ID
	bySession map[string][]*row // in sequence order
	first     map[string]int    // index of the first possibly pending row
	seqs      map[string]int64
	delivered map[string]int // event ID -> times marked
	failed    map[string]string
	dead      map[string]string
	reads     map[string]int // Pending calls per session
	calls     int            // every store call (PendingSessions, Pending, Mark*)
	// readDelay slows Pending reads of one session (a large backlog).
	readDelay map[string]time.Duration
}

type row struct {
	status   outbox.Status
	attempts int
	nextAt   time.Time
	env      events.Envelope
}

func newFake() *fakeOutbox {
	return &fakeOutbox{rows: map[string]*row{}, bySession: map[string][]*row{}, first: map[string]int{}, seqs: map[string]int64{},
		delivered: map[string]int{}, failed: map[string]string{}, dead: map[string]string{}, reads: map[string]int{}, readDelay: map[string]time.Duration{}}
}

// commit appends one event (as EventRepo.AppendTx does) and returns it.
func (f *fakeOutbox) commit(sid, typ string) events.Envelope {
	return f.commitThen(sid, typ, func(events.Envelope) {})
}

// commitThen runs then before anything can read the event from the
// outbox.
func (f *fakeOutbox) commitThen(sid, typ string, then func(events.Envelope)) events.Envelope {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seqs[sid]++
	env := events.Envelope{ID: fmt.Sprintf("%s-e%d", sid, f.seqs[sid]), Type: typ, SessionID: sid, Sequence: f.seqs[sid], OccurredAt: time.Now()}
	f.insertLocked(&row{status: outbox.Pending, nextAt: time.Now().Add(-time.Millisecond), env: env})
	then(env)
	return env
}

func (f *fakeOutbox) insertLocked(r *row) {
	f.rows[r.env.ID] = r
	f.bySession[r.env.SessionID] = append(f.bySession[r.env.SessionID], r)
}

// pendingLocked returns the session's pending rows in sequence order.
func (f *fakeOutbox) pendingLocked(sid string) []*row {
	rs := f.bySession[sid]
	i := f.first[sid]
	for i < len(rs) && rs[i].status != outbox.Pending {
		i++
	}
	f.first[sid] = i
	var out []*row
	for _, r := range rs[i:] {
		if r.status == outbox.Pending {
			out = append(out, r)
		}
	}
	return out
}

// readCount is the number of store calls so far.
func (f *fakeOutbox) readCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeOutbox) PendingSessions(_ context.Context, now time.Time) (map[string]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	out := map[string]int64{}
	for sid, rs := range f.bySession {
		for i := len(rs) - 1; i >= f.first[sid]; i-- {
			if r := rs[i]; r.status == outbox.Pending && !r.nextAt.After(now) {
				out[sid] = r.env.Sequence
				break
			}
		}
	}
	return out, nil
}

func (f *fakeOutbox) Pending(_ context.Context, sid string, after int64, limit int) ([]outbox.Delivery, error) {
	f.mu.Lock()
	delay := f.readDelay[sid]
	f.reads[sid]++
	f.calls++
	f.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []outbox.Delivery
	for _, r := range f.pendingLocked(sid) {
		if r.env.Sequence <= after {
			continue
		}
		if len(out) == limit {
			break
		}
		out = append(out, outbox.Delivery{OutboxID: "obx-" + r.env.ID, Attempts: r.attempts, NotBefore: r.nextAt, Envelope: r.env})
	}
	return out, nil
}

func (f *fakeOutbox) MarkDelivered(_ context.Context, ids []string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	for _, id := range ids {
		f.delivered[id]++
		if r := f.rows[id]; r != nil {
			r.status = outbox.Delivered
		}
	}
	return nil
}

func (f *fakeOutbox) MarkFailed(_ context.Context, id string, attempts int, next time.Time, lastErr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failed[id] = lastErr
	if r := f.rows[id]; r != nil {
		r.attempts, r.nextAt = attempts, next
	}
	return nil
}

func (f *fakeOutbox) MarkDead(_ context.Context, id string, attempts int, lastErr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dead[id] = lastErr
	if r := f.rows[id]; r != nil {
		r.status, r.attempts = outbox.Dead, attempts
	}
	return nil
}

func (f *fakeOutbox) ResetDelivering(_ context.Context) (int64, error) { return 0, nil }

func (f *fakeOutbox) Stats(_ context.Context) (outbox.Stats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for sid := range f.bySession {
		n += int64(len(f.pendingLocked(sid)))
	}
	return outbox.Stats{Pending: n}, nil
}

func (f *fakeOutbox) get(fn func(f *fakeOutbox) bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fn(f)
}

func testConfig() Config {
	return Config{BatchSize: 8, Interval: 10 * time.Millisecond, MaxAttempts: 3,
		BackoffInitial: 10 * time.Millisecond, BackoffMax: 50 * time.Millisecond, MarkInterval: 5 * time.Millisecond}
}

func start(t testing.TB, d *Dispatcher) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	go d.Run(ctx)
	t.Cleanup(func() {
		cancel()
		<-d.Done()
	})
}

// recorder collects published envelopes per session.
type recorder struct {
	mu   sync.Mutex
	seen map[string][]int64
	at   map[string]time.Time
}

func newRecorder() *recorder {
	return &recorder{seen: map[string][]int64{}, at: map[string]time.Time{}}
}

func (r *recorder) publish(sid string, env events.Envelope) error {
	r.mu.Lock()
	r.seen[sid] = append(r.seen[sid], env.Sequence)
	r.at[env.ID] = time.Now()
	r.mu.Unlock()
	return nil
}

func (r *recorder) count(sid string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.seen[sid])
}

func (r *recorder) inOrder(t *testing.T, sid string, n int) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	got := r.seen[sid]
	if len(got) != n {
		t.Fatalf("%s: %d events, want %d", sid, len(got), n)
	}
	for i, s := range got {
		if s != int64(i+1) {
			t.Fatalf("%s: out of order at %d: %v", sid, i, got)
		}
	}
}

func TestDispatcherDeliversAndMarks(t *testing.T) {
	store := newFake()
	bus := subscription.NewBus()
	defer bus.Close()
	sub := bus.Subscribe("s1", subscription.Durable, 16)
	d := New(store, bus, testConfig(), nil, observability.NewRegistry())
	env := store.commit("s1", "turn.started")
	start(t, d)
	// Found by discovery (no hand-off).
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if ev, ok := sub.Next(ctx); !ok || ev.ID != env.ID {
		t.Fatalf("event delivery: %v %v", ev, ok)
	}
	waitCond(t, 2*time.Second, func() bool { return store.get(func(f *fakeOutbox) bool { return f.delivered[env.ID] == 1 }) }, "mark delivered")
	if !d.Running() {
		t.Fatal("running flag")
	}
}

// TestDispatcherHandoffSkipsStore: a commit handed over to its lane is
// published without reading the outbox once the lane knows its cursor.
func TestDispatcherHandoffSkipsStore(t *testing.T) {
	store := newFake()
	rec := newRecorder()
	d := New(store, nil, testConfig(), nil, nil)
	d.SetPublishFn(rec.publish)
	start(t, d)
	d.Handoff("s1", []events.Envelope{store.commit("s1", "x")})
	waitCond(t, 2*time.Second, func() bool { return rec.count("s1") == 1 }, "first")
	store.mu.Lock()
	base := store.reads["s1"]
	store.mu.Unlock()
	for i := 0; i < 20; i++ {
		d.Handoff("s1", []events.Envelope{store.commit("s1", "x")})
		waitCond(t, 2*time.Second, func() bool { return rec.count("s1") == i+2 }, "hand-off")
	}
	store.mu.Lock()
	extra := store.reads["s1"] - base
	store.mu.Unlock()
	// Discovery may race a not-yet-marked entry into one read now and
	// then; the steady state must not read per event.
	if extra > 5 {
		t.Fatalf("hand-offs read the outbox %d times for 20 events", extra)
	}
	rec.inOrder(t, "s1", 21)
	waitCond(t, 2*time.Second, func() bool {
		return store.get(func(f *fakeOutbox) bool { return len(f.pendingLocked("s1")) == 0 })
	}, "all marked")
}

// TestDispatcherOrderWithGaps: hand-offs arriving out of order and
// entries appended without a hand-off are published in sequence order.
func TestDispatcherOrderWithGaps(t *testing.T) {
	store := newFake()
	rec := newRecorder()
	d := New(store, nil, testConfig(), nil, nil)
	d.SetPublishFn(rec.publish)
	start(t, d)
	var envs []events.Envelope
	for i := 0; i < 50; i++ {
		envs = append(envs, store.commit("s1", "x"))
	}
	// Reverse hand-off order, every third one never handed over.
	for i := len(envs) - 1; i >= 0; i-- {
		if i%3 != 0 {
			d.Handoff("s1", envs[i:i+1])
		}
	}
	waitCond(t, 3*time.Second, func() bool { return rec.count("s1") >= 50 }, "all delivered")
	time.Sleep(30 * time.Millisecond)
	rec.inOrder(t, "s1", 50)
}

// TestDispatcherRetriesThenDeadLetters: a failing entry is retried with
// backoff, then dead-lettered; the session's later entries wait behind it
// (per-session order) and other sessions are not delayed.
func TestDispatcherRetriesThenDeadLetters(t *testing.T) {
	store := newFake()
	rec := newRecorder()
	cfg := testConfig()
	cfg.MaxAttempts = 3
	cfg.BackoffInitial, cfg.BackoffMax = 40*time.Millisecond, 80*time.Millisecond
	d := New(store, nil, cfg, nil, nil)
	bad := store.commit("s1", "bad")
	d.SetPublishFn(func(sid string, env events.Envelope) error {
		if env.ID == bad.ID {
			return errors.New("publish exploded")
		}
		return rec.publish(sid, env)
	})
	start(t, d)
	d.Handoff("s1", []events.Envelope{bad})
	d.Handoff("s1", []events.Envelope{store.commit("s1", "after")})
	other := store.commit("s2", "other")
	d.Handoff("s2", []events.Envelope{other})
	waitCond(t, time.Second, func() bool { return rec.count("s2") == 1 }, "other session")
	if rec.count("s1") != 0 {
		t.Fatal("s1's later entry overtook the failing one")
	}
	waitCond(t, 3*time.Second, func() bool {
		return store.get(func(f *fakeOutbox) bool { return f.dead[bad.ID] == "publish exploded" })
	}, "dead letter after retries")
	if store.get(func(f *fakeOutbox) bool { return f.failed[bad.ID] == "" || f.rows[bad.ID].attempts != 3 }) {
		t.Fatal("retry via MarkFailed (attempts 1..2) then dead at 3 expected")
	}
	waitCond(t, time.Second, func() bool { return rec.count("s1") == 1 }, "later entry after dead letter")
}

// TestDispatcherRestartRedelivers: entries published but not yet marked
// when the dispatcher stopped are delivered again by the next one
// (at-least-once), and nothing pending is lost.
func TestDispatcherRestartRedelivers(t *testing.T) {
	store := newFake()
	for i := 0; i < 10; i++ {
		store.commit("s1", "x")
	}
	// A retry scheduled by the previous daemon keeps its attempts and
	// its time: start-up recovery finds it before it is due, and its
	// lane publishes it then (no polling: PERF-DMN-03).
	store.mu.Lock()
	env := events.Envelope{ID: "s2-e1", SessionID: "s2", Sequence: 1}
	store.seqs["s2"] = 1
	store.insertLocked(&row{status: outbox.Pending, attempts: 2, nextAt: time.Now().Add(300 * time.Millisecond), env: env})
	store.mu.Unlock()
	// A "crashed" daemon: nothing was marked. The new dispatcher finds
	// every entry by discovery.
	rec := newRecorder()
	cfg := testConfig()
	cfg.Interval = time.Hour // no fallback poll: recovery alone
	d := New(store, nil, cfg, nil, nil)
	d.SetPublishFn(rec.publish)
	start(t, d)
	waitCond(t, 2*time.Second, func() bool { return rec.count("s1") == 10 }, "recovery")
	rec.inOrder(t, "s1", 10)
	if rec.count("s2") != 0 {
		t.Fatal("the retry was published before its time")
	}
	waitCond(t, 2*time.Second, func() bool { return rec.count("s2") == 1 }, "retry after restart")
}

// TestDispatcherIdleReadsNothing (PERF-DMN-03): once delivered and
// marked, an idle dispatcher neither reads the outbox nor wakes its
// marker; a hand-off arms one fallback discovery, a wake runs one at
// once.
func TestDispatcherIdleReadsNothing(t *testing.T) {
	store := newFake()
	rec := newRecorder()
	cfg := testConfig() // fallback poll every 10 ms, marks after 5 ms
	d := New(store, nil, cfg, nil, nil)
	d.SetPublishFn(rec.publish)
	start(t, d)
	for i := 0; i < 5; i++ {
		d.Handoff("s1", []events.Envelope{store.commit("s1", "x")})
	}
	waitCond(t, 2*time.Second, func() bool {
		return rec.count("s1") == 5 && store.get(func(f *fakeOutbox) bool { return len(f.pendingLocked("s1")) == 0 })
	}, "delivered and marked")
	// The hand-offs armed at most a few fallback discoveries; then quiet.
	waitCond(t, 2*time.Second, func() bool {
		n := d.discoveries.Load()
		time.Sleep(5 * cfg.Interval)
		return d.discoveries.Load() == n
	}, "discovery settles")
	disc, wakes, reads := d.discoveries.Load(), d.marks.wakes.Load(), store.readCount()
	time.Sleep(20 * cfg.Interval) // 200 ms of idle: 20 fallback ticks, 40 marker intervals
	if got := d.discoveries.Load(); got != disc {
		t.Fatalf("idle dispatcher ran %d discoveries", got-disc)
	}
	if got := d.marks.wakes.Load(); got != wakes {
		t.Fatalf("idle marker woke %d times", got-wakes)
	}
	if got := store.readCount(); got != reads {
		t.Fatalf("idle dispatcher read the outbox %d times", got-reads)
	}
	// A wake (a commit outside Handoff) discovers at once.
	env := store.commit("s1", "outside")
	d.Wake()
	waitCond(t, time.Second, func() bool { return rec.count("s1") == 6 }, "woken discovery")
	if env.Sequence != 6 {
		t.Fatalf("sequence %d", env.Sequence)
	}
	// An append whose hand-off went missing is found by the fallback
	// poll after any later activity.
	store.commit("s2", "lost")
	d.Handoff("s3", []events.Envelope{store.commit("s3", "x")})
	waitCond(t, time.Second, func() bool { return rec.count("s2") == 1 && rec.count("s3") == 1 }, "fallback poll")
}

// TestDispatcherFairness: two flooding sessions progress together, one
// batch each in turn, and a third session's single event is not queued
// behind either backlog.
func TestDispatcherFairness(t *testing.T) {
	store := newFake()
	rec := newRecorder()
	cfg := testConfig()
	cfg.Workers = 1 // worst case: all lanes share one worker
	d := New(store, nil, cfg, nil, nil)
	d.SetPublishFn(rec.publish)
	for i := 0; i < 400; i++ {
		store.commit("a", "x")
		store.commit("b", "x")
	}
	start(t, d)
	waitCond(t, 2*time.Second, func() bool { return rec.count("a") > 0 && rec.count("b") > 0 }, "both started")
	q := store.commit("q", "x")
	sent := time.Now()
	d.Handoff("q", []events.Envelope{q})
	waitCond(t, 2*time.Second, func() bool { return rec.count("q") == 1 }, "quiet session")
	rec.mu.Lock()
	lat := rec.at[q.ID].Sub(sent)
	rec.mu.Unlock()
	if lat > 100*time.Millisecond {
		t.Fatalf("quiet session waited %v behind the floods", lat)
	}
	waitCond(t, 5*time.Second, func() bool { return rec.count("a") == 400 && rec.count("b") == 400 }, "floods")
	rec.inOrder(t, "a", 400)
	rec.inOrder(t, "b", 400)
}

func TestDispatcherBackoffBounds(t *testing.T) {
	d := New(nil, nil, Config{BackoffInitial: 100 * time.Millisecond, BackoffMax: 400 * time.Millisecond}, nil, nil)
	for i := 1; i <= 10; i++ {
		b := d.backoff(i)
		if b < 50*time.Millisecond || b > 450*time.Millisecond {
			t.Fatalf("backoff(%d) out of bounds: %v", i, b)
		}
	}
	if d.Done() == nil || d.Running() {
		t.Fatal("done channel pre-run")
	}
}

// isolation measures the commit-to-publish latency of a quiet session's
// events while another session floods: flood events committed by writers
// goroutines, the flooding session's outbox reads slowed by readDelay (a
// large backlog in SQLite). It returns the quiet session's p50 and p99.
func isolation(t testing.TB, floodN, probes int, readDelay time.Duration) (p50, p99 time.Duration) {
	store := newFake()
	store.readDelay["flood"] = readDelay
	var pubAt sync.Map
	d := New(store, nil, DefaultConfig(), nil, nil)
	d.SetPublishFn(func(sid string, env events.Envelope) error {
		if sid == "quiet" {
			pubAt.Store(env.ID, time.Now())
		}
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	go d.Run(ctx)
	defer func() { cancel(); <-d.Done() }()
	var stop atomic.Bool
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < floodN/4 && !stop.Load(); i++ {
				env := store.commit("flood", "x")
				if i%2 == 0 { // half the flood bypasses the hand-off
					d.Handoff("flood", []events.Envelope{env})
				}
			}
		}()
	}
	time.Sleep(5 * time.Millisecond)
	sent := map[string]time.Time{}
	for i := 0; i < probes; i++ {
		env := store.commit("quiet", "probe")
		sent[env.ID] = time.Now()
		d.Handoff("quiet", []events.Envelope{env})
		time.Sleep(time.Millisecond)
	}
	deadline := time.Now().Add(5 * time.Second)
	var lat []time.Duration
	for id, at := range sent {
		for {
			if v, ok := pubAt.Load(id); ok {
				lat = append(lat, v.(time.Time).Sub(at))
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("probe %s never published", id)
			}
			time.Sleep(time.Millisecond)
		}
	}
	stop.Store(true)
	wg.Wait()
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	return lat[len(lat)/2], lat[(len(lat)-1)*99/100]
}

func TestDispatcherIsolation(t *testing.T) {
	p50, p99 := isolation(t, 20000, 100, 5*time.Millisecond)
	t.Logf("quiet session commit->publish under flood: p50=%v p99=%v", p50, p99)
	// Behind a shared queue the probes would wait for the flood's backlog
	// (20000 entries read 64 at a time, 5 ms per read: seconds). The
	// bounds leave room for a loaded CI machine.
	if p50 > 20*time.Millisecond || p99 > 250*time.Millisecond {
		t.Fatalf("quiet session p50 %v p99 %v under another session's flood", p50, p99)
	}
}

func BenchmarkDispatcherIsolation(b *testing.B) {
	for i := 0; i < b.N; i++ {
		p50, p99 := isolation(b, 20000, 100, 5*time.Millisecond)
		b.ReportMetric(float64(p50.Microseconds()), "quiet-p50-µs")
		b.ReportMetric(float64(p99.Microseconds()), "quiet-p99-µs")
	}
}

func waitCond(t testing.TB, timeout time.Duration, fn func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", what)
}
