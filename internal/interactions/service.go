package interactions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Event is one durable event to append with a state change.
type Event struct {
	Type    string
	Payload map[string]any
}

// Committer runs a state change and appends its durable events in one
// transaction, then wakes the event dispatcher. The application's event
// service satisfies it through an adapter.
type Committer interface {
	Commit(ctx context.Context, sessionID string, fn func(tx *sqlite.Tx) error, evs ...Event) error
}

// TurnHook moves the owning turn into (waiting=true) or out of the
// waiting state. reason is the interaction kind ("question" or "plan").
type TurnHook func(ctx context.Context, sessionID, turnID string, waiting bool, reason string) error

// Cancellation reasons recorded on interaction.cancelled.
const (
	ReasonExecutionCancelled = "requesting execution cancelled"
	ReasonDaemonRestart      = "daemon restart"
	ReasonTimeout            = "timeout"
	ReasonDeclined           = "declined by user"
)

// Service owns the interaction lifecycle.
type Service struct {
	db       *sqlite.DB
	repo     sqlite.InteractionRepo
	items    sqlite.ItemRepo
	events   Committer
	plans    *PlanStore
	timeout  time.Duration
	turnHook TurnHook

	mu       sync.Mutex
	waiters  map[string]chan outcome
	shutdown atomic.Bool
	// shuttingDown, when set, reports a daemon shutdown that began before
	// SetShutdown was called (the application cancels executions before
	// modules close).
	shuttingDown func() bool
}

type outcome struct {
	in *sqlite.Interaction
	// system marks a cancellation made because the owning turn is going
	// away: the turn hook is not invoked.
	system bool
}

// NewService wires the service. timeout <= 0 means interactions wait
// until they are answered or cancelled. plans may be nil.
func NewService(db *sqlite.DB, events Committer, plans *PlanStore, timeout time.Duration) *Service {
	return &Service{db: db, events: events, plans: plans, timeout: timeout, waiters: map[string]chan outcome{}}
}

// SetTurnHook installs the turn-state hook.
func (s *Service) SetTurnHook(h TurnHook) { s.turnHook = h }

// SetShutdown flags daemon shutdown: waiting tools stop without touching
// their durable interactions (the next start's Recover cancels them).
func (s *Service) SetShutdown(v bool) { s.shutdown.Store(v) }

// SetShutdownProbe installs a check for a daemon shutdown in progress:
// a waiting tool whose context ends while it reports true leaves its
// interaction for Recover instead of cancelling it.
func (s *Service) SetShutdownProbe(f func() bool) { s.shuttingDown = f }

func (s *Service) stopping() bool {
	return s.shutdown.Load() || (s.shuttingDown != nil && s.shuttingDown())
}

// Plans exposes the plan store (nil when plan files are unavailable).
func (s *Service) Plans() *PlanStore { return s.plans }

// Request describes an interaction to raise.
type Request struct {
	SessionID string
	TurnID    string
	CallID    string
	Kind      Kind
	// Payload is a QuestionPayload or PlanPayload JSON object.
	Payload json.RawMessage
}

// Outcome is how a raised interaction ended.
type Outcome struct {
	// State is ANSWERED, CANCELLED or EXPIRED.
	State string
	// Answer is the normalised answer (ANSWERED only).
	Answer json.RawMessage
	// By is the client that answered or cancelled; Note the reason of a
	// cancellation.
	By   string
	Note string
	// Interaction is the resolved record.
	Interaction *sqlite.Interaction
}

