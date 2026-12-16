package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/sxh-io/sxh/internal/domain/conversation"
)

// ItemRepo persists conversation items. Per-session sequence numbers are
// allocated inside the caller's transaction, so history order is total and
// stable across replays.
type ItemRepo struct{}

// AppendTx stores one item, allocating the next per-session sequence.
func (ItemRepo) AppendTx(ctx context.Context, r Runner, it *conversation.Item) error {
	if _, inTx := cachesOf(r); !inTx {
		// Outside a transaction the sequence and the insert are two
		// commits: another append may commit a higher sequence in
		// between, which the cached histories' "seq > newest read"
		// would miss (VisibleTx). The daemon always appends in one.
		defer historyChange(r)()
	}
	seq, err := nextSequence(ctx, r, "itm:"+it.SessionID)
	if err != nil {
		return err
	}
	it.Seq = seq
	_, err = r.ExecContext(ctx, `INSERT INTO conversation_items
		(id, session_id, turn_id, type, content, seq, created_at) VALUES(?,?,?,?,?,?,?)`,
		it.ID, it.SessionID, it.TurnID, string(it.Type), string(it.Content), it.Seq, nano(it.CreatedAt))
	if err != nil {
		return fmt.Errorf("sqlite: insert item %s: %w", it.ID, err)
	}
	markItem(r, it.SessionID, it.Seq) // PERF-DMN-14 write marks (marks.go)
	return nil
}

// GetTx loads one item.
func (ItemRepo) GetTx(ctx context.Context, r Runner, id string) (*conversation.Item, error) {
	row := r.QueryRowContext(ctx, `SELECT id, session_id, turn_id, type, content, seq, created_at
		FROM conversation_items WHERE id=?`, id)
	return scanItem(row)
}

// ListBySessionTx returns items in sequence order, optionally after a
// sequence cursor (exclusive) with a limit (0 = unlimited).
func (ItemRepo) ListBySessionTx(ctx context.Context, r Runner, sessionID string, afterSeq int64, limit int) ([]*conversation.Item, error) {
	q := `SELECT id, session_id, turn_id, type, content, seq, created_at
		FROM conversation_items WHERE session_id=? AND seq>? ORDER BY seq`
	args := []any{sessionID, afterSeq}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list items: %w", err)
	}
	defer rows.Close()
	var out []*conversation.Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// LatestSeqTx returns the newest conversation sequence for the session
// (0 when the session has no items yet).
func (ItemRepo) LatestSeqTx(ctx context.Context, r Runner, sessionID string) (int64, error) {
	var last sql.NullInt64
	err := r.QueryRowContext(ctx, `SELECT MAX(seq) FROM conversation_items WHERE session_id=?`, sessionID).Scan(&last)
	if err != nil {
		return 0, fmt.Errorf("sqlite: latest item seq: %w", err)
	}
	if !last.Valid {
		return 0, nil
	}
	return last.Int64, nil
}

// nextSequence allocates the next value of a per-scope monotonic counter.
// It must run inside the caller's transaction; SQLite's single-writer lock
// plus the busy timeout make the check-then-insert safe under concurrency.
func nextSequence(ctx context.Context, r Runner, scope string) (int64, error) {
	res, err := r.ExecContext(ctx, `UPDATE sequences SET last = last + 1 WHERE scope=?`, scope)
	if err != nil {
		return 0, fmt.Errorf("sqlite: bump sequence %s: %w", scope, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := r.ExecContext(ctx, `INSERT INTO sequences(scope, last) VALUES(?, 1)
			ON CONFLICT(scope) DO UPDATE SET last = last + 1`, scope); err != nil {
			return 0, fmt.Errorf("sqlite: init sequence %s: %w", scope, err)
		}
	}
	var seq int64
	if err := r.QueryRowContext(ctx, `SELECT last FROM sequences WHERE scope=?`, scope).Scan(&seq); err != nil {
		return 0, fmt.Errorf("sqlite: read sequence %s: %w", scope, err)
	}
	return seq, nil
}

func scanItem(rs rowScanner) (*conversation.Item, error) {
	var (
		it        conversation.Item
		typ       string
		createdAt int64
		content   string
	)
	err := rs.Scan(&it.ID, &it.SessionID, &it.TurnID, &typ, &content, &it.Seq, &createdAt)
	it.Content = json.RawMessage(content)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan item: %w", err)
	}
	it.Type = conversation.ItemType(typ)
	it.CreatedAt = fromNano(createdAt)
	return &it, nil
}
