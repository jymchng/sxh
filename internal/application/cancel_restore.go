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

// Cancel before output (COMP-32). Claude Code rewinds the conversation
// when the user interrupts a turn whose prompt got no answer yet, and
// puts the prompt back into its input (2.1.337: restoreMessageSync(…,
// "auto_restore_cancel") after hve; the names are unchanged in 2.1.341).
// It does so only when its prompt input is empty, which the daemon cannot
// see: a client that will put the prompt back says so with turn.cancel
// {restore_prompt: true}. The daemon then hides the turn's items in the
// transaction that ends the turn CANCELLED, as session.rewind hides
// items, and commits session.rewound {reason: "cancelled_before_output"}
// right after turn.cancelled. The next model request does not carry the
// prompt; session.unrewind brings it back.

// FeatureCancelDropsPrompt advertises turn.cancel's restore_prompt.
const FeatureCancelDropsPrompt = "cancel_drops_prompt"

// FeatureStopRecords advertises what a user's stop leaves in the
// conversation (Claude Code 2.1.351): the reply so far as an
// assistant_message, the interrupt context item, and a running tool's
// refusal (docs/protocol/turns.md §9.1).
const FeatureStopRecords = "stop_records"

// FeatureApprovalNotes advertises context items of source
// approval_note: the note given with a "Yes" to a tool call.
const FeatureApprovalNotes = "approval_notes"

// ReasonCancelledBeforeOutput is the session.rewound reason of the drop.
const ReasonCancelledBeforeOutput = "cancelled_before_output"

// CancelOptions shape a client's cancel of a turn.
type CancelOptions struct {
	// RestorePrompt: the client puts the turn's prompt back into its
	// input, so a turn that produced nothing is taken out of the
	// conversation.
	RestorePrompt bool
	// By is the client that cancels (session.rewound's "by").
	By string
	// PutBack names a queued turn the cancelled turn took mid-turn: its
	// prompt goes back to the queue when the model has not answered it
	// (cancel_putback.go).
	PutBack string
}

// restorable are the item types a turn may hold and still count as
// having produced nothing: its prompt and what came with it (a hook's
// context, system rows) and thinking. Claude Code's hve skips system,
// attachment, progress and meta rows and an assistant message without
// text or tool call; any text, tool call or later user input keeps the
// turn.
var restorable = map[conversation.ItemType]bool{
	conversation.UserMessage: true,
	conversation.Context:     true,
	conversation.System:      true,
	conversation.APISystem:   true,
	conversation.Reasoning:   true,
}

// cancelRestore is the hide to apply with a CANCELLED transition.
type cancelRestore struct {
	boundary int64
	items    int64
	rewindID string
	by       string
}

// noteCancelRestore records that the client cancelling turnID restores
// its prompt; forgetCancelRestore takes the mark back.
func (s *Services) noteCancelRestore(turnID, by string) {
	s.ext.cancelRestore.Store(turnID, by)
}

func (s *Services) forgetCancelRestore(turnID string) { s.ext.cancelRestore.Delete(turnID) }

// planCancelRestore decides, before the transaction that ends tr with
// status, whether the turn's items go: tr ends CANCELLED by a client
// that restores its prompt, it is a user's agent turn, its visible
// items are its prompt and nothing a model produced, no item of the
// session is newer, and no steering input waits behind it. Every ending
// turn forgets its mark.
func (a *sessionActor) planCancelRestore(ctx context.Context, tr *turn.Turn, status turn.Status) *cancelRestore {
	if !status.Terminal() && status != turn.Interrupted {
		return nil
	}
	by, marked := a.svc.ext.cancelRestore.LoadAndDelete(tr.ID)
	if !marked || status != turn.Cancelled || tr.Kind() != turn.KindAgent {
		return nil
	}
	if src := tr.Metadata[turn.MetaSource]; src != "" && src != SourceUser {
		return nil // a notice, a wake-up, a message: not the user's to edit
	}
	db := a.svc.db.SQL()
	if pending, err := inputRepo.PendingByTurnTx(ctx, db, tr.ID); err != nil || len(pending) > 0 {
		return nil
	}
	var hist sqlite.HistoryRepo
	first, _, ok, err := hist.TurnBoundsTx(ctx, db, a.sessID, tr.ID)
	if err != nil || !ok {
		return nil
	}
	after, err := hist.ListTx(ctx, db, a.sessID, first-1, 0, false)
	if err != nil {
		return nil
	}
	prompt := false
	for _, it := range after {
		if it.TurnID != tr.ID || !restorable[it.Type] {
			return nil
		}
		prompt = prompt || it.Type == conversation.UserMessage
	}
	if !prompt {
		return nil
	}
	who, _ := by.(string)
	return &cancelRestore{boundary: first - 1, items: int64(len(after)), rewindID: domain.NewID("rwd"), by: who}
}

// applyTx hides the items inside the finishing transaction.
func (d *cancelRestore) applyTx(ctx context.Context, tx *sqlTx, sessionID string) error {
	var hist sqlite.HistoryRepo
	_, err := hist.RewindTx(ctx, tx, sessionID, d.boundary, d.rewindID, time.Now().UTC())
	return err
}

// event is the durable session.rewound of the drop (the fields of a
// session.rewind, with the reason).
func (d *cancelRestore) event(sessionID, turnID string) Event {
	return evm(event.SessionRewound, map[string]any{
		"session_id": sessionID, "rewind_id": d.rewindID, "to_turn_id": turnID, "position": "before",
		"mode": "conversation", "boundary_seq": d.boundary, "items_hidden": d.items, "files": []any{},
		"not_restorable": []any{}, "forced": false, "by": d.by, "reason": ReasonCancelledBeforeOutput,
	})
}

// TurnInterruptWith is TurnInterrupt for a client's cancel with options.
func (s *Services) TurnInterruptWith(ctx context.Context, sessionID, turnID string, opts CancelOptions) (*turn.Turn, error) {
	if opts.PutBack != "" {
		s.notePutBack(turnID, opts.PutBack)
		tr, err := s.TurnInterrupt(ctx, sessionID, turnID)
		if err != nil || tr == nil || tr.Status.Terminal() {
			s.forgetPutBack(turnID) // ended (or never will by this cancel)
		}
		return tr, err
	}
	if !opts.RestorePrompt {
		return s.TurnInterrupt(ctx, sessionID, turnID)
	}
	s.noteCancelRestore(turnID, opts.By)
	tr, err := s.TurnInterrupt(ctx, sessionID, turnID)
	if err != nil || tr == nil || tr.Status.Terminal() {
		s.forgetCancelRestore(turnID) // ended (or never will by this cancel)
	}
	return tr, err
}
