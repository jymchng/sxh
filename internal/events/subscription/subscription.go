package subscription

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/sxh-io/sxh/internal/events"
)

// Kind selects which event kinds a subscription receives.
type Kind int

const (
	// Durable delivers only durable domain events.
	Durable Kind = iota
	// Ephemeral delivers only ephemeral progress events.
	Ephemeral
	// All delivers both kinds.
	All
)

func (k Kind) accepts(e events.Envelope) bool {
	switch k {
	case Durable:
		return e.Kind() == events.KindDurable
	case Ephemeral:
		return e.Kind() == events.KindEphemeral
	default:
		return true
	}
}

// Subscription is one live event stream. C is buffered with the configured
// capacity; it is never closed, so a subscriber that lags may keep
// draining already-buffered events after Unsubscribe. Termination is
// signalled via Done.
type Subscription struct {
	ID        uint64
	SessionID string
	Kind      Kind

	C    <-chan events.Envelope
	Done <-chan struct{}

	ch         chan events.Envelope
	done       chan struct{}
	b          *Bus
	dropped    atomic.Int64
	closed     atomic.Bool
	doneClosed atomic.Bool

	// The overflow of an Ephemeral subscription (PERF-WIRE-13): events
	// published while ch is full, in order, adjacent deltas of one
	// stream merged. While it holds events every publication goes to it,
	// and Next takes from it once ch is empty, so order is kept.
	ovMu   sync.Mutex
	ov     []overflowed
	ovLen  atomic.Int32
	ovWake chan struct{}
	merged atomic.Int64

	// accept lists the optional event types the subscriber asked for
	// (Accept; PERF-WIRE-15).
	accept atomic.Pointer[[]string]
}

// overflowed is one event of the overflow; run is the merge in
// progress when it is a delta.
type overflowed struct {
	env events.Envelope
	run *events.DeltaRun
}

// OverflowCap bounds the overflow of an ephemeral subscription: past it
// an event that merges with none is dropped (counted). Deltas of one
// stream merge into one entry, so a stalled reader of one streamed
// answer holds a handful of entries.
const OverflowCap = 4096

// Next returns the next event, ok=false when the subscription is closed or
// ctx is cancelled first.
func (s *Subscription) Next(ctx context.Context) (events.Envelope, bool) {
	for {
		select {
		case ev, ok := <-s.ch:
			return ev, ok
		default:
		}
		if ev, ok := s.popOverflow(); ok {
			return ev, true
		}
		select {
		case ev, ok := <-s.ch:
			return ev, ok
		case <-s.ovWake:
			continue
		case <-s.done:
			select {
			case ev, ok := <-s.ch:
				return ev, ok
			default:
			}
			if ev, ok := s.popOverflow(); ok {
				return ev, true
			}
			return events.Envelope{}, false
		case <-ctx.Done():
			return events.Envelope{}, false
		}
	}
}

// popOverflow takes the oldest overflowed event.
func (s *Subscription) popOverflow() (events.Envelope, bool) {
	if s.ovLen.Load() == 0 {
		return events.Envelope{}, false
	}
	s.ovMu.Lock()
	if len(s.ov) == 0 {
		s.ovMu.Unlock()
		return events.Envelope{}, false
	}
	o := s.ov[0]
	s.ov[0] = overflowed{}
	s.ov = s.ov[1:]
	if len(s.ov) == 0 {
		s.ov = nil
	}
	s.ovLen.Store(int32(len(s.ov)))
	s.ovMu.Unlock()
	if o.run != nil {
		return o.run.Envelope(), true
	}
	return o.env, true
}

// deliver hands env to the subscriber without blocking: into ch, or,
// for an ephemeral subscription whose ch is full, into the overflow
// (merged with the last overflowed delta of the same stream). It
// reports false when the event was dropped.
func (s *Subscription) deliver(env events.Envelope) bool {
	if s.ovLen.Load() == 0 {
		select {
		case s.ch <- env:
			return true
		default:
		}
	}
	if s.Kind != Ephemeral {
		return false
	}
	s.ovMu.Lock()
	if len(s.ov) == 0 {
		// ch may have room again: keep the order (nothing overflowed).
		select {
		case s.ch <- env:
			s.ovMu.Unlock()
			return true
		default:
		}
	}
	d, isDelta := env.DeltaOf()
	if isDelta && len(s.ov) > 0 {
		last := &s.ov[len(s.ov)-1]
		if last.run != nil && last.run.Add(d) {
			s.ovMu.Unlock()
			s.merged.Add(1)
			return true
		}
	}
	if len(s.ov) >= OverflowCap {
		s.ovMu.Unlock()
		return false
	}
	o := overflowed{env: env}
	if isDelta {
		o.run = events.NewDeltaRun(env, d)
	}
	s.ov = append(s.ov, o)
	s.ovLen.Store(int32(len(s.ov)))
	s.ovMu.Unlock()
	select {
	case s.ovWake <- struct{}{}:
	default:
	}
	return true
}

