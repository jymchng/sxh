package client

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/events"
)

// Notification methods pushed by the daemon.
const (
	notifyEvent  = "event"
	notifyGap    = "events.gap"
	notifyClosed = "events.closed"
)

// Stream tuning.
const (
	// DefaultMaxPendingEvents is the default per-stream bound on durable
	// events received but not yet handed to the consumer.
	DefaultMaxPendingEvents = 100_000

	// ephemeralBacklog: ephemeral events are dropped (and counted) while
	// the stream's undelivered queue holds at least this many items.
	ephemeralBacklog = 1024
	// orphanCapPerSub / orphanMaxSubs bound frames buffered for
	// subscriptions that are not registered yet.
	orphanCapPerSub = 65536
	orphanMaxSubs   = 64
	// retiredMax bounds the retired-subscription set.
	retiredMax = 4096

	replayPageSize      = 512
	resubscribeAttempts = 3
	streamOpTimeout     = 30 * time.Second
)

var (
	// ErrStreamOverflow: the consumer fell more than
	// Options.MaxPendingEvents durable events behind.
	ErrStreamOverflow = errors.New("client: event stream overflow")
	// ErrSubscriptionClosed: the daemon ended the subscription
	// (events.closed notification).
	ErrSubscriptionClosed = errors.New("client: subscription closed by server")
	// ErrStreamGap: a sequence gap could be neither backfilled nor
	// repaired by resubscribing.
	ErrStreamGap = errors.New("client: unrecoverable event gap")
)

// StreamClosedError is the error an EventStream ends with when it stops
// for any reason other than Unsubscribe/Client.Close. Every durable event
// up to Cursor was handed to the stream's channel; after draining the
// channel, resume with Replay/Subscribe from Cursor to lose nothing. Err
// is the cause (ErrStreamOverflow, ErrSubscriptionClosed, ErrStreamGap or
// a connection-lost error) and is matched by errors.Is.
type StreamClosedError struct {
	SessionID      string
	SubscriptionID uint64
	Reason         string
	Cursor         int64
	Err            error
}

func (e *StreamClosedError) Error() string {
	return fmt.Sprintf("client: event stream for session %s closed: %s (resume after sequence %d)", e.SessionID, e.Reason, e.Cursor)
}

// Unwrap returns the cause.
func (e *StreamClosedError) Unwrap() error { return e.Err }

// gapNotice is the events.gap notification payload.
type gapNotice struct {
	SubscriptionID uint64 `json:"subscription_id"`
	SessionID      string `json:"session_id"`
	Expected       int64  `json:"expected"`
	Got            int64  `json:"got"`
	Cursor         int64  `json:"cursor"`
}

// closedNotice is the events.closed notification payload.
type closedNotice struct {
	SubscriptionID uint64 `json:"subscription_id"`
	SessionID      string `json:"session_id"`
	Reason         string `json:"reason"`
	Cursor         int64  `json:"cursor"`
}

type itemKind uint8

const (
	itemEvent   itemKind = iota // an event frame
	itemGap                     // events.gap: server ended the subscription
	itemClosed                  // events.closed: server ended the subscription
	itemEnd                     // client-side terminal marker (connection lost)
	itemCatchUp                 // orphan buffer overflowed: backfill to latest
)

// streamItem is one entry of a stream's undelivered queue.
type streamItem struct {
	kind    itemKind
	sub     uint64 // subscription id the frame arrived on (0: poll/internal)
	durable bool
	env     events.Envelope
	reason  string
	err     error
	// run holds the deltas merged into env while it waited.
	run *events.DeltaRun
}

// EventStream is an event subscription with cursor tracking. Durable
// events reach C in sequence order without loss or duplicates: frames are
// queued per stream (the connection reader never blocks on a consumer),
// duplicates are dropped by sequence, gaps are backfilled through
// events.replay, and a stream whose server subscription failed resumes
// transparently from its cursor. Ephemeral events may be dropped under
// pressure (see Dropped). When the stream ends, C is closed after the
// already-delivered events; Err then reports why (nil after Unsubscribe
// or Client.Close).
type EventStream struct {
	C chan events.Envelope

	client  *Client
	session string
	buffer  int
	poll    bool

	mu            sync.Mutex
	id            uint64
	queue         []streamItem
	durableQueued int
	maxPending    int
	wake          chan struct{}

	cursor       atomic.Int64 // highest durable sequence handed to C
	consumed     atomic.Int64 // highest durable sequence returned by Next
	received     atomic.Int64 // highest durable sequence queued (polling)
	dropped      atomic.Int64
	merged       atomic.Int64
	resubscribes atomic.Int64

	stopOnce sync.Once
	done     chan struct{} // closed when the stream is stopping
	finished chan struct{} // closed after the feeder exited and C closed
	errMu    sync.Mutex
	err      error
}

