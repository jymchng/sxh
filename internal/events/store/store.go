// Package store defines the durable event store contract used by replay
// and subscription code. The SQLite implementation lives in
// internal/storage/sqlite; sequence allocation and transactional append
// with the outbox belong to that implementation.
package store

import (
	"context"

	"github.com/sxh-io/sxh/internal/events"
)

// Store is the read side of the durable event log. Replay returns events
// with sequence > afterSeq, ordered by sequence, optionally filtered by
// type; limit <= 0 means unlimited.
type Store interface {
	Replay(ctx context.Context, sessionID string, afterSeq int64, limit int, types []string) ([]events.Envelope, error)
	// Latest returns the current high-water mark for the session and
	// whether any durable event exists.
	Latest(ctx context.Context, sessionID string) (int64, bool, error)
}
