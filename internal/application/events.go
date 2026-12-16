package application

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/dispatcher"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// EventService is the single publication path for durable events and
// ephemeral signals. Durable appends commit inside the caller's state
// transaction (via Commit) or their own (Durable), enqueue outbox rows
// atomically, and hand the committed envelopes to the session's
// dispatcher lane after commit.
type EventService struct {
	db         *sqlite.DB
	repos      *sqlite.Repos
	bus        *subscription.Bus
	dispatcher *dispatcher.Dispatcher
	logger     *slog.Logger
	listeners  listenerSet
}

// NewEventService wires the event service.
func NewEventService(db *sqlite.DB, repos *sqlite.Repos, bus *subscription.Bus, disp *dispatcher.Dispatcher, logger *slog.Logger) *EventService {
	if logger == nil {
		logger = slog.Default()
	}
	e := &EventService{db: db, repos: repos, bus: bus, dispatcher: disp, logger: logger}
	if disp != nil {
		disp.SetPublishFn(e.deliver)
	}
	return e
}

// CommitHook runs inside the transaction that appends a durable event of
// the type it is registered for, on every append path (Commit, Durable,
// CommitMessage, the permissions service, ...), just before the event row
// is written. It may add or change payload fields — the stored and
// delivered payload is the map after every hook ran — and write its own
// rows through r in the same transaction (r is the *sqlite.Tx). An error
// aborts the whole transaction: the state change and every event in it.
// Numbers in payload are json.Number. Hooks run on the committing
// goroutine while SQLite's write lock is held: keep them short, never
// call out of the process, and be idempotent (a busy transaction is
// retried, re-running the hooks).
type CommitHook = sqlite.AppendHook

// RegisterCommitHook registers a commit hook for one durable event type
// (call it from Module.Init). Hooks of a type run in registration order.
// Example: the usage module prices usage.recorded, adds cost fields to
// its payload and inserts its ledger row atomically with the event.
func (e *EventService) RegisterCommitHook(eventType string, h CommitHook) {
	e.repos.Events.OnAppend(eventType, h)
}

// Wake nudges the outbox dispatcher to look for pending entries of any
// session (after a transaction that appended events through the
// repositories directly). Prefer WakeSession when the session is known.
func (e *EventService) Wake() {
	if e.dispatcher != nil {
		e.dispatcher.Wake()
	}
}

// WakeSession nudges only the session's dispatcher lane (after a
// transaction that appended events for it through the repositories).
func (e *EventService) WakeSession(sessionID string) {
	if e.dispatcher != nil {
		e.dispatcher.WakeSession(sessionID)
	}
}

// Event is one pending durable event (type + marshalled payload), built
// with NewEvent and appended atomically with state changes by Commit.
type Event struct {
	typ     string
	payload json.RawMessage
	// record returns, after the commit, the record the event announces
	// as the committing code holds it (WithRecord); nil: none.
	record func() any
}

// WithRecord hands the event's record over from memory: Commit calls
// rec after the transaction and attaches its value to the delivered
// envelope (events.Envelope.Record, never stored), so the daemon sends
// it inline without reading it back (PERF-WIRE-11).
func (e Event) WithRecord(rec func() any) Event {
	e.record = rec
	return e
}

// NewEvent builds a pending durable event from a payload map.
func NewEvent(typ string, payload map[string]any) Event { return evm(typ, payload) }

// Type returns the event type.
func (e Event) Type() string { return e.typ }

// evm builds an Event from a payload map.
func evm(typ string, m map[string]any) Event {
	return Event{typ: typ, payload: marshalPayload(m)}
}

