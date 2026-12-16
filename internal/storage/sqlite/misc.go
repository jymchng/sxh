package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
)

// ArtifactMeta is the durable metadata of one content-addressed artifact.
// Bytes live on the filesystem (managed by internal/artifacts); only the
// reference is stored here.
type ArtifactMeta struct {
	ID          string
	SessionID   string
	SHA256      string
	Size        int64
	ContentType string
	Path        string
	CreatedAt   time.Time
}

// ArtifactRepo persists artifact references.
type ArtifactRepo struct{}

// InsertTx stores artifact metadata.
func (ArtifactRepo) InsertTx(ctx context.Context, r Runner, a *ArtifactMeta) error {
	_, err := r.ExecContext(ctx, `INSERT INTO artifacts (id, session_id, sha256, size, content_type, path, created_at)
		VALUES(?,?,?,?,?,?,?)`,
		a.ID, a.SessionID, a.SHA256, a.Size, a.ContentType, a.Path, nano(a.CreatedAt))
	if err != nil {
		return fmt.Errorf("sqlite: insert artifact %s: %w", a.ID, err)
	}
	return nil
}

// GetTx loads one artifact.
func (ArtifactRepo) GetTx(ctx context.Context, r Runner, id string) (*ArtifactMeta, error) {
	row := r.QueryRowContext(ctx, `SELECT id, session_id, sha256, size, content_type, path, created_at
		FROM artifacts WHERE id=?`, id)
	return scanArtifact(row)
}

// GetBySHTx finds an artifact by content hash (deduplication).
func (ArtifactRepo) GetBySHTx(ctx context.Context, r Runner, sessionID, sha string) (*ArtifactMeta, error) {
	row := r.QueryRowContext(ctx, `SELECT id, session_id, sha256, size, content_type, path, created_at
		FROM artifacts WHERE session_id=? AND sha256=? ORDER BY created_at LIMIT 1`, sessionID, sha)
	return scanArtifact(row)
}

