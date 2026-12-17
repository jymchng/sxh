package subscription

import (
	"slices"

	"github.com/sxh-io/sxh/internal/events"
)

// Optional events (PERF-WIRE-15): derived state the daemon pushes only
// to the subscriptions that asked for it (events.subscribe {accept}),
// so a client that does not know the event never receives it and the
// daemon works it out only while someone wants it.

// Accept adds optional event names the subscriber takes. Safe to call
// concurrently with publication.
func (s *Subscription) Accept(names ...string) {
	for {
		old := s.accept.Load()
		var next []string
		if old != nil {
			next = slices.Clone(*old)
		}
		for _, n := range names {
			if n != "" && !slices.Contains(next, n) {
				next = append(next, n)
			}
		}
		if s.accept.CompareAndSwap(old, &next) {
			return
		}
	}
}

// Accepts reports whether the subscriber asked for the optional event
// name.
func (s *Subscription) Accepts(name string) bool {
	a := s.accept.Load()
	return a != nil && slices.Contains(*a, name)
}

// Wants reports whether a live subscription of the session accepts the
// optional event name.
func (b *Bus) Wants(sessionID, name string) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return false
	}
	for _, sub := range b.subs[sessionID] {
		if sub.Accepts(name) {
			return true
		}
	}
	return false
}

// PublishAccepted delivers an ephemeral envelope only to the session's
// live subscriptions that accept the optional event name (never to the
// cross-session taps). It never blocks, as Publish.
func (b *Bus) PublishAccepted(sessionID, name string, env events.Envelope) {
	b.mu.RLock()
	if b.closed {
		b.mu.RUnlock()
		return
	}
	var targets []*Subscription
	for _, sub := range b.subs[sessionID] {
		if sub.Kind.accepts(env) && sub.Accepts(name) {
			targets = append(targets, sub)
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
