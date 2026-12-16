package history

import (
	"context"

	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// Snapshot assembles the session.snapshot result: everything a
// reattaching client needs to paint before it subscribes from cursor.
// The cursor is read first, so events after it may repeat state the
// snapshot already holds (reducers are idempotent) but none is missed.
// Absent data is omitted, never invented.
func (m *Module) Snapshot(ctx context.Context, sessionID string) (map[string]any, error) {
	cursor, _, err := m.svc.EventsLatest(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	sess, err := m.svc.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"session": dto.FromSession(sess), "cursor": cursor}

	if sess.CurrentTurnID != "" {
		if cur, err := m.svc.TurnLookup(ctx, sess.CurrentTurnID); err == nil && cur.Status.Active() {
			out["active_turn"] = dto.FromTurn(cur)
			var tails []map[string]any
			for _, t := range m.tails.Running(sessionID) {
				if t.TurnID == cur.ID {
					tails = append(tails, tailDTO(t))
				}
			}
			if len(tails) > 0 {
				out["tool_tails"] = tails
			}
		}
	}
	queued, err := m.svc.TurnQueueList(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out["queued_turns"] = dto.FromTurns(queued)

	approvals, err := m.svc.ApprovalsList(ctx, sessionID, "PENDING")
	if err != nil {
		return nil, err
	}
	out["pending_approvals"] = dto.FromApprovals(approvals)

	if steers, err := m.svc.PendingSteers(ctx, sessionID); err == nil && len(steers) > 0 {
		list := make([]map[string]any, 0, len(steers))
		for _, in := range steers {
			list = append(list, map[string]any{
				"input_id": in.ID, "turn_id": in.TurnID, "input": in.Text, "created_at": in.CreatedAt,
			})
		}
		out["pending_steers"] = list
	}

	db := m.svc.DB().SQL()
	if last, err := m.hist.LatestVisibleSeqTx(ctx, db, sessionID); err == nil && last > 0 {
		out["last_seq"] = last
	}
	// The latest compaction through the (session_id, type, seq) index
	// (PERF-WIRE-07): the compaction items only, not the whole history.
	if comps, err := m.hist.VisibleOfTypesTx(ctx, db, sessionID, 0, string(ItemCompaction)); err == nil {
		if c, it, ok := LatestCompaction(comps); ok {
			out["latest_compaction"] = map[string]any{
				"item_id": it.ID, "from_seq": c.FromSeq, "through_seq": c.ThroughSeq, "automatic": c.Automatic,
			}
		}
	}

	// Other areas' fields (pending_interactions, latest_todos,
	// usage_totals, processes, ...).
	for k, v := range m.svc.SnapshotContributions(ctx, sessionID) {
		if _, taken := out[k]; !taken {
			out[k] = v
		}
	}
	return out, nil
}

// TailDTO renders a tool-output tail for the protocol.
func tailDTO(t Tail) map[string]any {
	out := map[string]any{
		"call_id": t.CallID, "turn_id": t.TurnID, "tool": t.Tool, "data": t.Data,
		"offset": t.Offset, "total": t.Total, "done": t.Done,
	}
	if len(t.Streams) > 0 {
		out["streams"] = t.Streams
	}
	return out
}

// TailDTO is the exported form used by the routes.
func TailDTO(t Tail) map[string]any { return tailDTO(t) }
