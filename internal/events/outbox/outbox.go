package outbox

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/events"
)

// Status enumerates outbox entry states.
type Status string

// Entry statuses: Pending entries wait for (or are scheduled to retry)
// delivery; Delivering is a legacy in-flight state written by daemons
// before per-session lanes (ResetDelivering returns such rows to
// pending); Delivered entries were published to the live bus; Dead
// entries exhausted their delivery attempts (the event itself stays in
// the log).
const (
	Pending    Status = "pending"
	Delivering Status = "delivering"
	Delivered  Status = "delivered"
	Dead       Status = "dead"
)

// Delivery pairs a pending outbox row with its full event envelope.
// Attempts counts the delivery attempts that already failed for the
// entry; NotBefore is the earliest time of the next attempt (zero for an
// entry handed over at commit).
type Delivery struct {
	OutboxID  string
	Attempts  int
	NotBefore time.Time
	Envelope  events.Envelope
}

// Stats is a point-in-time outbox backlog snapshot.
type Stats struct {
	Pending    int64
	Delivering int64
	Delivered  int64
	Dead       int64
}

// Store is the delivery side of the outbox. Entries are addressed by
// their event ID (one outbox row per event). Reading pending entries
// claims nothing: the single in-process dispatcher keeps a per-session
// cursor, so the delivery path of a session never writes to the database
// before it publishes.
type Store interface {
	// PendingSessions returns, for every session with pending entries due
	// at or before now, the highest pending event sequence.
	PendingSessions(ctx context.Context, now time.Time) (map[string]int64, error)
	// Pending returns up to limit pending entries of sessionID whose
	// event sequence is greater than afterSeq, in sequence order (due or
	// not: NotBefore tells). afterSeq < 0 starts at the session's first
	// pending entry.
	Pending(ctx context.Context, sessionID string, afterSeq int64, limit int) ([]Delivery, error)
	// MarkDelivered records live delivery of the entries of eventIDs.
	MarkDelivered(ctx context.Context, eventIDs []string, at time.Time) error
	// MarkFailed records a failed attempt: attempts failed so far, the
	// retry time and the error.
	MarkFailed(ctx context.Context, eventID string, attempts int, nextAttempt time.Time, lastErr string) error
	// MarkDead terminates the retry cycle for the entry.
	MarkDead(ctx context.Context, eventID string, attempts int, lastErr string) error
	// ResetDelivering returns entries left in the legacy delivering state
	// to pending; it returns the affected count.
	ResetDelivering(ctx context.Context) (int64, error)
	Stats(ctx context.Context) (Stats, error)
}
