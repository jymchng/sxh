package application

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// A user turn cancelled before it produced anything leaves no trace in
// the conversation (Claude Code parity, owner decision 2026-12-03): its
// prompt is hidden the way session.rewind hides items, so the next
// model request does not see it, and the client puts the prompt back in
// its composer. The hide is a durable session.rewound with
// reason "cancelled_before_output" (position before, mode
// conversation), so session.unrewind can bring it back.

// ReasonCancelledBeforeOutput is the session.rewound reason of the drop.
const ReasonCancelledBeforeOutput = "cancelled_before_output"

// droppable item types: the prompt and what was added with it. Anything
// the model produced (text, reasoning, tool calls, plans, questions) or
// that came in while it ran (steering, messages) keeps the turn.
var droppable = map[conversation.ItemType]bool{
	conversation.UserMessage: true,
	conversation.Context:     true,
	conversation.System:      true,
}

// cancelledDrop is the hide to apply with a CANCELLED transition; nil
// when the turn keeps its items.
type cancelledDrop struct {
	boundary int64
	items    int64
	rewindID string
}

// planCancelledDrop decides, before the finishing transaction, whether
// the cancelled turn's items go. Only a user's agent turn whose visible
// items are all droppable and are the newest in the session qualifies.
func (a *sessionActor) planCancelledDrop(ctx context.Context, tr *turn.Turn, status turn.Status) *cancelledDrop {
	spoke := false
	if status.Terminal() {
		spoke = a.svc.events.takeOutput(tr.ID) // every ending turn forgets its mark
	}
	if status != turn.Cancelled || tr.Kind() != turn.KindAgent || tr.Metadata["source"] != SourceUser || spoke {
		return nil
	}
	var hist sqlite.HistoryRepo
	db := a.svc.db.SQL()
	first, _, ok, err := hist.TurnBoundsTx(ctx, db, a.sessID, tr.ID)
	if err != nil || !ok {
		return nil
	}
	after, err := hist.ListTx(ctx, db, a.sessID, first-1, 0, false)
	if err != nil || len(after) == 0 || after[0].Type != conversation.UserMessage {
		return nil
	}
	for _, it := range after {
		if it.TurnID != tr.ID || !droppable[it.Type] {
			return nil
		}
	}
	return &cancelledDrop{boundary: first - 1, items: int64(len(after)), rewindID: domain.NewID("rwd")}
}

// applyTx hides the items inside the finishing transaction.
func (d *cancelledDrop) applyTx(ctx context.Context, tx *sqlTx, sessionID string) error {
	var hist sqlite.HistoryRepo
	_, err := hist.RewindTx(ctx, tx, sessionID, d.boundary, d.rewindID, time.Now().UTC())
	return err
}

// event is the durable session.rewound of the drop.
func (d *cancelledDrop) event(sessionID, turnID string) Event {
	return evm(event.SessionRewound, map[string]any{
		"session_id": sessionID, "rewind_id": d.rewindID, "to_turn_id": turnID, "position": "before",
		"mode": "conversation", "boundary_seq": d.boundary, "items_hidden": d.items, "files": []any{},
		"not_restorable": []any{}, "forced": false, "by": "sxh-daemon", "reason": ReasonCancelledBeforeOutput,
	})
}

// noteOutput records that a turn streamed text, thinking or a tool call
// the user saw: such a turn keeps its prompt when cancelled even though
// the partial response was never stored.
func (e *EventService) noteOutput(typ string, payload map[string]any) {
	switch typ {
	case event.MessageDelta, event.AgentThinking, event.ToolStarted:
	default:
		return
	}
	if id, _ := payload["turn_id"].(string); id != "" {
		e.spoke.Store(id, true)
	}
}

// takeOutput reports (and forgets) whether the turn streamed output.
func (e *EventService) takeOutput(turnID string) bool {
	_, ok := e.spoke.LoadAndDelete(turnID)
	return ok
}
