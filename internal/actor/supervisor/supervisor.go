// Package supervisor provides the supervision decision logic used by the
// actor runtime's one-for-one restart policy, plus a Tracker that keeps
// an auditable failure history per supervised actor.
//
// The engine itself performs restarts (see internal/actor/runtime); this
// package owns the pure decision rules (restart budget, sliding window,
// backoff) and the escalation bookkeeping, so both stay independently
// testable.
package supervisor

import (
	"sync"
	"time"
)

// Decision is the outcome of evaluating a failure against a Policy.
type Decision int

const (
	// Restart schedules a one-for-one restart with backoff.
	Restart Decision = iota
	// Stop terminates the actor: the restart budget is exhausted.
	Stop
)

func (d Decision) String() string {
	if d == Restart {
		return "restart"
	}
	return "stop"
}

// Policy defines restart limits within a sliding window.
type Policy struct {
	MaxRestarts    int
	Window         time.Duration
	BackoffInitial time.Duration
	BackoffMax     time.Duration
}

// trimWindow returns the failure timestamps inside the window.
func (p Policy) trimWindow(history []time.Time, now time.Time) []time.Time {
	cutoff := now.Add(-p.Window)
	kept := make([]time.Time, 0, len(history))
	for _, ts := range history {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	return kept
}

// Decide evaluates a failure record against the policy. history contains
// prior restart timestamps (excluding the current failure).
func (p Policy) Decide(history []time.Time, now time.Time) Decision {
	recent := p.trimWindow(history, now)
	if len(recent) >= p.MaxRestarts {
		return Stop
	}
	return Restart
}

// Backoff returns the restart delay for failure number n (1-based),
// doubling from BackoffInitial up to BackoffMax.
func (p Policy) Backoff(n int) time.Duration {
	if n <= 1 {
		return p.BackoffInitial
	}
	d := p.BackoffInitial
	for i := 1; i < n && d < p.BackoffMax; i++ {
		d *= 2
	}
	if d > p.BackoffMax {
		d = p.BackoffMax
	}
	return d
}

// FailureRecord is one supervised failure.
type FailureRecord struct {
	ActorID string
	Err     string
	At      time.Time
}

// Tracker keeps a per-actor failure history and derives supervision
// decisions. It is safe for concurrent use and never blocks callers.
type Tracker struct {
	mu      sync.Mutex
	policy  Policy
	history map[string][]time.Time
	last    map[string]FailureRecord
}

// NewTracker creates a tracker for the given policy.
func NewTracker(policy Policy) *Tracker {
	return &Tracker{
		policy:  policy,
		history: map[string][]time.Time{},
		last:    map[string]FailureRecord{},
	}
}

// RecordFailure registers a failure and returns the resulting decision.
func (t *Tracker) RecordFailure(actorID string, errText string, now time.Time) Decision {
	t.mu.Lock()
	defer t.mu.Unlock()
	history := t.policy.trimWindow(t.history[actorID], now)
	t.history[actorID] = history
	t.last[actorID] = FailureRecord{ActorID: actorID, Err: errText, At: now}
	if t.policy.Decide(history, now) == Restart {
		t.history[actorID] = append(history, now)
		return Restart
	}
	return Stop
}

// History returns a copy of the restart timestamps for an actor.
func (t *Tracker) History(actorID string) []time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]time.Time, len(t.history[actorID]))
	copy(out, t.history[actorID])
	return out
}

// LastFailure returns the most recent failure record for an actor.
func (t *Tracker) LastFailure(actorID string) (FailureRecord, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, ok := t.last[actorID]
	return rec, ok
}
