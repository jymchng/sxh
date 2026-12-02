// Package runtime implements the native sxh actor runtime: a lightweight,
// goroutine-per-actor engine with bounded mailboxes, explicit lifecycle,
// one-for-one supervision, an actor registry and correlation-based Ask.
//
// Design rules (normative, from the PRD):
//   - one goroutine per actor, never one goroutine per message;
//   - actor state is owned exclusively by the actor;
//   - mailboxes are bounded; overflow policy is configurable;
//   - Ask uses no unbounded goroutines and leaks nothing on cancellation;
//   - delivery is at-most-once in memory; exactly-once effects belong to
//     the durable control plane, not the runtime;
//   - supervision is one-for-one with restart limits, backoff, terminal
//     stop-on-failure and escalation to a parent handler.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/actor/lifecycle"
	"github.com/sxh-io/sxh/internal/actor/mailbox"
	"github.com/sxh-io/sxh/internal/actor/message"
	"github.com/sxh-io/sxh/internal/actor/registry"
	"github.com/sxh-io/sxh/internal/observability"
)

// Actor processes messages sequentially. It must not spawn per-message
// goroutines that outlive Receive, and must honour ctx cancellation.
type Actor interface {
	Receive(ctx context.Context, msg message.Message) error
}

// Factory constructs (or reconstructs) an actor instance. Factories are
// required for restartable actors.
type Factory func() (Actor, error)

// Starter is an optional hook executed before the actor enters Running.
type Starter interface {
	OnStart(ctx context.Context) error
}

// Stopper is an optional hook executed after graceful drain completes.
type Stopper interface {
	OnStop(ctx context.Context)
}

// FailureAction selects behaviour when the restart budget is exhausted.
type FailureAction int

const (
	// FailureRestart restarts with backoff; on exhaustion the actor stops.
	FailureRestart FailureAction = iota
	// FailureStop stops the actor terminally (state FAILED) on failure.
	FailureStop
	// FailureEscalate notifies the escalation handler, then stops.
	FailureEscalate
)

func (a FailureAction) String() string {
	switch a {
	case FailureRestart:
		return "restart"
	case FailureStop:
		return "stop"
	case FailureEscalate:
		return "escalate"
	default:
		return "unknown"
	}
}

// Supervision is the one-for-one restart policy applied per actor. Action
// only differentiates behaviour once MaxRestarts within Window is used up.
type Supervision struct {
	MaxRestarts    int
	Window         time.Duration
	BackoffInitial time.Duration
	BackoffMax     time.Duration
	Action         FailureAction
}

// DefaultSupervision matches the documented daemon defaults.
func DefaultSupervision() Supervision {
	return Supervision{
		MaxRestarts:    3,
		Window:         30 * time.Second,
		BackoffInitial: 50 * time.Millisecond,
		BackoffMax:     2 * time.Second,
		Action:         FailureRestart,
	}
}

// backoff computes the delay before restart number n (1-based): exponential
// from BackoffInitial doubling up to BackoffMax.
func (s Supervision) backoff(n int) time.Duration {
	if n <= 1 {
		return s.BackoffInitial
	}
	d := s.BackoffInitial
	for i := 1; i < n && d < s.BackoffMax; i++ {
		d *= 2
	}
	if d > s.BackoffMax {
		d = s.BackoffMax
	}
	return d
}

// FailureInfo describes an actor failure for escalation handlers.
type FailureInfo struct {
	ActorID      string
	Kind         string
	Err          error
	PanicValue   any
	RestartCount int
}

// EscalationHandler is invoked when a failure escalates. It must not block.
type EscalationHandler func(FailureInfo)

// Engine errors.
var (
	ErrNotFound     = errors.New("runtime: actor not found")
	ErrDuplicate    = errors.New("runtime: duplicate actor id")
	ErrShuttingDown = errors.New("runtime: engine is shutting down")
)

type entry struct {
	id, kind string

	mu       sync.Mutex
	actor    Actor
	factory  Factory
	state    lifecycle.State
	pending  map[string]*message.Request
	restarts []time.Time
	lastErr  error
	breaking bool // run loop exits after the current message

	mb     *mailbox.Mailbox
	actx   context.Context
	cancel context.CancelFunc

	supervision Supervision

	// gen identifies the current run-session generation. Each supervised
	// restart increments it so a stale run-loop goroutine exiting late can
	// never finalise (or terminate) the freshly restarted actor instance.
	gen uint64

	done     chan struct{} // closed on terminal termination
	doneOnce sync.Once
}

