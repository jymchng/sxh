package permissions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// ErrAlreadyResolved is returned when a decision races a prior decision.
var ErrAlreadyResolved = errors.New("permissions: approval already resolved")

// ErrUnknownApproval is returned for unknown approval IDs.
var ErrUnknownApproval = errors.New("permissions: unknown approval")

// TurnHook transitions the owning turn around the approval window.
type TurnHook func(sessionID, turnID string, to turn.Status) error

// Service combines the policy engine with the durable approval workflow
// and implements tools.Gate.
type Service struct {
	engine   *Engine
	db       *sqlite.DB
	repos    *sqlite.Repos
	broker   EventSink
	ttl      time.Duration
	turnHook TurnHook
	waiters  map[string]chan decision
	mu       sync.Mutex
	shutdown atomic.Bool
}

// EventSink publishes durable and ephemeral events (satisfied by the
// application event service).
type EventSink interface {
	Durable(ctx context.Context, sessionID, typ string, payload json.RawMessage) error
	Ephemeral(ctx context.Context, sessionID, typ string, payload map[string]any)
}

// NewService wires the approval service.
func NewService(engine *Engine, db *sqlite.DB, repos *sqlite.Repos, sink EventSink, ttl time.Duration) *Service {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return &Service{
		engine:  engine,
		db:      db,
		repos:   repos,
		broker:  sink,
		ttl:     ttl,
		waiters: map[string]chan decision{},
	}
}

// SetTurnHook installs the turn-state transition hook.
func (s *Service) SetTurnHook(h TurnHook) { s.turnHook = h }

// SetShutdown flags daemon shutdown so waiting executions stop without
// cancelling their durable approvals.
func (s *Service) SetShutdown(v bool) { s.shutdown.Store(v) }

type decision struct {
	approved bool
	reason   string
}

// Check implements tools.Gate: evaluate the policy, then either decide
// immediately or create a durable approval and wait for an authorised
// decision or the timeout.
func (s *Service) Check(ctx context.Context, req tools.CheckRequest) (bool, string, error) {
	d := s.engine.Evaluate(req.Tool, req.Resource)
	switch d.Effect {
	case Allow:
		return true, d.Reason, nil
	case Deny:
		return false, d.Reason, nil
	}

	p := permission.NewRequest(req.SessionID, req.TurnID, req.Tool, req.Operation, req.Resource, req.RequestedBy, s.ttl)
	if err := s.db.WithTx(ctx, func(tx *sqlite.Tx) error {
		if err := s.repos.Approvals.InsertTx(ctx, tx, p); err != nil {
			return err
		}
		_, err := s.repos.Events.AppendTx(ctx, tx, req.SessionID, events.NewEvent{
			Type:    event.PermissionRequested,
			Version: 1,
			Payload: payloadOf(p),
		})
		return err
	}); err != nil {
		return false, "", fmt.Errorf("permissions: persist approval: %w", err)
	}
	if s.broker != nil {
		s.broker.Ephemeral(ctx, req.SessionID, event.AgentProgress, map[string]any{
			"phase": "awaiting_approval", "approval_id": p.ID, "tool": req.Tool,
		})
	}
	if s.turnHook != nil && req.TurnID != "" {
		if err := s.turnHook(req.SessionID, req.TurnID, turn.WaitingForApproval); err != nil {
			return false, "", fmt.Errorf("permissions: turn hook: %w", err)
		}
	}

	ch := make(chan decision, 1)
	s.mu.Lock()
	s.waiters[p.ID] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.waiters, p.ID)
		s.mu.Unlock()
	}()

	remaining := time.Until(p.ExpiresAt)
	if remaining <= 0 {
		remaining = time.Second
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()

	select {
	case dec := <-ch:
		if s.turnHook != nil && req.TurnID != "" {
			_ = s.turnHook(req.SessionID, req.TurnID, turn.Running)
		}
		return dec.approved, dec.reason, nil
	case <-timer.C:
		if expired := s.expire(ctx, p); expired != nil {
			if s.turnHook != nil && req.TurnID != "" {
				_ = s.turnHook(req.SessionID, req.TurnID, turn.Running)
			}
			return false, "approval timed out", nil
		}
		return false, "approval timed out", nil
	case <-ctx.Done():
		if s.shutdown.Load() {
			// Daemon shutdown: the approval record SURVIVES the restart
			// (normative). The executor is gone; an authorised decision
			// made after the restart is still persisted and auditable.
			return false, "execution interrupted by shutdown", ctx.Err()
		}
		// The requesting execution is going away (turn cancel): the
		// approval record is cancelled durably so it cannot linger.
		if cancelled := s.cancel(ctx, p); cancelled != nil {
			if s.turnHook != nil && req.TurnID != "" {
				_ = s.turnHook(req.SessionID, req.TurnID, turn.Running)
			}
		}
		return false, "approval cancelled", ctx.Err()
	}
}

func (s *Service) expire(ctx context.Context, p *permission.Request) *permission.Request {
	if err := p.Resolve(permission.Expired, "system", "approval timeout"); err != nil {
		return nil
	}
	return s.persistResolution(ctx, p, event.PermissionExpired)
}

