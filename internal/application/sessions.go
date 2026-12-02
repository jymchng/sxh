package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/actor/message"
	actorruntime "github.com/sxh-io/sxh/internal/actor/runtime"
	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	eventspkg "github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/replay"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workers"
	"github.com/sxh-io/sxh/internal/workspace"
)

// ErrNotFound is surfaced as protocol not-found.
var ErrNotFound = errors.New("application: not found")

// ErrConflict surfaces invalid state transitions and authorization limits.
var ErrConflict = errors.New("application: conflict")

// Services is the assembled control plane.
type Services struct {
	cfg      Config
	log      LoggerX
	metrics  MetricsX
	db       DBX
	repos    ReposX
	engine   EngineX
	bus      BusX
	dispatch DispatcherX
	events   *EventService
	provReg  ProvRegX
	workers  *workers.Manager
	perms    PermsX
	arts     ArtsX

	toolTimeout    time.Duration
	shellTimeout   time.Duration
	maxOutputBytes int
	maxIterations  int

	start    time.Time
	shutdown atomic.Bool

	// execCtx is the daemon-scoped execution context: jobs live on it, not
	// on the protocol request that submitted them. It is cancelled by
	// Close (shutdown) only; per-execution cancellation goes through the
	// worker manager.
	execCtx    context.Context
	execCancel context.CancelFunc
}

// Accessors used by the server layer.
func (s *Services) Providers() ProvRegX       { return s.provReg }
func (s *Services) Logger() LoggerX           { return s.log }
func (s *Services) Metrics() MetricsX         { return s.metrics }
func (s *Services) Engine() EngineX           { return s.engine }
func (s *Services) Bus() BusX                 { return s.bus }
func (s *Services) Dispatcher() DispatcherX   { return s.dispatch }
func (s *Services) Workers() *workers.Manager { return s.workers }
func (s *Services) Perms() PermsX             { return s.perms }
func (s *Services) Uptime() time.Duration     { return time.Since(s.start) }
func (s *Services) Shutdown()                 { s.shutdown.Store(true) }
func (s *Services) ShuttingDown() bool        { return s.shutdown.Load() }
func (s *Services) EventStore() eventStoreX   { return s.repos.EventStore }
func (s *Services) OutboxStats(ctx context.Context) (outboxStatsX, error) {
	return s.repos.Outbox.Stats(ctx)
}

// SessionCreate creates a session (idempotent by key).
func (s *Services) SessionCreate(ctx context.Context, name, workspacePath, idemKey string) (*session.Session, error) {
	if idemKey != "" {
		if raw, ok, err := s.repos.Idempotency.GetResultTx(ctx, s.db.SQL(), "session.create", idemKey); err == nil && ok {
			if existing, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), raw); err == nil {
				return existing, nil
			}
		}
	}
	ws, err := workspace.New(workspacePath)
	if err != nil {
		return nil, fmt.Errorf("session create: %w", err)
	}
	sess := session.New(name, ws.Root())
	if err := sess.Validate(); err != nil {
		return nil, err
	}
	if _, err := s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		if err := s.repos.Sessions.InsertTx(ctx, tx, sess); err != nil {
			return err
		}
		if idemKey != "" {
			return s.repos.Idempotency.PutTx(ctx, tx, "session.create", idemKey, sess.ID, 24*time.Hour)
		}
		return nil
	}, evm(event.SessionCreated, map[string]any{"session_id": sess.ID, "status": sess.Status.String()})); err != nil {
		return nil, err
	}
	if err := s.EnsureSessionActor(sess.ID); err != nil {
		return nil, err
	}
	return sess, nil
}

// SessionGet loads one session.
func (s *Services) SessionGet(ctx context.Context, id string) (*session.Session, error) {
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), id)
	if err != nil {
		return nil, ErrNotFound
	}
	return sess, nil
}

// SessionList lists sessions ordered by recency.
func (s *Services) SessionList(ctx context.Context, statuses []string, limit int) ([]*session.Session, error) {
	return s.repos.Sessions.ListTx(ctx, s.db.SQL(), statuses, limit)
}

// SessionUpdate renames / updates metadata via the session actor.
func (s *Services) SessionUpdate(ctx context.Context, id, name string, metadata map[string]string) (*session.Session, error) {
	if _, err := s.askActor(ctx, id, msgUpdateSession{SetName: name != "", Name: name, Metadata: metadata}); err != nil {
		return nil, err
	}
	return s.SessionGet(ctx, id)
}

// SessionPause pauses or resumes a session.
func (s *Services) SessionPause(ctx context.Context, id string, resume bool) (*session.Session, error) {
	if _, err := s.askActor(ctx, id, msgPauseSession{Resume: resume}); err != nil {
		return nil, err
	}
	return s.SessionGet(ctx, id)
}

