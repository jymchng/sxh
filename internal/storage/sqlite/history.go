package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
)

// HistoryItem is a conversation item together with its rewind state.
type HistoryItem struct {
	conversation.Item
	// RewoundAt is set when a session.rewind soft-hid the item.
	RewoundAt *time.Time
	// RewindID names the rewind operation that hid the item.
	RewindID string
}

// HistoryRepo holds the history queries that know about rewind (migration
// 0006): visible-item listing, soft-hide and restore, turn boundaries and
// the verbatim item copy used by session.fork.
type HistoryRepo struct{}

const historyCols = `id, session_id, turn_id, type, content, seq, created_at, rewound_at, rewind_id`

// ListTx returns the session's items in sequence order after afterSeq
// (exclusive), limit 0 = unlimited. Rewound items are left out unless
// includeRewound is set.
func (HistoryRepo) ListTx(ctx context.Context, r Runner, sessionID string, afterSeq int64, limit int, includeRewound bool) ([]*HistoryItem, error) {
	q := `SELECT ` + historyCols + ` FROM conversation_items WHERE session_id=? AND seq>?`
	if !includeRewound {
		q += ` AND rewound_at IS NULL`
	}
	q += ` ORDER BY seq`
	args := []any{sessionID, afterSeq}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list history: %w", err)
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
	return out, rows.Err()
}

// VisibleOfTypesTx returns the session's non-rewound items of the given
// types after afterSeq (exclusive), in sequence order: what VisibleTx
// returns, filtered, read through the (session_id, type, seq) index
// (PERF-DMN-04, -06) instead of loading every item with its content.
func (HistoryRepo) VisibleOfTypesTx(ctx context.Context, r Runner, sessionID string, afterSeq int64, types ...string) ([]conversation.Item, error) {
	if len(types) == 0 {
		return nil, nil
	}
	q := `SELECT ` + historyCols + ` FROM conversation_items WHERE session_id=? AND type IN (?` +
		strings.Repeat(",?", len(types)-1) + `) AND seq>? AND rewound_at IS NULL ORDER BY seq`
	args := make([]any, 0, len(types)+2)
	args = append(args, sessionID)
	for _, t := range types {
		args = append(args, t)
	}
	args = append(args, afterSeq)
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list history by type: %w", err)
	}
	defer rows.Close()
	var out []conversation.Item
	for rows.Next() {
		it, err := scanHistoryItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it.Item)
	}
	return out, rows.Err()
}

// VisibleTx returns the session's non-rewound items in sequence order.
//
// Read through the pool, the history is kept in memory and only the
// items appended since the last read are fetched (PERF-DMN-07: every
// model call and every session.context read the whole history). Items
// commit in sequence order (write transactions are serialized and
// allocate the sequence inside), so "seq > newest read" finds every
// new item; any other change of existing items (rewind, unrewind,
// content rewrites, a deleted or copied session) bumps the history
// generation and the next read starts over. The caller gets its own
// slice (the items' contents are shared and never changed in place).
func (h HistoryRepo) VisibleTx(ctx context.Context, r Runner, sessionID string) ([]conversation.Item, error) {
	c, inTx := cachesOf(r)
	if c == nil || inTx {
		return h.visibleAfter(ctx, r, sessionID, 0, nil)
	}
	e, gen := c.cachedHistory(sessionID)
	var base []conversation.Item
	var after int64
	if e != nil {
		base, after = e.items, e.last
	}
	items, err := h.visibleAfter(ctx, r, sessionID, after, base)
	if err != nil {
		return nil, err
	}
	last := after
	if n := len(items); n > 0 && items[n-1].Seq > last {
		last = items[n-1].Seq
	}
	c.storeHistory(sessionID, &histEntry{items: items, last: last, gen: gen})
	return slices.Clone(items), nil
}

// visibleAfter appends the visible items after seq to a copy of base.
func (h HistoryRepo) visibleAfter(ctx context.Context, r Runner, sessionID string, after int64, base []conversation.Item) ([]conversation.Item, error) {
	rows, err := h.ListTx(ctx, r, sessionID, after, 0, false)
	if err != nil {
		return nil, err
	}
	out := make([]conversation.Item, 0, len(base)+len(rows))
	out = append(out, base...)
	for _, it := range rows {
		out = append(out, it.Item)
	}
	return out, nil
}

