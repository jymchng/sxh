package application

import (
	"context"
	"fmt"

	"github.com/sxh-io/sxh/internal/domain/turn"
)

// Turn waiting state for interactions (questions and plan approvals,
// package internal/interactions). While a tool waits for a human the turn
// is WAITING_FOR_APPROVAL, as for a permission approval, and
// turn.status_changed carries the interaction kind as its reason.

// Reasons of turn.status_changed while an interaction holds the turn.
const (
	TurnWaitReasonQuestion = "question"
	TurnWaitReasonPlan     = "plan"
	// TurnWaitReasonElicitation: an MCP server asks the user for input
	// during a tool call (EXT-10).
	TurnWaitReasonElicitation = "elicitation"
)

type cmdTurnWaiting struct {
	turnID  string
	waiting bool
	reason  string
}

func (cmdTurnWaiting) Type() string { return "session/turn-waiting" }

func (c cmdTurnWaiting) run(ctx context.Context, a *sessionActor) (any, error) {
	tr, err := a.svc.repos.Turns.GetTx(ctx, a.svc.db.SQL(), c.turnID)
	if err != nil || tr.SessionID != a.sessID {
		return nil, nil // unknown turn: defensive no-op
	}
	from := tr.Status
	to := turn.Running
	if c.waiting {
		to = turn.WaitingForApproval
	}
	if err := tr.Transition(to); err != nil {
		return nil, nil // raced with cancel/finish or already there: serialized no-op
	}
	_, err = a.svc.events.Commit(ctx, tr.SessionID, func(tx *sqlTx) error {
		return a.svc.repos.Turns.UpdateTx(ctx, tx, tr)
	}, turnStatusChangedEvent(tr, from, c.reason))
	return nil, err
}

// SetTurnWaiting moves a RUNNING turn to WAITING_FOR_APPROVAL
// (waiting=true) or back to RUNNING, serialized with the session actor,
// emitting turn.status_changed with reason ("question" or "plan"). A turn
// that already left the window (cancelled, finished) is left alone.
func (s *Services) SetTurnWaiting(ctx context.Context, sessionID, turnID string, waiting bool, reason string) error {
	switch reason {
	case TurnWaitReasonQuestion, TurnWaitReasonPlan, TurnWaitReasonElicitation:
	default:
		return fmt.Errorf("application: unknown turn wait reason %q", reason)
	}
	_, err := s.askActor(ctx, sessionID, cmdTurnWaiting{turnID: turnID, waiting: waiting, reason: reason})
	return err
}
