package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// Steering (D23, plan D9 "send now"): turn.steer stores input for a
// running turn in pending_inputs; the agent loop drains it at the next
// tool-round boundary (AtToolRoundBoundary, registered here before every
// module hook) as user_message items with steered=true; input the turn
// never consumed becomes one queued turn when the turn ends.

// Steer outcomes.
const (
	SteerPending = "pending" // stored; injected at the next tool round
	SteerQueued  = "queued"  // the turn was not active: became a queued turn
)

// SteerOptions is one turn.steer request.
type SteerOptions struct {
	SessionID      string
	TurnID         string
	Input          string
	IdempotencyKey string
	// By names the requester (client id) for the durable event.
	By string
}

// SteerResult reports what happened to a steering input.
type SteerResult struct {
	InputID      string
	SessionID    string
	TurnID       string
	Outcome      string
	QueuedTurnID string
}

var inputRepo sqlite.InputRepo

// newInputID allocates a steering input id.
func newInputID() string { return domain.NewID("inp") }

// TurnSteer sends input to a turn. An active turn receives it at its next
// tool-round boundary; a turn that is not active (finished, queued,
// interrupted) turns it into a queued turn at once, so input is never lost
// to the race between a client seeing the turn run and the turn ending.
func (s *Services) TurnSteer(ctx context.Context, opts SteerOptions) (*SteerResult, error) {
	if strings.TrimSpace(opts.Input) == "" {
		return nil, fmt.Errorf("turn: input is required")
	}
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), opts.TurnID)
	if err != nil || (opts.SessionID != "" && tr.SessionID != opts.SessionID) {
		return nil, ErrNotFound
	}
	opts.SessionID = tr.SessionID
	res, err := s.askActorWithin(ctx, tr.SessionID, cmdSteer{opts: opts}, s.turnStartAskTimeout())
	if err != nil {
		return nil, err
	}
	out, _ := res.(*SteerResult)
	if out == nil {
		return nil, fmt.Errorf("turn: steer produced no result")
	}
	return out, nil
}

type cmdSteer struct{ opts SteerOptions }

func (cmdSteer) Type() string { return "session/steer" }

func (c cmdSteer) run(ctx context.Context, a *sessionActor) (any, error) {
	s, opts := a.svc, c.opts
	idemScope := "turn.steer:" + opts.TurnID
	if opts.IdempotencyKey != "" {
		if id, ok, err := s.repos.Idempotency.GetResultTx(ctx, s.db.SQL(), idemScope, opts.IdempotencyKey); err == nil && ok {
			if in, err := inputRepo.GetTx(ctx, s.db.SQL(), id); err == nil {
				return steerResultOf(in), nil
			}
		}
	}
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), opts.TurnID)
	if err != nil || tr.SessionID != a.sessID {
		return nil, ErrNotFound
	}
	sess, err := a.loadSession(ctx)
	if err != nil {
		return nil, err
	}
	if sess.Status.Terminal() || sess.Status == session.Paused {
		return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
	}
	in := &sqlite.PendingInput{
		ID: newInputID(), SessionID: sess.ID, TurnID: tr.ID, Text: opts.Input, CreatedBy: opts.By,
	}
	putIdem := func(tx *sqlTx) error {
		if opts.IdempotencyKey == "" {
			return nil
		}
		return s.repos.Idempotency.PutTx(ctx, tx, idemScope, opts.IdempotencyKey, in.ID, 24*time.Hour)
	}
	if tr.Status.Active() && tr.Kind() == turn.KindAgent {
		if _, err := s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
			if err := inputRepo.InsertTx(ctx, tx, in); err != nil {
				return err
			}
			return putIdem(tx)
		}, evm(event.TurnSteerAccepted, map[string]any{
			"session_id": sess.ID, "turn_id": tr.ID, "input_id": in.ID, "input": in.Text, "by": opts.By,
		})); err != nil {
			return nil, err
		}
		return &SteerResult{InputID: in.ID, SessionID: sess.ID, TurnID: tr.ID, Outcome: SteerPending}, nil
	}
	// Not active: the input becomes a queued turn now.
	queued, err := a.enqueueInputs(ctx, tr.ID, []*sqlite.PendingInput{in}, true, putIdem)
	if err != nil {
		return nil, err
	}
	if a.activeTurn(ctx, sess) == nil {
		a.drainQueue(ctx)
	}
	return &SteerResult{InputID: in.ID, SessionID: sess.ID, TurnID: tr.ID, Outcome: SteerQueued, QueuedTurnID: queued.ID}, nil
}