// Engine hosts actors and supervises their lifecycle.
type Engine struct {
	mu       sync.RWMutex
	entries  map[string]*entry
	registry *registry.Registry
	logger   *slog.Logger
	metrics  *observability.Registry

	capacity          int
	policy            mailbox.Policy
	supervision       Supervision
	escalation        EscalationHandler
	lifecycleObserver lifecycle.Observer

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	stopping atomic.Bool
}

// NewEngine creates an engine; apply Options for customisation.
func NewEngine(opts ...Option) *Engine {
	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{
		entries:  map[string]*entry{},
		registry: registry.New(),
		logger:   slog.Default(),
		capacity: 1024,
		policy:   mailbox.PolicyBlock,
		supervision: Supervision{
			MaxRestarts: 3, Window: 30 * time.Second,
			BackoffInitial: 50 * time.Millisecond, BackoffMax: 2 * time.Second,
			Action: FailureRestart,
		},
		ctx:    ctx,
		cancel: cancel,
	}
	for _, o := range opts {
		o(e)
	}
	return e
}

// Registry exposes the engine's actor registry.
func (e *Engine) Registry() *registry.Registry { return e.registry }

// Spawn creates, registers and starts an actor. The actor transitions
// CREATED -> STARTING -> (OnStart) -> RUNNING before Spawn returns.
func (e *Engine) Spawn(id, kind string, factory Factory, opts ...SpawnOption) (*Ref, error) {
	o := spawnOpts{capacity: e.capacity, policy: e.policy, supervision: e.supervision}
	for _, opt := range opts {
		opt(&o)
	}
	if factory == nil {
		return nil, errors.New("runtime: nil actor factory")
	}

	e.mu.Lock()
	if e.stopping.Load() {
		e.mu.Unlock()
		return nil, ErrShuttingDown
	}
	if _, exists := e.entries[id]; exists {
		e.mu.Unlock()
		return nil, fmt.Errorf("%w: %s", ErrDuplicate, id)
	}
	if err := e.registry.Register(id, kind); err != nil {
		e.mu.Unlock()
		return nil, err
	}
	actor, err := factory()
	if err != nil {
		e.registry.Remove(id)
		e.mu.Unlock()
		return nil, fmt.Errorf("runtime: factory for %s: %w", id, err)
	}
	actx, cancel := context.WithCancel(e.ctx)
	ent := &entry{
		id: id, kind: kind,
		actor: actor, factory: factory,
		state:   lifecycle.Created,
		pending: map[string]*message.Request{},
		mb: mailbox.New(o.capacity, o.policy,
			func(m message.Message) { e.metricsInc("sxh_mailbox_dropped_total", id) }),
		actx:        actx,
		cancel:      cancel,
		supervision: o.supervision,
		done:        make(chan struct{}),
	}
	e.entries[id] = ent
	e.wg.Add(1) // one run-session slot; released by finalizeTerminal
	e.mu.Unlock()

	e.transition(ent, lifecycle.Starting, "spawn")
	if s, ok := actor.(Starter); ok {
		if err := s.OnStart(actx); err != nil {
			e.finalizeSpawnFailure(ent, err)
			return nil, fmt.Errorf("runtime: OnStart for %s: %w", id, err)
		}
	}
	e.transition(ent, lifecycle.Running, "started")
	go e.run(ent)
	e.metricsInc("sxh_actor_spawns_total", id)
	e.logger.Debug("actor spawned", "id", id, "kind", kind)
	return &Ref{e: e, id: id, kind: kind}, nil
}

// finalizeSpawnFailure cleans up an actor whose OnStart failed before any
// run loop existed.
func (e *Engine) finalizeSpawnFailure(ent *entry, cause error) {
	e.mu.Lock()
	delete(e.entries, ent.id)
	e.mu.Unlock()
	ent.mu.Lock()
	if !ent.state.Terminal() {
		e.transitionLocked(ent, lifecycle.Failed, "OnStart failed")
	}
	ent.mu.Unlock()
	ent.mb.Close()
	e.failPending(ent, cause)
	ent.cancel()
	ent.doneOnce.Do(func() { close(ent.done) })
	e.wg.Done()
	e.logger.Error("actor failed during start", "actor", ent.id, "err", cause)
}

