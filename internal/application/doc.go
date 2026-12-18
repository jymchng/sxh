// Package application assembles the sxh daemon and is its control plane:
// it owns the services behind every protocol method (sessions, turns,
// approvals, conversation, events, workers, tools) and the startup,
// recovery and graceful-shutdown sequences.
//
// The package sits between the transports and the lower layers. The
// transports in [github.com/sxh-io/sxh/internal/server] translate protocol
// requests into calls on [Services]; [Services] coordinates the actor
// engine ([github.com/sxh-io/sxh/internal/actor/runtime]), SQLite storage
// ([github.com/sxh-io/sxh/internal/storage/sqlite]), the event system
// ([github.com/sxh-io/sxh/internal/events]), the permission service
// ([github.com/sxh-io/sxh/internal/permissions]), the embedded workers
// ([github.com/sxh-io/sxh/internal/workers]) and the agent loop
// ([github.com/sxh-io/sxh/internal/runtime/agent]).
//
// # Key types
//
//   - [Services] is the assembled control plane. It is created by [New] and
//     stopped with [Services.Close].
//   - [EventService] is the single publication path for events.
//     [EventService.Commit] runs a state mutation and appends the durable
//     events in one SQLite transaction, then hands them to the session's
//     outbox dispatcher lane.
//     [EventService.Durable], [EventService.CommitMessage] and
//     [EventService.Checkpoint] are conveniences over it;
//     [EventService.Ephemeral] publishes droppable progress signals on the
//     in-process bus and never touches the database. It satisfies the agent
//     loop's store interface and the permission service's event sink.
//   - [ErrNotFound] and [ErrConflict] are the error model: the server layer
//     maps them to the protocol "not found" and "conflict" codes, and maps
//     context deadlines to the "timeout" code. Everything else is an
//     internal error.
//
// # Startup
//
// [New] validates the configuration, creates the data and artifact
// directories, opens and migrates the database, and builds the bus, outbox
// dispatcher, actor engine, provider registry (types fake, openai and
// anthropic), permission engine and service, artifact store and worker
// manager. It then spawns the "system" actor, starts the dispatcher
// goroutine and runs [Services.Recover] before returning, so no component
// accepts work before recovery has finished. Session actors are not
// created at startup; they are spawned lazily by the first command for a
// session ([Services.EnsureSessionActor]).
//
// # Actors and concurrency
//
// Two kinds of actor exist, both spawned in this package:
//
//   - "system" (one per daemon): owns the daemon health flag and handles
//     shutdown coordination messages. It holds no durable state.
//   - "session:<id>" (one per session): serialises every durable
//     transition of that session: starting, finishing and cancelling turns,
//     attach and detach, session updates, pause and resume, and the
//     WAITING_FOR_APPROVAL window of a turn. Handlers do only fast local
//     work (database transitions, non-blocking worker submission); long
//     work never runs in an actor.
//
// Callers talk to a session actor through an Ask with a ten second
// timeout, and handler errors travel back to the caller as the Ask error.
// Because the transitions are serialised, a late completion that races a
// cancellation resolves deterministically: finishing an already terminal
// turn is a no-op, so a turn reaches its terminal state exactly once.
//
// The agent loop is not an actor. [Services.TurnSubmit] persists the turn
// and the user message, asks the session actor to start the turn (the
// execution ID equals the turn ID), and submits a job to the worker
// manager. The job runs the loop on a worker goroutine bound to a
// daemon-scoped context (cancelled only by [Services.Close]) and reports
// the outcome by sending a finish message to the session actor: COMPLETED
// on success, CANCELLED when only that execution was cancelled,
// INTERRUPTED when the daemon is shutting down, FAILED otherwise.
// [Services] is safe for concurrent use; its shutdown flag is atomic.
//
// # Durability and idempotency
//
// State transitions and their durable events are committed in the same
// transaction ([EventService.Commit]); the dispatcher later delivers the
// outbox rows to live subscribers, so a crash never loses an event and
// never publishes one for a state that was not committed.
// [Services.SessionCreate] and [Services.TurnSubmit] accept an idempotency
// key (kept for 24 hours); a repeated key returns the original session or
// turn. Oversized tool output is stored in the artifact store and
// referenced by a durable artifact.stored event.
//
// # Authorization
//
// This package enforces only the attach-time rule: [Services.SessionAttach]
// rejects a role above the caller's transport role unless that transport
// role can administer. Per-method attachment-role checks (controller,
// approver, admin) are performed by the server layer before the service
// is called.
//
// # Recovery
//
// [Services.Recover] runs, in this order:
//
//  1. outbox rows left in the legacy "delivering" state are returned to
//     pending;
//  2. agent turns that are RUNNING or WAITING_FOR_APPROVAL are kept for
//     resumption (ARCH-18, resume.go): a turn crashes have already
//     resumed MaxTurnResumes times, or lost FastCrashLimit times in a row
//     within FastCrashWindow of its start, becomes INTERRUPTED
//     (interrupted_by "daemon_crash") instead; other RUNNING or PENDING turns become
//     INTERRUPTED with the matching durable turn event;
//  3. workers recorded as BUSY are marked FAILED with the error
//     "daemon restart";
//  4. expired execution leases are released;
//  5. the permission service republishes still-pending approvals and
//     expires lapsed ones;
//  6. expired idempotency keys are deleted.
//
// After the modules recovered, [New] resumes the kept turns: a tool call
// without a result is reported to the model as interrupted (never re-run
// blindly) unless it is read-only or was still waiting for approval, and
// the agent loop continues from the transcript (turn.resumed).
//
// # Shutdown
//
// At a planned restart ([Services.PrepareHandover]) a turn still running
// when the execution context is cancelled is suspended (turn.suspended)
// rather than interrupted, for the successor to resume.
//
// [Services.Close] sets the shutdown flag (further protocol requests are
// refused with "unavailable"), tells the permission service not to cancel
// waiting approvals (they stay PENDING across the restart), cancels the
// execution context, stops the workers, shuts the actor engine down,
// waits up to two seconds for the outbox to drain, closes the bus and
// finally the database.
//
// # Usage
//
// The daemon binary wires the layers as follows:
//
//	cfg, err := config.Load(path, nil)
//	if err != nil { ... }
//	app, err := application.New(ctx, cfg, logger)
//	if err != nil { ... }
//	defer app.Close(context.Background())
//
//	srv := server.New(app, cfg)
//	unix := server.NewUnixTransport(srv, cfg.Socket.Path)
//	if err := unix.Start(); err != nil { ... }
//
// Embedding code may also call the service methods directly, for example
// [Services.SessionCreate], [Services.TurnSubmit] and
// [Services.EventsSubscribe].
package application