func steerResultOf(in *sqlite.PendingInput) *SteerResult {
	out := &SteerResult{InputID: in.ID, SessionID: in.SessionID, TurnID: in.TurnID, Outcome: SteerPending}
	if in.Outcome == sqlite.InputQueued {
		out.Outcome, out.QueuedTurnID = SteerQueued, in.QueuedTurn
	}
	return out
}

// enqueueInputs turns steering inputs into ONE QUEUED turn (texts joined
// by a blank line) with durable turn.queued, atomically with marking the
// inputs consumed. insert stores the input rows first (turn.steer on a
// turn that is not active); extra runs inside the transaction. The turn
// is only queued: the caller drains the queue when the session is free.
func (a *sessionActor) enqueueInputs(ctx context.Context, fromTurn string, inputs []*sqlite.PendingInput, insert bool, extra func(*sqlTx) error) (*turn.Turn, error) {
	s := a.svc
	texts := make([]string, 0, len(inputs))
	ids := make([]string, 0, len(inputs))
	for _, in := range inputs {
		texts = append(texts, in.Text)
		ids = append(ids, in.ID)
	}
	tr := turn.New(a.sessID, strings.Join(texts, "\n\n"))
	tr.Metadata[turn.MetaSource] = SourceUser
	tr.Metadata["steered_from"] = fromTurn
	tr.Metadata["input_ids"] = strings.Join(ids, ",")
	if err := tr.Validate(); err != nil {
		return nil, err
	}
	if err := tr.Transition(turn.Queued); err != nil {
		return nil, err
	}
	queued, err := s.repos.Turns.QueuedBySessionTx(ctx, s.db.SQL(), a.sessID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if _, err := s.events.Commit(ctx, a.sessID, func(tx *sqlTx) error {
		if err := s.repos.Turns.InsertTx(ctx, tx, tr); err != nil {
			return err
		}
		for _, in := range inputs {
			if insert {
				if err := inputRepo.InsertTx(ctx, tx, in); err != nil {
					return err
				}
			}
			if _, err := inputRepo.ConsumeTx(ctx, tx, in.ID, sqlite.InputQueued, "", tr.ID, now); err != nil {
				return err
			}
		}
		if extra != nil {
			return extra(tx)
		}
		return nil
	}, evm(event.TurnQueued, map[string]any{
		"turn_id": tr.ID, "session_id": a.sessID, "position": len(queued) + 1, "source": SourceUser,
		"steered_from": fromTurn, "input_ids": ids,
	}).WithRecord(turnRecord(tr))); err != nil {
		return nil, err
	}
	return tr, nil
}

// queueLeftoverInputs converts a finished turn's undelivered steering
// input into a queued turn. It runs in the actor right after the turn's
// terminal (or INTERRUPTED) status was committed.
func (a *sessionActor) queueLeftoverInputs(ctx context.Context, tr *turn.Turn) error {
	if tr.Status.Active() {
		return nil
	}
	pending, err := inputRepo.PendingByTurnTx(ctx, a.svc.db.SQL(), tr.ID)
	if err != nil || len(pending) == 0 {
		return err
	}
	sess, err := a.loadSession(ctx)
	if err != nil {
		return err
	}
	if sess.Status.Terminal() {
		now := time.Now().UTC()
		return a.svc.db.WithTx(ctx, func(tx *sqlTx) error {
			for _, in := range pending {
				if _, err := inputRepo.ConsumeTx(ctx, tx, in.ID, sqlite.InputDiscarded, "", "", now); err != nil {
					return err
				}
			}
			return nil
		})
	}
	_, err = a.enqueueInputs(ctx, tr.ID, pending, false, nil)
	return err
}

// RecoverSteerInputs converts the steering input of turns that are no
// longer active (interrupted by a crash or shutdown) into queued turns.
// The history module calls it from Recover, before queued turns drain.
func (s *Services) RecoverSteerInputs(ctx context.Context) error {
	pending, err := inputRepo.PendingTx(ctx, s.db.SQL())
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, in := range pending {
		if seen[in.TurnID] {
			continue
		}
		seen[in.TurnID] = true
		if _, err := s.askActor(ctx, in.SessionID, cmdLeftovers{turnID: in.TurnID}); err != nil {
			s.log.Warn("steer: recover leftovers", "session", in.SessionID, "turn", in.TurnID, "err", err)
		}
	}
	return nil
}

type cmdLeftovers struct{ turnID string }

func (cmdLeftovers) Type() string { return "session/steer-leftovers" }

func (c cmdLeftovers) run(ctx context.Context, a *sessionActor) (any, error) {
	tr, err := a.svc.repos.Turns.GetTx(ctx, a.svc.db.SQL(), c.turnID)
	if err != nil {
		return nil, err
	}
	return nil, a.queueLeftoverInputs(ctx, tr)
}

// PendingSteers lists a session's undelivered steering inputs (snapshot).
func (s *Services) PendingSteers(ctx context.Context, sessionID string) ([]*sqlite.PendingInput, error) {
	return inputRepo.PendingBySessionTx(ctx, s.db.SQL(), sessionID)
}

// steerBoundary is the core AtToolRoundBoundary hook: it delivers the
// turn's pending steering input, oldest first. Each input is persisted as
// a user_message {text, steered, input_id} with message.created and
// turn.steered in one transaction, then handed to the loop.
func (s *Services) steerBoundary(ctx context.Context, cs *agent.CallState) ([]providers.Message, error) {
	pending, err := inputRepo.PendingByTurnTx(ctx, s.db.SQL(), cs.TurnID)
	if err != nil {
		return nil, fmt.Errorf("steer: pending inputs: %w", err)
	}
	var out []providers.Message
	for _, in := range pending {
		raw, _ := json.Marshal(map[string]any{"text": in.Text, "steered": true, "input_id": in.ID})
		item, err := conversation.New(cs.SessionID, cs.TurnID, conversation.UserMessage, raw)
		if err != nil {
			return nil, err
		}
		_, err = s.events.Commit(ctx, cs.SessionID, func(tx *sqlTx) error {
			ok, err := inputRepo.ConsumeTx(ctx, tx, in.ID, sqlite.InputSteered, item.ID, "", time.Now().UTC())
			if err != nil {
				return err
			}
			if !ok {
				return errAlreadyConsumed
			}
			return s.repos.Items.AppendTx(ctx, tx, item)
		},
			evm(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": cs.TurnID, "type": string(item.Type)}),
			evm(event.TurnSteered, map[string]any{
				"session_id": cs.SessionID, "turn_id": cs.TurnID, "input_id": in.ID, "item_id": item.ID, "iteration": cs.Iteration,
			}))
		if errors.Is(err, errAlreadyConsumed) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("steer: deliver %s: %w", in.ID, err)
		}
		out = append(out, providers.Message{Role: providers.RoleUser,
			Blocks: []providers.ContentBlock{providers.TextBlock{Text: in.Text}}})
	}
	return out, nil
}

var errAlreadyConsumed = errors.New("steer: input already consumed")

// loopHooks returns the hooks of one execution: the core steering drain
// first (so steered input precedes module deliveries at a boundary), then
// the mid-turn delivery of queued prompts (midturn.go), then every
// module's hooks.
func (s *Services) loopHooks() *agent.Hooks {
	core := &agent.Hooks{
		AtToolRoundBoundary: []agent.RoundBoundaryHook{s.steerBoundary, s.midTurnBoundary},
		// The Bash edit diff is recorded before any module's hooks run,
		// so PostToolUse hooks (extensions module) receive it.
		AfterToolCall: []func(context.Context, *agent.ToolCallInfo, *tools.Result){s.editDiffAfter},
	}
	head, tail := s.sendNowHooks()
	return head.Merge(core).Merge(s.hooks()).Merge(tail)
}
