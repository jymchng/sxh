package application

import (
	"context"
	"encoding/json"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Put back on interrupt (Claude Code 2.1.351, interrupt_requeue_taken_v1;
// live, docs/cc-parity/captures/cc-2.1.351/sdkctl/sdk3-rq3). A prompt
// sent while a turn works is taken into that turn at its next tool
// round (midturn.go). When the user stops the turn right then, believing
// the prompt still waited, Claude Code puts the prompt back in its
// queue instead of losing it with the stopped turn: the row the turn
// wrote for it leaves the conversation, so the model sees the prompt
// once, and the prompt runs next, in a turn of its own.
//
// The daemon cannot see what the sender believed: a client says so with
// turn.cancel {put_back: <queued turn id>}, naming the queued turn the
// running turn took (turn.queued_delivered). When that cancel ends the
// turn CANCELLED and the model has not answered since the delivery, the
// transaction that ends the turn hides the prompt's user_message item
// and inserts a new QUEUED turn with the prompt's input, ahead of the
// queue; turn.queued and turn.queued_put_back precede turn.cancelled.
// The new turn starts alone: the prompts queued behind it do not join
// it at its start (they may be taken mid-turn as by any turn). A prompt
// is put back at most once.

// FeatureQueueJoinedNamed advertises turn.started's joined (the queued
// turns whose prompts start the turn with it) and the one-text join of
// a print session's queued prompts (item field joined: "line").
const FeatureQueueJoinedNamed = "queue_joined_named"

// FeatureCancelPutBack advertises turn.cancel's put_back and the
// turn.queued_put_back event.
const FeatureCancelPutBack = "cancel_put_back"

// FeatureModelRequesting advertises the ephemeral model.requesting
// event.
const FeatureModelRequesting = "model_requesting"

// FeatureModelRequestingTook advertises took in model.requesting: the
// queued prompts the request is the first to carry.
const FeatureModelRequestingTook = "model_requesting_took"

// Turn metadata of a put-back.
const (
	// MetaPutBackFrom is, on the new queued turn, the queued turn whose
	// delivered prompt it carries.
	MetaPutBackFrom = "put_back_from"
	// MetaPutBackTo is, on the delivered queued turn, the turn that
	// carries its prompt now.
	MetaPutBackTo = "put_back_to"
)

// putBackKept are the item types that may follow the prompt in its turn
// and still mean the model has not answered it: what came with the
// prompt (a hook's context, notices) and the record of the stop.
var putBackKept = map[conversation.ItemType]bool{
	conversation.Context:   true,
	conversation.System:    true,
	conversation.APISystem: true,
}

// cancelPutBack is the put-back to apply with a CANCELLED transition.
type cancelPutBack struct {
	from   *turn.Turn // the delivered queued turn
	next   *turn.Turn // the new queued turn
	itemID string
	hideID string
}

func (s *Services) notePutBack(turnID, queuedTurnID string) {
	s.ext.cancelPutBack.Store(turnID, queuedTurnID)
}

func (s *Services) forgetPutBack(turnID string) { s.ext.cancelPutBack.Delete(turnID) }

// wasPutBack reports a queued turn that carries a prompt put back: it
// starts alone (drainQueue).
func wasPutBack(t *turn.Turn) bool { return t.Metadata[MetaPutBackFrom] != "" }

// planPutBack decides, before the transaction that ends tr with status,
// whether the prompt the cancelling client named goes back to the
// queue: tr ends CANCELLED, the named queued turn was delivered into it
// mid-turn and was not put back before, its user_message item is still
// in the conversation, and nothing a model produced (and no later
// prompt) follows it. Every ending turn forgets its mark.
func (a *sessionActor) planPutBack(ctx context.Context, tr *turn.Turn, status turn.Status) *cancelPutBack {
	if !status.Terminal() && status != turn.Interrupted {
		return nil
	}
	v, marked := a.svc.ext.cancelPutBack.LoadAndDelete(tr.ID)
	fromID, _ := v.(string)
	if !marked || fromID == "" || status != turn.Cancelled || tr.Kind() != turn.KindAgent {
		return nil
	}
	db := a.svc.db.SQL()
	from, err := a.svc.repos.Turns.GetTx(ctx, db, fromID)
	if err != nil || from.SessionID != a.sessID || from.Status != turn.Cancelled || from.Error != ErrDeliveredMidTurn ||
		from.Metadata["delivered_to"] != tr.ID || from.Metadata[MetaPutBackTo] != "" || wasPutBack(from) || !midTurnPrompt(from) {
		return nil
	}
	var hist sqlite.HistoryRepo
	first, _, ok, err := hist.TurnBoundsTx(ctx, db, a.sessID, tr.ID)
	if err != nil || !ok {
		return nil
	}
	items, err := hist.ListTx(ctx, db, a.sessID, first-1, 0, false)
	if err != nil {
		return nil
	}
	itemID := ""
	for _, it := range items {
		if itemID == "" {
			if it.TurnID != tr.ID || it.Type != conversation.UserMessage {
				continue
			}
			var c struct {
				QueuedTurnID string `json:"queued_turn_id"`
				Delivered    string `json:"delivered"`
			}
			if json.Unmarshal(it.Content, &c) == nil && c.QueuedTurnID == from.ID && c.Delivered == DeliveryMidTurn {
				itemID = it.ID
			}
			continue
		}
		if it.TurnID != tr.ID || !putBackKept[it.Type] {
			return nil // the model answered, or a later prompt followed
		}
	}
	if itemID == "" {
		return nil
	}
	next := turn.New(a.sessID, from.Input)
	for k, v := range from.Metadata {
		if k != "delivered_to" {
			next.Metadata[k] = v
		}
	}
	next.Metadata[MetaPutBackFrom] = from.ID
	// Ahead of the prompts queued since: the queue is ordered by
	// creation.
	next.CreatedAt = from.CreatedAt
	if next.Validate() != nil || next.Transition(turn.Queued) != nil {
		return nil
	}
	return &cancelPutBack{from: from, next: next, itemID: itemID, hideID: "putback_" + next.ID}
}

// applyTx hides the prompt's item and queues its new turn inside the
// finishing transaction.
func (d *cancelPutBack) applyTx(ctx context.Context, a *sessionActor, tx *sqlTx) error {
	var hist sqlite.HistoryRepo
	if _, err := hist.HideItemTx(ctx, tx, a.sessID, d.itemID, d.hideID, time.Now().UTC()); err != nil {
		return err
	}
	d.from.Metadata[MetaPutBackTo] = d.next.ID
	if err := a.svc.repos.Turns.UpdateTx(ctx, tx, d.from); err != nil {
		return err
	}
	return a.svc.repos.Turns.InsertTx(ctx, tx, d.next)
}

// events are the durable turn.queued of the new turn and the
// turn.queued_put_back of the move.
func (d *cancelPutBack) events(sessionID, turnID string) []Event {
	return []Event{
		evm(event.TurnQueued, map[string]any{
			"turn_id": d.next.ID, "session_id": sessionID, "position": 1, "source": d.next.Metadata[turn.MetaSource],
			MetaPutBackFrom: d.from.ID,
		}).WithRecord(turnRecord(d.next)),
		evm(event.TurnQueuedPutBack, map[string]any{
			"session_id": sessionID, "turn_id": turnID, "from_turn_id": d.from.ID, "queued_turn_id": d.next.ID,
			"item_id": d.itemID, "input": d.next.Input,
		}),
	}
}

// midTurnPrompt reports a turn that was a user's plain prompt (what
// midTurnEligible took), whatever its status now.
func midTurnPrompt(t *turn.Turn) bool {
	if t.Kind() != turn.KindAgent || isCommandTurn(t) {
		return false
	}
	src := t.Metadata[turn.MetaSource]
	return src == SourceUser || src == ""
}