// RewoundIDsTx returns the ids of the session's rewound items.
func (HistoryRepo) RewoundIDsTx(ctx context.Context, r Runner, sessionID string) (map[string]bool, error) {
	rows, err := r.QueryContext(ctx, `SELECT id FROM conversation_items WHERE session_id=? AND rewound_at IS NOT NULL`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("sqlite: rewound ids: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// RewindTx soft-hides the session's visible items with seq > afterSeq and
// returns how many rows were hidden.
func (HistoryRepo) RewindTx(ctx context.Context, r Runner, sessionID string, afterSeq int64, rewindID string, at time.Time) (int64, error) {
	defer historyChange(r)()
	res, err := r.ExecContext(ctx, `UPDATE conversation_items SET rewound_at=?, rewind_id=?
		WHERE session_id=? AND seq>? AND rewound_at IS NULL`, nano(at), rewindID, sessionID, afterSeq)
	if err != nil {
		return 0, fmt.Errorf("sqlite: rewind items: %w", err)
	}
	return res.RowsAffected()
}

// HideItemTx soft-hides one item under rewindID and reports whether it
// was visible: a prompt a running turn had taken that goes back to the
// queue (turn.cancel put_back) leaves the conversation alone, the items
// after it stay.
func (HistoryRepo) HideItemTx(ctx context.Context, r Runner, sessionID, itemID, rewindID string, at time.Time) (bool, error) {
	defer historyChange(r)()
	res, err := r.ExecContext(ctx, `UPDATE conversation_items SET rewound_at=?, rewind_id=?
		WHERE session_id=? AND id=? AND rewound_at IS NULL`, nano(at), rewindID, sessionID, itemID)
	if err != nil {
		return false, fmt.Errorf("sqlite: hide item: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// UnrewindTx makes the items hidden by one rewind operation visible again
// and returns how many rows were restored.
func (HistoryRepo) UnrewindTx(ctx context.Context, r Runner, sessionID, rewindID string) (int64, error) {
	defer historyChange(r)()
	res, err := r.ExecContext(ctx, `UPDATE conversation_items SET rewound_at=NULL, rewind_id=''
		WHERE session_id=? AND rewind_id=? AND rewound_at IS NOT NULL`, sessionID, rewindID)
	if err != nil {
		return 0, fmt.Errorf("sqlite: unrewind items: %w", err)
	}
	return res.RowsAffected()
}

// Rewind summarises one rewind operation still present in the history.
type Rewind struct {
	ID      string
	At      time.Time
	FromSeq int64 // first hidden sequence
	Items   int64
}

// RewindsTx lists the rewind operations whose items are still hidden,
// newest first.
func (HistoryRepo) RewindsTx(ctx context.Context, r Runner, sessionID string) ([]Rewind, error) {
	rows, err := r.QueryContext(ctx, `SELECT rewind_id, MAX(rewound_at), MIN(seq), COUNT(*)
		FROM conversation_items WHERE session_id=? AND rewound_at IS NOT NULL
		GROUP BY rewind_id ORDER BY MAX(rewound_at) DESC`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list rewinds: %w", err)
	}
	defer rows.Close()
	var out []Rewind
	for rows.Next() {
		var (
			rw Rewind
			at int64
		)
		if err := rows.Scan(&rw.ID, &at, &rw.FromSeq, &rw.Items); err != nil {
			return nil, err
		}
		rw.At = fromNano(at)
		out = append(out, rw)
	}
	return out, rows.Err()
}

// TurnBoundsTx returns the first and last sequence of the turn's visible
// items. ok=false when the turn has no visible item.
func (HistoryRepo) TurnBoundsTx(ctx context.Context, r Runner, sessionID, turnID string) (first, last int64, ok bool, err error) {
	var lo, hi sql.NullInt64
	err = r.QueryRowContext(ctx, `SELECT MIN(seq), MAX(seq) FROM conversation_items
		WHERE session_id=? AND turn_id=? AND rewound_at IS NULL`, sessionID, turnID).Scan(&lo, &hi)
	if err != nil {
		return 0, 0, false, fmt.Errorf("sqlite: turn bounds: %w", err)
	}
	if !lo.Valid || !hi.Valid {
		return 0, 0, false, nil
	}
	return lo.Int64, hi.Int64, true, nil
}

// LatestVisibleSeqTx returns the newest visible item sequence (0 = none).
func (HistoryRepo) LatestVisibleSeqTx(ctx context.Context, r Runner, sessionID string) (int64, error) {
	var last sql.NullInt64
	err := r.QueryRowContext(ctx, `SELECT MAX(seq) FROM conversation_items
		WHERE session_id=? AND rewound_at IS NULL`, sessionID).Scan(&last)
	if err != nil {
		return 0, fmt.Errorf("sqlite: latest visible seq: %w", err)
	}
	return last.Int64, nil
}

// InsertCopyTx stores an item keeping its Seq (session.fork copies the
// source sequence numbers so compaction ranges stay valid). The caller
// must finish with SetItemSequenceTx.
func (HistoryRepo) InsertCopyTx(ctx context.Context, r Runner, it *conversation.Item) error {
	defer historyChange(r)()
	_, err := r.ExecContext(ctx, `INSERT INTO conversation_items
		(id, session_id, turn_id, type, content, seq, created_at) VALUES(?,?,?,?,?,?,?)`,
		it.ID, it.SessionID, it.TurnID, string(it.Type), string(it.Content), it.Seq, nano(it.CreatedAt))
	if err != nil {
		return fmt.Errorf("sqlite: copy item %s: %w", it.ID, err)
	}
	markItem(r, it.SessionID, it.Seq) // PERF-DMN-14 write marks (marks.go)
	return nil
}

// SetItemSequenceTx raises the session's item sequence counter to at
// least last, so the next appended item gets last+1.
func (HistoryRepo) SetItemSequenceTx(ctx context.Context, r Runner, sessionID string, last int64) error {
	_, err := r.ExecContext(ctx, `INSERT INTO sequences(scope, last) VALUES(?, ?)
		ON CONFLICT(scope) DO UPDATE SET last = MAX(last, excluded.last)`, "itm:"+sessionID, last)
	if err != nil {
		return fmt.Errorf("sqlite: set item sequence: %w", err)
	}
	return nil
}

func scanHistoryItem(rs rowScanner) (*HistoryItem, error) {
	var (
		it        HistoryItem
		typ       string
		createdAt int64
		content   string
		rewound   sql.NullInt64
	)
	if err := rs.Scan(&it.ID, &it.SessionID, &it.TurnID, &typ, &content, &it.Seq, &createdAt, &rewound, &it.RewindID); err != nil {
		return nil, fmt.Errorf("sqlite: scan history item: %w", err)
	}
	it.Content = json.RawMessage(content)
	it.Type = conversation.ItemType(typ)
	it.CreatedAt = fromNano(createdAt)
	it.RewoundAt = timeFromNullNano(rewound)
	return &it, nil
}

// LatestEventsTx returns the payloads (with their sequence) of the
// session's newest durable events of one type, newest first. Context
// accounting reads the last usage.recorded with it.
func (HistoryRepo) LatestEventsTx(ctx context.Context, r Runner, sessionID, typ string, limit int) ([]EventPayload, error) {
	if limit <= 0 {
		limit = 1
	}
	rows, err := r.QueryContext(ctx, `SELECT sequence, payload FROM events
		WHERE session_id=? AND type=? ORDER BY sequence DESC LIMIT ?`, sessionID, typ, limit)
	if err != nil {
		return nil, fmt.Errorf("sqlite: latest events: %w", err)
	}
	defer rows.Close()
	var out []EventPayload
	for rows.Next() {
		var (
			ep      EventPayload
			payload string
		)
		if err := rows.Scan(&ep.Sequence, &payload); err != nil {
			return nil, err
		}
		ep.Payload = json.RawMessage(payload)
		out = append(out, ep)
	}
	return out, rows.Err()
}

// EventPayload is one stored event's sequence and payload.
type EventPayload struct {
	Sequence int64
	Payload  json.RawMessage
}

// TurnItemBoundsTx returns the first and last sequence of every turn's
// visible items in the session.
func (HistoryRepo) TurnItemBoundsTx(ctx context.Context, r Runner, sessionID string) (map[string][2]int64, error) {
	rows, err := r.QueryContext(ctx, `SELECT turn_id, MIN(seq), MAX(seq) FROM conversation_items
		WHERE session_id=? AND rewound_at IS NULL GROUP BY turn_id`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("sqlite: turn item bounds: %w", err)
	}
	defer rows.Close()
	out := map[string][2]int64{}
	for rows.Next() {
		var (
			id     string
			lo, hi int64
		)
		if err := rows.Scan(&id, &lo, &hi); err != nil {
			return nil, err
		}
		out[id] = [2]int64{lo, hi}
	}
	return out, rows.Err()
}