// itemContent builds the content of the question/plan conversation item:
// the payload fields plus the interaction identity, state and answer, so
// a transcript renders from items alone.
func itemContent(in *sqlite.Interaction, overrides map[string]any) json.RawMessage {
	m := map[string]any{}
	_ = json.Unmarshal(in.Payload, &m)
	m["interaction_id"] = in.ID
	m["call_id"] = in.CallID
	m["kind"] = in.Kind
	m["state"] = in.State
	if len(in.Answer) > 0 {
		m["answer"] = PublicAnswer(in.Answer)
	}
	if in.AnsweredBy != "" {
		m["answered_by"] = in.AnsweredBy
	}
	if in.Note != "" {
		m["note"] = in.Note
	}
	for k, v := range overrides {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return b
}

func basePayload(in *sqlite.Interaction) map[string]any {
	return map[string]any{
		"interaction_id": in.ID,
		"session_id":     in.SessionID,
		"turn_id":        in.TurnID,
		"call_id":        in.CallID,
		"kind":           in.Kind,
		"item_id":        in.ItemID,
		"state":          in.State,
	}
}

func requestedEvent(in *sqlite.Interaction) Event {
	m := basePayload(in)
	m["payload"] = json.RawMessage(rawOrEmpty(in.Payload))
	m["required_role"] = RequiredRole(Kind(in.Kind))
	m["created_at"] = in.CreatedAt.UnixNano()
	if in.ExpiresAt != nil {
		m["expires_at"] = in.ExpiresAt.UnixNano()
	}
	return Event{Type: EventRequested, Payload: m}
}

func rawOrEmpty(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || !json.Valid(raw) {
		return json.RawMessage(`{}`)
	}
	return raw
}

func resolvedEvent(in *sqlite.Interaction) Event {
	m := basePayload(in)
	if in.ResolvedAt != nil {
		m["resolved_at"] = in.ResolvedAt.UnixNano()
	}
	if in.State == sqlite.InteractionAnswered {
		m["answer"] = PublicAnswer(json.RawMessage(rawOrEmpty(in.Answer)))
		m["answered_by"] = in.AnsweredBy
		return Event{Type: EventAnswered, Payload: m}
	}
	m["reason"] = in.Note
	m["cancelled_by"] = in.AnsweredBy
	return Event{Type: EventCancelled, Payload: m}
}

func validatePayload(kind Kind, raw json.RawMessage) error {
	switch kind {
	case KindQuestion:
		var p QuestionPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return fmt.Errorf("%w: question payload: %v", ErrInvalid, err)
		}
		return p.Validate()
	case KindPlan:
		var p PlanPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return fmt.Errorf("%w: plan payload: %v", ErrInvalid, err)
		}
		// An empty plan is asked about too: Claude Code's "Exit plan
		// mode?" ("Claude wants to exit plan mode").
		return nil
	case KindElicitation:
		var p ElicitationPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return fmt.Errorf("%w: elicitation payload: %v", ErrInvalid, err)
		}
		return p.Validate()
	}
	return fmt.Errorf("%w: unknown interaction kind %q", ErrInvalid, kind)
}