// ListBySessionTx lists a session's artifacts, newest first.
func (ArtifactRepo) ListBySessionTx(ctx context.Context, r Runner, sessionID string, limit int) ([]*ArtifactMeta, error) {
	q := `SELECT id, session_id, sha256, size, content_type, path, created_at
		FROM artifacts WHERE session_id=? ORDER BY created_at DESC`
	args := []any{sessionID}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list artifacts: %w", err)
	}
	defer rows.Close()
	var out []*ArtifactMeta
	for rows.Next() {
		a, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func scanArtifact(rs rowScanner) (*ArtifactMeta, error) {
	var (
		a         ArtifactMeta
		createdAt int64
	)
	err := rs.Scan(&a.ID, &a.SessionID, &a.SHA256, &a.Size, &a.ContentType, &a.Path, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan artifact: %w", err)
	}
	a.CreatedAt = fromNano(createdAt)
	return &a, nil
}

// Checkpoint is one durable agent-execution checkpoint.
type Checkpoint struct {
	ID        string
	SessionID string
	TurnID    string
	Stage     string
	State     string // JSON snapshot
	CreatedAt time.Time
}

// CheckpointRepo persists execution checkpoints.
type CheckpointRepo struct{}

// SaveTx stores a checkpoint.
func (CheckpointRepo) SaveTx(ctx context.Context, r Runner, c *Checkpoint) error {
	if c.ID == "" {
		c.ID = domain.NewCheckpointID()
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = now()
	}
	_, err := r.ExecContext(ctx, `INSERT INTO checkpoints (id, session_id, turn_id, stage, state, created_at)
		VALUES(?,?,?,?,?,?)`, c.ID, c.SessionID, c.TurnID, c.Stage, c.State, nano(c.CreatedAt))
	if err != nil {
		return fmt.Errorf("sqlite: save checkpoint %s: %w", c.ID, err)
	}
	if checkpointPruneDue(c.TurnID) {
		// PERF-DMN-16: a turn keeps its newest checkpoint and its
		// turn_limit one (all that is read of a turn's checkpoints);
		// older ones go every checkpointPruneEvery saves of the turn,
		// so a turn holds fewer than that many more.
		if _, err := r.ExecContext(ctx, `DELETE FROM checkpoints WHERE turn_id=? AND stage<>? AND rowid < (
			SELECT MAX(rowid) FROM checkpoints WHERE turn_id=?)`, c.TurnID, checkpointStageTurnLimit, c.TurnID); err != nil {
			return fmt.Errorf("sqlite: prune checkpoints of %s: %w", c.TurnID, err)
		}
	}
	return nil
}

// LatestForTurnTx returns the newest checkpoint of a turn.
func (CheckpointRepo) LatestForTurnTx(ctx context.Context, r Runner, turnID string) (*Checkpoint, error) {
	row := r.QueryRowContext(ctx, `SELECT id, session_id, turn_id, stage, state, created_at
		FROM checkpoints WHERE turn_id=? ORDER BY created_at DESC LIMIT 1`, turnID)
	return scanCheckpoint(row)
}

// ListForTurnTx returns all checkpoints of a turn, newest first.
func (CheckpointRepo) ListForTurnTx(ctx context.Context, r Runner, turnID string) ([]*Checkpoint, error) {
	rows, err := r.QueryContext(ctx, `SELECT id, session_id, turn_id, stage, state, created_at
		FROM checkpoints WHERE turn_id=? ORDER BY created_at DESC`, turnID)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list checkpoints: %w", err)
	}
	defer rows.Close()
	var out []*Checkpoint
	for rows.Next() {
		c, err := scanCheckpoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanCheckpoint(rs rowScanner) (*Checkpoint, error) {
	var (
		c         Checkpoint
		createdAt int64
	)
	err := rs.Scan(&c.ID, &c.SessionID, &c.TurnID, &c.Stage, &c.State, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan checkpoint: %w", err)
	}
	c.CreatedAt = fromNano(createdAt)
	return &c, nil
}

// IdempotencyRepo stores command results for exactly-once effects.
type IdempotencyRepo struct{}

// GetResultTx returns the stored result for (scope, key) if present and
// unexpired.
func (IdempotencyRepo) GetResultTx(ctx context.Context, r Runner, scope, key string) (string, bool, error) {
	var result string
	var expires int64
	err := r.QueryRowContext(ctx, `SELECT result, expires_at FROM idempotency_keys WHERE scope=? AND key=?`, scope, key).
		Scan(&result, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("sqlite: idempotency get: %w", err)
	}
	if expires <= nano(now()) {
		return "", false, nil
	}
	return result, true, nil
}

// PutTx stores an idempotency result in the caller's transaction so the
// command effect and its idempotency record commit atomically.
func (IdempotencyRepo) PutTx(ctx context.Context, r Runner, scope, key, result string, ttl time.Duration) error {
	if _, err := r.ExecContext(ctx, `INSERT INTO idempotency_keys (scope, key, result, created_at, expires_at)
		VALUES(?,?,?,?,?)
		ON CONFLICT(scope, key) DO UPDATE SET result=excluded.result, created_at=excluded.created_at, expires_at=excluded.expires_at`,
		scope, key, result, nano(now()), nano(now().Add(ttl))); err != nil {
		return fmt.Errorf("sqlite: idempotency put: %w", err)
	}
	return nil
}

// DeleteExpiredTx removes lapsed idempotency records (maintenance).
func (IdempotencyRepo) DeleteExpiredTx(ctx context.Context, r Runner) (int64, error) {
	res, err := r.ExecContext(ctx, `DELETE FROM idempotency_keys WHERE expires_at <= ?`, nano(now()))
	if err != nil {
		return 0, fmt.Errorf("sqlite: idempotency cleanup: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ActorRecord is the durable supervision record of one actor.
type ActorRecord struct {
	ID        string
	Kind      string
	State     string
	Restarts  int64
	LastError string
	UpdatedAt time.Time
}

// ActorRepo persists supervision records for inspection and recovery.
type ActorRepo struct{}

// UpsertTx stores or refreshes one actor record.
func (ActorRepo) UpsertTx(ctx context.Context, r Runner, rec *ActorRecord) error {
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = now()
	}
	_, err := r.ExecContext(ctx, `INSERT INTO actors (id, kind, state, restarts, last_error, updated_at)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, state=excluded.state,
			restarts=excluded.restarts, last_error=excluded.last_error, updated_at=excluded.updated_at`,
		rec.ID, rec.Kind, rec.State, rec.Restarts, rec.LastError, nano(rec.UpdatedAt))
	if err != nil {
		return fmt.Errorf("sqlite: upsert actor %s: %w", rec.ID, err)
	}
	return nil
}

// ListTx returns all actor records.
func (ActorRepo) ListTx(ctx context.Context, r Runner) ([]*ActorRecord, error) {
	rows, err := r.QueryContext(ctx, `SELECT id, kind, state, restarts, last_error, updated_at FROM actors ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list actors: %w", err)
	}
	defer rows.Close()
	var out []*ActorRecord
	for rows.Next() {
		var rec ActorRecord
		var updated int64
		if err := rows.Scan(&rec.ID, &rec.Kind, &rec.State, &rec.Restarts, &rec.LastError, &updated); err != nil {
			return nil, err
		}
		rec.UpdatedAt = fromNano(updated)
		out = append(out, &rec)
	}
	return out, rows.Err()
}

// DeleteTx removes an actor record.
func (ActorRepo) DeleteTx(ctx context.Context, r Runner, id string) error {
	_, err := r.ExecContext(ctx, `DELETE FROM actors WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("sqlite: delete actor %s: %w", id, err)
	}
	return nil
}