// Merged returns the number of deltas merged into an earlier one
// (PERF-WIRE-13) instead of being dropped.
func (s *Subscription) Merged() int64 { return s.merged.Load() }

// Unsubscribe removes the subscription from its bus. Idempotent.
func (s *Subscription) Unsubscribe() {
	if s.b != nil && s.closed.CompareAndSwap(false, true) {
		s.b.remove(s)
	}
}

// Dropped returns the number of events dropped for this subscriber due to
// buffer overflow.
func (s *Subscription) Dropped() int64 { return s.dropped.Load() }

// Bus is the session-scoped publish/subscribe hub. It is safe for
// concurrent use.
type Bus struct {
	mu      sync.RWMutex
	subs    map[string]map[uint64]*Subscription
	nextID  uint64
	closed  bool
	dropped atomic.Int64 // total drops across all subscribers
}

// NewBus creates a bus. DefaultSubscriptionBuffer applies to subscriptions
// created without an explicit buffer size.
const DefaultSubscriptionBuffer = 256

// NewBus creates an empty bus.
func NewBus() *Bus {
	return &Bus{subs: map[string]map[uint64]*Subscription{}}
}

// Subscribe registers a live subscription for one session. buffer <= 0
// selects the default buffer size.
func (b *Bus) Subscribe(sessionID string, kind Kind, buffer int) *Subscription {
	if buffer <= 0 {
		buffer = DefaultSubscriptionBuffer
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	sub := &Subscription{
		ID:        b.nextID,
		SessionID: sessionID,
		Kind:      kind,
		ch:        make(chan events.Envelope, buffer),
		done:      make(chan struct{}),
		b:         b,
		ovWake:    make(chan struct{}, 1),
	}
	sub.C = sub.ch
	sub.Done = sub.done
	if b.subs[sessionID] == nil {
		b.subs[sessionID] = map[uint64]*Subscription{}
	}
	b.subs[sessionID][sub.ID] = sub
	return sub
}

// Publish delivers the envelope to every matching live subscriber of the
// session. It never blocks: a full subscriber buffer drops the event for
// that subscriber only (counted via Dropped and Bus.Dropped), except on
// an ephemeral subscription, where it overflows and deltas merge
// (PERF-WIRE-13). Publishing to a closed bus is a no-op. The envelope
// gets an encoding cache shared by every subscriber (PERF-WIRE-14).
func (b *Bus) Publish(sessionID string, kind Kind, env events.Envelope) {
	b.mu.RLock()
	if b.closed {
		b.mu.RUnlock()
		return
	}
	// Snapshot under the read lock; sends target buffered channels that are
	// never closed, so delivering outside the lock is race-free.
	targets := make([]*Subscription, 0, 4)
	for _, sub := range b.subs[sessionID] {
		if sub.Kind.accepts(env) {
			targets = append(targets, sub)
		}
	}
	// Cross-session taps (see wildcard.go).
	if sessionID != AllSessions {
		for _, sub := range b.subs[AllSessions] {
			if sub.Kind.accepts(env) {
				targets = append(targets, sub)
			}
		}
	}
	b.mu.RUnlock()

	if env.Wire == nil && len(targets) > 0 {
		env.Wire = events.NewWire()
	}
	for _, sub := range targets {
		if !sub.deliver(env) {
			sub.dropped.Add(1)
			b.dropped.Add(1)
		}
	}
}

func (b *Bus) remove(sub *Subscription) {
	b.mu.Lock()
	if m := b.subs[sub.SessionID]; m != nil {
		delete(m, sub.ID)
		if len(m) == 0 {
			delete(b.subs, sub.SessionID)
		}
	}
	b.mu.Unlock()
	if sub.doneClosed.CompareAndSwap(false, true) {
		close(sub.done)
	}
}

// SubscriberCount returns the number of live subscribers of one session.
func (b *Bus) SubscriberCount(sessionID string) int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs[sessionID])
}

// TotalSubscribers returns the number of live subscribers across sessions.
func (b *Bus) TotalSubscribers() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	n := 0
	for _, m := range b.subs {
		n += len(m)
	}
	return n
}

// Sessions reports the sessions that currently have subscribers.
func (b *Bus) Sessions() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]string, 0, len(b.subs))
	for s := range b.subs {
		out = append(out, s)
	}
	return out
}

// Dropped returns the process-wide drop counter.
func (b *Bus) Dropped() int64 { return b.dropped.Load() }

// Close tears the bus down: all subscriptions are removed (Done closes)
// and further publishes are no-ops.
func (b *Bus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for _, m := range b.subs {
		for _, sub := range m {
			if sub.doneClosed.CompareAndSwap(false, true) {
				close(sub.done)
			}
		}
	}
	b.subs = map[string]map[uint64]*Subscription{}
}