// newStream builds a stream starting after cursor. The caller registers
// it and starts its feeder with go s.run().
func newStream(c *Client, sessionID string, cursor int64, buffer int, poll bool) *EventStream {
	maxPending := DefaultMaxPendingEvents
	if c != nil {
		maxPending = c.maxPend
	}
	s := &EventStream{
		C:          make(chan events.Envelope, max(buffer, 16)),
		client:     c,
		session:    sessionID,
		buffer:     buffer,
		poll:       poll,
		maxPending: maxPending,
		wake:       make(chan struct{}, 1),
		done:       make(chan struct{}),
		finished:   make(chan struct{}),
	}
	s.cursor.Store(cursor)
	s.received.Store(cursor)
	return s
}

// Subscribe opens a live event stream after cursor (events with a higher
// sequence are delivered). Over HTTP it falls back to polling
// events.replay. buffer sizes the consumer channel C.
func (c *Client) Subscribe(ctx context.Context, sessionID string, cursor int64, buffer int) (*EventStream, error) {
	if c.pollMode {
		return c.pollSubscribe(ctx, sessionID, cursor, buffer)
	}
	var out struct {
		SubscriptionID uint64 `json:"subscription_id"`
		Cursor         int64  `json:"cursor"`
	}
	params := map[string]any{"session_id": sessionID, "cursor": cursor, "buffer": buffer}
	if accept := c.subscribeAccept(); accept != nil {
		params["accept"] = accept
	}
	if err := c.Do(ctx, "events.subscribe", params, &out); err != nil {
		return nil, err
	}
	s := newStream(c, sessionID, cursor, buffer, false)
	go s.run()
	c.register(s, out.SubscriptionID)
	return s, nil
}

// register binds s to a server subscription id and hands it the frames
// that raced ahead of the registration.
func (c *Client) register(s *EventStream, id uint64) {
	c.subsMu.Lock()
	defer c.subsMu.Unlock()
	s.mu.Lock()
	s.id = id
	s.mu.Unlock()
	if c.ended {
		err := c.Err()
		if err == ErrClosed {
			s.stop(nil)
		} else {
			s.stop(&StreamClosedError{SessionID: s.session, SubscriptionID: id, Reason: fmt.Sprint(err), Cursor: s.cursor.Load(), Err: err})
		}
		return
	}
	c.subs[id] = s
	for _, it := range c.orphans[id] {
		s.push(it)
	}
	if c.orphanTrunc[id] {
		s.push(streamItem{kind: itemCatchUp, sub: id})
	}
	delete(c.orphans, id)
	delete(c.orphanTrunc, id)
}

// retire detaches id from the routing table; later frames for it are
// dropped.
func (c *Client) retire(id uint64, s *EventStream) {
	c.subsMu.Lock()
	defer c.subsMu.Unlock()
	if cur, ok := c.subs[id]; ok && cur == s {
		delete(c.subs, id)
	}
	delete(c.orphans, id)
	delete(c.orphanTrunc, id)
	if s != nil && s.poll {
		return
	}
	if len(c.retired) >= retiredMax {
		c.retired = map[uint64]struct{}{}
	}
	c.retired[id] = struct{}{}
}

// route hands one frame to its stream (or the orphan buffer). It runs on
// the connection reader and never blocks.
func (c *Client) route(id uint64, it streamItem) {
	c.subsMu.Lock()
	defer c.subsMu.Unlock()
	if s, ok := c.subs[id]; ok {
		s.push(it)
		return
	}
	if g, ok := c.global[id]; ok {
		g.push(it)
		return
	}
	if _, dead := c.retired[id]; dead || c.ended {
		return
	}
	q, known := c.orphans[id]
	if !known && len(c.orphans) >= orphanMaxSubs {
		c.orphanDropped.Add(1)
		return
	}
	if len(q) >= orphanCapPerSub {
		// Recoverable: the stream backfills via events.replay.
		c.orphanDropped.Add(1)
		c.orphanTrunc[id] = true
		return
	}
	c.orphans[id] = append(q, it)
}

