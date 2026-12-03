package application

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// Mid-turn delivery of queued prompts (COMP-31, docs/protocol/turns.md
// "Mid-turn delivery"; Claude Code 2.1.335, composer-keys.md §9). Claude
// Code drains its prompt queue after every tool batch, before the next
// model call, and sends the queued prompts to the model inside the running
// turn. The daemon does the same: at each tool-round boundary after the
// first model call, the running agent turn takes every QUEUED turn of its
// session that is a plain user prompt. Each one ends CANCELLED (error
// "delivered_mid_turn") and becomes a user_message item of the running
// turn {text, delivered: "mid_turn", queued_turn_id}, with message.created,
// turn.cancelled and turn.queued_delivered in one transaction. The model
// sees the text wrapped by agent.MidTurnText.
//
// Not taken (they wait for the turn to end, as in Claude Code):
//   - inputs the daemon queued itself (source monitor, message, schedule,
//     system, subagent: Claude Code's task notifications);
//   - turns of another kind (compaction, ...);
//   - prompts submitted with delivery "turn_end" (a client marks the
//     prompts its slash commands produce: Claude Code never sends a queued
//     slash command to the model mid-turn);
//   - anything when the turn is being cancelled or the daemon shuts down.
//
// `!` shell input never enters the turn queue (shell.run).

// Turn metadata of mid-turn delivery.
const (
	// MetaDelivery is the turn metadata key set from turn.submit
	// {delivery}. DeliveryTurnEnd keeps a queued prompt out of mid-turn
	// delivery.
	MetaDelivery    = "delivery"
	DeliveryMidTurn = agent.DeliveredMidTurn
	DeliveryTurnEnd = "turn_end"
	// ErrDeliveredMidTurn is the error of a queued turn whose input a
	// running turn took.
	ErrDeliveredMidTurn = "delivered_mid_turn"
)

// ValidDelivery reports whether v is an accepted turn.submit delivery.
func ValidDelivery(v string) bool { return v == "" || v == DeliveryMidTurn || v == DeliveryTurnEnd }

// RegisterMidTurnPromptHook adds a hook run on the session actor for each
// queued prompt about to be delivered mid-turn (TurnStart.TurnID is the
// queued turn). It plays the part of the turn-start hooks a queued turn
// would have run (Claude Code: UserPromptSubmit): Block ends the queued
// turn CANCELLED ("blocked: <reason>") instead of delivering it;
// AdditionalContext is stored as a context item after the prompt.
func (s *Services) RegisterMidTurnPromptHook(h TurnStartHook) {
	if h == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.midTurn = append(s.ext.midTurn, h)
}

func (s *Services) runMidTurnPromptHooks(ctx context.Context, t TurnStart) (TurnStartDecision, error) {
	s.ext.mu.RLock()
	hooks := append([]TurnStartHook(nil), s.ext.midTurn...)
	s.ext.mu.RUnlock()
	var out TurnStartDecision
	if len(hooks) == 0 {
		return out, nil
	}
	ctx, cancel := context.WithTimeout(ctx, TurnStartHookTimeout)
	defer cancel()
	var extra []string
	for _, h := range hooks {
		d, err := h(ctx, t)
		if err != nil {
			return TurnStartDecision{}, err
		}
		if d.AdditionalContext != "" {
			extra = append(extra, d.AdditionalContext)
		}
		if d.Block {
			return TurnStartDecision{Block: true, Reason: d.Reason}, nil
		}
	}
	out.AdditionalContext = strings.Join(extra, "\n\n")
	return out, nil
}

// midTurnEligible reports whether a queued turn may be delivered to the
// running turn of its session.
func midTurnEligible(t *turn.Turn) bool {
	if t.Status != turn.Queued || t.Kind() != turn.KindAgent {
		return false
	}
	if src := t.Metadata[turn.MetaSource]; src != SourceUser && src != "" {
		return false
	}
	return t.Metadata[MetaDelivery] != DeliveryTurnEnd
}

// midTurnAskTimeout bounds the boundary's ask to the session actor
// beyond the prompt hooks: a busy actor only delays delivery to a later
// boundary (or the turn's end), it never stalls the turn for long.
const midTurnAskTimeout = 5 * time.Second

// midTurnBoundary is the core AtToolRoundBoundary hook (after steering):
// it hands the session's eligible queued prompts to the running turn.
func (s *Services) midTurnBoundary(ctx context.Context, cs *agent.CallState) ([]providers.Message, error) {
	if cs.Iteration < 2 || ctx.Err() != nil || s.ShuttingDown() {
		return nil, nil // iteration 1: the turn's own prompt was just sent
	}
	queued, err := s.repos.Turns.QueuedBySessionTx(ctx, s.db.SQL(), cs.SessionID)
	if err != nil {
		s.log.Warn("midturn: list queued", "session", cs.SessionID, "err", err)
		return nil, nil
	}
	found := false
	for _, q := range queued {
		if midTurnEligible(q) {
			found = true
			break
		}
	}
	if !found {
		return nil, nil
	}
	s.ext.mu.RLock()
	hooked := len(s.ext.midTurn) > 0
	s.ext.mu.RUnlock()
	timeout := midTurnAskTimeout
	if hooked {
		timeout += TurnStartHookTimeout
	}
	res, err := s.askActorWithin(ctx, cs.SessionID, cmdMidTurn{turnID: cs.TurnID, iteration: cs.Iteration, workspace: cs.WorkspacePath}, timeout)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("midturn: deliver queued prompts", "session", cs.SessionID, "turn", cs.TurnID, "err", err)
		}
		return nil, nil // they stay queued: a later boundary or the turn's end
	}
	out, _ := res.([]providers.Message)
	return out, nil
}

