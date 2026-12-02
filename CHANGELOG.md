# Changelog

## v0.1.0 — 2026-12-02

Initial implementation of the sxh PRD: a lightweight, event-driven,
actor-oriented coding-agent runtime as a single Go daemon.

### Added
- **Actor runtime** (`internal/actor`): goroutine-per-actor engine,
  bounded mailboxes (block/fail/drop), correlated Ask with cancellation
  and late-reply safety, explicit lifecycle with observer hooks,
  registry with duplicate prevention, one-for-one supervision with
  restart budget/backoff and restart-generation isolation.
- **Domain model** with explicit state machines: session, turn,
  conversation items, attachments (roles), approval requests, workers.
- **Storage**: pure-Go SQLite (WAL, FK, busy timeout), versioned
  embedded migrations, repositories with optimistic concurrency,
  idempotency keys, per-scope sequence allocation.
- **Event system**: durable envelopes with per-session monotonic
  sequences, atomic state+event commits, transactional outbox +
  dispatcher (retry, backoff, dead-letter), ephemeral pub/sub with
  drop accounting, race-free replay-to-live with gap detection.
- **Providers**: neutral interface, deterministic fake, OpenAI and
  Anthropic streaming adapters (SSE, tool calls, usage, error
  classification) with httptest fixture suites.
- **Agent runtime**: context assembly, streaming, permission-gated tool
  orchestration, checkpoints, retry policy, artifact spill-over.
- **Tools**: registry + executor (gating, audit, timeouts) and 12
  workspace-confined built-ins (fs, search, shell, git, worktrees).
- **Permissions**: glob policy engine (allow/deny/ask) and durable
  approval workflow surviving daemon restarts.
- **Workers**: fenced leases with monotonic tokens, heartbeats,
  embedded manager, stale-token rejection.
- **Protocol**: JSON-RPC 2.0 over Unix socket, HTTP and WebSocket;
  35+ methods; role-based authorization; connection identity adoption.
- **Go SDK** (`pkg/client`): typed helpers, live subscriptions with
  cursor tracking, HTTP polling fallback, orphan-frame buffering.
- **CLI**: `sxh` (session/turn/events/worker/permission/config/version)
  and `sxhd` (daemon with graceful shutdown).
- **Observability**: slog structured logging, dependency-free metrics
  registry with Prometheus text rendering, `/healthz`, `/metrics`.
- **Recovery**: interrupted executions, stuck outbox rows, stale
  workers, expired leases, approval republication.
- **Quality**: 37 test suites (unit/integration/resilience/e2e), race-
  clean, benchmarks, Makefile, CI workflow, coverage gate tooling,
  documentation set.

### Known limitations
- Union statement coverage is 84.7% (73.9% strict per-package) against
  the PRD gate of >90%; the gate is armed and the follow-up is described
  in docs/development.md.
- Interrupted turns are marked INTERRUPTED and re-submitted; mid-turn
  checkpoint resume is recorded as follow-up work.
