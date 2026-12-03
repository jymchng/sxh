package application

import (
	"context"
	"fmt"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// ReasonTerminated is the cancellation reason of turns ended by
// session.terminate.
const ReasonTerminated = "terminated"

// TerminateResult is the answer of session.terminate.
type TerminateResult struct {
	SessionID string `json:"session_id"`
	// Terminated is false when the session was already closed.
	Terminated bool   `json:"terminated"`
	Status     string `json:"status"`
	// CancelledTurns counts the running and queued turns cancelled;
	// Children lists the subagent descendants terminated with it.
	CancelledTurns int      `json:"cancelled_turns"`
	Children       []string `json:"children"`
}

// SessionTerminate stops a session for good (HUB-12): its running turn is
// cancelled, its queued turns are dropped, its subagent descendants are
// terminated, and the session moves to COMPLETED, which takes no further
// turns or messages. A session.terminated event follows the status
// change; the procs, scheduler, goals and agents modules then stop the
// session's processes and monitors, delete its schedules, clear its goal
// and fail its undelivered inbound messages. History is kept, and the
// session stays listed until it is archived.
func (s *Services) SessionTerminate(ctx context.Context, sessionID, clientID string) (*TerminateResult, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.Status == session.Archived {
		return nil, fmt.Errorf("%w: session %s is archived", ErrConflict, sessionID)
	}
	res := &TerminateResult{SessionID: sessionID, Status: sess.Status.String(), Children: []string{}}
	if sess.Status == session.Completed || sess.Status == session.Failed {
		return res, nil
	}
	// The session closes first, so a child's completion notice is
	// refused instead of starting a new turn in it.
	out, err := s.askActor(ctx, sessionID, cmdTerminate{clientID: clientID})
	if err != nil {
		return nil, err
	}
	n, _ := out.(int)
	res.Terminated, res.CancelledTurns, res.Status = true, n, session.Completed.String()
	kids, err := s.repos.Sessions.ListFilteredTx(ctx, s.db.SQL(), sqlite.SessionFilter{ParentSessionID: sessionID, Kind: string(session.KindSubagent)})
	if err != nil {
		return nil, err
	}
	for _, k := range kids {
		if m := s.Agents(); m != nil {
			_, _, _ = m.Cancel(ctx, k.ID) // recorded as a human stop
		}
		sub, err := s.SessionTerminate(ctx, k.ID, clientID)
		if err != nil {
			s.log.Warn("terminate: child", "session", k.ID, "err", err)
			continue
		}
		if sub.Terminated {
			res.Children = append(res.Children, k.ID)
			res.Children = append(res.Children, sub.Children...)
		}
	}
	return res, nil
}

// cmdTerminate is the serialized part of session.terminate: queued turns
// are cancelled, the running turn is asked to stop, and the session is
// closed (COMPLETED, no current turn) in one step, so no queued turn can
// start in between.
type cmdTerminate struct{ clientID string }

func (cmdTerminate) Type() string { return "session/terminate" }

func (c cmdTerminate) run(ctx context.Context, a *sessionActor) (any, error) {
	svc := a.svc
	sess, err := a.loadSession(ctx)
	if err != nil {
		return nil, err
	}
	if sess.Status == session.Archived || sess.Status == session.Completed || sess.Status == session.Failed {
		return 0, nil
	}
	cancelled := 0
	queued, err := svc.repos.Turns.QueuedBySessionTx(ctx, svc.db.SQL(), sess.ID)
	if err != nil {
		return nil, err
	}
	for _, q := range queued {
		if err := a.finish(ctx, msgFinishTurn{TurnID: q.ID, Status: turn.Cancelled, Err: ReasonTerminated}); err == nil {
			cancelled++
		}
	}
	if sess, err = a.loadSession(ctx); err != nil {
		return nil, err
	}
	if cur := a.activeTurn(ctx, sess); cur != nil {
		cancelled++
		switch cur.Status {
		case turn.Running, turn.WaitingForApproval:
			if !svc.workers.Cancel(cur.ID) {
				_ = a.finish(ctx, msgFinishTurn{TurnID: cur.ID, Status: turn.Cancelled, Err: ReasonTerminated})
			}
		default:
			_ = a.finish(ctx, msgFinishTurn{TurnID: cur.ID, Status: turn.Cancelled, Err: ReasonTerminated})
		}
		if sess, err = a.loadSession(ctx); err != nil {
			return nil, err
		}
	}
	// The cancelled execution reports its turn's end later; the session
	// no longer waits for it.
	sess.CurrentTurnID = ""
	if !session.CanTransition(sess.Status, session.Completed) {
		// CREATED, PAUSED and INTERRUPTED close through ACTIVE (the
		// state machine has no direct way to COMPLETED from them).
		if err := sess.Transition(session.Active); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrConflict, err)
		}
	}
	if err := sess.Transition(session.Completed); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	status := sessionStatusEvent(sess, event.SessionCompleted)
	terminated := evm(event.SessionTerminated, map[string]any{
		"session_id": sess.ID, "status": sess.Status.String(), "by_client_id": c.clientID,
		"cancelled_turns": cancelled,
	})
	if _, err := svc.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		return svc.repos.Sessions.UpdateTx(ctx, tx, sess)
	}, status, terminated); err != nil {
		return nil, err
	}
	return cancelled, nil
}
