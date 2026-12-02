// Package workers is the execution-plane worker layer: it runs jobs (in the
// daemon, agent turns) on embedded workers, each holding a fenced lease so
// that an expired or superseded worker can never mutate durable state.
//
// The control plane (sessions, turns, approvals, events) is owned by the
// application layer and its actors; execution is deliberately separate.
// [github.com/sxh-io/sxh/internal/application] submits one job per turn
// and the job drives the agent loop
// ([github.com/sxh-io/sxh/internal/runtime/agent]). The package is built
// on the worker and lease repositories of
// [github.com/sxh-io/sxh/internal/storage/sqlite] and the worker state
// machine in [github.com/sxh-io/sxh/internal/domain/worker].
//
// # Key types
//
//   - [Manager] supervises workers. [NewManager] builds it from the
//     database, repositories, a [Config] and optional logger and metrics.
//   - [Job] is a unit of execution: it receives a context and its [Lease]
//     and must honour cancellation.
//   - [Lease] is the fencing identity of a running job: execution ID, worker
//     ID, fencing token and TTL.
//   - [Config] bounds the layer: lease TTL, heartbeat interval and the
//     maximum number of concurrent executions. [DefaultConfig] gives 30s,
//     10s and 4; non-positive values are replaced by defaults (the
//     heartbeat falls back to a third of the TTL when only it is unset).
//
// # Lifecycle of a job
//
// [Manager.Submit] takes a concurrency slot, creates a worker record
// (kind "embedded", state BUSY) in the database, acquires the execution's
// lease in the database and starts the job on its own goroutine, returning
// immediately. Submit blocks while all slots are taken, until the caller's
// context ends. It fails with [ErrNoCapacity] when the lease for that
// execution ID is already held by another worker's unexpired lease, and with
// an error when the manager has been stopped. Acquiring a lease returns a
// fencing token: 1 for a new lease, and one more than the previous holder's
// when an expired lease is taken over. The lease row is deleted on release,
// so tokens increase across takeovers of a live row, not across a
// release-and-reacquire cycle.
//
// While the job runs, a heartbeat goroutine renews the lease every
// heartbeat interval. If renewal reports that the lease expired or was
// taken over, the job's context is cancelled at once: a worker that lost
// its lease must stop. Transient renewal errors are retried on the next
// tick. When the job returns, the worker releases the lease with its own
// token only, so a stale worker can never release a newer lease, and the
// worker record returns to IDLE (or FAILED if the job returned an error
// without having been cancelled). Job outcomes are not returned by
// [Manager.Submit]; a job reports them itself through events and durable
// state.
//
// # Fencing
//
// A job that performs an authoritative write must call [Manager.Validate]
// with its [Lease] token inside the same transaction as the write, and
// abort if it returns false. This is what makes a superseded worker
// harmless: its token no longer matches the current, unexpired lease.
// Validation is the caller's responsibility; the manager does not
// intercept writes.
//
// # Concurrency
//
// [Manager] is safe for concurrent use. Running executions are tracked in
// a map guarded by a mutex; concurrency is bounded by a semaphore.
// [Manager.Cancel] cancels one execution by ID (it reports false for an
// unknown or finished one), [Manager.Running] and [Manager.ActiveCount]
// inspect it, and [Manager.Stop] cancels every running execution, waits for
// them to release their resources (or for its context) and then refuses new
// submissions. Worker bookkeeping writes use detached, time-bounded
// contexts so that they survive the cancellation of the job.
//
// After a crash, execution leases and BUSY worker records are repaired by
// the recovery procedure in [github.com/sxh-io/sxh/internal/application]:
// BUSY workers are marked FAILED and expired leases are released.
//
// # Usage
//
//	mgr := workers.NewManager(db, repos, workers.DefaultConfig(), logger, metrics)
//	err := mgr.Submit(ctx, executionID, func(ctx context.Context, l workers.Lease) error {
//		// run; before each authoritative write, inside its transaction:
//		//   ok, err := mgr.Validate(ctx, tx, l.ExecutionID, l.Token)
//		return nil
//	})
//	...
//	mgr.Stop(shutdownCtx)
package workers
