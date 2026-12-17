// Package sqlite is the durable control-plane store of sxh: the only
// package that touches SQL. It implements sessions, turns, conversation
// items, durable events, the transactional outbox, workers and fenced
// leases, approvals, attachments, artifact references, checkpoints,
// idempotency keys and actor supervision records on SQLite through the
// pure-Go modernc.org/sqlite driver (registered as "sqlite").
//
// In the architecture, [github.com/sxh-io/sxh/internal/application] is the
// sole consumer: it opens the database, runs [Migrate], builds a [Repos]
// and composes the repositories inside [DB.WithTx]. The event system sees
// this package only through small interfaces:
// [github.com/sxh-io/sxh/internal/events/store.Store] is satisfied by
// [EventStore] and [github.com/sxh-io/sxh/internal/events/outbox.Store] by
// [OutboxStore].
//
// # Opening and migrating
//
// [Open] builds a DSN whose pragmas are applied to every pooled
// connection (not just the first): foreign_keys(1), busy_timeout(<ms>),
// journal_mode(WAL) and synchronous(NORMAL). When the arguments are not
// positive the defaults are a pool of 8 connections and a 5 second busy
// timeout. Transactions begin IMMEDIATE (_txlock=immediate), so a
// read-then-write transaction waits for the write lock under busy_timeout
// instead of failing with SQLITE_BUSY on the lock upgrade. [Migrate] applies the embedded migrations/NNNN_name.sql files
// in version order, one transaction per migration, recording each in the
// schema_migrations table. It is idempotent, so it is safe to call on
// every start, and it returns how many migrations were applied.
// [SchemaVersion] reports the highest applied version. Timestamps are
// stored as INTEGER unix nanoseconds (UTC) and JSON documents as TEXT.
//
//	db, err := sqlite.Open(ctx, "/var/lib/sxh/sxh.db", 5*time.Second, 8)
//	if err != nil {
//		return err
//	}
//	defer db.Close()
//	if _, err := sqlite.Migrate(ctx, db); err != nil {
//		return err
//	}
//	repos := sqlite.NewRepos(db)
//
// # Transactions
//
// [DB.WithTx] runs a function in one transaction: it commits when the
// function returns nil and rolls back on error or panic (the panic is
// re-raised). A busy or locked database ("database is locked", "database
// table is locked", "database is busy") is retried, up to 6 attempts in
// total, with a 20ms to 640ms exponential backoff on top of the
// busy_timeout pragma. The whole function is re-run on each retry, so it
// must be free of side effects outside the transaction. Nested
// transactions are not supported; pass the [Tx] down instead.
// Transactions are never meant to span network calls or tool execution.
//
// Every repository method takes a [Runner], which both the pool
// ([DB.SQL]) and a [Tx] satisfy. The stateless repository types are plain
// value types whose zero value is ready to use; their methods carry the Tx
// suffix to signal that callers normally pass a transaction.
//
// # Repositories
//
// [Repos] bundles them: [SessionRepo], [TurnRepo], [ItemRepo], [EventRepo],
// [WorkerRepo], [LeaseRepo], [ApprovalRepo], [AttachmentRepo],
// [ArtifactRepo], [CheckpointRepo], [IdempotencyRepo] and [ActorRepo],
// plus the stateful [EventStore] and [OutboxStore] that own a [DB].
// [NewRepos] populates only DB, EventStore and Outbox; the stateless
// repositories are left as zero values.
//
// # Atomic state and events
//
// [EventRepo.AppendTx] inserts an event row and its outbox row (status
// pending) in the caller's transaction, so a state transition and its
// durable event commit or roll back together. Sequences are allocated per
// scope from the sequences table by one upsert ... RETURNING inside the
// caller's transaction ("evt:<session>" for events, "itm:<session>" for
// conversation items). SQLite's single-writer lock serialises writers, so
// per-session event sequences are strictly monotonic and gap-free for
// committed events; a unique index on (session_id, sequence) backs this.
// A rolled-back transaction takes its sequence numbers with it.
//
// [DB.WithTx] queues the process's write transactions FIFO before BEGIN
// IMMEDIATE (bounded by the busy timeout): SQLite's busy handler sleeps
// and is unfair, so without the gate one session's stream of commits
// starved another session's commit for seconds (EVT-LANE-1).
// [OutboxStore] reads pending entries per session in sequence order
// without claiming them; the dispatcher's lanes keep the cursor.
//
// [EventStore] is the read side: [EventStore.Replay] returns events with
// sequence greater than a cursor in sequence order (optionally filtered by
// type and limited), and [EventStore.Latest] returns the high-water mark.
//
// # Outbox
//
// [OutboxStore.ClaimBatch] moves due pending rows (oldest first) to
// delivering, incrementing attempts, in one transaction.
// [OutboxStore.MarkDelivered] records success, [OutboxStore.MarkFailed]
// requeues an entry as pending at a later time, [OutboxStore.MarkDead]
// ends its retry cycle, and [OutboxStore.ResetDelivering] re-queues rows
// stranded by a crash (called at startup). [OutboxStore.Stats] counts rows
// by status. Delivery is at-least-once; the event log itself stays
// authoritative.
//
// # Leases and fencing
//
// [LeaseRepo.AcquireTx] creates a lease for an execution (token 1) or, if
// the existing lease is expired or already held by the same worker, takes
// it over with an incremented fencing token; a live lease held by another
// worker fails with [ErrLeaseHeld]. [LeaseRepo.ValidTx] is true only for
// the current token on an unexpired lease; authoritative writes are
// expected to check it inside the same transaction. [LeaseRepo.RenewTx]
// extends a valid lease and [LeaseRepo.ReleaseTx] deletes it only when the
// token still matches, so a stale holder can never release a newer lease.
//
// # Idempotency and concurrency control
//
// [IdempotencyRepo.PutTx] stores a result under (scope, key) with a TTL in
// the same transaction as the command's effect; [IdempotencyRepo.GetResultTx]
// returns it until it expires, and [IdempotencyRepo.DeleteExpiredTx] is the
// maintenance sweep. Sessions use optimistic concurrency:
// [SessionRepo.UpdateTx] matches only when the stored version equals the
// caller's Version-1 and returns [ErrConflict] on a lost race. Turn,
// approval and worker updates are by primary key without a version check.
// [AttachmentRepo.AttachTx] keeps one active attachment per client and
// session by detaching the previous one first.
//
// # Checkpoints and other records
//
// [CheckpointRepo] stores agent-loop stage snapshots (the state is an
// opaque JSON string) per turn; [ArtifactRepo] stores only references
// (hash, size, path) to the content-addressed files managed by
// [github.com/sxh-io/sxh/internal/artifacts]; [ActorRepo] records
// supervision state for inspection.
//
// # Errors
//
// Lookups of missing rows return [ErrNotFound]; failed optimistic checks
// return [ErrConflict]; a held lease returns [ErrLeaseHeld]. Errors are
// wrapped with context and are meant to be tested with errors.Is. The
// [ErrBusy] sentinel is declared but is not returned by this package:
// when busy retries are exhausted the driver error is returned unchanged.
//
// # Concurrency
//
// A [DB] and its pool are safe for concurrent use. A [Tx] must be used by
// one goroutine only. SQLite permits a single writer at a time, so write
// transactions queue behind the busy timeout and the WithTx retries.
package sqlite