// SessionArchive archives a session (terminal transition).
func (s *Services) SessionArchive(ctx context.Context, id string) (*session.Session, error) {
	sess, err := s.SessionGet(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := sess.Transition(session.Archived); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	if _, err := s.events.Commit(ctx, id, func(tx *sqlTx) error {
		return s.repos.Sessions.UpdateTx(ctx, tx, sess)
	}, sessionStatusEvent(sess, event.SessionArchived)); err != nil {
		return nil, err
	}
	return sess, nil
}

// SessionDelete removes an archived session and its dependent rows.
func (s *Services) SessionDelete(ctx context.Context, id string) error {
	sess, err := s.SessionGet(ctx, id)
	if err != nil {
		return err
	}
	if sess.Status != session.Archived {
		return fmt.Errorf("%w: only archived sessions can be deleted", ErrConflict)
	}
	return s.db.WithTx(ctx, func(tx *sqlTx) error {
		for _, stmt := range []struct {
			q    string
			args []any
		}{
			{"DELETE FROM conversation_items WHERE session_id=?", []any{id}},
			{"DELETE FROM turns WHERE session_id=?", []any{id}},
			{"DELETE FROM attachments WHERE session_id=?", []any{id}},
			{"DELETE FROM approvals WHERE session_id=?", []any{id}},
			{"DELETE FROM checkpoints WHERE session_id=?", []any{id}},
			{"DELETE FROM artifacts WHERE session_id=?", []any{id}},
			{"DELETE FROM outbox WHERE session_id=?", []any{id}},
			{"DELETE FROM events WHERE session_id=?", []any{id}},
			{"DELETE FROM sequences WHERE scope=?", []any{"evt:" + id}},
			{"DELETE FROM sequences WHERE scope=?", []any{"itm:" + id}},
		} {
			if _, err := tx.ExecContext(ctx, stmt.q, stmt.args...); err != nil {
				return err
			}
		}
		return s.repos.Sessions.DeleteTx(ctx, tx, id)
	})
}

// attachClient (actor path) persists the attachment.
func (s *Services) attachClient(ctx context.Context, sessionID, clientID, roleStr string) error {
	role, err := attachment.ParseRole(roleStr)
	if err != nil {
		return err
	}
	a, err := attachment.New(sessionID, clientID, role)
	if err != nil {
		return err
	}
	return s.db.WithTx(ctx, func(tx *sqlTx) error {
		return s.repos.Attachments.AttachTx(ctx, tx, a)
	})
}

// SessionAttach attaches a client with a role, enforcing transport-role
// dominance when authentication is enabled. Admin transports may grant
// any role; lesser transports may not exceed their own level.
func (s *Services) SessionAttach(ctx context.Context, sessionID, clientID, roleStr string, transportRole attachment.Role) (*attachment.Attachment, error) {
	if _, err := s.SessionGet(ctx, sessionID); err != nil {
		return nil, err
	}
	role, err := attachment.ParseRole(roleStr)
	if err != nil {
		return nil, err
	}
	if !transportRole.CanAdmin() && role.Level() > transportRole.Level() {
		return nil, fmt.Errorf("%w: transport role %s cannot attach as %s", ErrConflict, transportRole, role)
	}
	if _, err := s.askActor(ctx, sessionID, msgAttach{ClientID: clientID, Role: roleStr}); err != nil {
		return nil, err
	}
	active, err := s.repos.Attachments.ActiveBySessionTx(ctx, s.db.SQL(), sessionID)
	if err != nil {
		return nil, err
	}
	for _, a := range active {
		if a.ClientID == clientID {
			return a, nil
		}
	}
	return nil, ErrNotFound
}

// SessionDetach detaches a client. Detaching never terminates the session
// or any running execution.
func (s *Services) SessionDetach(ctx context.Context, sessionID, clientID string) (bool, error) {
	if _, err := s.askActor(ctx, sessionID, msgDetach{ClientID: clientID}); err != nil {
		return false, err
	}
	return true, nil
}

// SessionAttachments lists active attachments.
func (s *Services) SessionAttachments(ctx context.Context, sessionID string) ([]*attachment.Attachment, error) {
	return s.repos.Attachments.ActiveBySessionTx(ctx, s.db.SQL(), sessionID)
}

// TurnSubmit creates a turn, starts it through the session actor and hands
// execution to a worker. Idempotent by key.
func (s *Services) TurnSubmit(ctx context.Context, sessionID, input, idemKey string) (*turn.Turn, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.Status.Terminal() || sess.Status == session.Paused {
		return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
	}
	if idemKey != "" {
		if raw, ok, err := s.repos.Idempotency.GetResultTx(ctx, s.db.SQL(), "turn.submit:"+sessionID, idemKey); err == nil && ok {
			if tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), raw); err == nil {
				return tr, nil
			}
		}
	}
	tr := turn.New(sessionID, input)
	if err := tr.Validate(); err != nil {
		return nil, err
	}
	item, err := conversation.NewUserMessage(sessionID, tr.ID, input)
	if err != nil {
		return nil, err
	}
	if _, err := s.events.Commit(ctx, sessionID, func(tx *sqlTx) error {
		if err := s.repos.Turns.InsertTx(ctx, tx, tr); err != nil {
			return err
		}
		if err := s.repos.Items.AppendTx(ctx, tx, item); err != nil {
			return err
		}
		if idemKey != "" {
			return s.repos.Idempotency.PutTx(ctx, tx, "turn.submit:"+sessionID, idemKey, tr.ID, 24*time.Hour)
		}
		return nil
	}, evm(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": tr.ID, "type": string(conversation.UserMessage)})); err != nil {
		return nil, err
	}
	if err := s.EnsureSessionActor(sessionID); err != nil {
		return nil, err
	}
	// Serialize the start through the session actor.
	if _, err := s.askActor(ctx, sessionID, msgStartTurn{TurnID: tr.ID, ExecutionID: tr.ID}); err != nil {
		return nil, err
	}
	if err := s.startExecution(ctx, sess, tr); err != nil {
		_, _ = s.askActor(ctx, sessionID, msgFinishTurn{TurnID: tr.ID, Status: turn.Failed, Err: err.Error()})
		return nil, err
	}
	return s.repos.Turns.GetTx(ctx, s.db.SQL(), tr.ID)
}

