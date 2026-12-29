package dispatcher

import (
	"context"
	"log/slog"
	"math/rand"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/outbox"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/observability"
)

// Config controls dispatch behaviour.
type Config struct {
	// BatchSize caps the entries one lane delivers per turn before the
	// next ready session gets a worker (round-robin fairness).
	BatchSize int
	// Interval is the fallback discovery period (PERF-DMN-03). Commits
	// hand their envelopes over (Handoff) or wake the dispatcher (Wake,
	// WakeSession), so delivery never waits for it; it is the safety net
	// for an append whose hand-off went missing, and it only polls when
	// something touched the outbox since the last discovery: an idle
	// daemon does not read the database. Start-up recovery reads every
	// pending entry, due or not (retries scheduled by the previous run
	// are then timed by their lanes).
	Interval    time.Duration
	MaxAttempts int
	// BackoffInitial and BackoffMax bound the retry delay of a failed
	// entry; the session's later entries wait behind it (per-session
	// order), other sessions are unaffected.
	BackoffInitial time.Duration
	BackoffMax     time.Duration
	// Workers is the number of delivery goroutines shared by all lanes.
	// One lane runs on at most one worker at a time, so a flooding
	// session occupies at most one of them.
	Workers int
	// MarkInterval is how long delivered entries wait to be marked in the
	// outbox (asynchronously, in one transaction per round). The marker
	// sleeps while it has nothing to mark.
	MarkInterval time.Duration
	// LaneBuffer caps the envelopes a lane keeps in memory from commit
	// hand-offs; beyond it the lane reads the rest from the outbox.
	LaneBuffer int
	// LaneIdle is how long an idle lane keeps its cursor before it is
	// dropped (a new lane re-reads the session's first pending entry).
	LaneIdle time.Duration
}

// DefaultConfig returns the documented daemon defaults.
func DefaultConfig() Config {
	return Config{
		BatchSize:      64,
		Interval:       2 * time.Second,
		MaxAttempts:    8,
		BackoffInitial: 200 * time.Millisecond,
		BackoffMax:     30 * time.Second,
		Workers:        4,
		MarkInterval:   10 * time.Millisecond,
		LaneBuffer:     256,
		LaneIdle:       time.Minute,
	}
}

// publishFunc abstracts live publication (overridden in failure tests).
type publishFunc func(sessionID string, env events.Envelope) error

// Dispatcher drives outbox delivery through one lane per session.
type Dispatcher struct {
	store   outbox.Store
	bus     *subscription.Bus
	cfg     Config
	logger  *slog.Logger
	metric  *observability.Registry
	publish publishFunc
	// attach adds the inline record to an envelope before it is
	// published (SetAttachFn); nil: none.
	attach atomic.Pointer[AttachFunc]

	mu    sync.Mutex // guards lanes; taken before any lane.mu
	lanes map[string]*lane

	qmu   sync.Mutex // guards ready; taken after lane.mu
	ready []*lane
	kick  chan struct{}

	marks *marker

	wake chan struct{}
	// dirty: the outbox was touched (hand-off, wake) since the last
	// discovery, so the fallback poll looks again.
	dirty    atomic.Bool
	stopOnce sync.Once
	stopped  chan struct{}
	running  atomic.Bool
	// discoveries counts outbox discovery reads (tests).
	discoveries atomic.Int64
}

// lane is the delivery state of one session. Its fields are guarded by
// mu; a lane is stepped by at most one worker at a time (queued).
type lane struct {
	sid string
	mu  sync.Mutex

	// mem holds envelopes handed over at commit, plus entries read from
	// the outbox that are waiting (retry), sorted by sequence, all above
	// cursor.
	mem []outbox.Delivery
	// cursor is the highest sequence published (or dead-lettered); valid
	// once inited.
	cursor int64
	inited bool
	// needScan asks the next step to read the outbox (entries may be
	// pending that are not in mem).
	needScan bool
	// queued: in the ready queue or being stepped.
	queued       bool
	blockedUntil time.Time
	timer        *time.Timer
	unmarked     int
	lastActive   time.Time
}

