package application

import (
	"context"
	"fmt"

	"github.com/sxh-io/sxh/internal/actor/message"
	actorruntime "github.com/sxh-io/sxh/internal/actor/runtime"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// sqlTx aliases the storage transaction for handler signatures.
type sqlTx = sqlite.Tx

// Actor message types for the session coordinator. Actors own session
// command ordering; every durable transition for a session flows through
// its actor so commands are strictly serialized.

type msgStartTurn struct {
	TurnID      string
	ExecutionID string
}

func (msgStartTurn) Type() string { return "session/start-turn" }

type msgFinishTurn struct {
	TurnID string
	Status turn.Status
	Result string
	Err    string
}

func (msgFinishTurn) Type() string { return "session/finish-turn" }

type msgCancelTurn struct {
	TurnID string
}

func (msgCancelTurn) Type() string { return "session/cancel-turn" }

type msgAttach struct {
	ClientID string
	Role     string
}

func (msgAttach) Type() string { return "session/attach" }

type msgDetach struct {
	ClientID string
}

func (msgDetach) Type() string { return "session/detach" }

type msgUpdateSession struct {
	Metadata map[string]string
	SetName  bool
	Name     string
}

func (msgUpdateSession) Type() string { return "session/update" }

type msgPauseSession struct{ Resume bool }

func (msgPauseSession) Type() string { return "session/pause" }

type msgTurnApprovalState struct {
	TurnID string
	To     turn.Status
}

func (msgTurnApprovalState) Type() string { return "session/turn-approval-state" }

// sessionActor owns the serialized command handling of one session.
// Handlers perform only fast, local operations: database transitions and
// non-blocking worker submissions. Long-running work lives in worker
// goroutines, never here.
type sessionActor struct {
	svc    *Services
	sessID string
}

func (a *sessionActor) Receive(ctx context.Context, msg message.Message) error {
	if req, ok := msg.(*message.Request); ok {
		return a.handleRequest(ctx, req)
	}
	return nil
}

func (a *sessionActor) handleRequest(ctx context.Context, req *message.Request) error {
	// Reply discipline: handler errors MUST travel as message.Error so Ask
	// surfaces them; OK carries only success values.
	var handlerErr error
	switch m := req.Payload.(type) {
	case msgStartTurn:
		handlerErr = a.startTurn(ctx, m)
	case msgFinishTurn:
		handlerErr = a.finishTurn(ctx, m)
	case msgCancelTurn:
		handlerErr = a.cancelTurn(ctx, m)
	case msgAttach:
		handlerErr = a.attach(ctx, m)
	case msgDetach:
		handlerErr = a.detach(ctx, m)
	case msgUpdateSession:
		handlerErr = a.update(ctx, m)
	case msgPauseSession:
		handlerErr = a.pause(ctx, m)
	case msgTurnApprovalState:
		handlerErr = a.turnApprovalState(ctx, m)
	default:
		handlerErr = message.ErrNotHandled
	}
	if handlerErr != nil {
		req.Respond(message.Error(handlerErr))
	} else {
		req.Respond(message.OK(nil))
	}
	return nil
}

func (a *sessionActor) startTurn(ctx context.Context, m msgStartTurn) error {
	tr, err := a.svc.repos.Turns.GetTx(ctx, a.svc.db.SQL(), m.TurnID)
	if err != nil {
		return err
	}
	if tr.Status != turn.Pending {
		return fmt.Errorf("turn %s is %s, cannot start", tr.ID, tr.Status)
	}
	if err := tr.Transition(turn.Running); err != nil {
		return err
	}
	tr.ExecutionID = m.ExecutionID
	sess, err := a.svc.repos.Sessions.GetTx(ctx, a.svc.db.SQL(), a.sessID)
	if err != nil {
		return err
	}
	if sess.CurrentTurnID != "" {
		if cur, err := a.svc.repos.Turns.GetTx(ctx, a.svc.db.SQL(), sess.CurrentTurnID); err == nil && !cur.Status.Terminal() {
			return fmt.Errorf("session %s already has an active turn %s", sess.ID, sess.CurrentTurnID)
		}
	}
	prev := sess.Status
	switch sess.Status {
	case session.Created, session.Idle, session.Interrupted:
		if err := sess.Transition(session.Active); err != nil {
			return err
		}
	case session.Active:
		// Already active: keep the status, just bind the turn.
	case session.Paused:
		return fmt.Errorf("session %s is PAUSED; resume it to submit turns", sess.ID)
	default:
		return fmt.Errorf("session %s is %s, cannot start turns", sess.ID, sess.Status)
	}
	sess.CurrentTurnID = tr.ID

	startEvt := event.SessionUpdated
	if prev == session.Paused {
		startEvt = event.SessionResumed
	}
	_, err = a.svc.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		if err := a.svc.repos.Turns.UpdateTx(ctx, tx, tr); err != nil {
			return err
		}
		return a.svc.repos.Sessions.UpdateTx(ctx, tx, sess)
	},
		turnStartedEvent(tr),
		sessionStatusEvent(sess, startEvt),
	)
	return err
}