// startExecution hands the agent loop to the worker layer.
func (s *Services) startExecution(ctx context.Context, sess *session.Session, tr *turn.Turn) error {
	provName := sess.Config["provider"]
	if provName == "" {
		provName = s.provReg.DefaultName()
	}
	prov, err := s.provReg.Get(provName)
	if err != nil {
		return err
	}
	model := sess.Config["model"]
	if model == "" {
		model = s.providerModel(provName)
	}
	ws, err := workspace.New(sess.WorkspacePath)
	if err != nil {
		return err
	}
	reg, err := builtin.RegistryFor(ws, builtin.ShellConfig{
		Timeout:        s.shellTimeout,
		MaxOutputBytes: int64(s.maxOutputBytes),
	})
	if err != nil {
		return err
	}
	executor := tools.NewExecutor(reg, s.perms, s.toolTimeout, s.log, s.metrics)
	executor.Audit = s.events.Audit

	loop := agent.New(prov, provName, reg, executor, s.events, artifactSink{svc: s}, agent.Config{
		MaxIterations: s.maxIterations,
		RetryAttempts: 2,
		RetryBackoff:  300 * time.Millisecond,
		MaxOutput:     s.maxOutputBytes,
	}, s.log)

	job := func(jobCtx context.Context, _ workers.Lease) error {
		final, runErr := loop.Run(jobCtx, agent.TurnRequest{
			SessionID:     sess.ID,
			TurnID:        tr.ID,
			WorkspacePath: sess.WorkspacePath,
			Model:         model,
			SystemPrompt:  sess.Config["system_prompt"],
		})
		status := turn.Completed
		errMsg := ""
		result := final
		switch {
		case runErr == nil:
		case jobCtx.Err() != nil && s.shutdown.Load():
			status, errMsg = turn.Interrupted, "daemon shutdown"
		case jobCtx.Err() != nil:
			status, errMsg = turn.Cancelled, "cancelled"
		default:
			status, errMsg = turn.Failed, runErr.Error()
			result = ""
		}
		// Fire-and-forget back to the session actor; never block the worker.
		req := message.NewRequest(msgFinishTurn{TurnID: tr.ID, Status: status, Result: result, Err: errMsg})
		tctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.engine.Tell(tctx, sessionActorID(sess.ID), req)
		return nil
	}
	return s.workers.Submit(s.execCtx, tr.ID, job)
}