// New builds a dispatcher over the given outbox store and bus.
func New(store outbox.Store, bus *subscription.Bus, cfg Config, logger *slog.Logger, m *observability.Registry) *Dispatcher {
	def := DefaultConfig()
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = def.BatchSize
	}
	if cfg.Interval <= 0 {
		cfg.Interval = def.Interval
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = def.MaxAttempts
	}
	if cfg.BackoffInitial <= 0 {
		cfg.BackoffInitial = def.BackoffInitial
	}
	if cfg.BackoffMax <= 0 {
		cfg.BackoffMax = def.BackoffMax
	}
	if cfg.Workers <= 0 {
		cfg.Workers = def.Workers
	}
	if cfg.MarkInterval <= 0 {
		cfg.MarkInterval = def.MarkInterval
	}
	if cfg.LaneBuffer <= 0 {
		cfg.LaneBuffer = def.LaneBuffer
	}
	if cfg.LaneIdle <= 0 {
		cfg.LaneIdle = def.LaneIdle
	}
	if logger == nil {
		logger = slog.Default()
	}
	d := &Dispatcher{
		store:  store,
		bus:    bus,
		cfg:    cfg,
		logger: logger,
		metric: m,
		publish: func(sessionID string, env events.Envelope) error {
			bus.Publish(sessionID, subscription.All, env)
			return nil
		},
		lanes:   map[string]*lane{},
		kick:    make(chan struct{}, cfg.Workers),
		wake:    make(chan struct{}, 1),
		stopped: make(chan struct{}),
	}
	d.marks = &marker{d: d, signal: make(chan struct{}, 1)}
	return d
}

// SetPublishFn overrides live publication (test injection).
func (d *Dispatcher) SetPublishFn(fn publishFunc) { d.publish = fn }

// AttachFunc returns env with the record it announces attached
// (events.Envelope InlineItem, InlineTurn, InlineApproval), or env
// unchanged. It runs on the session's delivery lane once per event,
// before every subscriber receives it.
type AttachFunc func(env events.Envelope) events.Envelope

// SetAttachFn installs the function that attaches inline records to
// the envelopes before they are published (PERF-WIRE-11, feature
// event_records_inline; the server installs it). Safe while running.
func (d *Dispatcher) SetAttachFn(fn AttachFunc) {
	if fn == nil {
		d.attach.Store(nil)
		return
	}
	d.attach.Store(&fn)
}

// Run drives delivery until ctx is cancelled: Workers delivery
// goroutines, the delivered-marker and the discovery loop. It is
// normally started once per daemon in its own goroutine.
func (d *Dispatcher) Run(ctx context.Context) {
	if !d.running.CompareAndSwap(false, true) {
		return
	}
	defer d.stopOnce.Do(func() { close(d.stopped) })
	var wg sync.WaitGroup
	for i := 0; i < d.cfg.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d.worker(ctx)
		}()
	}
	markDone := make(chan struct{})
	go func() {
		defer close(markDone)
		d.marks.run(ctx)
	}()
	ticker := time.NewTicker(d.cfg.Interval)
	defer ticker.Stop()
	// Start-up recovery: every session with pending entries, due or not,
	// until one discovery succeeds.
	recovering, due := true, true
	for {
		if due {
			d.dirty.Store(false)
			at := time.Now().UTC()
			if recovering {
				at = recoverAll
			}
			if d.discover(ctx, at) {
				recovering = false
			} else {
				d.dirty.Store(true) // try again at the next tick
			}
		}
		d.evictIdle()
		select {
		case <-ctx.Done():
			wg.Wait()
			<-markDone
			d.stopTimers()
			return
		case <-ticker.C:
			due = recovering || d.dirty.Load()
		case <-d.wake:
			due = true
		}
	}
}

// recoverAll is the due time of start-up discovery: later than any
// retry time, so it finds every pending entry.
var recoverAll = time.Unix(1<<40, 0).UTC()