// Commit runs fn and appends events in ONE transaction, then hands the
// committed envelopes to the session's dispatcher lane, which publishes
// them without another database round trip and independently of other
// sessions' backlogs. This is the atomic state-transition-plus-event
// primitive.
func (e *EventService) Commit(ctx context.Context, sessionID string, fn func(tx *sqlite.Tx) error, evs ...Event) ([]events.Envelope, error) {
	news := make([]events.NewEvent, 0, len(evs))
	for _, ev := range evs {
		news = append(news, events.NewEvent{Type: ev.typ, Version: 1, Payload: ev.payload})
	}
	var out []events.Envelope
	err := e.db.WithTx(ctx, func(tx *sqlite.Tx) error {
		if fn != nil {
			if err := fn(tx); err != nil {
				return err
			}
		}
		appended, err := e.repos.Events.AppendTx(ctx, tx, sessionID, news...)
		if err != nil {
			return err
		}
		out = appended
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(out) == len(evs) {
		for i, ev := range evs {
			if ev.record != nil {
				out[i].Record = ev.record()
			}
		}
	}
	if e.dispatcher != nil {
		e.dispatcher.Handoff(sessionID, out)
	}
	return out, nil
}

// Durable appends one durable event in its own transaction.
func (e *EventService) Durable(ctx context.Context, sessionID, typ string, payload map[string]any) error {
	_, err := e.Commit(ctx, sessionID, nil, evm(typ, payload))
	return err
}

// CommitMessage persists a conversation item plus its message.created
// event atomically.
func (e *EventService) CommitMessage(ctx context.Context, sessionID, turnID string, it *conversation.Item) error {
	_, err := e.Commit(ctx, sessionID, func(tx *sqlite.Tx) error {
		return e.repos.Items.AppendTx(ctx, tx, it)
	}, evm(event.MessageCreated, map[string]any{
		"item_id": it.ID, "turn_id": turnID, "type": string(it.Type),
	}).WithRecord(func() any { return *it }))
	return err
}

// Checkpoint persists a loop checkpoint and its durable event.
func (e *EventService) Checkpoint(ctx context.Context, sessionID, turnID, stage string, state any) error {
	raw, err := json.Marshal(state)
	if err != nil {
		raw = []byte("{}")
	}
	// B11: allocate the ID before building the event payload (SaveTx
	// would assign it only inside the transaction, after the payload was
	// marshalled with an empty checkpoint_id).
	cp := &sqlite.Checkpoint{ID: domain.NewCheckpointID(), SessionID: sessionID, TurnID: turnID, Stage: stage, State: string(raw)}
	_, err = e.Commit(ctx, sessionID, func(tx *sqlite.Tx) error {
		return e.repos.Checkpoints.SaveTx(ctx, tx, cp)
	}, evm(event.CheckpointTaken, map[string]any{"checkpoint_id": cp.ID, "turn_id": turnID, "stage": stage}))
	return err
}

// Ephemeral publishes a transient progress signal on the live bus. It is
// droppable by design and never touches the database.
func (e *EventService) Ephemeral(_ context.Context, sessionID, typ string, payload map[string]any) {
	// Ephemeral envelopes carry no durable sequence (Sequence 0).
	e.bus.Publish(sessionID, subscription.Ephemeral, envelopeOf(typ, sessionID, payload))
}

// deliver is the dispatcher's publish function: live bus first, then the
// in-process event listeners.
func (e *EventService) deliver(sessionID string, env events.Envelope) error {
	e.bus.Publish(sessionID, subscription.All, env)
	e.notify(env)
	return nil
}

// PublishLive is used by the dispatcher-independent paths (tests).
func (e *EventService) PublishLive(sessionID string, env events.Envelope) {
	e.bus.Publish(sessionID, subscription.All, env)
}

// permSink adapts the event service to permissions.EventSink.
type permSink struct{ svc *EventService }

// Durable implements permissions.EventSink (raw JSON payload form).
func (p permSink) Durable(ctx context.Context, sessionID, typ string, payload json.RawMessage) error {
	_, err := p.svc.Commit(ctx, sessionID, nil, Event{typ: typ, payload: payload})
	return err
}

// Ephemeral implements permissions.EventSink.
func (p permSink) Ephemeral(ctx context.Context, sessionID, typ string, payload map[string]any) {
	p.svc.Ephemeral(ctx, sessionID, typ, payload)
}

// Wake nudges the dispatcher after the permissions service appended
// events inside its own transaction (B16).
func (p permSink) Wake() { p.svc.Wake() }

// Handoff passes envelopes the permissions service committed itself
// (with the records they announce) to the session's dispatcher lane, as
// Commit does.
func (p permSink) Handoff(sessionID string, envs []events.Envelope) {
	if p.svc.dispatcher != nil {
		p.svc.dispatcher.Handoff(sessionID, envs)
		return
	}
	p.svc.Wake()
}

// PermSink returns the permissions adapter.
func (e *EventService) PermSink() permSink { return permSink{svc: e} }

// Audit implements the tools.Executor audit hook: tool lifecycle facts
// become durable domain events.
func (e *EventService) Audit(eventType, sessionID, turnID, tool string, meta map[string]any) {
	if sessionID == "" {
		return
	}
	if meta == nil {
		meta = map[string]any{}
	}
	meta["tool"] = tool
	meta["turn_id"] = turnID
	if err := e.Durable(context.Background(), sessionID, eventType, meta); err != nil {
		e.logger.Warn("audit event failed", "type", eventType, "err", err)
	}
}

// History implements the agent.Store facade over the event service: the
// session's visible conversation (items hidden by session.rewind are
// never part of the model context).
func (e *EventService) History(ctx context.Context, sessionID string) ([]conversation.Item, error) {
	return sqlite.HistoryRepo{}.VisibleTx(ctx, e.db.SQL(), sessionID)
}

func marshalPayload(m map[string]any) json.RawMessage {
	if m == nil {
		return json.RawMessage("{}")
	}
	b, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

func envelopeOf(typ, sessionID string, payload map[string]any) events.Envelope {
	return events.Envelope{
		ID:         domain.NewEventID(),
		Type:       typ,
		Version:    1,
		SessionID:  sessionID,
		OccurredAt: time.Now().UTC(),
		Payload:    marshalPayload(payload),
	}
}
