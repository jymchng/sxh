package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Post states of a snapshot (file_snapshots.post_state).
const (
	PostUnknown = ""       // the tool never reported back (crash, cancel)
	PostFile    = "file"   // a regular file with post_sha256
	PostAbsent  = "absent" // the path did not exist after the call
)

// FileSnapshot is the pre-image of one path taken before a write tool ran
// (migration 0006).
type FileSnapshot struct {
	ID         string
	SessionID  string
	TurnID     string
	CallID     string
	Tool       string
	Path       string // workspace-relative, slash separated
	Existed    bool
	ArtifactID string
	SHA256     string
	Size       int64
	Mode       uint32
	// Skipped is non-empty when no pre-image could be kept (too_large,
	// not_regular, unreadable); such a path cannot be restored.
	Skipped    string
	PostState  string
	PostSHA256 string
	// ItemSeq is the session's newest conversation sequence when the
	// snapshot was taken; a rewind to boundary B restores rows with
	// ItemSeq > B.
	ItemSeq    int64
	RestoredAt *time.Time
	RewindID   string
	CreatedAt  time.Time
}

// SnapshotRepo persists file snapshots.
type SnapshotRepo struct{}

const snapshotCols = `id, session_id, turn_id, call_id, tool, path, existed, artifact_id, sha256, size, mode,
	skipped, post_state, post_sha256, item_seq, restored_at, rewind_id, created_at`