// Wake asks for an immediate discovery pass over the whole outbox (after
// a commit whose sessions the caller does not name).
func (d *Dispatcher) Wake() {
	d.dirty.Store(true)
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// WakeSession schedules the session's lane to read its pending outbox
// entries (after a commit that appended events for it outside
// [Dispatcher.Handoff]). Other sessions are not touched.
func (d *Dispatcher) WakeSession(sessionID string) {
	if sessionID == "" {
		d.Wake()
		return
	}
	d.dirty.Store(true)
	l := d.lockLane(sessionID)
	l.needScan = true
	d.scheduleLocked(l)
	l.mu.Unlock()
}

// Handoff passes the envelopes of a committed transaction to their
// session's lane, which publishes them without reading the outbox. The
// outbox rows stay pending until delivery is marked, so a crash before
// that re-delivers them (at-least-once). Call it after the commit.
func (d *Dispatcher) Handoff(sessionID string, envs []events.Envelope) {
	if len(envs) == 0 {
		return
	}
	d.dirty.Store(true)
	if sessionID == "" {
		sessionID = envs[0].SessionID
	}
	l := d.lockLane(sessionID)
	for _, env := range envs {
		if l.inited && env.Sequence <= l.cursor {
			continue
		}
		if len(l.mem) >= d.cfg.LaneBuffer {
			// Too far behind: the outbox has the rest.
			l.needScan = true
			break
		}
		l.insertLocked(outbox.Delivery{Envelope: env})
	}
	d.scheduleLocked(l)
	l.mu.Unlock()
}

// Done reports dispatcher termination.
func (d *Dispatcher) Done() <-chan struct{} { return d.stopped }

// Running reports whether the dispatch loop has been started.
func (d *Dispatcher) Running() bool { return d.running.Load() }

// lockLane returns the session's lane (created if needed) with its mutex
// held; holding d.mu while locking it keeps eviction from racing.
func (d *Dispatcher) lockLane(sid string) *lane {
	d.mu.Lock()
	l := d.lanes[sid]
	if l == nil {
		l = &lane{sid: sid}
		d.lanes[sid] = l
	}
	l.mu.Lock()
	l.lastActive = time.Now()
	d.mu.Unlock()
	return l
}

// insertLocked adds a delivery to mem in sequence order (no duplicates).
func (l *lane) insertLocked(dl outbox.Delivery) {
	seq := dl.Envelope.Sequence
	n := len(l.mem)
	if n == 0 || l.mem[n-1].Envelope.Sequence < seq {
		l.mem = append(l.mem, dl)
		return
	}
	i := sort.Search(n, func(i int) bool { return l.mem[i].Envelope.Sequence >= seq })
	if i < n && l.mem[i].Envelope.Sequence == seq {
		// Handed over once is handed over, whichever copy stays.
		read := l.mem[i].Envelope.FromOutbox && dl.Envelope.FromOutbox
		defer func() { l.mem[i].Envelope.FromOutbox = read }()
		// Keep the entry that knows more (a retry's attempts).
		if dl.Attempts > l.mem[i].Attempts || dl.NotBefore.After(l.mem[i].NotBefore) {
			if dl.Envelope.Record == nil {
				dl.Envelope.Record = l.mem[i].Envelope.Record
			}
			l.mem[i] = dl
		} else if l.mem[i].Envelope.Record == nil {
			// The outbox read came first: the hand-off brings the record.
			l.mem[i].Envelope.Record = dl.Envelope.Record
		}
		return
	}
	l.mem = append(l.mem, outbox.Delivery{})
	copy(l.mem[i+1:], l.mem[i:])
	l.mem[i] = dl
}

// hasWorkLocked reports whether a step would do anything now.
func (l *lane) hasWorkLocked(now time.Time) bool {
	if now.Before(l.blockedUntil) {
		return false
	}
	return l.needScan || len(l.mem) > 0
}

// scheduleLocked puts the lane on the ready queue unless it is already
// there or running (the running step re-checks for work when it ends).
func (d *Dispatcher) scheduleLocked(l *lane) {
	if l.queued || !l.hasWorkLocked(time.Now()) {
		return
	}
	l.queued = true
	d.push(l)
}

func (d *Dispatcher) push(l *lane) {
	d.qmu.Lock()
	d.ready = append(d.ready, l)
	d.qmu.Unlock()
	select {
	case d.kick <- struct{}{}:
	default:
	}
}

func (d *Dispatcher) pop() *lane {
	d.qmu.Lock()
	defer d.qmu.Unlock()
	if len(d.ready) == 0 {
		return nil
	}
	l := d.ready[0]
	d.ready[0] = nil
	d.ready = d.ready[1:]
	return l
}

func (d *Dispatcher) worker(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		l := d.pop()
		if l == nil {
			select {
			case <-ctx.Done():
				return
			case <-d.kick:
			}
			continue
		}
		d.step(ctx, l)
	}
}

