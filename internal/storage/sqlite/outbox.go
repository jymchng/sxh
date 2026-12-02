package sqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/outbox"
)

// OutboxStore implements outbox.Store on SQLite.
type OutboxStore struct {
	db *DB
}

// NewOutboxStore returns the outbox delivery store.
func NewOutboxStore(db *DB) *OutboxStore { return &OutboxStore{db: db} }

// ClaimBatch atomically claims up to limit due, pending entries by moving
// them to the delivering state (incrementing attempts) and returns them
// with their full envelopes. A crash after the claim leaves rows in
// delivering; startup calls ResetDelivering to re-queue them.
func (s *OutboxStore) ClaimBatch(ctx context.Context, limit int) ([]outbox.Delivery, error) {
	if limit <= 0 {
		limit = 64
	}
	var deliveries []outbox.Delivery
	err := s.db.WithTx(ctx, func(tx *Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT o.id, o.attempts, e.id, e.session_id, e.type, e.version, e.sequence, e.occurred_at, e.correlation, e.causation, e.payload
			FROM outbox o JOIN events e ON e.id = o.event_id
			WHERE o.status='pending' AND o.next_attempt_at <= ?
			ORDER BY o.created_at
			LIMIT ?`, nano(now()), limit)
		if err != nil {
			return fmt.Errorf("sqlite: claim outbox: %w", err)
		}
		type claimed struct {
			id       string
			attempts int
			env      events.Envelope
		}
		var found []claimed
		for rows.Next() {
			var c claimed
			var occurred int64
			var payload string
			if err := rows.Scan(&c.id, &c.attempts, &c.env.ID, &c.env.SessionID, &c.env.Type, &c.env.Version,
				&c.env.Sequence, &occurred, &c.env.Correlation, &c.env.Causation, &payload); err != nil {
				rows.Close()
				return err
			}
			c.env.OccurredAt = fromNano(occurred)
			c.env.Payload = []byte(payload)
			found = append(found, c)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		for _, c := range found {
			res, err := tx.ExecContext(ctx, `UPDATE outbox SET status='delivering', attempts=attempts+1 WHERE id=? AND status='pending'`, c.id)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 1 {
				deliveries = append(deliveries, outbox.Delivery{
					OutboxID: c.id,
					Attempts: c.attempts + 1,
					Envelope: c.env,
				})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return deliveries, nil
}

// MarkDelivered records successful live delivery.
func (s *OutboxStore) MarkDelivered(ctx context.Context, ids []string, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	return s.db.WithTx(ctx, func(tx *Tx) error {
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx,
				`UPDATE outbox SET status='delivered', delivered_at=? WHERE id=? AND status IN ('pending','delivering')`,
				nano(at), id); err != nil {
				return err
			}
		}
		return nil
	})
}

// MarkFailed re-queues a failed entry for retry at nextAttempt.
func (s *OutboxStore) MarkFailed(ctx context.Context, id string, nextAttempt time.Time, lastErr string) error {
	_, err := s.db.inner.ExecContext(ctx,
		`UPDATE outbox SET status='pending', next_attempt_at=?, last_error=? WHERE id=?`,
		nano(nextAttempt), lastErr, id)
	if err != nil {
		return fmt.Errorf("sqlite: outbox mark failed %s: %w", id, err)
	}
	return nil
}

// MarkDead terminates the retry cycle of a persistently failing entry.
func (s *OutboxStore) MarkDead(ctx context.Context, id string, lastErr string) error {
	_, err := s.db.inner.ExecContext(ctx,
		`UPDATE outbox SET status='dead', last_error=? WHERE id=?`, lastErr, id)
	if err != nil {
		return fmt.Errorf("sqlite: outbox mark dead %s: %w", id, err)
	}
	return nil
}

// ResetDelivering re-queues entries left in delivering by a crash.
func (s *OutboxStore) ResetDelivering(ctx context.Context) (int64, error) {
	res, err := s.db.inner.ExecContext(ctx, `UPDATE outbox SET status='pending' WHERE status='delivering'`)
	if err != nil {
		return 0, fmt.Errorf("sqlite: reset delivering: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// Stats snapshots the outbox backlog by status.
func (s *OutboxStore) Stats(ctx context.Context) (outbox.Stats, error) {
	rows, err := s.db.inner.QueryContext(ctx, `SELECT status, COUNT(*) FROM outbox GROUP BY status`)
	if err != nil {
		return outbox.Stats{}, fmt.Errorf("sqlite: outbox stats: %w", err)
	}
	defer rows.Close()
	st := outbox.Stats{}
	for rows.Next() {
		var status string
		var n int64
		if err := rows.Scan(&status, &n); err != nil {
			return st, err
		}
		switch outbox.Status(status) {
		case outbox.Pending:
			st.Pending = n
		case outbox.Delivering:
			st.Delivering = n
		case outbox.Delivered:
			st.Delivered = n
		case outbox.Dead:
			st.Dead = n
		}
	}
	return st, rows.Err()
}
