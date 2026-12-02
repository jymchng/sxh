// Package worker defines the worker aggregate: an execution capacity that
// is assigned tasks by the control plane. Authoritative mutation of
// session state remains with the control plane; workers hold leases and
// fencing tokens (see internal/workers) so stale workers can never modify
// durable state.
//
// # Worker
//
// A [Worker] has a "wrk_" identifier, a Type ("embedded" or "process"; the
// field is a free string that must be non-empty), a [Status], the
// CurrentExecution it is running, LastHeartbeat, LastError and Metadata.
// [New] creates a worker in [Starting]. [Worker.Validate] requires a
// well-formed ID and a non-empty type. [Worker.Heartbeat] records a
// liveness timestamp (the heartbeat renews leases; see internal/workers).
//
// # State machine
//
//	STARTING -> IDLE | BUSY | FAILED | STOPPING
//	IDLE     -> BUSY | STOPPING | FAILED
//	BUSY     -> IDLE | FAILED | STOPPING
//	STOPPING -> STOPPED | FAILED
//	STOPPED, FAILED -> (none)
//
// [Worker.Transition] enforces the table and clears CurrentExecution when
// a terminal status ([Stopped], [Failed]) is reached; [Status.Terminal],
// [CanTransition], [TransitionsFrom] and [ParseStatus] complete the API.
// [Worker.Assign] moves an [Idle] worker to [Busy] and binds an execution;
// [Worker.Release] moves a [Busy] worker back to [Idle] and clears the
// binding. Both return an error from any other state.
//
// # Ownership
//
// A Worker is a plain struct with no locking; the worker manager in
// internal/workers owns and serialises mutation. The record is the
// control plane's view only: the fencing token that actually protects
// state lives on the lease, not here. On daemon start, recovery fails
// workers left BUSY by the previous process.
package worker