// push appends an item to the undelivered queue. It never blocks.
func (s *EventStream) push(it streamItem) {
	s.mu.Lock()
	if s.isDone() {
		s.mu.Unlock()
		return
	}
	if it.kind == itemEvent {
		if it.durable {
			if s.durableQueued >= s.maxPending {
				s.mu.Unlock()
				s.overflow()
				return
			}
			s.durableQueued++
			if it.env.Sequence > s.received.Load() {
				s.received.Store(it.env.Sequence)
			}
		} else if len(s.queue) >= ephemeralBacklog {
			// Behind: a delta merges into the last queued delta of its
			// stream (PERF-WIRE-13); other ephemeral events are dropped.
			d, isDelta := events.ParseDelta(it.env)
			if isDelta {
				last := &s.queue[len(s.queue)-1]
				if last.kind == itemEvent && !last.durable && last.sub == it.sub {
					if last.run == nil {
						if ld, ok := events.ParseDelta(last.env); ok {
							last.run = events.NewDeltaRun(last.env, ld)
						}
					}
					if last.run != nil && last.run.Add(d) {
						s.mu.Unlock()
						s.merged.Add(1)
						return
					}
				}
			}
			if !isDelta || len(s.queue) >= 4*ephemeralBacklog {
				s.mu.Unlock()
				s.dropped.Add(1)
				return
			}
		}
	}
	s.queue = append(s.queue, it)
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// overflow ends the stream: the consumer is too far behind to buffer
// more durable events without unbounded memory.
func (s *EventStream) overflow() {
	s.stop(&StreamClosedError{
		SessionID:      s.session,
		SubscriptionID: s.SubscriptionID(),
		Reason:         fmt.Sprintf("consumer more than %d durable events behind", s.maxPending),
		Cursor:         s.cursor.Load(),
		Err:            ErrStreamOverflow,
	})
	// May run on the connection reader: tell the server asynchronously.
	go s.unregister(true)
}

func (s *EventStream) isDone() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// stop ends the stream immediately (first reason wins). Undelivered
// queued items are discarded; events already in C stay readable.
func (s *EventStream) stop(err error) {
	s.stopOnce.Do(func() {
		s.errMu.Lock()
		s.err = err
		s.errMu.Unlock()
		close(s.done)
		s.mu.Lock()
		s.queue = nil
		s.durableQueued = 0
		s.mu.Unlock()
	})
}

// run is the stream's feeder: it moves queued items to C in order,
// enforcing sequence continuity. It is the only writer and closer of C.
func (s *EventStream) run() {
	defer close(s.finished)
	defer func() {
		// Fix the error's cursor now that nothing more can reach C.
		s.errMu.Lock()
		if sce, ok := s.err.(*StreamClosedError); ok {
			cp := *sce
			cp.Cursor = s.cursor.Load()
			s.err = &cp
		}
		s.errMu.Unlock()
		close(s.C)
	}()
	for {
		it, ok := s.pop()
		if !ok {
			return
		}
		if !s.process(it) {
			return
		}
	}
}

func (s *EventStream) pop() (streamItem, bool) {
	for {
		if s.isDone() {
			return streamItem{}, false
		}
		s.mu.Lock()
		if len(s.queue) > 0 {
			it := s.queue[0]
			s.queue[0] = streamItem{}
			s.queue = s.queue[1:]
			if len(s.queue) == 0 {
				s.queue = nil
			}
			if it.kind == itemEvent && it.durable {
				s.durableQueued--
			}
			s.mu.Unlock()
			if it.run != nil {
				it.env, it.run = it.run.Envelope(), nil
			}
			return it, true
		}
		s.mu.Unlock()
		select {
		case <-s.wake:
		case <-s.done:
			return streamItem{}, false
		}
	}
}

// process handles one item; false ends the feeder.
func (s *EventStream) process(it streamItem) bool {
	switch it.kind {
	case itemEnd:
		s.stop(it.err)
		return false
	case itemClosed:
		if it.sub != s.SubscriptionID() {
			return true // notice for a superseded subscription
		}
		s.stop(&StreamClosedError{
			SessionID: s.session, SubscriptionID: it.sub,
			Reason: "server closed subscription: " + it.reason,
			Cursor: s.cursor.Load(), Err: ErrSubscriptionClosed,
		})
		s.unregister(false)
		return false
	case itemGap:
		if it.sub != s.SubscriptionID() {
			return true
		}
		return s.resubscribe(false, it.reason)
	case itemCatchUp:
		if it.sub != s.SubscriptionID() {
			return true
		}
		if !s.backfill(0) && !s.isDone() {
			return s.resubscribe(true, "orphan buffer overflow")
		}
		return !s.isDone()
	case itemEvent:
		if it.sub != 0 && it.sub != s.SubscriptionID() {
			return true // frame from a superseded subscription
		}
		if !it.durable {
			return s.deliver(it.env, false)
		}
		return s.handleDurable(it.env)
	}
	return true
}

func (s *EventStream) handleDurable(env events.Envelope) bool {
	seq := env.Sequence
	if seq <= 0 {
		return s.deliver(env, false)
	}
	last := s.cursor.Load()
	if seq <= last {
		return true // duplicate
	}
	if seq > last+1 {
		ok := s.backfill(seq - 1)
		if s.isDone() {
			return false
		}
		if !ok {
			// The replay could not close the gap: restart the server
			// subscription from the cursor (it replays then goes live).
			return s.resubscribe(true, fmt.Sprintf("sequence gap after %d (got %d)", s.cursor.Load(), seq))
		}
		if seq <= s.cursor.Load() {
			return true
		}
	}
	return s.deliver(env, true)
}

// deliver hands env to the consumer, blocking until it is accepted or the
// stream stops.
func (s *EventStream) deliver(env events.Envelope, durable bool) bool {
	select {
	case s.C <- env:
		if durable && env.Sequence > s.cursor.Load() {
			s.cursor.Store(env.Sequence)
		}
		return true
	case <-s.done:
		return false
	}
}

// opCtx returns a context cancelled when the stream stops.
func (s *EventStream) opCtx() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), streamOpTimeout)
	go func() {
		select {
		case <-s.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// backfill replays durable events from the store until the cursor reaches
// target (target <= 0: until the replay is exhausted). It reports whether
// the target was reached.
func (s *EventStream) backfill(target int64) bool {
	if s.client == nil {
		return false
	}
	ctx, cancel := s.opCtx()
	defer cancel()
	for target <= 0 || s.cursor.Load() < target {
		var page struct {
			Events []events.Envelope `json:"events"`
			Cursor int64             `json:"cursor"`
		}
		err := s.client.Do(ctx, "events.replay", map[string]any{
			"session_id": s.session, "after": s.cursor.Load(), "limit": replayPageSize,
		}, &page)
		if err != nil {
			return false
		}
		progressed := false
		for _, e := range page.Events {
			cur := s.cursor.Load()
			if e.Sequence <= cur {
				continue
			}
			if e.Sequence != cur+1 {
				return false
			}
			if !s.deliver(e, true) {
				return false
			}
			progressed = true
		}
		if !progressed {
			return target <= 0
		}
	}
	return true
}

// resubscribe replaces the server subscription with a new one starting
// at the cursor. Frames of the old subscription are ignored from now on.
func (s *EventStream) resubscribe(unsubscribeOld bool, reason string) bool {
	if s.poll {
		// Polling re-reads from the delivered cursor on the next tick.
		s.received.Store(s.cursor.Load())
		return true
	}
	old := s.SubscriptionID()
	if s.client == nil {
		s.stop(&StreamClosedError{SessionID: s.session, SubscriptionID: old, Reason: reason, Cursor: s.cursor.Load(), Err: ErrStreamGap})
		return false
	}
	s.client.retire(old, s)
	if unsubscribeOld {
		ctx, cancel := s.opCtx()
		_ = s.client.Do(ctx, "events.unsubscribe", map[string]any{"subscription_id": old}, nil)
		cancel()
	}
	var lastErr error
	for attempt := 0; attempt < resubscribeAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(time.Duration(50<<attempt) * time.Millisecond):
			case <-s.done:
				return false
			}
		}
		var out struct {
			SubscriptionID uint64 `json:"subscription_id"`
		}
		ctx, cancel := s.opCtx()
		err := s.client.Do(ctx, "events.subscribe", map[string]any{
			"session_id": s.session, "cursor": s.cursor.Load(), "buffer": s.buffer,
		}, &out)
		cancel()
		if err == nil {
			s.resubscribes.Add(1)
			s.client.register(s, out.SubscriptionID)
			return !s.isDone()
		}
		lastErr = err
		if s.isDone() {
			return false
		}
		if errors.Is(err, ErrClosed) {
			break
		}
	}
	cause := ErrStreamGap
	if errors.Is(lastErr, ErrConnectionLost) {
		cause = lastErr
	}
	s.stop(&StreamClosedError{
		SessionID: s.session, SubscriptionID: old,
		Reason: fmt.Sprintf("%s; resubscribe failed: %v", reason, lastErr),
		Cursor: s.cursor.Load(), Err: cause,
	})
	return false
}

