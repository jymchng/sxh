package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/turn"
)

// History paging (PERF-HIST-01, -02): the newest items of a session,
// and the items before a sequence, read through the (session_id, seq)
// index backwards, so the cost is the page, not the history.

// ListBeforeTx returns the session's last limit items with seq < before
// (before <= 0: no upper bound; limit <= 0: no limit), in sequence order.
// Rewound items are left out unless includeRewound is set.
func (HistoryRepo) ListBeforeTx(ctx context.Context, r Runner, sessionID string, before int64, limit int, includeRewound bool) ([]*HistoryItem, error) {
	q := `SELECT ` + historyCols + ` FROM conversation_items WHERE session_id=?`
	args := []any{sessionID}
	if before > 0 {
		q += ` AND seq<?`
		args = append(args, before)
	}
	if !includeRewound {
		q += ` AND rewound_at IS NULL`
	}
	q += ` ORDER BY seq DESC`
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list history before: %w", err)
	}
	defer rows.Close()
	var out []*HistoryItem
	for rows.Next() {
		it, err := scanHistoryItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.Reverse(out)
	return out, nil
}

// CountTx counts the session's items (rewound ones only with
// includeRewound), through the (session_id, rewound_at) index.
func (HistoryRepo) CountTx(ctx context.Context, r Runner, sessionID string, includeRewound bool) (int64, error) {
	q := `SELECT COUNT(*) FROM conversation_items WHERE session_id=?`
	if !includeRewound {
		q += ` AND rewound_at IS NULL`
	}
	var n int64
	if err := r.QueryRowContext(ctx, q, sessionID).Scan(&n); err != nil {
		return 0, fmt.Errorf("sqlite: count history: %w", err)
	}
	return n, nil
}

// AnyBeforeTx reports whether the session has an item with seq < before
// (rewound ones count only with includeRewound).
func (HistoryRepo) AnyBeforeTx(ctx context.Context, r Runner, sessionID string, before int64, includeRewound bool) (bool, error) {
	q := `SELECT 1 FROM conversation_items WHERE session_id=? AND seq<?`
	if !includeRewound {
		q += ` AND rewound_at IS NULL`
	}
	q += ` LIMIT 1`
	var one int
	err := r.QueryRowContext(ctx, q, sessionID, before).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("sqlite: history before: %w", err)
	}
	return true, nil
}

// CreatedAtFromTx returns the creation time (unix nanoseconds) of the
// session's first item with seq >= from, rewound or not; ok is false
// when there is none.
func (HistoryRepo) CreatedAtFromTx(ctx context.Context, r Runner, sessionID string, from int64) (int64, bool, error) {
	var at int64
	err := r.QueryRowContext(ctx, `SELECT created_at FROM conversation_items
		WHERE session_id=? AND seq>=? ORDER BY seq LIMIT 1`, sessionID, from).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("sqlite: item time: %w", err)
	}
	return at, true, nil
}

// ListWindowTx returns the session's turns created in [from, to) (unix
// nanoseconds; from <= 0: no lower bound, to <= 0: no upper bound) and
// the turns named in ids, newest first as ListBySessionTx.
func (TurnRepo) ListWindowTx(ctx context.Context, r Runner, sessionID string, from, to int64, ids []string) ([]*turn.Turn, error) {
	var conds []string
	args := []any{sessionID}
	var win []string
	if from > 0 {
		win = append(win, `created_at>=?`)
		args = append(args, from)
	}
	if to > 0 {
		win = append(win, `created_at<?`)
		args = append(args, to)
	}
	if len(win) == 0 {
		win = []string{`1`}
	}
	conds = append(conds, `(`+strings.Join(win, ` AND `)+`)`)
	if len(ids) > 0 {
		conds = append(conds, `id IN (?`+strings.Repeat(`,?`, len(ids)-1)+`)`)
		for _, id := range ids {
			args = append(args, id)
		}
	}
	q := `SELECT id, session_id, input, status, result, error, execution_id, started_at, completed_at, created_at, updated_at, metadata
		FROM turns WHERE session_id=? AND (` + strings.Join(conds, ` OR `) + `) ORDER BY created_at DESC`
	return scanTurns(ctx, r, q, args...)
}
