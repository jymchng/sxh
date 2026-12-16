package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Interaction states.
const (
	InteractionPending   = "PENDING"
	InteractionAnswered  = "ANSWERED"
	InteractionCancelled = "CANCELLED"
	InteractionExpired   = "EXPIRED"
)

// Interaction is one durable question or plan approval (migration 0004).
type Interaction struct {
	ID             string
	SessionID      string
	TurnID         string
	CallID         string
	Kind           string // question|plan
	Payload        json.RawMessage
	State          string
	Answer         json.RawMessage // empty until answered
	AnsweredBy     string
	Note           string // cancellation or expiry reason
	ItemID         string
	IdempotencyKey string
	CreatedAt      time.Time
	ResolvedAt     *time.Time
	ExpiresAt      *time.Time
}

// InteractionRepo persists interactions. Stateless: use InteractionRepo{}.
type InteractionRepo struct{}

const interactionCols = `id, session_id, turn_id, call_id, kind, payload, state, answer, answered_by, note, item_id, idempotency_key, created_at, resolved_at, expires_at`

// InsertTx stores a new interaction.
func (InteractionRepo) InsertTx(ctx context.Context, r Runner, in *Interaction) error {
	defer tablesWrite(r, tableInteractions)()
	_, err := r.ExecContext(ctx, `INSERT INTO interactions (`+interactionCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		in.ID, in.SessionID, in.TurnID, in.CallID, in.Kind, rawOr(in.Payload, "{}"), in.State,
		string(in.Answer), in.AnsweredBy, in.Note, in.ItemID, in.IdempotencyKey,
		nano(in.CreatedAt), nullNano(in.ResolvedAt), nullNano(in.ExpiresAt))
	if err != nil {
		return fmt.Errorf("sqlite: insert interaction %s: %w", in.ID, err)
	}
	return nil
}

// GetTx loads one interaction.
func (InteractionRepo) GetTx(ctx context.Context, r Runner, id string) (*Interaction, error) {
	return scanInteraction(r.QueryRowContext(ctx, `SELECT `+interactionCols+` FROM interactions WHERE id=?`, id))
}

// ResolveTx moves a PENDING interaction to its resolved state. It fails
// with ErrNotFound when the row is missing or no longer PENDING, so two
// concurrent resolutions cannot both succeed.
func (InteractionRepo) ResolveTx(ctx context.Context, r Runner, in *Interaction) error {
	defer tablesWrite(r, tableInteractions)()
	res, err := r.ExecContext(ctx, `UPDATE interactions SET state=?, answer=?, answered_by=?, note=?, idempotency_key=?, resolved_at=?
		WHERE id=? AND state='PENDING'`,
		in.State, string(in.Answer), in.AnsweredBy, in.Note, in.IdempotencyKey, nullNano(in.ResolvedAt), in.ID)
	if err != nil {
		return fmt.Errorf("sqlite: resolve interaction %s: %w", in.ID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListTx lists interactions, newest first, optionally filtered by session
// and state ("" = any).
//
// A session's list read through the pool is kept in memory until the
// next write of the table (PERF-DMN-03: the session sockets poll it).
func (InteractionRepo) ListTx(ctx context.Context, r Runner, sessionID, state string) ([]*Interaction, error) {
	if sessionID == "" {
		return listInteractions(ctx, r, sessionID, state)
	}
	key := sessionID + "\x00" + state
	c, v, gen, ok := cachedList(r, tableInteractions, key)
	if ok {
		return cloneInteractions(v.([]*Interaction)), nil
	}
	out, err := listInteractions(ctx, r, sessionID, state)
	if err == nil && c != nil {
		c.storeList(tableInteractions, key, len(out), cloneInteractions(out), gen)
	}
	return out, err
}

func cloneInteractions(in []*Interaction) []*Interaction {
	if in == nil {
		return nil
	}
	out := make([]*Interaction, len(in))
	for i, x := range in {
		cp := *x
		cp.Payload = slices.Clone(x.Payload)
		cp.Answer = slices.Clone(x.Answer)
		if x.ResolvedAt != nil {
			t := *x.ResolvedAt
			cp.ResolvedAt = &t
		}
		if x.ExpiresAt != nil {
			t := *x.ExpiresAt
			cp.ExpiresAt = &t
		}
		out[i] = &cp
	}
	return out
}

func listInteractions(ctx context.Context, r Runner, sessionID, state string) ([]*Interaction, error) {
	q := `SELECT ` + interactionCols + ` FROM interactions WHERE 1=1`
	var args []any
	if sessionID != "" {
		q += ` AND session_id=?`
		args = append(args, sessionID)
	}
	if state != "" {
		q += ` AND state=?`
		args = append(args, state)
	}
	q += ` ORDER BY created_at DESC, id DESC`
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list interactions: %w", err)
	}
	defer rows.Close()
	var out []*Interaction
	for rows.Next() {
		in, err := scanInteraction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// SetItemContentTx rewrites the content of a conversation item. It exists
// for question and plan items, whose content is completed with the answer
// when their interaction resolves.
func (InteractionRepo) SetItemContentTx(ctx context.Context, r Runner, itemID string, content json.RawMessage) error {
	if !json.Valid(content) {
		return fmt.Errorf("sqlite: item content must be valid JSON")
	}
	defer historyChange(r)()
	_, err := r.ExecContext(ctx, `UPDATE conversation_items SET content=? WHERE id=?`, string(content), itemID)
	if err != nil {
		return fmt.Errorf("sqlite: update item %s: %w", itemID, err)
	}
	return nil
}

func scanInteraction(rs rowScanner) (*Interaction, error) {
	var (
		in              Interaction
		payload, answer string
		created         int64
		resolved, exp   sql.NullInt64
	)
	err := rs.Scan(&in.ID, &in.SessionID, &in.TurnID, &in.CallID, &in.Kind, &payload, &in.State, &answer,
		&in.AnsweredBy, &in.Note, &in.ItemID, &in.IdempotencyKey, &created, &resolved, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan interaction: %w", err)
	}
	in.Payload = json.RawMessage(payload)
	if answer != "" {
		in.Answer = json.RawMessage(answer)
	}
	in.CreatedAt = fromNano(created)
	in.ResolvedAt = timeFromNullNano(resolved)
	in.ExpiresAt = timeFromNullNano(exp)
	return &in, nil
}