// unregister removes the stream from the client and optionally tells the
// server to stop its subscription.
func (s *EventStream) unregister(sendUnsubscribe bool) {
	if s.client == nil {
		return
	}
	id := s.SubscriptionID()
	s.client.retire(id, s)
	if !sendUnsubscribe || s.poll || id == 0 || s.client.closed.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.client.Do(ctx, "events.unsubscribe", map[string]any{"subscription_id": id}, nil)
}

// SubscriptionID returns the current server subscription id (it changes
// when the stream resubscribes).
func (s *EventStream) SubscriptionID() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.id
}

// SessionID returns the subscribed session.
func (s *EventStream) SessionID() string { return s.session }

// Cursor returns the highest durable sequence delivered so far (handed to
// C, or returned by Next).
func (s *EventStream) Cursor() int64 {
	c, n := s.cursor.Load(), s.consumed.Load()
	if n > c {
		return n
	}
	return c
}

// Dropped counts ephemeral events dropped because the consumer was slow.
// Durable events are never dropped.
func (s *EventStream) Dropped() int64 { return s.dropped.Load() }

// Merged counts the deltas merged into a queued one while the consumer
// was behind (PERF-WIRE-13): their text is in that one, nothing lost.
func (s *EventStream) Merged() int64 { return s.merged.Load() }

