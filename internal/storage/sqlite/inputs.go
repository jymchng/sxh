package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Outcomes of a steering input (pending_inputs.outcome).
const (
	InputSteered   = "steered"   // injected into the running turn
	InputQueued    = "queued"    // turn ended first; became a queued turn
	InputDiscarded = "discarded" // dropped (turn cancelled, session gone)
)

// PendingInput is one turn.steer input (migration 0007).
type PendingInput struct {
	ID         string
	SessionID  string
	TurnID     string
	Text       string
	CreatedBy  string
	CreatedAt  time.Time
	ConsumedAt *time.Time
	Outcome    string
	ItemID     string
	QueuedTurn string
}

// InputRepo persists steering inputs.
type InputRepo struct{}

const inputCols = `id, session_id, turn_id, text, created_by, created_at, consumed_at, outcome, item_id, queued_turn`

// InsertTx stores a new, unconsumed input.
func (InputRepo) InsertTx(ctx context.Context, r Runner, in *PendingInput) error {
	if in.CreatedAt.IsZero() {
		in.CreatedAt = now()
	}
	_, err := r.ExecContext(ctx, `INSERT INTO pending_inputs
		(id, session_id, turn_id, text, created_by, created_at) VALUES(?,?,?,?,?,?)`,
		in.ID, in.SessionID, in.TurnID, in.Text, in.CreatedBy, nano(in.CreatedAt))
	if err != nil {
		return fmt.Errorf("sqlite: insert pending input %s: %w", in.ID, err)
	}
	return nil
}

// GetTx loads one input.
func (InputRepo) GetTx(ctx context.Context, r Runner, id string) (*PendingInput, error) {
	return scanInput(r.QueryRowContext(ctx, `SELECT `+inputCols+` FROM pending_inputs WHERE id=?`, id))
}

// PendingByTurnTx returns the turn's unconsumed inputs, oldest first.
func (InputRepo) PendingByTurnTx(ctx context.Context, r Runner, turnID string) ([]*PendingInput, error) {
	return queryInputs(ctx, r, `SELECT `+inputCols+` FROM pending_inputs
		WHERE turn_id=? AND consumed_at IS NULL ORDER BY created_at, rowid`, turnID)
}

// PendingBySessionTx returns the session's unconsumed inputs, oldest first.
func (InputRepo) PendingBySessionTx(ctx context.Context, r Runner, sessionID string) ([]*PendingInput, error) {
	return queryInputs(ctx, r, `SELECT `+inputCols+` FROM pending_inputs
		WHERE session_id=? AND consumed_at IS NULL ORDER BY created_at, rowid`, sessionID)
}

// PendingTx returns every unconsumed input (startup recovery).
func (InputRepo) PendingTx(ctx context.Context, r Runner) ([]*PendingInput, error) {
	return queryInputs(ctx, r, `SELECT `+inputCols+` FROM pending_inputs
		WHERE consumed_at IS NULL ORDER BY created_at, rowid`)
}

// ConsumeTx marks an unconsumed input consumed with its outcome. It
// reports false when the row was already consumed (a concurrent drain).
func (InputRepo) ConsumeTx(ctx context.Context, r Runner, id, outcome, itemID, queuedTurn string, at time.Time) (bool, error) {
	res, err := r.ExecContext(ctx, `UPDATE pending_inputs SET consumed_at=?, outcome=?, item_id=?, queued_turn=?
		WHERE id=? AND consumed_at IS NULL`, nano(at), outcome, itemID, queuedTurn, id)
	if err != nil {
		return false, fmt.Errorf("sqlite: consume pending input %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func queryInputs(ctx context.Context, r Runner, q string, args ...any) ([]*PendingInput, error) {
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list pending inputs: %w", err)
	}
	defer rows.Close()
	var out []*PendingInput
	for rows.Next() {
		in, err := scanInput(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

func scanInput(rs rowScanner) (*PendingInput, error) {
	var (
		in       PendingInput
		created  int64
		consumed sql.NullInt64
	)
	err := rs.Scan(&in.ID, &in.SessionID, &in.TurnID, &in.Text, &in.CreatedBy, &created, &consumed,
		&in.Outcome, &in.ItemID, &in.QueuedTurn)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan pending input: %w", err)
	}
	in.CreatedAt = fromNano(created)
	in.ConsumedAt = timeFromNullNano(consumed)
	return &in, nil
}
