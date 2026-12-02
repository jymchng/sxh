package outbox

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/events"
)

// Status enumerates outbox entry states.
type Status string

// Entry statuses: Pending entries wait for (or are scheduled to retry)
// delivery; Delivering entries are claimed by a dispatcher and in flight;
// Delivered entries were published to the live bus; Dead entries exhausted
// their delivery attempts (the event itself stays in the log).
const (
	Pending    Status = "pending"
	Delivering Status = "delivering"
	Delivered  Status = "delivered"
	Dead       Status = "dead"
)

// Delivery pairs a claimed outbox row with its full event envelope.
// Attempts counts how many delivery attempts have been made for the entry
// (already including the current one).
type Delivery struct {
	OutboxID string
	Attempts int
	Envelope events.Envelope
}

// Stats is a point-in-time outbox backlog snapshot.
type Stats struct {
	Pending    int64
	Delivering int64
	Delivered  int64
	Dead       int64
}

// Store is the delivery side of the outbox. ClaimBatch atomically moves up
// to limit pending, due entries into the delivering state and returns them
// with their envelopes. A crash between claim and delivery is recovered by
// ResetDelivering at daemon startup.
type Store interface {
	ClaimBatch(ctx context.Context, limit int) ([]Delivery, error)
	MarkDelivered(ctx context.Context, outboxIDs []string, at time.Time) error
	// MarkFailed schedules a retry at nextAttempt and records lastErr.
	MarkFailed(ctx context.Context, outboxID string, nextAttempt time.Time, lastErr string) error
	// MarkDead terminates the retry cycle for the entry.
	MarkDead(ctx context.Context, outboxID string, lastErr string) error
	// ResetDelivering returns entries stuck in delivering (e.g. after a
	// daemon crash) to the pending state; it returns the affected count.
	ResetDelivering(ctx context.Context) (int64, error)
	Stats(ctx context.Context) (Stats, error)
}