func (a *sessionActor) finishTurn(ctx context.Context, m msgFinishTurn) error {
	tr, err := a.svc.repos.Turns.GetTx(ctx, a.svc.db.SQL(), m.TurnID)
	if err != nil {
		return err
	}
	if tr.Status.Terminal() {
		return nil // late completion after cancel: deterministic no-op
	}
	if err := tr.Transition(m.Status); err != nil {
		return nil // racy with an in-flight cancel: serialized no-op
	}
	tr.Result = m.Result
	tr.Error = m.Err
	sess, err := a.svc.repos.Sessions.GetTx(ctx, a.svc.db.SQL(), a.sessID)
	if err != nil {
		return err
	}
	if sess.CurrentTurnID == tr.ID {
		sess.CurrentTurnID = ""
		if sess.Status == session.Active {
			_ = sess.Transition(session.Idle)
		}
	}
	_, err = a.svc.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		if err := a.svc.repos.Turns.UpdateTx(ctx, tx, tr); err != nil {
			return err
		}
		return a.svc.repos.Sessions.UpdateTx(ctx, tx, sess)
	},
		turnFinishedEvent(tr),
		sessionStatusEvent(sess, sessionEventForStatus(sess.Status)),
	)
	return err
}

func (a *sessionActor) cancelTurn(_ context.Context, m msgCancelTurn) error {
	// Ask the worker layer to stop the execution (non-blocking). The agent
	// goroutine observes cancellation and reports msgFinishTurn(CANCELLED)
	// shortly; the terminal transition happens exactly once, through the
	// same serialization point.
	a.svc.workers.Cancel(m.TurnID)
	return nil
}

func (a *sessionActor) attach(ctx context.Context, m msgAttach) error {
	return a.svc.attachClient(ctx, a.sessID, m.ClientID, m.Role)
}

func (a *sessionActor) detach(ctx context.Context, m msgDetach) error {
	_, err := a.svc.repos.Attachments.DetachClientTx(ctx, a.svc.db.SQL(), a.sessID, m.ClientID)
	return err
}

func (a *sessionActor) update(ctx context.Context, m msgUpdateSession) error {
	sess, err := a.svc.repos.Sessions.GetTx(ctx, a.svc.db.SQL(), a.sessID)
	if err != nil {
		return err
	}
	if m.SetName {
		sess.Name = m.Name
	}
	if m.Metadata != nil {
		sess.Metadata = m.Metadata
	}
	sess.Touch()
	_, err = a.svc.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		return a.svc.repos.Sessions.UpdateTx(ctx, tx, sess)
	}, sessionStatusEvent(sess, event.SessionUpdated))
	return err
}

// turnApprovalState moves a RUNNING turn into (or out of) the approval
// window. The transition is a serialized no-op when a cancel raced ahead.
func (a *sessionActor) turnApprovalState(ctx context.Context, m msgTurnApprovalState) error {
	tr, err := a.svc.repos.Turns.GetTx(ctx, a.svc.db.SQL(), m.TurnID)
	if err != nil {
		return nil // unknown turn: defensive no-op (hook callers ignore)
	}
	if err := tr.Transition(m.To); err != nil {
		return nil // raced with cancel/finish; serialized no-op
	}
	_, err = a.svc.events.Commit(ctx, tr.SessionID, func(tx *sqlTx) error {
		return a.svc.repos.Turns.UpdateTx(ctx, tx, tr)
	}, turnFinishedEvent(tr))
	return err
}

func (a *sessionActor) pause(ctx context.Context, m msgPauseSession) error {
	sess, err := a.svc.repos.Sessions.GetTx(ctx, a.svc.db.SQL(), a.sessID)
	if err != nil {
		return err
	}
	evtName := event.SessionPaused
	if m.Resume {
		if err := sess.Transition(session.Active); err != nil {
			return err
		}
		evtName = event.SessionResumed
	} else {
		if err := sess.Transition(session.Paused); err != nil {
			return err
		}
	}
	_, err = a.svc.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		return a.svc.repos.Sessions.UpdateTx(ctx, tx, sess)
	}, sessionStatusEvent(sess, evtName))
	return err
}

// ---- event helpers ----

func turnStartedEvent(tr *turn.Turn) event0 {
	return evm(event.TurnStarted, map[string]any{"turn_id": tr.ID, "session_id": tr.SessionID})
}

func turnFinishedEvent(tr *turn.Turn) event0 {
	typ := event.TurnCompleted
	switch tr.Status {
	case turn.Failed:
		typ = event.TurnFailed
	case turn.Cancelled:
		typ = event.TurnCancelled
	case turn.Interrupted:
		typ = event.TurnInterrupted
	}
	payload := map[string]any{"turn_id": tr.ID, "session_id": tr.SessionID, "status": tr.Status.String()}
	if tr.Error != "" {
		payload["error"] = tr.Error
	}
	return evm(typ, payload)
}

func sessionStatusEvent(s *session.Session, typ string) event0 {
	return evm(typ, map[string]any{"session_id": s.ID, "status": s.Status.String()})
}

func sessionEventForStatus(st session.Status) string {
	switch st {
	case session.Completed:
		return event.SessionCompleted
	case session.Failed:
		return event.SessionFailed
	case session.Archived:
		return event.SessionArchived
	default:
		return event.SessionUpdated
	}
}

// Ensure the actor kind is referenced (spawn uses this prefix).
var _ = actorruntime.DefaultSupervision
