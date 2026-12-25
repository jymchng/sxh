package application

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/events"
)

// ---- caller identity ----

// Caller identifies who made a protocol request. The server puts it in
// the request context (WithCaller); configuration validators, session
// create checks and handlers read it with CallerFrom.
type Caller struct {
	ClientID string
	// TransportRole is the connection's role (anonymous, token or
	// runtime.auth).
	TransportRole attachment.Role
	// SessionID is the session the method resolved for authorization
	// ("" for methods without one); Role is the caller's attachment role
	// on it ("" when not attached).
	SessionID string
	Role      attachment.Role
	// Terminal: the caller is a program a person runs at a terminal of
	// this machine: an admin connection on the Unix control socket whose
	// client process the daemon checked when it connected (not started
	// by a session's command, not detached, with a controlling
	// terminal). Only the server sets it; a remote client, a session's
	// socket and a client the daemon could not read never have it.
	// What a session may take as the person's own choice (the plugin
	// directories of --plugin-dir) asks for it.
	Terminal bool
}

type callerKey struct{}

// WithCaller returns ctx carrying c.
func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// CallerFrom returns the caller recorded in ctx (ok=false for internal
// calls: recovery, queue drains, modules).
func CallerFrom(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(callerKey{}).(Caller)
	return c, ok
}

// ---- coded errors ----

// CodedError is an application error with a protocol error code and
// structured data. The server maps it to a JSON-RPC error with exactly
// that code, message and data (wrapping with %w keeps it detectable).
// Areas use codes from the range reserved for them in docs/protocol.md,
// e.g. NewCodedError(-32006, "untrusted_workspace", map[string]any{"path": p}).
type CodedError struct {
	Code    int
	Message string
	Data    any
}

func (e *CodedError) Error() string {
	if e.Data != nil {
		return fmt.Sprintf("%s (code %d): %v", e.Message, e.Code, e.Data)
	}
	return fmt.Sprintf("%s (code %d)", e.Message, e.Code)
}

// NewCodedError builds a CodedError.
func NewCodedError(code int, msg string, data any) error {
	return &CodedError{Code: code, Message: msg, Data: data}
}

// ---- session create checks ----

// SessionCreateCheck vets a session before it is persisted (workspace
// trust, quotas, ...); an error rejects session.create and nothing is
// written. opts.WorkspacePath is the resolved workspace root. The
// request's Caller is in ctx for protocol calls.
type SessionCreateCheck func(ctx context.Context, opts CreateOptions) error

// RegisterSessionCreateCheck adds a create check (all must accept; they
// run in registration order).
func (s *Services) RegisterSessionCreateCheck(c SessionCreateCheck) {
	if c == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.createChecks = append(s.ext.createChecks, c)
}

func (s *Services) runSessionCreateChecks(ctx context.Context, opts CreateOptions) error {
	s.ext.mu.RLock()
	checks := append([]SessionCreateCheck(nil), s.ext.createChecks...)
	s.ext.mu.RUnlock()
	for _, c := range checks {
		if err := c(ctx, opts); err != nil {
			return err
		}
	}
	return nil
}

// ---- turn-start hooks ----

// TurnStart describes a turn about to start: it is still PENDING/QUEUED,
// and its user_message item is not persisted yet.
type TurnStart struct {
	SessionID     string
	TurnID        string
	WorkspacePath string
	Input         string
	Source        string            // SourceUser, SourceMonitor, ...
	Meta          map[string]string // turn metadata (read-only)
}

// TurnStartDecision is a turn-start hook's verdict.
type TurnStartDecision struct {
	// Block stops the turn: it ends CANCELLED with error
	// "blocked: <Reason>" and no user_message item is written.
	Block  bool
	Reason string
	// Hook says which hook blocked it and how; nil: the turn ends with
	// the error alone.
	Hook *PromptHook
	// AdditionalContext is persisted as a context item right after the
	// user message and sent to the model with it.
	AdditionalContext string
}

// TurnStartHook runs when a turn is about to start (submitted or
// drained from the queue). Hooks run in registration order on the
// session actor, within TurnStartHookTimeout in total: keep them short.
// The first Block wins; additional contexts are joined. An error fails
// the turn ("turn start hook: <err>").
type TurnStartHook func(ctx context.Context, t TurnStart) (TurnStartDecision, error)

// TurnStartHookTimeout bounds all turn-start hooks of one turn.
var TurnStartHookTimeout = 2 * time.Minute

// RegisterTurnStartHook adds a turn-start hook.
func (s *Services) RegisterTurnStartHook(h TurnStartHook) {
	if h == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.turnStart = append(s.ext.turnStart, h)
}

func (s *Services) runTurnStartHooks(ctx context.Context, t TurnStart) (TurnStartDecision, error) {
	s.ext.mu.RLock()
	hooks := append([]TurnStartHook(nil), s.ext.turnStart...)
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
			return TurnStartDecision{Block: true, Reason: d.Reason, Hook: d.Hook}, nil
		}
	}
	out.AdditionalContext = strings.Join(extra, "\n\n")
	return out, nil
}

// contextItemFor builds the context item carrying turn-start additional
// context (content {text, source}).
func contextItemFor(sessionID, turnID, text string) (*conversation.Item, error) {
	return conversation.NewContext(sessionID, turnID, text, "turn_start_hook")
}

// ---- event listeners ----

