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
	// Kind is text | task | notice | protocol ("" reads as text).
	Kind string
	// Summary is the sender's short label for previews.
	Summary string
	// InReplyTo is the id of the message this one answers.
	InReplyTo string
	// DeliveredRound is the model-call number, within DeliveredTurnID,
	// before which the message was injected (0 while undelivered).
	DeliveredRound int
	// ExpiresAt, when set, is when an undelivered message expires.
	ExpiresAt *time.Time
	// Notify is NotifyRequested when the sender asked for one idle
	// notice from the recipient and NotifySent once it was sent.
	Notify int
}

// Idle-notice states of a message (column notify_when_idle).
const (
	NotifyRequested = 1
	NotifySent      = 2
)

// Message states.
const (
	MessagePending   = "pending"
	MessageDelivered = "delivered"
	MessageFailed    = "failed"
	// MessageRefused: the send was refused (reason in Failure); the row
	// records the attempt in the recipient's inbox and is never delivered.
	MessageRefused = "refused"
	// MessageExpired: still undelivered at ExpiresAt.
	MessageExpired = "expired"
	// MessageCancelled: withdrawn while pending (session.cancel_message).
	MessageCancelled = "cancelled"
)

// MessageRepo persists inter-session messages. It is not part of Repos
// (repos.go is a shared file); construct it directly: sqlite.MessageRepo{}.
type MessageRepo struct{}

const messageColumns = `id, from_session_id, from_label, to_session_id, relation, body, state, wake,
	idempotency_key, failure, delivered_turn_id, item_id, outcome, outcome_turn_id, hops, created_at, delivered_at,
	kind, summary, in_reply_to, delivered_round, expires_at, notify_when_idle`

// InsertTx stores a new message.
func (MessageRepo) InsertTx(ctx context.Context, r Runner, m *SessionMessage) error {
	if m.State == "" {
		m.State = MessagePending
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now().UTC()
	}
	if m.Kind == "" {
		m.Kind = "text"
	}
	_, err := r.ExecContext(ctx, `INSERT INTO session_messages (`+messageColumns+`)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.FromSessionID, m.FromLabel, m.ToSessionID, m.Relation, m.Body, m.State, boolInt(m.Wake),
		m.IdempotencyKey, m.Failure, m.DeliveredTurnID, m.ItemID, m.Outcome, m.OutcomeTurnID, m.Hops, nano(m.CreatedAt), nullNano(m.DeliveredAt),
		m.Kind, m.Summary, m.InReplyTo, m.DeliveredRound, nullNano(m.ExpiresAt), m.Notify)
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
func (MessageRepo) MarkDeliveredTx(ctx context.Context, r Runner, id, turnID, itemID string, round int, at time.Time) (bool, error) {
	res, err := r.ExecContext(ctx, `UPDATE session_messages
		SET state='delivered', delivered_turn_id=?, item_id=?, delivered_round=?, delivered_at=?
		WHERE id=? AND state='pending'`, turnID, itemID, round, nano(at), id)
	if err != nil {
		return false, fmt.Errorf("sqlite: deliver message %s: %w", id, err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// MarkFailedTx moves a pending message to failed with a reason. It
// returns false when the message is no longer pending.
func (r0 MessageRepo) MarkFailedTx(ctx context.Context, r Runner, id, reason string) (bool, error) {
	return r0.MarkEndedTx(ctx, r, id, MessageFailed, reason)
}

// MarkEndedTx moves a pending message to a final undelivered state
// (failed, expired or cancelled) with a reason. It returns false when the
// message is no longer pending.
func (MessageRepo) MarkEndedTx(ctx context.Context, r Runner, id, state, reason string) (bool, error) {
	res, err := r.ExecContext(ctx, `UPDATE session_messages SET state=?, failure=?
		WHERE id=? AND state='pending'`, state, reason, id)
	if err != nil {
		return false, fmt.Errorf("sqlite: end message %s: %w", id, err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ExpiredDueTx lists pending messages whose expiry has passed, oldest
// first; toSessionID "" means every recipient.
func (MessageRepo) ExpiredDueTx(ctx context.Context, r Runner, toSessionID string, now time.Time) ([]*SessionMessage, error) {
	q := `SELECT ` + messageColumns + ` FROM session_messages WHERE state='pending' AND expires_at IS NOT NULL AND expires_at<=?`
	args := []any{nano(now)}
	if toSessionID != "" {
		q += ` AND to_session_id=?`
		args = append(args, toSessionID)
	}
	return queryMessages(ctx, r, q+` ORDER BY created_at, id`, args...)
}

// NotifyExpiredTx lists the messages whose sender asked for an idle
// notice before the given time and did not get one yet, in send order.
func (MessageRepo) NotifyExpiredTx(ctx context.Context, r Runner, before time.Time) ([]*SessionMessage, error) {
	return queryMessages(ctx, r, `SELECT `+messageColumns+` FROM session_messages
		WHERE notify_when_idle=1 AND created_at<=? ORDER BY created_at, id`, nano(before))
}

// PruneRefusedTx keeps the newest keep refused rows of a recipient.
func (MessageRepo) PruneRefusedTx(ctx context.Context, r Runner, toSessionID string, keep int) error {
	_, err := r.ExecContext(ctx, `DELETE FROM session_messages WHERE to_session_id=? AND state='refused' AND id NOT IN (
		SELECT id FROM session_messages WHERE to_session_id=? AND state='refused' ORDER BY created_at DESC, id DESC LIMIT ?)`,
		toSessionID, toSessionID, keep)
	if err != nil {
		return fmt.Errorf("sqlite: prune refused messages: %w", err)
	}
	return nil
}

// PairCountSinceTx counts the accepted messages (any state but refused)
// one sender stored for one recipient since a time (burst guard).
// fromLabel narrows client relays (fromSessionID ""), which share the
// empty sender id.
func (MessageRepo) PairCountSinceTx(ctx context.Context, r Runner, fromSessionID, fromLabel, toSessionID string, since time.Time) (int, error) {
	var n int
	err := r.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_messages
		WHERE from_session_id=? AND to_session_id=? AND state<>'refused' AND created_at>=?
		AND (?<>'' OR from_label=?)`, fromSessionID, toSessionID, nano(since), fromSessionID, fromLabel).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("sqlite: count pair messages: %w", err)
	}
	return n, nil
}