// step delivers up to BatchSize entries of one lane in sequence order,
// then requeues the lane at the tail if it has more (round-robin).
func (d *Dispatcher) step(ctx context.Context, l *lane) {
	now := time.Now()
	l.mu.Lock()
	if now.Before(l.blockedUntil) {
		l.queued = false
		l.mu.Unlock()
		return
	}
	scan := !l.inited || l.needScan ||
		(len(l.mem) > 0 && l.mem[0].Envelope.Sequence != l.cursor+1)
	after := int64(-1)
	if l.inited {
		after = l.cursor
	}
	var memTop int64
	if n := len(l.mem); n > 0 {
		memTop = l.mem[n-1].Envelope.Sequence
	}
	l.mu.Unlock()

	// verified: entries up to this sequence need no contiguity check (the
	// outbox read proved nothing pending is missing below them).
	verified := int64(-1)
	if scan {
		rows, err := d.store.Pending(ctx, l.sid, after, d.cfg.BatchSize)
		if err != nil {
			if ctx.Err() == nil {
				d.logger.Warn("outbox read failed", "session", l.sid, "err", err)
				d.count("sxh_outbox_claim_failures_total", 1)
			}
			l.mu.Lock()
			d.blockLocked(l, now.Add(d.cfg.Interval))
			l.queued = false
			l.mu.Unlock()
			return
		}
		l.mu.Lock()
		if !l.inited {
			// The cursor starts below the first pending entry. With nothing
			// pending and nothing handed over the lane stays uninitialised,
			// so its next read starts at the first pending entry again
			// instead of walking the session from sequence 0.
			switch {
			case len(rows) > 0 && (len(l.mem) == 0 || rows[0].Envelope.Sequence <= l.mem[0].Envelope.Sequence):
				l.inited, l.cursor = true, rows[0].Envelope.Sequence-1
			case len(l.mem) > 0:
				l.inited, l.cursor = true, l.mem[0].Envelope.Sequence-1
			}
		}
		full := len(rows) == d.cfg.BatchSize
		l.needScan = full
		for _, r := range rows {
			if r.Envelope.Sequence > l.cursor {
				r.Envelope.FromOutbox = true
				l.insertLocked(r)
			}
		}
		if full {
			verified = rows[len(rows)-1].Envelope.Sequence
		} else {
			// Everything committed before the read is in rows or mem.
			verified = memTop
			if n := len(rows); n > 0 && rows[n-1].Envelope.Sequence > verified {
				verified = rows[n-1].Envelope.Sequence
			}
		}
		l.mu.Unlock()
	}

	// Take the deliverable prefix out of mem.
	now = time.Now()
	l.mu.Lock()
	cursor := l.cursor
	var batch []outbox.Delivery
	for _, dl := range l.mem {
		if len(batch) == d.cfg.BatchSize {
			break
		}
		seq := dl.Envelope.Sequence
		if seq != cursor+1 && seq > verified {
			// A gap: an earlier commit's hand-off is still on its way, or
			// its entry was appended outside Handoff. Read the outbox.
			l.needScan = true
			break
		}
		batch = append(batch, dl)
		cursor = seq
	}
	l.mem = l.mem[len(batch):]
	l.mu.Unlock()

	var delivered []string
	var blockUntil time.Time
	var rest []outbox.Delivery
	cursor = -1
	for i, dl := range batch {
		if ctx.Err() != nil {
			rest = batch[i:]
			break
		}
		if dl.NotBefore.After(now) {
			blockUntil = dl.NotBefore
			rest = batch[i:]
			break
		}
		env := dl.Envelope
		if fn := d.attach.Load(); fn != nil {
			env = (*fn)(env)
		}
		if err := d.publish(l.sid, env); err != nil {
			if !d.handleFailure(ctx, &dl, err) {
				blockUntil = dl.NotBefore
				rest = append([]outbox.Delivery{dl}, batch[i+1:]...)
				break
			}
		} else {
			delivered = append(delivered, env.ID)
			d.count("sxh_outbox_delivered_total", 1)
		}
		cursor = env.Sequence
	}

	l.mu.Lock()
	if cursor > l.cursor {
		l.cursor = cursor
	}
	for _, dl := range rest {
		l.insertLocked(dl)
	}
	// Drop hand-offs that arrived for entries the outbox read delivered.
	i := 0
	for i < len(l.mem) && l.mem[i].Envelope.Sequence <= l.cursor {
		i++
	}
	l.mem = l.mem[i:]
	if len(l.mem) == 0 {
		l.mem = nil
	}
	l.unmarked += len(delivered)
	l.lastActive = time.Now()
	if !blockUntil.IsZero() {
		d.blockLocked(l, blockUntil)
	}
	if ctx.Err() == nil && l.hasWorkLocked(time.Now()) {
		d.push(l) // tail of the queue: other sessions go first
	} else {
		l.queued = false
	}
	l.mu.Unlock()
	if len(delivered) > 0 {
		d.marks.add(l, delivered)
	}
}