// Ask raises an interaction and blocks until it is answered, cancelled or
// expired. The interaction, its conversation item and the
// interaction.requested event are committed together before anything is
// announced.
//
// It returns an error only when the interaction could not be raised or
// when ctx ended (turn cancellation: the interaction is cancelled durably;
// daemon shutdown: it is left for Recover). A user cancellation or a
// timeout is an Outcome, not an error.
func (s *Service) Ask(ctx context.Context, req Request) (Outcome, error) {
	if err := domain.ValidID(domain.PrefixSession, req.SessionID); err != nil {
		return Outcome{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := validatePayload(req.Kind, req.Payload); err != nil {
		return Outcome{}, err
	}
	now := time.Now().UTC()
	in := &sqlite.Interaction{
		ID:        domain.NewID("int"),
		SessionID: req.SessionID,
		TurnID:    req.TurnID,
		CallID:    req.CallID,
		Kind:      string(req.Kind),
		Payload:   append(json.RawMessage(nil), req.Payload...),
		State:     sqlite.InteractionPending,
		ItemID:    domain.NewItemID(),
		CreatedAt: now,
	}
	if s.timeout > 0 {
		exp := now.Add(s.timeout)
		in.ExpiresAt = &exp
	}
	item := &conversation.Item{
		ID: in.ItemID, SessionID: in.SessionID, TurnID: in.TurnID,
		Type: conversation.ItemType(in.Kind), Content: itemContent(in, nil), CreatedAt: now,
	}

	// Register the waiter before the commit so an answer arriving right
	// after it is never missed.
	ch := make(chan outcome, 1)
	s.mu.Lock()
	s.waiters[in.ID] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.waiters, in.ID)
		s.mu.Unlock()
	}()

	err := s.events.Commit(ctx, in.SessionID, func(tx *sqlite.Tx) error {
		if err := s.repo.InsertTx(ctx, tx, in); err != nil {
			return err
		}
		return s.items.AppendTx(ctx, tx, item)
	}, Event{Type: event.MessageCreated, Payload: map[string]any{"item_id": item.ID, "turn_id": in.TurnID, "type": in.Kind}},
		requestedEvent(in))
	if err != nil {
		return Outcome{}, fmt.Errorf("interactions: persist: %w", err)
	}

	hook := func(waiting bool) {
		if s.turnHook != nil && in.TurnID != "" {
			hctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = s.turnHook(hctx, in.SessionID, in.TurnID, waiting, in.Kind)
		}
	}
	hook(true)

	var timeout <-chan time.Time
	if in.ExpiresAt != nil {
		t := time.NewTimer(time.Until(*in.ExpiresAt))
		defer t.Stop()
		timeout = t.C
	}

	select {
	case out := <-ch:
		if !out.system {
			hook(false)
		}
		return outcomeOf(out.in), nil
	case <-timeout:
		cur, _ := s.resolveSystem(context.Background(), in.ID, sqlite.InteractionExpired, ReasonTimeout)
		hook(false)
		if cur == nil {
			return Outcome{State: sqlite.InteractionExpired, Note: ReasonTimeout, Interaction: in}, nil
		}
		// cur is the EXPIRED record, or the answer that won the race.
		return outcomeOf(cur), nil
	case <-ctx.Done():
		if s.stopping() {
			return Outcome{}, ctx.Err()
		}
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = s.resolveSystem(cctx, in.ID, sqlite.InteractionCancelled, ReasonExecutionCancelled)
		return Outcome{}, ctx.Err()
	}
}

func outcomeOf(in *sqlite.Interaction) Outcome {
	return Outcome{State: in.State, Answer: in.Answer, By: in.AnsweredBy, Note: in.Note, Interaction: in}
}

// resolveSystem moves a still-PENDING interaction to a non-answered state
// (CANCELLED or EXPIRED). It returns the current record; when the
// interaction was already resolved the record is returned unchanged.
func (s *Service) resolveSystem(ctx context.Context, id, state, reason string) (*sqlite.Interaction, error) {
	return s.resolve(ctx, id, state, "system", reason)
}

func (s *Service) resolve(ctx context.Context, id, state, by, reason string) (*sqlite.Interaction, error) {
	in, err := s.repo.GetTx(ctx, s.db.SQL(), id)
	if err != nil {
		if errors.Is(err, sqlite.ErrNotFound) {
			return nil, ErrUnknown
		}
		return nil, err
	}
	if in.State != sqlite.InteractionPending {
		return in, ErrAlreadyResolved
	}
	now := time.Now().UTC()
	in.State, in.AnsweredBy, in.Note, in.ResolvedAt = state, by, reason, &now
	err = s.events.Commit(ctx, in.SessionID, func(tx *sqlite.Tx) error {
		if err := s.repo.ResolveTx(ctx, tx, in); err != nil {
			return err
		}
		return s.repo.SetItemContentTx(ctx, tx, in.ItemID, itemContent(in, nil))
	}, resolvedEvent(in), Event{Type: event.MessageUpdated, Payload: map[string]any{"item_id": in.ItemID, "turn_id": in.TurnID, "type": in.Kind}})
	if errors.Is(err, sqlite.ErrNotFound) {
		// Lost the race against an answer or another cancellation.
		cur, gerr := s.repo.GetTx(ctx, s.db.SQL(), id)
		if gerr != nil {
			return nil, gerr
		}
		return cur, ErrAlreadyResolved
	}
	if err != nil {
		return nil, err
	}
	return in, nil
}

func (s *Service) notify(id string, out outcome) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch, ok := s.waiters[id]; ok {
		delete(s.waiters, id)
		select {
		case ch <- out:
		default:
		}
	}
}