// PendingDuplicateTx finds a still-undelivered message with the same
// sender, recipient and text stored since a time (duplicate guard).
func (MessageRepo) PendingDuplicateTx(ctx context.Context, r Runner, fromSessionID, fromLabel, toSessionID, body string, since time.Time) (*SessionMessage, error) {
	return scanMessage(r.QueryRowContext(ctx, `SELECT `+messageColumns+` FROM session_messages
		WHERE from_session_id=? AND to_session_id=? AND state='pending' AND created_at>=? AND body=?
		AND (?<>'' OR from_label=?) ORDER BY created_at, id LIMIT 1`,
		fromSessionID, toSessionID, nano(since), body, fromSessionID, fromLabel))
}

// LastDeliveredToTx returns the message most recently delivered to a
// session (the default target of `@reply`).
func (MessageRepo) LastDeliveredToTx(ctx context.Context, r Runner, toSessionID string) (*SessionMessage, error) {
	return scanMessage(r.QueryRowContext(ctx, `SELECT `+messageColumns+` FROM session_messages
		WHERE to_session_id=? AND state='delivered' ORDER BY delivered_at DESC, created_at DESC, id DESC LIMIT 1`, toSessionID))
}

// NotifyDueTx lists the delivered messages of a recipient whose sender
// asked for an idle notice that was not sent yet, in send order.
func (MessageRepo) NotifyDueTx(ctx context.Context, r Runner, toSessionID string) ([]*SessionMessage, error) {
	return queryMessages(ctx, r, `SELECT `+messageColumns+` FROM session_messages
		WHERE to_session_id=? AND state='delivered' AND notify_when_idle=1 ORDER BY created_at, id`, toSessionID)
}

// MarkNotifiedTx records that the idle notice of a message was sent. It
// returns false when it was not (or no longer) requested.
func (MessageRepo) MarkNotifiedTx(ctx context.Context, r Runner, id string) (bool, error) {
	res, err := r.ExecContext(ctx, `UPDATE session_messages SET notify_when_idle=2 WHERE id=? AND notify_when_idle=1`, id)
	if err != nil {
		return false, fmt.Errorf("sqlite: notify message %s: %w", id, err)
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
	var delivered, expires sql.NullInt64
	err := row.Scan(&m.ID, &m.FromSessionID, &m.FromLabel, &m.ToSessionID, &m.Relation, &m.Body, &m.State, &wake,
		&m.IdempotencyKey, &m.Failure, &m.DeliveredTurnID, &m.ItemID, &m.Outcome, &m.OutcomeTurnID, &m.Hops, &created, &delivered,
		&m.Kind, &m.Summary, &m.InReplyTo, &m.DeliveredRound, &expires, &m.Notify)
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
	if expires.Valid {
		t := fromNano(expires.Int64)
		m.ExpiresAt = &t
	}
	return &m, nil
}