// EventListener receives a durable event after it was committed and
// delivered to the live bus. Listeners run on their own goroutine per
// registration, in delivery order; they may block (a slow listener only
// delays itself) and may call back into Services. Delivery is in-process
// and best-effort: events committed while the daemon was down, or
// beyond maxListenerBacklog pending per listener, are not delivered
// (dropped events are logged), and the dispatcher's at-least-once retry
// can repeat an event (dedupe on Envelope.ID). Consumers that must not
// miss an event use a commit hook (transactional) or read the log in
// Module.Recover.
type EventListener func(ctx context.Context, env events.Envelope)

// maxListenerBacklog bounds the pending events of one listener.
const maxListenerBacklog = 65536

// OnEvent registers a listener for one durable event type ("*" for all
// types). Typical use from Module.Init: session.created → SessionStart
// hooks; permission.requested → notifications.
func (s *Services) OnEvent(eventType string, fn EventListener) {
	s.events.listeners.mu.Lock()
	if s.events.listeners.scopeOf == nil {
		s.events.listeners.scopeOf = s.listenerScope
	}
	s.events.listeners.mu.Unlock()
	s.events.OnEvent(eventType, fn)
}

// listenerScope is the call scope a listener of a session's event reads
// the session's state through (PERF-DMN-11): the session's running call,
// else the call that ran last. What the listener derives from the
// session row and the settings is then what that call derived, under the
// same generations (a change since is worked out again), instead of a
// work-out per listener whose count would depend on when the listener
// runs.
func (s *Services) listenerScope(sessionID string) *callScope {
	st := s.existingState(sessionID)
	if st == nil {
		return nil
	}
	if sc := st.cur.Load(); sc != nil {
		return sc
	}
	return st.last.Load()
}

type listenerSet struct {
	// delivered counts the durable events handed to notify, pending the
	// listener calls queued and not yet ended (ListenerCounts).
	delivered, pending atomic.Int64

	mu     sync.Mutex
	byType map[string][]*listener
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	closed bool
	// scopeOf gives a session's event to its listeners with the call
	// scope of the session (Services.listenerScope).
	scopeOf func(sessionID string) *callScope
}

type listener struct {
	typ   string
	fn    EventListener
	mu    sync.Mutex
	queue []events.Envelope
	wake  chan struct{}
	// scopeOf: listenerSet.scopeOf when the listener was registered.
	scopeOf func(sessionID string) *callScope
}

// OnEvent registers a listener (see Services.OnEvent).
func (e *EventService) OnEvent(eventType string, fn EventListener) {
	if eventType == "" || fn == nil {
		return
	}
	ls := &e.listeners
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if ls.closed {
		return
	}
	if ls.byType == nil {
		ls.byType = map[string][]*listener{}
		ls.ctx, ls.cancel = context.WithCancel(context.Background())
	}
	l := &listener{typ: eventType, fn: fn, wake: make(chan struct{}, 1), scopeOf: ls.scopeOf}
	ls.byType[eventType] = append(ls.byType[eventType], l)
	ls.wg.Add(1)
	go e.runListener(ls.ctx, l)
}

// notify queues env for every matching listener.
func (e *EventService) notify(env events.Envelope) {
	ls := &e.listeners
	defer ls.delivered.Add(1)
	ls.mu.Lock()
	if ls.closed || len(ls.byType) == 0 {
		ls.mu.Unlock()
		return
	}
	targets := append(append([]*listener(nil), ls.byType[env.Type]...), ls.byType["*"]...)
	ls.mu.Unlock()
	for _, l := range targets {
		l.mu.Lock()
		if len(l.queue) >= maxListenerBacklog {
			l.mu.Unlock()
			e.logger.Warn("event listener backlog full; event dropped", "type", env.Type, "listener", l.typ, "event", env.ID)
			continue
		}
		l.queue = append(l.queue, env)
		ls.pending.Add(1)
		l.mu.Unlock()
		select {
		case l.wake <- struct{}{}:
		default:
		}
	}
}

func (e *EventService) runListener(ctx context.Context, l *listener) {
	defer e.listeners.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.wake:
		}
		for {
			l.mu.Lock()
			if len(l.queue) == 0 {
				l.mu.Unlock()
				break
			}
			env := l.queue[0]
			l.queue[0] = events.Envelope{}
			l.queue = l.queue[1:]
			l.mu.Unlock()
			if ctx.Err() != nil {
				return
			}
			func() {
				defer func() {
					if r := recover(); r != nil {
						e.logger.Error("event listener panicked", "type", env.Type, "panic", r)
					}
				}()
				lctx := ctx
				if l.scopeOf != nil && env.SessionID != "" {
					if sc := l.scopeOf(env.SessionID); sc != nil {
						lctx = context.WithValue(ctx, callScopeKey{}, sc)
					}
				}
				defer e.listeners.pending.Add(-1)
				l.fn(lctx, env)
			}()
		}
	}
}

// ListenerCounts returns the durable events delivered to the event
// listeners so far and the listener calls not yet ended (measurement:
// the SQL count guards wait for the listeners of what they ran).
func (s *Services) ListenerCounts() (delivered, pending int64) {
	ls := &s.events.listeners
	return ls.delivered.Load(), ls.pending.Load()
}

// closeListeners stops listener goroutines (their ctx is cancelled) and
// waits for them until ctx ends.
func (e *EventService) closeListeners(ctx context.Context) {
	ls := &e.listeners
	ls.mu.Lock()
	if ls.closed {
		ls.mu.Unlock()
		return
	}
	ls.closed = true
	cancel := ls.cancel
	ls.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	done := make(chan struct{})
	go func() { ls.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}