// Get returns the reference for a live actor.
func (e *Engine) Get(id string) (*Ref, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	ent, ok := e.entries[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return &Ref{e: e, id: id, kind: ent.kind}, nil
}

// Tell delivers a message without waiting for a response.
func (e *Engine) Tell(ctx context.Context, id string, msg message.Message) error {
	ref, err := e.Get(id)
	if err != nil {
		return err
	}
	return ref.Tell(ctx, msg)
}

// Ask submits a correlated request and waits for the single response,
// ctx cancellation or actor termination.
func (e *Engine) Ask(ctx context.Context, id string, payload message.Message) (any, error) {
	ref, err := e.Get(id)
	if err != nil {
		return nil, err
	}
	return ref.Ask(ctx, payload)
}

// Stop initiates graceful termination of one actor and waits for it.
func (e *Engine) Stop(ctx context.Context, id string) error {
	ref, err := e.Get(id)
	if err != nil {
		return err
	}
	return ref.Stop(ctx)
}

// Shutdown gracefully stops every actor. Mailboxes stop accepting new
// messages immediately; queued messages are processed before exit. When
// ctx expires first, remaining actor contexts are hard-cancelled.
func (e *Engine) Shutdown(ctx context.Context) error {
	e.stopping.Store(true)
	e.mu.RLock()
	entries := make([]*entry, 0, len(e.entries))
	for _, ent := range e.entries {
		entries = append(entries, ent)
	}
	e.mu.RUnlock()

	for _, ent := range entries {
		ent.mu.Lock()
		if !ent.state.Terminal() && ent.state != lifecycle.Stopping {
			e.transitionLocked(ent, lifecycle.Stopping, "engine shutdown")
		}
		// Closing the mailbox is unconditional: running actors drain their
		// queued messages and exit; failed actors awaiting a restart lose
		// their intake (documented at-most-once in-memory semantics).
		ent.mb.Close()
		ent.mu.Unlock()
	}

	for _, ent := range entries {
		select {
		case <-ent.done:
		case <-ctx.Done():
			for _, ent2 := range entries {
				select {
				case <-ent2.done:
				default:
					ent2.mu.Lock()
					restartPending := ent2.state == lifecycle.Failed && ent2.mb.Closed()
					ent2.mu.Unlock()
					if restartPending {
						e.cleanupAbortedRestart(ent2)
					} else {
						ent2.cancel()
					}
				}
			}
			hardCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			for _, ent2 := range entries {
				select {
				case <-ent2.done:
				case <-hardCtx.Done():
					cancel()
					e.failPending(ent2, message.ErrActorStopped)
					return fmt.Errorf("runtime: actor %s did not terminate", ent2.id)
				}
			}
			cancel()
			return ctx.Err()
		}
	}

	for _, ent := range entries {
		select {
		case <-ent.done:
		default:
			e.failPending(ent, message.ErrActorStopped)
		}
	}
	e.cancel()
	e.logger.Info("actor engine shut down", "actors", len(entries))
	return nil
}

// Stats returns a live snapshot of actor mailbox depths.
func (e *Engine) Stats() map[string]mailbox.Stats {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]mailbox.Stats, len(e.entries))
	for id, ent := range e.entries {
		out[id] = ent.mb.Stats()
	}
	return out
}

// Count returns the number of live actors.
func (e *Engine) Count() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return len(e.entries)
}

// ---- internal mechanics ----

func (e *Engine) transition(ent *entry, to lifecycle.State, reason string) {
	ent.mu.Lock()
	defer ent.mu.Unlock()
	e.transitionLocked(ent, to, reason)
}

func (e *Engine) transitionLocked(ent *entry, to lifecycle.State, reason string) {
	from := ent.state
	if from == to {
		return
	}
	if !lifecycle.CanTransition(from, to) {
		e.logger.Warn("invalid lifecycle transition suppressed",
			"actor", ent.id, "from", from.String(), "to", to.String())
		return
	}
	ent.state = to
	e.registry.SetState(ent.id, to)
	e.metricsInc("sxh_actor_transitions_total", ent.id)
	if e.lifecycleObserver != nil {
		e.lifecycleObserver(lifecycle.Transition{
			ActorID: ent.id, From: from, To: to, Reason: reason,
			Timestamp: time.Now().UTC().UnixNano(),
		})
	}
}

func (e *Engine) trackPending(ent *entry, req *message.Request) error {
	ent.mu.Lock()
	defer ent.mu.Unlock()
	if ent.state.Terminal() || ent.state == lifecycle.Stopping {
		return message.ErrActorStopped
	}
	ent.pending[req.ID] = req
	return nil
}

