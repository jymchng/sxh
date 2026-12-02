package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/sxh-io/sxh/internal/domain/turn"
)

// TurnRepo persists turn aggregates.
type TurnRepo struct{}

// InsertTx stores a new turn.
func (TurnRepo) InsertTx(ctx context.Context, r Runner, t *turn.Turn) error {
	meta, _ := marshalJSONMap(t.Metadata)
	_, err := r.ExecContext(ctx, `INSERT INTO turns
		(id, session_id, input, status, result, error, execution_id, started_at, completed_at, created_at, updated_at, metadata)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.SessionID, t.Input, string(t.Status), t.Result, t.Error, t.ExecutionID,
		nullNano(t.StartedAt), nullNano(t.CompletedAt), nano(t.CreatedAt), nano(t.UpdatedAt), meta)
	if err != nil {
		return fmt.Errorf("sqlite: insert turn %s: %w", t.ID, err)
	}
	return nil
}

// GetTx loads one turn.
func (TurnRepo) GetTx(ctx context.Context, r Runner, id string) (*turn.Turn, error) {
	row := r.QueryRowContext(ctx, `SELECT id, session_id, input, status, result, error, execution_id, started_at, completed_at, created_at, updated_at, metadata
		FROM turns WHERE id=?`, id)
	return scanTurn(row)
}

// UpdateTx persists the mutable turn fields.
func (TurnRepo) UpdateTx(ctx context.Context, r Runner, t *turn.Turn) error {
	meta, _ := marshalJSONMap(t.Metadata)
	res, err := r.ExecContext(ctx, `UPDATE turns SET
		status=?, result=?, error=?, execution_id=?, started_at=?, completed_at=?, updated_at=?, metadata=?
		WHERE id=?`,
		string(t.Status), t.Result, t.Error, t.ExecutionID,
		nullNano(t.StartedAt), nullNano(t.CompletedAt), nano(t.UpdatedAt), meta, t.ID)
	if err != nil {
		return fmt.Errorf("sqlite: update turn %s: %w", t.ID, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListBySessionTx returns the session's turns, newest first.
func (TurnRepo) ListBySessionTx(ctx context.Context, r Runner, sessionID string, limit int) ([]*turn.Turn, error) {
	q := `SELECT id, session_id, input, status, result, error, execution_id, started_at, completed_at, created_at, updated_at, metadata
		FROM turns WHERE session_id=? ORDER BY created_at DESC`
	args := []any{sessionID}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	return scanTurns(ctx, r, q, args...)
}

// ActiveTx returns all turns in non-terminal states across sessions; used
// by startup recovery to find interrupted executions.
func (TurnRepo) ActiveTx(ctx context.Context, r Runner) ([]*turn.Turn, error) {
	q := `SELECT id, session_id, input, status, result, error, execution_id, started_at, completed_at, created_at, updated_at, metadata
		FROM turns WHERE status IN ('PENDING','RUNNING','WAITING_FOR_APPROVAL') ORDER BY created_at`
	return scanTurns(ctx, r, q)
}

// QueuedBySessionTx returns the session's QUEUED turns oldest first (the
// dequeue order).
func (TurnRepo) QueuedBySessionTx(ctx context.Context, r Runner, sessionID string) ([]*turn.Turn, error) {
	q := `SELECT id, session_id, input, status, result, error, execution_id, started_at, completed_at, created_at, updated_at, metadata
		FROM turns WHERE session_id=? AND status='QUEUED' ORDER BY created_at, rowid`
	return scanTurns(ctx, r, q, sessionID)
}

// SessionsWithQueuedTx lists the ids of sessions that have QUEUED turns.
func (TurnRepo) SessionsWithQueuedTx(ctx context.Context, r Runner) ([]string, error) {
	rows, err := r.QueryContext(ctx, `SELECT DISTINCT session_id FROM turns WHERE status='QUEUED'`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: queued sessions: %w", err)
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

func scanTurns(ctx context.Context, r Runner, q string, args ...any) ([]*turn.Turn, error) {
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list turns: %w", err)
	}
	defer rows.Close()
	var out []*turn.Turn
	for rows.Next() {
		t, err := scanTurn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func scanTurn(rs rowScanner) (*turn.Turn, error) {
	var (
		t                    turn.Turn
		status               string
		meta                 string
		started, done        sql.NullInt64
		createdAt, updatedAt int64
	)
	err := rs.Scan(&t.ID, &t.SessionID, &t.Input, &status, &t.Result, &t.Error, &t.ExecutionID,
		&started, &done, &createdAt, &updatedAt, &meta)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan turn: %w", err)
	}
	t.Status = turn.Status(status)
	t.StartedAt = timeFromNullNano(started)
	t.CompletedAt = timeFromNullNano(done)
	t.CreatedAt = fromNano(createdAt)
	t.UpdatedAt = fromNano(updatedAt)
	_ = json.Unmarshal([]byte(meta), &t.Metadata)
	if t.Metadata == nil {
		t.Metadata = map[string]string{}
	}
	return &t, nil
}