// Resubscribes counts transparent server resubscriptions (gap repair).
func (s *EventStream) Resubscribes() int64 { return s.resubscribes.Load() }

// Err reports why the stream ended: nil while it runs and after
// Unsubscribe/Client.Close; otherwise a *StreamClosedError. Call it once
// Next returned ok=false (or C was closed).
func (s *EventStream) Err() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.err
}

// Done is closed once the stream has ended and C is closed.
func (s *EventStream) Done() <-chan struct{} { return s.finished }

// Next blocks for the next event; ok=false when the stream ended (check
// Err) or ctx was cancelled. Buffered events drain before ok=false.
func (s *EventStream) Next(ctx context.Context) (events.Envelope, bool) {
	select {
	case env, ok := <-s.C:
		if !ok {
			return events.Envelope{}, false
		}
		if env.Sequence > 0 && env.Sequence > s.consumed.Load() && !isEphemeralFrame(env) {
			s.consumed.Store(env.Sequence)
		}
		return env, true
	case <-ctx.Done():
		return events.Envelope{}, false
	}
}

// isEphemeralFrame: ephemeral envelopes carry no durable sequence.
func isEphemeralFrame(env events.Envelope) bool { return env.Sequence <= 0 }

// Unsubscribe closes the subscription (Err stays nil).
func (s *EventStream) Unsubscribe() {
	already := s.isDone()
	s.stop(nil)
	if !already {
		s.unregister(true)
	}
}

// closeOnce is kept for internal callers: a normal close.
func (s *EventStream) closeOnce() { s.Unsubscribe() }

// pollSubscribe implements subscriptions over HTTP by replay polling. The
// poller only fetches more while the stream's queue is short, so a slow
// consumer applies backpressure instead of growing memory.
func (c *Client) pollSubscribe(ctx context.Context, sessionID string, cursor int64, buffer int) (*EventStream, error) {
	s := newStream(c, sessionID, cursor, max(buffer, 64), true)
	c.subsMu.Lock()
	c.pollSeq++
	id := uint64(1)<<63 + c.pollSeq
	s.mu.Lock()
	s.id = id
	s.mu.Unlock()
	c.subs[id] = s
	c.subsMu.Unlock()
	go s.run()
	go func() {
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				s.stop(&StreamClosedError{SessionID: sessionID, Reason: "subscribe context done", Cursor: s.cursor.Load(), Err: ctx.Err()})
				return
			case <-s.done:
				return
			case <-ticker.C:
				s.mu.Lock()
				backlog := len(s.queue)
				s.mu.Unlock()
				if backlog >= ephemeralBacklog {
					continue
				}
				var page struct {
					Events []events.Envelope `json:"events"`
				}
				err := c.Do(ctx, "events.replay", map[string]any{
					"session_id": sessionID, "after": s.received.Load(), "limit": 256,
				}, &page)
				if err != nil {
					if errors.Is(err, ErrClosed) {
						return
					}
					continue
				}
				for _, env := range page.Events {
					if env.Sequence > s.received.Load() {
						s.push(streamItem{kind: itemEvent, durable: true, env: env})
					}
				}
			}
		}
	}()
	return s, nil
}