// TxExtra is extra work committed atomically with an answer (for a plan
// approval: the permission-mode change and its session.config_changed
// event).
type TxExtra struct {
	InTx   func(ctx context.Context, tx *sqlite.Tx) error
	Events []Event
}

// AnswerOptions tunes Answer.
type AnswerOptions struct {
	// IdempotencyKey makes a retry safe: answering an already answered
	// interaction with the key of the winning answer returns the stored
	// record instead of ErrAlreadyResolved.
	IdempotencyKey string
	// Prepare runs after validation and before the commit. plan is set
	// for plan interactions. Returning an error rejects the answer.
	Prepare func(in *sqlite.Interaction, plan *PlanAnswer) (TxExtra, error)
}

// Answer records the answer of an authorised client (the protocol layer
// checks the attachment role first: controller for questions, approver
// for plans) and wakes the waiting tool. The answer is validated against
// the interaction's payload. Answering a resolved interaction fails with
// ErrAlreadyResolved: the first answer wins.
func (s *Service) Answer(ctx context.Context, id, by string, raw json.RawMessage, opts AnswerOptions) (*sqlite.Interaction, error) {
	if by == "" {
		return nil, fmt.Errorf("%w: an answer needs an identified client", ErrInvalid)
	}
	in, err := s.repo.GetTx(ctx, s.db.SQL(), id)
	if err != nil {
		if errors.Is(err, sqlite.ErrNotFound) {
			return nil, ErrUnknown
		}
		return nil, err
	}
	replay := func(cur *sqlite.Interaction) (*sqlite.Interaction, error) {
		if opts.IdempotencyKey != "" && cur.State == sqlite.InteractionAnswered && cur.IdempotencyKey == opts.IdempotencyKey {
			return cur, nil
		}
		return nil, fmt.Errorf("%w: interaction %s is %s", ErrAlreadyResolved, cur.ID, cur.State)
	}
	if in.State != sqlite.InteractionPending {
		return replay(in)
	}

	var (
		norm      json.RawMessage
		plan      *PlanAnswer
		overrides map[string]any
	)
	switch Kind(in.Kind) {
	case KindQuestion:
		var p QuestionPayload
		if err := json.Unmarshal(in.Payload, &p); err != nil {
			return nil, fmt.Errorf("interactions: stored payload: %w", err)
		}
		if _, norm, err = ParseQuestionAnswer(p, raw); err != nil {
			return nil, err
		}
	case KindElicitation:
		var p ElicitationPayload
		if err := json.Unmarshal(in.Payload, &p); err != nil {
			return nil, fmt.Errorf("interactions: stored payload: %w", err)
		}
		if _, norm, err = ParseElicitationAnswer(p, raw); err != nil {
			return nil, err
		}
	case KindPlan:
		a, n, err := ParsePlanAnswer(raw)
		if err != nil {
			return nil, err
		}
		plan, norm = &a, n
		// The item records the plan as it stands when it is decided (the
		// user may have edited the file).
		if s.plans != nil {
			if cur, err := s.plans.Read(in.SessionID); err == nil && cur.Exists {
				overrides = map[string]any{"plan": cur.Content}
			}
		}
	default:
		return nil, fmt.Errorf("%w: unknown interaction kind %q", ErrInvalid, in.Kind)
	}

	var extra TxExtra
	if opts.Prepare != nil {
		if extra, err = opts.Prepare(in, plan); err != nil {
			return nil, err
		}
	}

	now := time.Now().UTC()
	in.State, in.Answer, in.AnsweredBy, in.IdempotencyKey, in.ResolvedAt = sqlite.InteractionAnswered, norm, by, opts.IdempotencyKey, &now
	evs := append([]Event{
		resolvedEvent(in),
		{Type: event.MessageUpdated, Payload: map[string]any{"item_id": in.ItemID, "turn_id": in.TurnID, "type": in.Kind}},
	}, extra.Events...)
	err = s.events.Commit(ctx, in.SessionID, func(tx *sqlite.Tx) error {
		if err := s.repo.ResolveTx(ctx, tx, in); err != nil {
			return err
		}
		if err := s.repo.SetItemContentTx(ctx, tx, in.ItemID, itemContent(in, overrides)); err != nil {
			return err
		}
		if extra.InTx != nil {
			return extra.InTx(ctx, tx)
		}
		return nil
	}, evs...)
	if errors.Is(err, sqlite.ErrNotFound) {
		cur, gerr := s.repo.GetTx(ctx, s.db.SQL(), id)
		if gerr != nil {
			return nil, gerr
		}
		return replay(cur)
	}
	if err != nil {
		return nil, err
	}
	s.notify(in.ID, outcome{in: in})
	return in, nil
}