// blockLocked holds the lane until t and arms a timer that reschedules it.
func (d *Dispatcher) blockLocked(l *lane, t time.Time) {
	l.blockedUntil = t
	if l.timer != nil {
		l.timer.Stop()
	}
	l.timer = time.AfterFunc(time.Until(t), func() {
		l.mu.Lock()
		l.blockedUntil = time.Time{}
		d.scheduleLocked(l)
		l.mu.Unlock()
	})
}

// handleFailure records a failed attempt. It returns true when the entry
// was dead-lettered (the lane moves on) and false when it is retried
// (dl.Attempts and dl.NotBefore updated; the lane waits for it).
func (d *Dispatcher) handleFailure(ctx context.Context, dl *outbox.Delivery, cause error) bool {
	dl.Attempts++
	id := dl.Envelope.ID
	if dl.Attempts >= d.cfg.MaxAttempts {
		if err := d.store.MarkDead(ctx, id, dl.Attempts, cause.Error()); err != nil {
			d.logger.Error("outbox mark dead failed", "event", id, "err", err)
		}
		d.count("sxh_outbox_dead_total", 1)
		d.logger.Error("outbox entry dead-lettered", "event", id, "attempts", dl.Attempts, "err", cause)
		return true
	}
	dl.NotBefore = time.Now().Add(d.backoff(dl.Attempts))
	if err := d.store.MarkFailed(ctx, id, dl.Attempts, dl.NotBefore.UTC(), cause.Error()); err != nil {
		d.logger.Error("outbox mark failed failed", "event", id, "err", err)
	}
	d.count("sxh_outbox_retries_total", 1)
	return false
}

// discover reads which sessions have pending entries due at or before
// at beyond what their lanes know and schedules those lanes (recovery,
// retries after a restart, appends made outside Handoff). It reports
// whether the outbox could be read.
func (d *Dispatcher) discover(ctx context.Context, at time.Time) bool {
	if ctx.Err() != nil {
		return false
	}
	d.discoveries.Add(1)
	pending, err := d.store.PendingSessions(ctx, at)
	if err != nil {
		if ctx.Err() == nil {
			d.logger.Warn("outbox discovery failed", "err", err)
			d.count("sxh_outbox_claim_failures_total", 1)
		}
		return false
	}
	for sid, top := range pending {
		d.mu.Lock()
		l := d.lanes[sid]
		if l != nil {
			l.mu.Lock()
			known := l.inited && top <= l.cursor
			if n := len(l.mem); n > 0 && top <= l.mem[n-1].Envelope.Sequence {
				known = true
			}
			d.mu.Unlock()
			if known {
				l.mu.Unlock()
				continue
			}
		} else {
			d.mu.Unlock()
			l = d.lockLane(sid)
		}
		l.needScan = true
		d.scheduleLocked(l)
		l.mu.Unlock()
	}
	return true
}

// evictIdle drops lanes with nothing in flight that were idle for
// LaneIdle.
func (d *Dispatcher) evictIdle() {
	cutoff := time.Now().Add(-d.cfg.LaneIdle)
	d.mu.Lock()
	defer d.mu.Unlock()
	for sid, l := range d.lanes {
		l.mu.Lock()
		if !l.queued && len(l.mem) == 0 && !l.needScan && l.unmarked == 0 &&
			l.blockedUntil.IsZero() && l.lastActive.Before(cutoff) {
			delete(d.lanes, sid)
		}
		l.mu.Unlock()
	}
}