// cmdMidTurn takes the eligible queued prompts into a running turn, on
// the session actor (serialized with submits, turn.queue.remove and the
// queue drain).
type cmdMidTurn struct {
	turnID    string
	iteration int
	workspace string
}

func (cmdMidTurn) Type() string { return "session/mid-turn" }

func (c cmdMidTurn) run(ctx context.Context, a *sessionActor) (any, error) {
	s := a.svc
	if s.ShuttingDown() {
		return nil, nil
	}
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), c.turnID)
	if err != nil || tr.SessionID != a.sessID || tr.Status != turn.Running || tr.Kind() != turn.KindAgent {
		return nil, nil
	}
	sess, err := a.loadSession(ctx)
	if err != nil || sess.CurrentTurnID != tr.ID || sess.Status == session.Paused || sess.Status.Terminal() {
		return nil, nil
	}
	queued, err := s.repos.Turns.QueuedBySessionTx(ctx, s.db.SQL(), a.sessID)
	if err != nil {
		return nil, err
	}
	var (
		msgs   []providers.Message
		items  []*conversation.Item
		ended  []*turn.Turn
		evs    []Event
		reject []msgFinishTurn
	)
	for _, q := range queued {
		if !midTurnEligible(q) {
			continue
		}
		dec, herr := s.runMidTurnPromptHooks(ctx, TurnStart{
			SessionID: a.sessID, TurnID: q.ID, WorkspacePath: c.workspace,
			Input: q.Input, Source: q.Metadata[turn.MetaSource], Meta: q.Metadata,
		})
		switch {
		case herr != nil:
			reject = append(reject, msgFinishTurn{TurnID: q.ID, Status: turn.Failed, Err: "turn start hook: " + herr.Error(), Code: ErrCodeHook})
			continue
		case dec.Block:
			reason := dec.Reason
			if reason == "" {
				reason = "blocked by a turn-start hook"
			}
			reject = append(reject, msgFinishTurn{TurnID: q.ID, Status: turn.Cancelled, Err: "blocked: " + reason})
			continue
		}
		if err := q.Transition(turn.Cancelled); err != nil {
			continue
		}
		raw, _ := json.Marshal(map[string]any{"text": q.Input, "delivered": DeliveryMidTurn, "queued_turn_id": q.ID})
		item, err := conversation.New(a.sessID, tr.ID, conversation.UserMessage, raw)
		if err != nil {
			return nil, err
		}
		msg := agent.MidTurnMessage(q.Input)
		items = append(items, item)
		evs = append(evs, evm(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": tr.ID, "type": string(item.Type)}))
		if dec.AdditionalContext != "" {
			ci, err := contextItemFor(a.sessID, tr.ID, dec.AdditionalContext)
			if err != nil {
				return nil, err
			}
			items = append(items, ci)
			evs = append(evs, evm(event.MessageCreated, map[string]any{"item_id": ci.ID, "turn_id": tr.ID, "type": string(ci.Type)}))
			msg.Blocks = append(msg.Blocks, providers.TextBlock{Text: dec.AdditionalContext})
		}
		q.Error = ErrDeliveredMidTurn
		q.Metadata["delivered_to"] = tr.ID
		ended = append(ended, q)
		evs = append(evs, turnFinishedEvent(q), evm(event.TurnQueuedDelivered, map[string]any{
			"session_id": a.sessID, "turn_id": tr.ID, "queued_turn_id": q.ID, "item_id": item.ID,
			"input": q.Input, "iteration": c.iteration, "delivered": DeliveryMidTurn,
		}))
		msgs = append(msgs, msg)
	}
	if len(ended) > 0 {
		if _, err := s.events.Commit(ctx, a.sessID, func(tx *sqlTx) error {
			for _, q := range ended {
				if err := s.repos.Turns.UpdateTx(ctx, tx, q); err != nil {
					return err
				}
			}
			for _, it := range items {
				if err := s.repos.Items.AppendTx(ctx, tx, it); err != nil {
					return err
				}
			}
			return nil
		}, evs...); err != nil {
			return nil, err
		}
	}
	for _, m := range reject {
		if err := a.finish(ctx, m); err != nil {
			s.log.Warn("midturn: end blocked prompt", "session", a.sessID, "turn", m.TurnID, "err", err)
		}
	}
	return msgs, nil
}