// InsertTx stores a snapshot row.
func (SnapshotRepo) InsertTx(ctx context.Context, r Runner, s *FileSnapshot) error {
	if s.CreatedAt.IsZero() {
		s.CreatedAt = now()
	}
	_, err := r.ExecContext(ctx, `INSERT INTO file_snapshots
		(id, session_id, turn_id, call_id, tool, path, existed, artifact_id, sha256, size, mode,
		 skipped, post_state, post_sha256, item_seq, created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		s.ID, s.SessionID, s.TurnID, s.CallID, s.Tool, s.Path, boolInt(s.Existed), s.ArtifactID, s.SHA256,
		s.Size, int64(s.Mode), s.Skipped, s.PostState, s.PostSHA256, s.ItemSeq, nano(s.CreatedAt))
	if err != nil {
		return fmt.Errorf("sqlite: insert file snapshot %s: %w", s.ID, err)
	}
	markSnapshot(r, s.SessionID)
	return nil
}

// SetPostTx records the state of the path right after the tool ran.
func (SnapshotRepo) SetPostTx(ctx context.Context, r Runner, id, state, sha string) error {
	_, err := r.ExecContext(ctx, `UPDATE file_snapshots SET post_state=?, post_sha256=? WHERE id=?`, state, sha, id)
	if err != nil {
		return fmt.Errorf("sqlite: set snapshot post state %s: %w", id, err)
	}
	return nil
}

// DeleteTx removes snapshot rows (the rows of a tool call that never
// ran). The stored pre-image artifacts are shared by hash and stay.
func (SnapshotRepo) DeleteTx(ctx context.Context, r Runner, ids []string) error {
	for _, id := range ids {
		if _, err := r.ExecContext(ctx, `DELETE FROM file_snapshots WHERE id=?`, id); err != nil {
			return fmt.Errorf("sqlite: delete file snapshot %s: %w", id, err)
		}
	}
	return nil
}

// GetTx loads one snapshot.
func (SnapshotRepo) GetTx(ctx context.Context, r Runner, id string) (*FileSnapshot, error) {
	return scanSnapshot(r.QueryRowContext(ctx, `SELECT `+snapshotCols+` FROM file_snapshots WHERE id=?`, id))
}

// ListAfterSeqTx returns the session's unconsumed snapshots with
// item_seq > afterSeq in capture order (afterSeq < 0 lists all of them).
func (SnapshotRepo) ListAfterSeqTx(ctx context.Context, r Runner, sessionID string, afterSeq int64) ([]*FileSnapshot, error) {
	return querySnapshots(ctx, r, `SELECT `+snapshotCols+` FROM file_snapshots
		WHERE session_id=? AND item_seq>? AND restored_at IS NULL ORDER BY created_at, rowid`, sessionID, afterSeq)
}

// ListBySessionTx returns every snapshot of the session in capture order,
// including consumed ones.
func (SnapshotRepo) ListBySessionTx(ctx context.Context, r Runner, sessionID string) ([]*FileSnapshot, error) {
	return querySnapshots(ctx, r, `SELECT `+snapshotCols+` FROM file_snapshots
		WHERE session_id=? ORDER BY created_at, rowid`, sessionID)
}

// ListByTurnTx returns the turn's snapshots in capture order.
func (SnapshotRepo) ListByTurnTx(ctx context.Context, r Runner, turnID string) ([]*FileSnapshot, error) {
	return querySnapshots(ctx, r, `SELECT `+snapshotCols+` FROM file_snapshots
		WHERE turn_id=? ORDER BY created_at, rowid`, turnID)
}

// LatestForPathTx returns the newest unconsumed snapshot of a path.
func (SnapshotRepo) LatestForPathTx(ctx context.Context, r Runner, sessionID, path string) (*FileSnapshot, error) {
	return scanSnapshot(r.QueryRowContext(ctx, `SELECT `+snapshotCols+` FROM file_snapshots
		WHERE session_id=? AND path=? AND restored_at IS NULL ORDER BY created_at DESC, rowid DESC LIMIT 1`, sessionID, path))
}

// MarkRestoredTx marks snapshots consumed by a rewind operation.
func (SnapshotRepo) MarkRestoredTx(ctx context.Context, r Runner, ids []string, rewindID string, at time.Time) error {
	for _, id := range ids {
		if _, err := r.ExecContext(ctx, `UPDATE file_snapshots SET restored_at=?, rewind_id=?
			WHERE id=? AND restored_at IS NULL`, nano(at), rewindID, id); err != nil {
			return fmt.Errorf("sqlite: mark snapshot %s restored: %w", id, err)
		}
	}
	return nil
}

// CountBySessionTx counts the session's snapshot rows.
func (SnapshotRepo) CountBySessionTx(ctx context.Context, r Runner, sessionID string) (int64, error) {
	var n int64
	err := r.QueryRowContext(ctx, `SELECT COUNT(*) FROM file_snapshots WHERE session_id=?`, sessionID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("sqlite: count snapshots: %w", err)
	}
	return n, nil
}

// PruneTx deletes the session's oldest snapshot rows beyond keep and
// returns how many were removed. Artifact bytes are left in the store
// (they are content-addressed and may be shared).
func (SnapshotRepo) PruneTx(ctx context.Context, r Runner, sessionID string, keep int) (int64, error) {
	if keep <= 0 {
		return 0, nil
	}
	res, err := r.ExecContext(ctx, `DELETE FROM file_snapshots WHERE session_id=? AND rowid NOT IN (
		SELECT rowid FROM file_snapshots WHERE session_id=? ORDER BY created_at DESC, rowid DESC LIMIT ?)`,
		sessionID, sessionID, keep)
	if err != nil {
		return 0, fmt.Errorf("sqlite: prune snapshots: %w", err)
	}
	return res.RowsAffected()
}

// PruneCheckpointsTx keeps the snapshot rows of the session's newest
// keep turns and deletes those of older turns, returning how many rows
// were removed. A turn is a checkpoint in Claude Code's sense: it makes
// one per prompt and keeps the newest 100 of a session. Rows whose turn
// is not stored are left alone.
func (SnapshotRepo) PruneCheckpointsTx(ctx context.Context, r Runner, sessionID string, keep int) (int64, error) {
	if keep <= 0 {
		return 0, nil
	}
	res, err := r.ExecContext(ctx, `DELETE FROM file_snapshots WHERE session_id=? AND turn_id IN (
		SELECT id FROM turns WHERE session_id=? ORDER BY created_at DESC, rowid DESC LIMIT -1 OFFSET ?)`,
		sessionID, sessionID, keep)
	if err != nil {
		return 0, fmt.Errorf("sqlite: prune checkpoints: %w", err)
	}
	return res.RowsAffected()
}

func querySnapshots(ctx context.Context, r Runner, q string, args ...any) ([]*FileSnapshot, error) {
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list file snapshots: %w", err)
	}
	defer rows.Close()
	var out []*FileSnapshot
	for rows.Next() {
		s, err := scanSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func scanSnapshot(rs rowScanner) (*FileSnapshot, error) {
	var (
		s        FileSnapshot
		existed  int64
		mode     int64
		restored sql.NullInt64
		created  int64
	)
	err := rs.Scan(&s.ID, &s.SessionID, &s.TurnID, &s.CallID, &s.Tool, &s.Path, &existed, &s.ArtifactID, &s.SHA256,
		&s.Size, &mode, &s.Skipped, &s.PostState, &s.PostSHA256, &s.ItemSeq, &restored, &s.RewindID, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan file snapshot: %w", err)
	}
	s.Existed = existed != 0
	s.Mode = uint32(mode)
	s.RestoredAt = timeFromNullNano(restored)
	s.CreatedAt = fromNano(created)
	return &s, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
