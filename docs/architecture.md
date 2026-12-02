# Architecture

Normative rules from the PRD are marked **(N)**. This document describes
what is implemented in v0.1.0 and where each guarantee lives.

## Deployment shape

One `sxhd` daemon, one SQLite database (WAL), an embedded actor runtime,
embedded execution workers, local clients over Unix socket / HTTP /
WebSocket. No Redis, Kafka, external broker or orchestrator. **(N)**
Internal boundaries (control plane vs execution plane, event system,
storage) are package boundaries (`internal/...`) chosen so extraction
into separate processes later does not require a redesign. **(N)**

## Actors own state

`internal/actor` is a native runtime: one goroutine per actor (**N**),
bounded mailboxes with `block|fail|drop` overflow policies (**N**),
correlated Ask with single-shot reply channels (no unbounded goroutines,
late responses discarded, `ErrActorStopped` on termination **N**), an
actor registry with duplicate-ID prevention (**N**), and one-for-one
supervision with a restart budget (MaxRestarts within a window),
exponential backoff and `restart|stop|escalate` actions (**N**).

Delivery semantics: in-memory Tell/Ask are **at-most-once**, FIFO per
mailbox, and never claim exactly-once; exactly-once effects live in the
durable layer via idempotency keys and transactional state transitions.
**(N)**

Actors in the daemon (all spawned in `internal/application`):

| Actor | ID | Owns |
|---|---|---|
| System | `system` | daemon health, shutdown flag |
| Session | `session:<id>` | session command ordering, turn lifecycle transitions, attachments |

Provider clients, repositories, serializers and the agent loop are
ordinary components, not actors — actors exist only where independent
mutable state, lifecycle or supervision justifies them. **(N)**

Supervised restarts bump a per-entry run-session *generation*; a stale
run-loop goroutine exiting after a restart can never finalise the fresh
instance (see `engine.runExit`).

## Events communicate and record facts

`internal/events` defines the envelope
(`{id, type, version, session_id, sequence, occurred_at, correlation,
causation, payload}`) and the two event classes:

- **Durable domain events** — appended to SQLite inside the *same
  transaction* as their state transition, with a strictly monotonic
  per-session sequence allocated from the `sequences` table under the
  SQLite write lock. **(N)**
- **Ephemeral events** (`agent.thinking`, `message.delta`,
  `tool.output`, …) — published in-process only, droppable under
  pressure, never persisted, never required to reconstruct state. **(N)**

### Transactional outbox

`EventService.Commit(ctx, session, fn, events...)` runs the state
mutation and the event/outbox inserts in one transaction, then wakes the
dispatcher. The dispatcher claims due rows (status `pending` →
`delivering`, attempts incremented), publishes to the live bus and marks
`delivered`. Failures retry with exponential backoff + jitter; after
`MaxAttempts` entries become `dead` (visible in `runtime.status`) — the
event log remains authoritative regardless. **(N)** A crash between claim
and delivery is recovered by `ResetDelivering` at startup.

### Replay-to-live handoff

`internal/events/replay` implements the normative sequence: register the
live durable subscription **first**, capture the high-water mark
**second**, replay `(cursor, hwm]`, then stream live events, dropping
duplicates by sequence. Gaps (subscriber-buffer overflow) are detectable:
`Stream.Next` returns `ErrGap{Expected, Got}` and continues from the
observed sequence so clients can backfill. Per-session ordering is
guaranteed for durable events; ephemeral events ride a separate
subscription and may interleave (distinguishable by `kind` and
`sequence == 0`). **(N)**

## Persistence

SQLite via the pure-Go `modernc.org/sqlite` driver; pragmas
(`foreign_keys`, `busy_timeout`, `journal_mode=WAL`, `synchronous`) are
set per connection through DSN parameters so every pooled connection is
correctly configured. Versioned migrations live in
`internal/storage/sqlite/migrations/*.sql` and are applied idempotently
in per-migration transactions. **(N)** Transactions never span network
calls or tool execution. **(N)** `WithTx` retries `SQLITE_BUSY` /
`SQLITE_LOCKED` with backoff on top of the busy timeout.

## Control plane vs execution plane

Session/turn state, approvals, attachments and events are owned by the
control plane. Execution (agent loop, model requests, tools, processes)
runs in embedded workers (`internal/workers`). Every execution holds a
**lease** with a monotonically increasing **fencing token**
(`worker_leases`, unique per execution, incremented transactionally on
every acquisition/renewal-by-takeover). Authoritative writes validate the
token inside the same transaction; superseded or expired tokens can never
mutate state, and stale tokens cannot release newer leases. **(N)**
Heartbeats renew leases; losing a lease cancels the job.

## Multi-client

Attachments (`internal/domain/attachment`) are client↔session
relationships with roles `observer < controller < approver < admin`.
Disconnecting a client never terminates sessions or executions. **(N)**
Authorization: reads are transport-gated; mutations require an attachment
with the matching role; `permission.approve/deny` resolve the session
through the approval record; attach obeys transport-role dominance.
With authentication enabled (`auth.tokens`), anonymous connections are
observers and upgrade via `runtime.auth`; disabled (default, local unix
trust) they are admins — documented trade-off.

## Agent runtime

`internal/runtime/agent.Loop` assembles context from durable history,
streams provider responses (text deltas → ephemeral `message.delta`),
persists completed messages/tool calls/results as durable items +
`message.created` events, evaluates every tool call through the
permission engine, checkpoints loop stages to the `checkpoints` table,
and honours cancellation at every stage. Provider failures are classified
(auth/rate-limit/timeout/network/server); only retryable kinds are
retried with backoff. **(N)** Oversized tool outputs spill into the
content-addressed artifact store (sha256, dedup, atomic writes,
integrity verification) and events carry references, never bytes. **(N)**

## Recovery

On start `application.Recover` performs, in order: reset `delivering`
outbox rows → mark `RUNNING`/`PENDING` turns `INTERRUPTED` (**N** —
external operations are never blindly re-run; safe resumption from
checkpoints is a recorded follow-up) → keep `WAITING_FOR_APPROVAL` turns
and republish their pending approvals → fail workers left `BUSY` → drop
expired leases → expire lapsed approvals → clean expired idempotency
keys. Approvals persist across restarts by design: a waiting execution
interrupted by shutdown leaves its approval `PENDING` (an authorised
decision after the restart is still recorded), while an explicit turn
cancellation cancels its approval.

## Guarantees and limitations (v0.1.0)

Guaranteed: durable per-session event ordering; atomic state+event
commits; outbox delivery across restarts; race-free replay-to-live;
fenced worker writes; approval durability; client independence from
session lifetime; graceful shutdown draining workers → actors →
dispatcher → storage.

Not guaranteed (documented limits): exactly-once in-memory actor
delivery; global ordering across sessions; resuming a mid-provider-call
turn from a checkpoint (turns are marked INTERRUPTED and re-submitted);
live event delivery to disconnected clients (they replay); duplicate
suppressing across a subscriber gap without client-side sequence checks.