// TurnCancel cancels a running turn via the session actor.
func (s *Services) TurnCancel(ctx context.Context, sessionID, turnID string) (*turn.Turn, error) {
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), turnID)
	if err != nil || tr.SessionID != sessionID {
		return nil, ErrNotFound
	}
	if tr.Status == turn.Pending {
		if err := tr.Transition(turn.Cancelled); err == nil {
			if _, err := s.events.Commit(ctx, sessionID, func(tx *sqlTx) error {
				return s.repos.Turns.UpdateTx(ctx, tx, tr)
			}, turnFinishedEvent(tr)); err != nil {
				return nil, err
			}
		}
		return tr, nil
	}
	if _, err := s.askActor(ctx, sessionID, msgCancelTurn{TurnID: turnID}); err != nil {
		return nil, err
	}
	return s.repos.Turns.GetTx(ctx, s.db.SQL(), turnID)
}

// TurnGet loads one turn.
func (s *Services) TurnGet(ctx context.Context, sessionID, turnID string) (*turn.Turn, error) {
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), turnID)
	if err != nil || tr.SessionID != sessionID {
		return nil, ErrNotFound
	}
	return tr, nil
}

// TurnList lists a session's turns.
func (s *Services) TurnList(ctx context.Context, sessionID string, limit int) ([]*turn.Turn, error) {
	return s.repos.Turns.ListBySessionTx(ctx, s.db.SQL(), sessionID, limit)
}

// ConversationList pages a session's items by sequence.
func (s *Services) ConversationList(ctx context.Context, sessionID string, afterSeq int64, limit int) ([]*conversation.Item, error) {
	return s.repos.Items.ListBySessionTx(ctx, s.db.SQL(), sessionID, afterSeq, limit)
}

// ConversationGet loads one item.
func (s *Services) ConversationGet(ctx context.Context, id string) (*conversation.Item, error) {
	it, err := s.repos.Items.GetTx(ctx, s.db.SQL(), id)
	if err != nil {
		return nil, ErrNotFound
	}
	return it, nil
}

// EventsReplay replays durable events after a cursor.
func (s *Services) EventsReplay(ctx context.Context, sessionID string, after int64, limit int, types []string) ([]eventspkg.Envelope, error) {
	return s.repos.EventStore.Replay(ctx, sessionID, after, limit, types)
}

// EventsLatest returns the durable high-water mark.
func (s *Services) EventsLatest(ctx context.Context, sessionID string) (int64, bool, error) {
	return s.repos.EventStore.Latest(ctx, sessionID)
}

// EventsSubscribe builds a race-free replay-to-live stream.
func (s *Services) EventsSubscribe(ctx context.Context, sessionID string, after int64, buffer int) (*replay.Stream, error) {
	return replay.NewLiveStream(ctx, s.repos.EventStore, s.bus, sessionID, after, buffer)
}

// artifactSink bridges the loop to the artifact store.
type artifactSink struct{ svc *Services }

func (a artifactSink) PutRef(ctx context.Context, sessionID string, data []byte, contentType string) (json.RawMessage, error) {
	ref, err := a.svc.arts.Put(ctx, sessionID, data, contentType)
	if err != nil {
		return nil, err
	}
	if err := a.svc.events.Durable(ctx, sessionID, event.ArtifactStored, map[string]any{
		"artifact_id": ref.ID, "sha256": ref.SHA256, "size": ref.Size, "content_type": contentType,
	}); err != nil {
		return nil, err
	}
	return ref.Marshal(), nil
}

// sessionActorID is the deterministic actor id of a session.
func sessionActorID(sessionID string) string { return "session:" + sessionID }

// EnsureSessionActor spawns (or reuses) the session's actor.
func (s *Services) EnsureSessionActor(sessionID string) error {
	if _, err := s.engine.Get(sessionActorID(sessionID)); err == nil {
		return nil
	}
	sid := sessionID
	_, err := s.engine.Spawn(sessionActorID(sid), "session", func() (actorruntime.Actor, error) {
		return &sessionActor{svc: s, sessID: sid}, nil
	})
	if err != nil && !strings.Contains(err.Error(), "duplicate") {
		return err
	}
	return nil
}

// askActor sends a request to a session's actor and waits for the reply.
func (s *Services) askActor(ctx context.Context, sessionID string, payload message.Message) (any, error) {
	if err := s.EnsureSessionActor(sessionID); err != nil {
		return nil, err
	}
	actx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return s.engine.Ask(actx, sessionActorID(sessionID), payload)
}

// transitionTurnForApproval is the permissions turn hook: it moves the
// owning turn through the approval window via the session actor.
func (s *Services) transitionTurnForApproval(sessionID, turnID string, to turn.Status) error {
	_, err := s.askActor(context.Background(), sessionID, msgTurnApprovalState{TurnID: turnID, To: to})
	return err
}

// providerModel resolves the configured model for a provider name.
func (s *Services) providerModel(name string) string {
	if pc, ok := s.cfg.Providers.Registry[name]; ok {
		return pc.Model
	}
	return ""
}

var _ = domain.NewID
