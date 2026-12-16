package history

import (
	"context"

	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// History in pages (PERF-HIST-01, -02; features session_snapshot_tail
// and conversation_list_before): a client attaches with the newest items
// (Tail) and pages older ones in (Before) as it needs them, each page
// read through the (session_id, seq) index, so its cost is the page and
// not the history.
//
// Each page carries the turns and approvals its items need: the turns
// its items name, plus every turn created in the page's time window,
// and the approvals of those turns. The windows of successive pages
// meet (a page's window ends where the newer page's begins, at the
// creation time of the item the client passes as before_seq: the newer
// page's first_seq), the tail's window is open to the future and the
// oldest page's to the past, so the tail and every page before it
// together hold every turn and every approval of the session, as
// turn.list and permission.list list them.

// DefaultTailItems is the tail a client gets when it asks for one
// without a size (PRD-05: at least two screens).
const DefaultTailItems = 200

// Page is a window of a session's history.
type Page struct {
	// Items are in sequence order.
	Items []*sqlite.HistoryItem
	// Turns are newest first (turn.list's order); Approvals too
	// (permission.list's order).
	Turns     []*turn.Turn
	Approvals []*permission.Request
	// Total is the number of visible items of the session (Tail only).
	Total int64
	// HasMore reports older items before FirstSeq (the seq of the first
	// item; 0 when the page is empty): the next page is the one before
	// FirstSeq.
	HasMore  bool
	FirstSeq int64
}

// Tail returns the newest n visible items of a session (n < 0: all of
// them, with every turn and approval: what conversation.history,
// turn.list and permission.list return), with the turns and approvals
// they need, the pending approvals and the number of visible items.
func (m *Module) Tail(ctx context.Context, sessionID string, n int) (*Page, error) {
	db := m.svc.DB().SQL()
	limit := n
	if n < 0 {
		limit = 0
	}
	items, err := m.hist.ListBeforeTx(ctx, db, sessionID, 0, limit, false)
	if err != nil {
		return nil, err
	}
	p := &Page{Items: items, Total: int64(len(items))}
	if n >= 0 && len(items) == n {
		if p.Total, err = m.hist.CountTx(ctx, db, sessionID, false); err != nil {
			return nil, err
		}
	}
	if len(items) > 0 {
		p.FirstSeq = items[0].Seq
	}
	p.HasMore = p.Total > int64(len(items))
	if !p.HasMore {
		return p, m.allRecords(ctx, sessionID, p)
	}
	from := items[0].CreatedAt.UnixNano()
	if p.Turns, err = (sqlite.TurnRepo{}).ListWindowTx(ctx, db, sessionID, from, 0, turnIDs(items)); err != nil {
		return nil, err
	}
	return p, m.pageApprovals(ctx, sessionID, p, true)
}

// Before returns the limit items before seq before (limit <= 0: all of
// them), oldest first, with the turns and approvals they need. The
// client passes the first_seq of the newer page it holds.
func (m *Module) Before(ctx context.Context, sessionID string, before int64, limit int, includeRewound bool) (*Page, error) {
	db := m.svc.DB().SQL()
	items, err := m.hist.ListBeforeTx(ctx, db, sessionID, before, limit, includeRewound)
	if err != nil {
		return nil, err
	}
	p := &Page{Items: items}
	if len(items) > 0 {
		p.FirstSeq = items[0].Seq
		if p.HasMore, err = m.hist.AnyBeforeTx(ctx, db, sessionID, p.FirstSeq, includeRewound); err != nil {
			return nil, err
		}
	}
	var from int64
	if p.HasMore {
		from = items[0].CreatedAt.UnixNano()
	}
	to, ok, err := m.hist.CreatedAtFromTx(ctx, db, sessionID, before)
	if err != nil {
		return nil, err
	}
	if !ok {
		to = 0 // nothing at or after before: the window is open to the future
	}
	if to <= 0 && from <= 0 {
		return p, m.allRecords(ctx, sessionID, p)
	}
	if p.Turns, err = (sqlite.TurnRepo{}).ListWindowTx(ctx, db, sessionID, from, to, turnIDs(items)); err != nil {
		return nil, err
	}
	return p, m.pageApprovals(ctx, sessionID, p, false)
}

// allRecords sets every turn and approval of the session.
func (m *Module) allRecords(ctx context.Context, sessionID string, p *Page) error {
	var err error
	if p.Turns, err = m.svc.TurnList(ctx, sessionID, 0); err != nil {
		return err
	}
	p.Approvals, err = m.svc.ApprovalsList(ctx, sessionID, "")
	return err
}

// pageApprovals sets the approvals of the page's turns; the tail also
// gets the pending ones and those of no turn.
func (m *Module) pageApprovals(ctx context.Context, sessionID string, p *Page, tail bool) error {
	all, err := m.svc.ApprovalsList(ctx, sessionID, "")
	if err != nil {
		return err
	}
	in := make(map[string]bool, len(p.Turns))
	for _, t := range p.Turns {
		in[t.ID] = true
	}
	for _, a := range all {
		if in[a.TurnID] || (tail && (a.TurnID == "" || a.State == permission.Pending)) {
			p.Approvals = append(p.Approvals, a)
		}
	}
	return nil
}

// turnIDs lists the distinct turns of items.
func turnIDs(items []*sqlite.HistoryItem) []string {
	seen := map[string]bool{}
	var out []string
	for _, it := range items {
		if it.TurnID != "" && !seen[it.TurnID] {
			seen[it.TurnID] = true
			out = append(out, it.TurnID)
		}
	}
	return out
}
