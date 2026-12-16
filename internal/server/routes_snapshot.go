package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// session.snapshot (BE-B, D24): the state a reattaching client paints
// before subscribing from the returned cursor. See
// docs/protocol/history.md §7.
//
// With tail_items (feature session_snapshot_tail, PERF-WIRE-16,
// PERF-HIST-01) it is the one attach call: the answer also holds the
// newest items, the turns and approvals they need, items_total,
// has_more and first_seq (the before_seq of the next older page,
// conversation.list, feature conversation_list_before). Without it the
// answer is unchanged.

// Features of the paged history.
const (
	FeatureSnapshotTail = "session_snapshot_tail"
	FeatureListBefore   = "conversation_list_before"
)

func init() {
	RegisterRoutes("snapshot", snapshotRoutes)
	RegisterFeatures("session_snapshot", FeatureSnapshotTail, FeatureListBefore)
}

func snapshotRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.SessionSnapshot, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				// TailItems: > 0 the newest N items, < 0 every item
				// (with every turn and approval), 0 or absent: no items
				// (the answer of older daemons).
				TailItems int `json:"tail_items"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			m, e := historyModule(s)
			if e != nil {
				return nil, e
			}
			// The cursor is read first (Snapshot), so the records read
			// after it are at least as new: events after the cursor may
			// repeat them (reducers are idempotent), none is missed.
			out, err := m.Snapshot(ctx, p.SessionID)
			if err != nil {
				return nil, historyErr(err)
			}
			if p.TailItems == 0 {
				return out, nil
			}
			page, err := m.Tail(ctx, p.SessionID, p.TailItems)
			if err != nil {
				return nil, historyErr(err)
			}
			s.pageFields(ctx, out, page)
			out["items_total"] = page.Total
			// The session in session.get's form (with its socket), so
			// the snapshot replaces session.get at attach.
			if sd, ok := out["session"].(*dto.Session); ok && sd != nil {
				sd.SocketPath = s.socks.Path(sd.ID)
			}
			return out, nil
		}},
	}
}

// pageFields adds a history page to an answer: items (in the
// conversation.list form), turns (turn.list's), approvals
// (permission.list's), has_more and first_seq.
func (s *Server) pageFields(ctx context.Context, out map[string]any, p *history.Page) {
	out["items"] = historyItems(p.Items)
	out["turns"] = dto.FromTurns(p.Turns)
	approvals := make([]*dto.ApprovalView, 0, len(p.Approvals))
	for _, a := range p.Approvals {
		approvals = append(approvals, approvalView(a, s.app.ApprovalDetail(ctx, a.ID)))
	}
	out["approvals"] = approvals
	out["has_more"] = p.HasMore
	out["first_seq"] = p.FirstSeq
}

// conversationListBefore is conversation.list {before_seq} (PERF-HIST-02).
func (s *Server) conversationListBefore(ctx context.Context, sessionID string, before int64, limit int, includeRewound bool) (any, *jsonrpc.Error) {
	m, e := historyModule(s)
	if e != nil {
		return nil, e
	}
	page, err := m.Before(ctx, sessionID, before, limit, includeRewound)
	if err != nil {
		return nil, historyErr(err)
	}
	out := map[string]any{}
	s.pageFields(ctx, out, page)
	return out, nil
}
