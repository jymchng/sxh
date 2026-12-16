package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/events/outbox"
)

// OutboxStore implements outbox.Store on SQLite.
type OutboxStore struct {
	db *DB
}

// NewOutboxStore returns the outbox delivery store.
func NewOutboxStore(db *DB) *OutboxStore { return &OutboxStore{db: db} }

// PendingSessions returns, per session with pending entries due at or
// before at, the highest pending event sequence.
func (s *OutboxStore) PendingSessions(ctx context.Context, at time.Time) (map[string]int64, error) {
	rows, err := s.db.inner.QueryContext(ctx, `SELECT o.session_id, MAX(e.sequence)
		FROM outbox o JOIN events e ON e.id = o.event_id
		WHERE o.status='pending' AND o.next_attempt_at <= ?
		GROUP BY o.session_id`, nano(at))
	if err != nil {
		return nil, fmt.Errorf("sqlite: outbox pending sessions: %w", err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var sid string
		var seq int64
		if err := rows.Scan(&sid, &seq); err != nil {
			return nil, err
		}
		out[sid] = seq
	}
	return out, rows.Err()
}

// Pending returns up to limit pending entries of sessionID with event
// sequence > afterSeq, in sequence order, with their full envelopes. It
// only reads (no claim, no write lock): the dispatcher's per-session
// cursor keeps an entry from being published twice by one daemon. The
// query walks the session's events in sequence order (CROSS JOIN fixes
// the loop order) and stops after limit pending rows, so payloads of
// other rows are never read.
func (s *OutboxStore) Pending(ctx context.Context, sessionID string, afterSeq int64, limit int) ([]outbox.Delivery, error) {
	if limit <= 0 {
		limit = 64
	}
	if afterSeq < 0 {
		var first sql.NullInt64
		if err := s.db.inner.QueryRowContext(ctx, `SELECT MIN(e.sequence)
			FROM outbox o JOIN events e ON e.id = o.event_id
			WHERE o.session_id=? AND o.status='pending'`, sessionID).Scan(&first); err != nil {
			return nil, fmt.Errorf("sqlite: outbox first pending: %w", err)
		}
		if !first.Valid {
			return nil, nil
		}
		afterSeq = first.Int64 - 1
	}
	rows, err := s.db.inner.QueryContext(ctx, `SELECT o.id, o.attempts, o.next_attempt_at,
			e.id, e.session_id, e.type, e.version, e.sequence, e.occurred_at, e.correlation, e.causation, e.payload
		FROM events e CROSS JOIN outbox o ON o.event_id = e.id
		WHERE e.session_id=? AND e.sequence > ? AND o.status='pending'
		ORDER BY e.sequence
		LIMIT ?`, sessionID, afterSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("sqlite: outbox pending: %w", err)
	}
	defer rows.Close()
	var out []outbox.Delivery
	for rows.Next() {
		var d outbox.Delivery
		var next, occurred int64
		var payload string
		if err := rows.Scan(&d.OutboxID, &d.Attempts, &next, &d.Envelope.ID, &d.Envelope.SessionID, &d.Envelope.Type,
			&d.Envelope.Version, &d.Envelope.Sequence, &occurred, &d.Envelope.Correlation, &d.Envelope.Causation, &payload); err != nil {
			return nil, err
		}
		d.NotBefore = fromNano(next)
		d.Envelope.OccurredAt = fromNano(occurred)
		d.Envelope.Payload = []byte(payload)
		out = append(out, d)
	}
	return out, rows.Err()
}

// MarkDelivered records successful live delivery of the entries of
// eventIDs (one transaction, one statement per entry). A delivered entry
// is removed (PERF-DMN-16: delivered rows were never read again and
// grew without bound) and counted in outbox_delivered, which Stats
// reads.
func (s *OutboxStore) MarkDelivered(ctx context.Context, eventIDs []string, at time.Time) error {
	if len(eventIDs) == 0 {
		return nil
	}
	return s.db.WithTx(ctx, func(tx *Tx) error {
		stmt, err := tx.PrepareContext(ctx,
			`DELETE FROM outbox WHERE event_id=? AND status IN ('pending','delivering') RETURNING session_id`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		counts := map[string]int64{}
		var order []string
		for _, id := range eventIDs {
			rows, err := stmt.QueryContext(ctx, id)
			if err != nil {
				return err
			}
			for rows.Next() {
				var sid string
				if err := rows.Scan(&sid); err != nil {
					rows.Close()
					return err
				}
				if counts[sid] == 0 {
					order = append(order, sid)
				}
				counts[sid]++
			}
			if err := rows.Close(); err != nil {
				return err
			}
		}
		for _, sid := range order {
			if _, err := tx.ExecContext(ctx, `INSERT INTO outbox_delivered (session_id, n) VALUES (?, ?)
				ON CONFLICT(session_id) DO UPDATE SET n = n + excluded.n`, sid, counts[sid]); err != nil {
				return err
			}
		}
		return nil
	})
}

// MarkFailed re-queues a failed entry for retry at nextAttempt.
func (s *OutboxStore) MarkFailed(ctx context.Context, eventID string, attempts int, nextAttempt time.Time, lastErr string) error {
	_, err := s.db.inner.ExecContext(ctx,
		`UPDATE outbox SET status='pending', attempts=?, next_attempt_at=?, last_error=? WHERE event_id=?`,
		attempts, nano(nextAttempt), lastErr, eventID)
	if err != nil {
		return fmt.Errorf("sqlite: outbox mark failed %s: %w", eventID, err)
	}
	return nil
}

// MarkDead terminates the retry cycle of a persistently failing entry.
func (s *OutboxStore) MarkDead(ctx context.Context, eventID string, attempts int, lastErr string) error {
	_, err := s.db.inner.ExecContext(ctx,
		`UPDATE outbox SET status='dead', attempts=?, last_error=? WHERE event_id=?`, attempts, lastErr, eventID)
	if err != nil {
		return fmt.Errorf("sqlite: outbox mark dead %s: %w", eventID, err)
	}
	return nil
}

// ResetDelivering re-queues entries left in the legacy delivering state
// (written by daemons before per-session lanes, which claim nothing).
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
	if err := rows.Err(); err != nil {
		return st, err
	}
	var gone sql.NullInt64
	if err := s.db.inner.QueryRowContext(ctx, `SELECT SUM(n) FROM outbox_delivered`).Scan(&gone); err != nil {
		return st, fmt.Errorf("sqlite: outbox delivered count: %w", err)
	}
	st.Delivered += gone.Int64
	return st, nil
}
