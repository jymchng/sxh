package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SessionMessage is one inter-session message row (table
// session_messages, migration 0011).
type SessionMessage struct {
	ID              string
	FromSessionID   string
	FromLabel       string
	ToSessionID     string
	Relation        string
	Body            string
	State           string // pending | delivered | failed
	Wake            bool
	IdempotencyKey  string
	Failure         string
	DeliveredTurnID string
	ItemID          string
	// Outcome and OutcomeTurnID record what the sender was told
	// (idempotent replays return the same answer).
	Outcome       string
	OutcomeTurnID string
	// Hops counts agent-to-agent messages since the last client input
	// along the chain that produced this message (loop guard).
	Hops        int
	CreatedAt   time.Time
	DeliveredAt *time.Time
}

// Message states.
const (
	MessagePending   = "pending"
	MessageDelivered = "delivered"
	MessageFailed    = "failed"
)

// MessageRepo persists inter-session messages. It is not part of Repos
// (repos.go is a shared file); construct it directly: sqlite.MessageRepo{}.
type MessageRepo struct{}

const messageColumns = `id, from_session_id, from_label, to_session_id, relation, body, state, wake,
	idempotency_key, failure, delivered_turn_id, item_id, outcome, outcome_turn_id, hops, created_at, delivered_at`

// InsertTx stores a new message.
func (MessageRepo) InsertTx(ctx context.Context, r Runner, m *SessionMessage) error {
	if m.State == "" {
		m.State = MessagePending
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now().UTC()
	}
	_, err := r.ExecContext(ctx, `INSERT INTO session_messages (`+messageColumns+`)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.FromSessionID, m.FromLabel, m.ToSessionID, m.Relation, m.Body, m.State, boolInt(m.Wake),
		m.IdempotencyKey, m.Failure, m.DeliveredTurnID, m.ItemID, m.Outcome, m.OutcomeTurnID, m.Hops, nano(m.CreatedAt), nullNano(m.DeliveredAt))
	if err != nil {
		return fmt.Errorf("sqlite: insert message %s: %w", m.ID, err)
	}
	return nil
}

// GetTx loads one message.
func (MessageRepo) GetTx(ctx context.Context, r Runner, id string) (*SessionMessage, error) {
	return scanMessage(r.QueryRowContext(ctx, `SELECT `+messageColumns+` FROM session_messages WHERE id=?`, id))
}

// ByIdempotencyTx finds an earlier message with the same idempotency key
// for the same sender/recipient pair.
func (MessageRepo) ByIdempotencyTx(ctx context.Context, r Runner, toSessionID, fromSessionID, key string) (*SessionMessage, error) {
	if key == "" {
		return nil, ErrNotFound
	}
	return scanMessage(r.QueryRowContext(ctx, `SELECT `+messageColumns+` FROM session_messages
		WHERE to_session_id=? AND from_session_id=? AND idempotency_key=?`, toSessionID, fromSessionID, key))
}

// PendingForTx lists a session's undelivered messages in send order.
func (MessageRepo) PendingForTx(ctx context.Context, r Runner, toSessionID string) ([]*SessionMessage, error) {
	return queryMessages(ctx, r, `SELECT `+messageColumns+` FROM session_messages
		WHERE to_session_id=? AND state='pending' ORDER BY created_at, id`, toSessionID)
}

// MessageFilter narrows ListTx. Exactly one of ToSessionID/FromSessionID
// should be set; zero values of the rest do not filter.
type MessageFilter struct {
	ToSessionID   string
	FromSessionID string
	State         string
	Limit         int
}

// ListTx lists messages, newest first.
func (MessageRepo) ListTx(ctx context.Context, r Runner, f MessageFilter) ([]*SessionMessage, error) {
	q := `SELECT ` + messageColumns + ` FROM session_messages`
	var where []string
	var args []any
	if f.ToSessionID != "" {
		where = append(where, `to_session_id=?`)
		args = append(args, f.ToSessionID)
	}
	if f.FromSessionID != "" {
		where = append(where, `from_session_id=?`)
		args = append(args, f.FromSessionID)
	}
	if f.State != "" {
		where = append(where, `state=?`)
		args = append(args, f.State)
	}
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, ` AND `)
	}
	q += ` ORDER BY created_at DESC, id DESC`
	if f.Limit > 0 {
		q += ` LIMIT ?`
		args = append(args, f.Limit)
	}
	return queryMessages(ctx, r, q, args...)
}

// MarkDeliveredTx moves a pending message to delivered. It returns false
// (and changes nothing) when the message is no longer pending, which makes
// delivery idempotent: only the transaction that wins the update may
// append the conversation item.
func (MessageRepo) MarkDeliveredTx(ctx context.Context, r Runner, id, turnID, itemID string, at time.Time) (bool, error) {
	res, err := r.ExecContext(ctx, `UPDATE session_messages
		SET state='delivered', delivered_turn_id=?, item_id=?, delivered_at=?
		WHERE id=? AND state='pending'`, turnID, itemID, nano(at), id)
	if err != nil {
		return false, fmt.Errorf("sqlite: deliver message %s: %w", id, err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// MarkFailedTx moves a pending message to failed with a reason. It
// returns false when the message is no longer pending.
func (MessageRepo) MarkFailedTx(ctx context.Context, r Runner, id, reason string) (bool, error) {
	res, err := r.ExecContext(ctx, `UPDATE session_messages SET state='failed', failure=?
		WHERE id=? AND state='pending'`, reason, id)
	if err != nil {
		return false, fmt.Errorf("sqlite: fail message %s: %w", id, err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// SetOutcomeTx records what the sender of a message was told.
func (MessageRepo) SetOutcomeTx(ctx context.Context, r Runner, id, outcome, turnID string) error {
	_, err := r.ExecContext(ctx, `UPDATE session_messages SET outcome=?, outcome_turn_id=? WHERE id=?`, outcome, turnID, id)
	if err != nil {
		return fmt.Errorf("sqlite: message outcome %s: %w", id, err)
	}
	return nil
}

// PendingWakeCountTx counts a session's undelivered messages flagged
// wake.
func (MessageRepo) PendingWakeCountTx(ctx context.Context, r Runner, toSessionID string) (int, error) {
	var n int
	err := r.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_messages WHERE to_session_id=? AND state='pending' AND wake=1`, toSessionID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("sqlite: count wake messages: %w", err)
	}
	return n, nil
}

// PendingCountTx counts a session's undelivered messages.
func (MessageRepo) PendingCountTx(ctx context.Context, r Runner, toSessionID string) (int, error) {
	var n int
	err := r.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_messages WHERE to_session_id=? AND state='pending'`, toSessionID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("sqlite: count messages: %w", err)
	}
	return n, nil
}

// PendingCountsTx returns the undelivered-message count of every session
// that has any.
func (MessageRepo) PendingCountsTx(ctx context.Context, r Runner) (map[string]int, error) {
	rows, err := r.QueryContext(ctx, `SELECT to_session_id, COUNT(*) FROM session_messages WHERE state='pending' GROUP BY to_session_id`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: count messages: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// SessionsWithPendingWakeTx lists sessions that have pending messages
// flagged wake (recovery: start a turn for the idle ones).
func (MessageRepo) SessionsWithPendingWakeTx(ctx context.Context, r Runner) ([]string, error) {
	rows, err := r.QueryContext(ctx, `SELECT DISTINCT to_session_id FROM session_messages WHERE state='pending' AND wake=1 ORDER BY to_session_id`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: pending wake sessions: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DeleteBySessionTx removes every message to or from a session (session
// deletion). Rows addressed to the session also go through the foreign
// key cascade; this covers the sender side.
func (MessageRepo) DeleteBySessionTx(ctx context.Context, r Runner, sessionID string) error {
	_, err := r.ExecContext(ctx, `DELETE FROM session_messages WHERE to_session_id=? OR from_session_id=?`, sessionID, sessionID)
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func queryMessages(ctx context.Context, r Runner, q string, args ...any) ([]*SessionMessage, error) {
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list messages: %w", err)
	}
	defer rows.Close()
	var out []*SessionMessage
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func scanMessage(row interface{ Scan(...any) error }) (*SessionMessage, error) {
	var m SessionMessage
	var wake int
	var created int64
	var delivered sql.NullInt64
	err := row.Scan(&m.ID, &m.FromSessionID, &m.FromLabel, &m.ToSessionID, &m.Relation, &m.Body, &m.State, &wake,
		&m.IdempotencyKey, &m.Failure, &m.DeliveredTurnID, &m.ItemID, &m.Outcome, &m.OutcomeTurnID, &m.Hops, &created, &delivered)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan message: %w", err)
	}
	m.Wake = wake != 0
	m.CreatedAt = fromNano(created)
	if delivered.Valid {
		t := fromNano(delivered.Int64)
		m.DeliveredAt = &t
	}
	return &m, nil
}