// Cancel declines a pending interaction on behalf of a client (Esc in a
// question or plan dialog). The waiting tool resumes and tells the model
// the user declined; the turn continues.
func (s *Service) Cancel(ctx context.Context, id, by, reason string) (*sqlite.Interaction, error) {
	if by == "" {
		return nil, fmt.Errorf("%w: a cancellation needs an identified client", ErrInvalid)
	}
	if reason == "" {
		reason = ReasonDeclined
	}
	in, err := s.resolve(ctx, id, sqlite.InteractionCancelled, by, reason)
	if err != nil {
		if errors.Is(err, ErrAlreadyResolved) && in != nil {
			return nil, fmt.Errorf("%w: interaction %s is %s", ErrAlreadyResolved, in.ID, in.State)
		}
		return nil, err
	}
	s.notify(in.ID, outcome{in: in})
	return in, nil
}

// CancelPendingForTurn cancels every pending interaction of a turn that
// is going away and releases the tools waiting on them. It returns the
// number cancelled. During daemon shutdown it is a no-op.
func (s *Service) CancelPendingForTurn(ctx context.Context, turnID, reason string) (int, error) {
	if turnID == "" || s.stopping() {
		return 0, nil
	}
	if reason == "" {
		reason = ReasonExecutionCancelled
	}
	pending, err := s.repo.ListTx(ctx, s.db.SQL(), "", sqlite.InteractionPending)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range pending {
		if p.TurnID != turnID {
			continue
		}
		in, err := s.resolveSystem(ctx, p.ID, sqlite.InteractionCancelled, reason)
		if errors.Is(err, ErrAlreadyResolved) {
			continue
		}
		if err != nil {
			return n, err
		}
		n++
		s.notify(in.ID, outcome{in: in, system: true})
	}
	return n, nil
}

// Recover runs at daemon start, before any execution exists: no tool is
// left waiting, so every PENDING interaction becomes CANCELLED (reason
// "daemon restart") with a durable interaction.cancelled event. The
// application interrupts the owning turns. It returns the number
// cancelled.
func (s *Service) Recover(ctx context.Context) (int, error) {
	pending, err := s.repo.ListTx(ctx, s.db.SQL(), "", sqlite.InteractionPending)
	if err != nil {
		return 0, fmt.Errorf("interactions: recover: %w", err)
	}
	n := 0
	for _, p := range pending {
		if _, err := s.resolveSystem(ctx, p.ID, sqlite.InteractionCancelled, ReasonDaemonRestart); err != nil {
			if errors.Is(err, ErrAlreadyResolved) {
				continue
			}
			return n, fmt.Errorf("interactions: recover %s: %w", p.ID, err)
		}
		n++
	}
	return n, nil
}

// Get returns one interaction.
func (s *Service) Get(ctx context.Context, id string) (*sqlite.Interaction, error) {
	in, err := s.repo.GetTx(ctx, s.db.SQL(), id)
	if errors.Is(err, sqlite.ErrNotFound) {
		return nil, ErrUnknown
	}
	return in, err
}

// List returns interactions, newest first, optionally filtered by session
// and state.
func (s *Service) List(ctx context.Context, sessionID, state string) ([]*sqlite.Interaction, error) {
	switch state {
	case "", sqlite.InteractionPending, sqlite.InteractionAnswered, sqlite.InteractionCancelled, sqlite.InteractionExpired:
	default:
		return nil, fmt.Errorf("%w: unknown state %q", ErrInvalid, state)
	}
	return s.repo.ListTx(ctx, s.db.SQL(), sessionID, state)
}
