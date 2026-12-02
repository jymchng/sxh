// Package runtime implements the native sxh actor runtime: a lightweight,
// goroutine-per-actor engine with bounded mailboxes, an explicit lifecycle,
// one-for-one supervision, an actor registry and correlation-based Ask.
//
// In the sxh architecture actors own independent mutable state. The
// application layer ([github.com/sxh-io/sxh/internal/application])
// spawns a "system" actor and one "session" actor per live session
// (ID "session:<id>") on a single [Engine]; provider clients,
// repositories and the agent loop are ordinary components, not actors.
//
// # Design rules
//
//   - One goroutine per actor, never one goroutine per message: each
//     actor has a single run-loop goroutine that dequeues from its
//     mailbox and calls [Actor.Receive] sequentially.
//   - Actor state is owned exclusively by the actor. Other goroutines
//     interact with it only by sending messages through a [Ref].
//   - Mailboxes are bounded; the overflow policy (block, fail or drop) is
//     configurable per engine ([WithCapacity], [WithPolicy]) and per actor
//     ([WithMailbox]); see [github.com/sxh-io/sxh/internal/actor/mailbox].
//   - Delivery is at-most-once and FIFO per mailbox in memory; exactly-once
//     effects belong to the durable control plane, not the runtime. The
//     message whose handling failed is not retried; messages still queued
//     stay in the retained mailbox and are processed by the restarted
//     instance.
//   - Ask spawns no goroutines of its own (only a blocked mailbox send
//     briefly uses the mailbox's transient context watcher) and leaks
//     nothing on cancellation.
//
// # Using the engine
//
//	e := runtime.NewEngine(runtime.WithCapacity(256))
//	ref, err := e.Spawn("session:ses_1", "session", func() (runtime.Actor, error) {
//		return newSessionActor(), nil
//	})
//	...
//	_ = ref.Tell(ctx, someMessage)               // fire and forget
//	val, err := ref.Ask(ctx, someQuery)          // correlated request/response
//	...
//	_ = e.Shutdown(ctx)                          // drain every actor
//
// An actor implements [Actor] (Receive). It may also implement [Starter]
// (OnStart runs before the actor enters Running; a failure aborts
// [Engine.Spawn]) and [Stopper] (OnStop runs after a graceful drain, only
// when the actor ends in state Stopped). A [Factory] builds the actor and
// is called again on every supervised restart, so a restartable actor
// starts from fresh state.
//
// Spawn drives the actor CREATED, STARTING, (OnStart), RUNNING before it
// returns; the states and legal transitions are defined in
// [github.com/sxh-io/sxh/internal/actor/lifecycle] and each transition is
// mirrored into the [registry.Registry] returned by [Engine.Registry] and
// reported to an optional [WithLifecycleObserver].
//
// # Ask semantics
//
// [Ref.Ask] enqueues a [message.Request] and waits for the first of: the
// response, context cancellation, or actor termination. The outcomes are
// the handler's value; the error returned by Receive (an actor panic is
// recovered and surfaces as an "actor panic" error); [message.ErrNotHandled]
// when Receive returned nil without the handler responding;
// [message.ErrActorStopped] when the actor stops or is stopping before it
// answers; or the context error. Late responses are discarded.
//
// # Supervision and failure handling
//
// When Receive returns an error or panics the engine applies the actor's
// [Supervision] policy. Failure timestamps are counted in a sliding
// Window; as long as the count does not exceed MaxRestarts the actor is
// parked in FAILED, waits an exponentially growing delay (BackoffInitial
// doubling up to BackoffMax) and is restarted on a fresh run-loop session,
// keeping its mailbox, through Restarting to Running. When the budget is
// exhausted, or immediately for [FailureStop] and [FailureEscalate],
// the actor is terminated in state FAILED: its mailbox is closed, pending
// Asks fail with [message.ErrActorStopped], and [FailureEscalate] first
// calls the [EscalationHandler] installed with [WithEscalation] (which
// must not block). [DefaultSupervision] gives the daemon defaults (3
// restarts per 30s, 50ms to 2s backoff). A failure of the factory or
// OnStart during a restart reschedules another attempt.
//
// Each restart bumps a per-entry run-session generation so a stale
// run-loop goroutine exiting late after a restart cannot finalise the
// fresh instance.
//
// # Concurrency
//
// An [Engine] and a [Ref] are safe for concurrent use from any goroutine.
// The actor itself is only ever invoked from its own run-loop goroutine
// (one at a time, restarts included), so actor-owned state needs no
// locking. The engine keeps a WaitGroup of run sessions and restart timers
// so [Engine.Shutdown] knows when everything has finished.
//
// [Engine.Shutdown] first refuses new spawns ([ErrShuttingDown]), moves
// every actor to Stopping and closes its mailbox so queued messages still
// drain, and waits for all actors. If the supplied context expires first,
// remaining actor contexts are hard-cancelled and Shutdown returns the
// context error (or an error naming an actor that did not terminate within
// two further seconds). [Ref.Stop] stops a single actor the same way and
// is idempotent. Once an actor has terminated its [Ref] reports
// [ErrNotFound] from Tell and Ask and [lifecycle.Stopped] from State.
//
// # Observability
//
// With [WithMetrics] the engine records, per actor, the counters
// sxh_actor_spawns_total, sxh_actor_transitions_total,
// sxh_actor_messages_total, sxh_actor_failures_total,
// sxh_actor_restarts_total, sxh_actor_stops_total and
// sxh_mailbox_dropped_total, and the histogram
// sxh_actor_message_latency_seconds (see
// [github.com/sxh-io/sxh/internal/observability]). [Engine.Stats] returns a
// live snapshot of mailbox depths.
package runtime