func (e *Engine) untrackPending(ent *entry, reqID string) {
	ent.mu.Lock()
	delete(ent.pending, reqID)
	ent.mu.Unlock()
}

func (e *Engine) failPending(ent *entry, err error) {
	if err == nil {
		err = message.ErrActorStopped
	}
	ent.mu.Lock()
	pending := ent.pending
	ent.pending = map[string]*message.Request{}
	ent.mu.Unlock()
	for _, req := range pending {
		req.Respond(message.Error(err))
	}
}

// run is the actor's single processing goroutine. It captures its run
// session generation so a late exit after a supervised restart cannot
// interfere with the successor session.
func (e *Engine) run(ent *entry) {
	ent.mu.Lock()
	gen := ent.gen
	ent.mu.Unlock()
	for {
		msg, ok := ent.mb.Dequeue(ent.actx)
		if !ok {
			break // closed+drained, or hard-cancelled
		}
		e.process(ent, msg)
		ent.mu.Lock()
		brk := ent.breaking
		ent.mu.Unlock()
		if brk {
			break
		}
	}
	e.runExit(ent, gen)
}

func (e *Engine) process(ent *entry, msg message.Message) {
	start := time.Now()
	var panicValue any
	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				panicValue = r
				err = fmt.Errorf("actor panic: %v", r)
			}
		}()
		return ent.actor.Receive(ent.actx, msg)
	}()

	e.metricsInc("sxh_actor_messages_total", ent.id)
	e.metricsObserve("sxh_actor_message_latency_seconds", time.Since(start).Seconds(), ent.id)

	if req, ok := msg.(*message.Request); ok {
		if err != nil {
			req.Respond(message.Error(err))
		} else {
			// Deterministic answer for silent handlers.
			req.Respond(message.Error(message.ErrNotHandled))
		}
	}
	if err != nil {
		e.fail(ent, err, panicValue)
	}
}