func (d *Dispatcher) stopTimers() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, l := range d.lanes {
		l.mu.Lock()
		if l.timer != nil {
			l.timer.Stop()
		}
		l.mu.Unlock()
	}
}

// backoff returns the retry delay after attempt n (1-based): exponential
// growth with jitter, capped at BackoffMax.
func (d *Dispatcher) backoff(attempt int) time.Duration {
	delay := d.cfg.BackoffInitial
	for i := 1; i < attempt && delay < d.cfg.BackoffMax; i++ {
		delay *= 2
	}
	if delay > d.cfg.BackoffMax {
		delay = d.cfg.BackoffMax
	}
	half := delay / 2
	jitter := time.Duration(rand.Int63n(int64(half) + 1))
	return half + jitter
}

func (d *Dispatcher) count(name string, v float64) {
	if d.metric != nil {
		d.metric.AddCounter(name, v)
	}
}

// marker records delivered entries in the outbox off the delivery path:
// lanes hand it event IDs, it writes them every MarkInterval in one
// transaction. A crash before a round re-delivers those entries at the
// next start (at-least-once).
type marker struct {
	d      *Dispatcher
	mu     sync.Mutex
	ids    []string
	lanes  []*lane // parallel to ids
	signal chan struct{}
	// wakes counts the marker's wake-ups (tests).
	wakes atomic.Int64
	// rounds counts the marker's write transactions (MarkRounds).
	rounds atomic.Int64
}

// MarkRounds is the number of write transactions the delivered-marker
// has run (one per round). Their number follows the wall time of the
// activity (at most one round per MarkInterval, plus one per 4 x
// BatchSize entries), not the number of events, so the database guard
// (PERF-GUARD-02) counts them apart from the per-call transactions.
func (d *Dispatcher) MarkRounds() int64 { return d.marks.rounds.Load() }

func (m *marker) add(l *lane, ids []string) {
	m.mu.Lock()
	first := len(m.ids) == 0
	m.ids = append(m.ids, ids...)
	for range ids {
		m.lanes = append(m.lanes, l)
	}
	big := len(m.ids) >= 4*m.d.cfg.BatchSize
	m.mu.Unlock()
	if first || big {
		select {
		case m.signal <- struct{}{}:
		default:
		}
	}
}

// queued reports how many entries wait to be marked.
func (m *marker) queued() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.ids)
}

// run marks delivered entries MarkInterval after the first of a round
// arrived (at once when a round grows big), and sleeps while there is
// nothing to mark (PERF-DMN-03: no ticker on an idle daemon).
func (m *marker) run(ctx context.Context) {
	t := time.NewTimer(time.Hour)
	t.Stop()
	defer t.Stop()
	armed := false
	for {
		select {
		case <-ctx.Done():
			// Final round on the way out (the daemon closes storage
			// after the dispatcher).
			fctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			m.flush(fctx)
			cancel()
			return
		case <-m.signal:
			m.wakes.Add(1)
			if m.queued() < 4*m.d.cfg.BatchSize {
				if !armed {
					t.Reset(m.d.cfg.MarkInterval)
					armed = true
				}
				continue
			}
		case <-t.C:
			m.wakes.Add(1)
			armed = false
		}
		m.flush(ctx)
		// Left over (a failed round, or entries added during it): the
		// next round follows after MarkInterval.
		if !armed && m.queued() > 0 {
			t.Reset(m.d.cfg.MarkInterval)
			armed = true
		}
	}
}

func (m *marker) flush(ctx context.Context) {
	m.mu.Lock()
	ids, lanes := m.ids, m.lanes
	m.ids, m.lanes = nil, nil
	m.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	m.rounds.Add(1)
	if err := m.d.store.MarkDelivered(ctx, ids, time.Now().UTC()); err != nil {
		if ctx.Err() == nil {
			m.d.logger.Error("outbox mark delivered failed", "count", len(ids), "err", err)
		}
		// Keep them for the next round (a re-delivery after a crash is
		// harmless; losing the mark is not).
		m.mu.Lock()
		m.ids = append(ids, m.ids...)
		m.lanes = append(lanes, m.lanes...)
		m.mu.Unlock()
		return
	}
	for _, l := range lanes {
		l.mu.Lock()
		l.unmarked--
		l.mu.Unlock()
	}
}