func (s *Service) cancel(_ context.Context, p *permission.Request) *permission.Request {
	// The requesting context is already cancelled; persistence must use a
	// detached context or the cancellation record would never be written.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := p.Resolve(permission.Cancelled, "system", "requesting execution cancelled"); err != nil {
		return nil
	}
	return s.persistResolution(ctx, p, event.PermissionExpired)
}

func (s *Service) persistResolution(ctx context.Context, p *permission.Request, typ string) *permission.Request {
	err := s.db.WithTx(ctx, func(tx *sqlite.Tx) error {
		if err := s.repos.Approvals.UpdateTx(ctx, tx, p); err != nil {
			return err
		}
		_, err := s.repos.Events.AppendTx(ctx, tx, p.SessionID, events.NewEvent{
			Type: typ, Version: 1, Payload: payloadOf(p),
		})
		return err
	})
	if err != nil {
		return nil
	}
	return p
}

// Decide records an authorised decision (approved=true/false), persists it
// durably, publishes the lifecycle event and wakes a waiting execution if
// one is attached to this daemon instance. Deciding a non-pending approval
// fails with ErrAlreadyResolved (duplicate decisions are rejected).
func (s *Service) Decide(ctx context.Context, approvalID, resolvedBy string, approved bool, note string) (*permission.Request, error) {
	var p *permission.Request
	err := s.db.WithTx(ctx, func(tx *sqlite.Tx) (err error) {
		p, err = s.repos.Approvals.GetTx(ctx, tx, approvalID)
		if err != nil {
			return err
		}
		state := permission.Denied
		if approved {
			state = permission.Approved
		}
		if err := p.Resolve(state, resolvedBy, note); err != nil {
			return fmt.Errorf("%w: %v", ErrAlreadyResolved, err)
		}
		if err := s.repos.Approvals.UpdateTx(ctx, tx, p); err != nil {
			return err
		}
		typ := event.PermissionDenied
		if approved {
			typ = event.PermissionApproved
		}
		_, err = s.repos.Events.AppendTx(ctx, tx, p.SessionID, events.NewEvent{
			Type: typ, Version: 1, Payload: payloadOf(p),
		})
		return err
	})
	if err != nil {
		if errors.Is(err, sqlite.ErrNotFound) {
			return nil, ErrUnknownApproval
		}
		return nil, err
	}

	s.mu.Lock()
	if ch, ok := s.waiters[approvalID]; ok {
		delete(s.waiters, approvalID)
		dec := decision{approved: approved, reason: "decided by " + resolvedBy}
		if note != "" {
			dec.reason += ": " + note
		}
		select {
		case ch <- dec:
		default:
		}
	}
	s.mu.Unlock()
	return p, nil
}

// Recover re-publishes pending approvals after a daemon restart so newly
// attached approvers learn about them, and expires lapsed ones. Approval
// state lives in SQLite, never in memory.
func (s *Service) Recover(ctx context.Context) error {
	var pending []*permission.Request
	err := s.db.WithTx(ctx, func(tx *sqlite.Tx) (err error) {
		pending, err = s.repos.Approvals.PendingTx(ctx, tx)
		return err
	})
	if err != nil {
		return fmt.Errorf("permissions: recover pending: %w", err)
	}
	for _, p := range pending {
		if s.broker != nil {
			// Republish through the durable path so the event survives.
			if err := s.broker.Durable(ctx, p.SessionID, event.PermissionRequested, payloadOf(p)); err != nil {
				return err
			}
		}
	}
	var expired []*permission.Request
	err = s.db.WithTx(ctx, func(tx *sqlite.Tx) (err error) {
		expired, err = s.repos.Approvals.ExpireStaleTx(ctx, tx)
		if err != nil {
			return err
		}
		for _, p := range expired {
			if _, err := s.repos.Events.AppendTx(ctx, tx, p.SessionID, events.NewEvent{
				Type: event.PermissionExpired, Version: 1, Payload: payloadOf(p),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	return err
}

// List returns approvals, optionally filtered by session and state.
func (s *Service) List(ctx context.Context, sessionID, state string) ([]*permission.Request, error) {
	if sessionID != "" {
		return s.repos.Approvals.ListBySessionTx(ctx, s.db.SQL(), sessionID, state)
	}
	if state == "PENDING" || state == "" {
		return s.repos.Approvals.PendingTx(ctx, s.db.SQL())
	}
	return s.repos.Approvals.ListBySessionTx(ctx, s.db.SQL(), "", state)
}

// Get returns one approval.
func (s *Service) Get(ctx context.Context, id string) (*permission.Request, error) {
	return s.repos.Approvals.GetTx(ctx, s.db.SQL(), id)
}

// Engine exposes the policy engine (introspection endpoints).
func (s *Service) Engine() *Engine { return s.engine }

func payloadOf(p *permission.Request) json.RawMessage {
	b, err := json.Marshal(map[string]any{
		"approval_id": p.ID,
		"session_id":  p.SessionID,
		"turn_id":     p.TurnID,
		"tool":        p.Tool,
		"operation":   p.Operation,
		"resource":    p.Resource,
		"state":       string(p.State),
		"expires_at":  p.ExpiresAt.UnixNano(),
	})
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

var _ tools.Gate = (*Service)(nil)