// fail applies supervision to a failed actor.
func (e *Engine) fail(ent *entry, cause error, panicValue any) {
	e.metricsInc("sxh_actor_failures_total", ent.id)

	ent.mu.Lock()
	if e.stopping.Load() || ent.state.Terminal() || ent.state == lifecycle.Stopping {
		ent.mu.Unlock()
		return
	}
	now := time.Now().UTC()
	ent.lastErr = cause
	cutoff := now.Add(-ent.supervision.Window)
	kept := ent.restarts[:0]
	for _, ts := range ent.restarts {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	ent.restarts = append(kept, now)
	restartCount := len(ent.restarts)
	ent.mu.Unlock()

	_ = e.registry.Update(ent.id, func(rec registry.Record) registry.Record {
		rec.RestartCount = restartCount
		if cause != nil {
			rec.LastError = cause.Error()
		}
		return rec
	})

	switch ent.supervision.Action {
	case FailureStop:
		e.terminate(ent, cause)
	case FailureEscalate:
		if e.escalation != nil {
			e.escalation(FailureInfo{
				ActorID: ent.id, Kind: ent.kind, Err: cause,
				PanicValue: panicValue, RestartCount: restartCount,
			})
		}
		e.terminate(ent, cause)
	default: // FailureRestart: one-for-one restart until the budget is used up
		exhausted := restartCount > ent.supervision.MaxRestarts
		if exhausted {
			e.terminate(ent, cause)
			return
		}
		e.scheduleRestart(ent, cause, restartCount)
	}
}

// scheduleRestart parks the actor in FAILED and arranges a delayed
// one-for-one restart on a fresh run-session.
func (e *Engine) scheduleRestart(ent *entry, cause error, restartCount int) {
	ent.mu.Lock()
	e.transitionLocked(ent, lifecycle.Failed, cause.Error())
	ent.breaking = true // current run loop exits after the failing message
	ent.mu.Unlock()

	// Reserve the next run session before the timer fires so Shutdown can
	// never race a spawn (see the runtime design documentation).
	e.wg.Add(1)
	delay := ent.supervision.backoff(restartCount)
	time.AfterFunc(delay, func() { e.doRestart(ent, cause, restartCount) })
}

func (e *Engine) doRestart(ent *entry, cause error, restartCount int) {
	defer e.wg.Done() // release the session reserved by scheduleRestart
	ent.mu.Lock()
	if e.stopping.Load() || ent.state != lifecycle.Failed {
		ent.mu.Unlock()
		e.cleanupAbortedRestart(ent)
		return
	}
	newActor, err := ent.factory()
	if err != nil {
		ent.mu.Unlock()
		e.scheduleRestart(ent, fmt.Errorf("factory during restart: %w", err), restartCount+1)
		return
	}
	if s, ok := newActor.(Starter); ok {
		if err := s.OnStart(ent.actx); err != nil {
			ent.mu.Unlock()
			e.scheduleRestart(ent, fmt.Errorf("OnStart during restart: %w", err), restartCount+1)
			return
		}
	}
	ent.actor = newActor
	now := time.Now().UTC()
	_ = e.registry.Update(ent.id, func(rec registry.Record) registry.Record {
		rec.RestartCount = restartCount
		rec.LastRestart = &now
		rec.LastError = ""
		return rec
	})
	ent.gen++            // invalidate the failed run session; see runExit
	ent.breaking = false // the successor session must keep processing
	e.transitionLocked(ent, lifecycle.Restarting, "supervised restart")
	e.transitionLocked(ent, lifecycle.Running, "restart complete")
	e.metricsInc("sxh_actor_restarts_total", ent.id)
	ent.mu.Unlock()

	e.wg.Add(1)
	go e.run(ent)
}

// cleanupAbortedRestart finalises an actor whose pending restart was
// cancelled (engine shutdown). It releases no WaitGroup slot: the slot
// reserved by scheduleRestart is released by doRestart's caller-side defer.
func (e *Engine) cleanupAbortedRestart(ent *entry) {
	e.failPending(ent, message.ErrActorStopped)
	ent.mb.Close()
	ent.cancel()
	e.mu.Lock()
	_, live := e.entries[ent.id]
	if live {
		delete(e.entries, ent.id)
	}
	e.mu.Unlock()
	if live {
		ent.doneOnce.Do(func() { close(ent.done) })
	}
}

// terminate performs a terminal stop with state FAILED (stop-on-failure).
// The current run loop observes breaking and exits, and runExit performs
// the terminal cleanup.
func (e *Engine) terminate(ent *entry, cause error) {
	ent.mu.Lock()
	if ent.state.Terminal() {
		ent.mu.Unlock()
		return
	}
	e.transitionLocked(ent, lifecycle.Failed, "terminal failure")
	ent.breaking = true
	ent.mu.Unlock()
	ent.mb.Close()
	e.failPending(ent, message.ErrActorStopped)
	if cause != nil {
		e.logger.Error("actor terminated with failure", "actor", ent.id, "err", cause)
	}
}

// runExit finalises a run-loop session. A stale session (its generation
// was superseded by a supervised restart) only releases its WaitGroup
// slot: ownership of the entry belongs to the successor session.
func (e *Engine) runExit(ent *entry, gen uint64) {
	ent.mu.Lock()
	if gen != ent.gen {
		ent.mu.Unlock()
		e.wg.Done()
		return
	}
	st := ent.state
	if st == lifecycle.Failed && !ent.mb.Closed() {
		// Failed awaiting supervised restart: ownership belongs to
		// doRestart, which reserved this session's WaitGroup slot.
		ent.mu.Unlock()
		e.wg.Done()
		return
	}
	if !st.Terminal() {
		e.transitionLocked(ent, lifecycle.Stopping, "run loop exit")
		e.transitionLocked(ent, lifecycle.Stopped, "drained")
	}
	terminal := ent.state
	ent.mu.Unlock()

	e.finalizeTerminal(ent, terminal)
}

// finalizeTerminal releases resources of a terminally stopped actor.
func (e *Engine) finalizeTerminal(ent *entry, terminal lifecycle.State) {
	if s, ok := ent.actor.(Stopper); ok && terminal == lifecycle.Stopped {
		s.OnStop(context.Background())
	}
	e.failPending(ent, message.ErrActorStopped)
	ent.mb.Close()
	ent.cancel()

	e.mu.Lock()
	delete(e.entries, ent.id)
	e.mu.Unlock()

	if terminal == lifecycle.Stopped {
		e.registry.Remove(ent.id)
	}
	ent.doneOnce.Do(func() { close(ent.done) })
	e.metricsInc("sxh_actor_stops_total", ent.id)
	e.wg.Done()
}

func (e *Engine) metricsInc(name, actor string) {
	if e.metrics != nil {
		e.metrics.IncCounter(name, "actor", actor)
	}
}

func (e *Engine) metricsObserve(name string, v float64, actor string) {
	if e.metrics != nil {
		e.metrics.Observe(name, v, "actor", actor)
	}
}
