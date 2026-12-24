# Architecture

Normative rules from the PRD are marked **(N)**. This document describes
what is implemented and where each guarantee lives (written at v0.1.68;
the names below were checked against v0.1.120).

## Deployment shape

One `sxh-daemon` daemon, one SQLite database (WAL), an embedded actor runtime,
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
mutation and the event/outbox inserts in one transaction, then hands the
committed envelopes to the session's **dispatcher lane** (EVT-LANE-1).
Each session has its own lane: it publishes in sequence order to the
live bus, independently of other sessions' backlogs. A small worker pool
steps ready lanes round-robin, at most `BatchSize` entries per turn, one
worker per lane at a time, so a flooding session cannot delay another
session's events. A lane reads the outbox (read-only, per session, in
sequence order) only to fill a gap, after a restart, or for rows
appended outside `Commit` (a periodic discovery pass and `Wake` find
those). Delivered rows are marked `delivered` asynchronously in batches;
a crash before the mark publishes them again (at-least-once, subscribers
dedupe by sequence). Failures retry with exponential backoff + jitter,
blocking only the failing session's later events (per-session order);
after `MaxAttempts` entries become `dead` (visible in `runtime.status`) —
the event log remains authoritative regardless. **(N)** Rows left in the
legacy `delivering` state by older daemons are re-queued by
`ResetDelivering` at startup. SQLite write transactions of the daemon
enter a FIFO gate before `BEGIN IMMEDIATE`, so one session's stream of
commits cannot starve another session's commit through SQLite's sleeping
busy handler.

### Replay-to-live handoff

`internal/events/replay` implements the normative sequence: register the
live durable subscription **first**, capture the high-water mark
**second**, replay `(cursor, hwm]`, then stream live events, dropping
duplicates by sequence. The bus never blocks publishers, so a lagging
subscriber loses events (counted per subscription). `Stream.Next`
self-heals: whenever the subscription's drop counter moved it re-reads
the store (pages of 512) before taking live events, so lost events —
including a lost *tail* that no later event would reveal — are
delivered in order. `ErrGap{Expected, Got}` remains for the case the
store cannot be read; the server then backfills from the store once
more and, failing that, sends `events.gap` (any other end of a stream
sends `events.closed`): a subscription never stops silently (B13).
Per-session ordering is guaranteed for durable events; ephemeral events
ride a separate subscription and may interleave (distinguishable by
`kind` and `sequence == 0`). **(N)**

Each connection has one ordered outbound queue for responses and
durable frames plus a droppable lane for ephemeral frames. Responses
and durable frames are never dropped: when one cannot be queued within
the stall timeout (60 s) the server closes the real socket / WebSocket
and forgets the connection, so the client sees a disconnect and
re-subscribes from its cursor (B14). The SDK surfaces this
(`Client.Done/Err`, `EventStream.Err` with `ErrConnectionLost`,
`ErrStreamGap`, `ErrStreamOverflow`) and never drops durable events
silently (B14b).

## Persistence

SQLite via the pure-Go `modernc.org/sqlite` driver; pragmas
(`foreign_keys`, `busy_timeout`, `journal_mode=WAL`, `synchronous`) are
set per connection through DSN parameters so every pooled connection is
correctly configured. Versioned migrations live in
`internal/storage/sqlite/migrations/NNNN_name.sql` and are applied
idempotently in per-migration transactions. **(N)** Application is
set-based: every embedded version not yet recorded in
`schema_migrations` is applied in version order (so branches adding
different numbers merge in any order); duplicate versions are rejected
at startup. Reserved numbers: 0002 approval context + lineage (Phase 0),
0003 permissions, 0004 interactions, 0005 workspace trust, 0006
history, 0007 inputs, 0008 usage, 0009 workspace, 0010 procs, 0011
agents/messages, 0012 schedules, 0013 extensions; later migrations take
the next free number (`ls internal/storage/sqlite/migrations`). Transactions never span network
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
Authorization is declared per method by its `server.RouteSpec`: a
transport gate (`session.create` needs a controller transport,
`runtime.shutdown` admin), then — for session mutations — an attachment
on the session the route's resolver finds (from `session_id`, the
approval, the turn or the execution) with at least the route's role.
Reads are transport-gated only; attach obeys transport-role dominance.
The full table is in [protocol.md](protocol.md#authorization) and is
pinned by `TestRouteContract`. With authentication enabled
(`auth.tokens`), anonymous Unix-socket connections are observers and
upgrade via `runtime.auth`; disabled (default, local unix trust) they
are admins — documented trade-off. The HTTP/WebSocket transport is off
by default and never anonymous: every request passes a Host check, an
Origin check and a bearer token (`auth.tokens` or the generated
`<data_dir>/http.token`) before it reaches the protocol
([transport security](protocol/transport.md)).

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

`sxh-daemon` holds an exclusive `flock` on `<database>.lock` for its lifetime
and takes it *before* recovery, so a second daemon on the same database
exits instead of interrupting the live one's turns; the Unix transport
never unlinks a socket a live daemon answers on (or a non-socket file).
`runtime.shutdown` stops the process like SIGTERM (B17).

On start `application.Recover` performs, in order: reset `delivering`
outbox rows → keep the turns that were running (`RUNNING`,
`WAITING_FOR_APPROVAL`) for resumption (feature `turn_resume`; external
operations are never blindly re-run: a tool call cut off without a
result gets an "Interrupted" error result, and the turn continues from
its committed items with `turn.suspended` / `turn.resumed`,
[protocol/turns.md](protocol/turns.md)) → cancel every `PENDING` approval
(reason `"daemon restart"`; the execution that waited for it is gone, so
a later decision could never take effect) → free sessions left active →
fail workers left `BUSY` → drop expired leases → expire lapsed
approvals → clean expired idempotency keys → module `Recover` → drain
each session's `QUEUED` turns → resume the kept turns.

## Guarantees and limitations

Guaranteed: durable per-session event ordering; atomic state+event
commits; outbox delivery across restarts; race-free, gap-healing
replay-to-live; no silent loss of responses or durable frames (stalled
connections are closed); fenced worker writes; approval records are
durable (pending ones are cancelled, visibly, on restart); client
independence from session lifetime; single daemon per database;
graceful shutdown draining modules → workers → actors → dispatcher →
listeners → storage.

Not guaranteed (documented limits): exactly-once in-memory actor
delivery; global ordering across sessions; re-running a tool call cut off by a
crash (it gets an error result, and the model decides);
live event delivery to disconnected clients (they replay from their
cursor); in-process event listeners are best-effort (see below).

## Extension seams (how to add an area without editing hot files)

Phase 0 split every "central switch" into a registry, so a workstream
adds **new files** (and one line in an append-only list) instead of
editing shared ones. Rules of thumb:

- Process-global registrations (item types, ephemeral event names,
  config validators, route modules, features, module factories, tool
  providers that need no daemon state) are made from an `init()` of the
  area's package.
- Per-daemon registrations (anything that needs `*Services` or keeps
  state) are made in `Module.Init`.
- An area package is linked into the binary by one blank import in
  `internal/modules/all/all.go` (append-only, sorted). `cmd/sxh-daemon` and
  the test harness import that package; `internal/application` never
  imports an area package, so there are no import cycles.

### Layout of an area

```
internal/usage/                 // the area package (any name)
  module.go     // init(): application.RegisterModule("usage", New)
  routes.go     // init(): server.RegisterRoutes("usage", routes); server.RegisterFeatures("usage")
  events.go     // init(): event.RegisterEphemeral(...) for its ephemeral types
internal/storage/sqlite/migrations/0008_usage.sql   // its reserved number
internal/modules/all/all.go     // + _ "github.com/sxh-io/sxh/internal/usage"
```

Alternatively, small glue may live inside `internal/application`
(`<area>.go` calling `RegisterModule` from `init()`) or
`internal/server/routes_<area>.go`; the registration calls are the
same.

### Modules — `internal/application`

```go
type Module interface {
    Name() string
    Init(s *Services) error            // before recovery: register everything here
    Recover(ctx context.Context) error // after core recovery, before queued turns drain
    Close(ctx context.Context) error   // shutdown, reverse init order, before workers/actors stop
}
func RegisterModule(name string, factory func() Module) // from init(); panics on duplicates
func RegisteredModules() []string
func NewWithOptions(ctx, cfg, logger, Options{Modules []Module; NoRegisteredModules bool}) (*Services, error)
func (s *Services) Module(name string) Module             // peer lookup (do it lazily)
func (s *Services) Events() *EventService
func (s *Services) Repos() ReposX
func (s *Services) DB() DBX
func (s *Services) Config() Config
func (s *Services) RunInSession(ctx, sessionID string, fn func(ctx context.Context) (any, error)) (any, error) // serialized with the session actor
```

Registered modules initialize in name order and must not depend on each
other's `Init` order. A module failing `Init`/`Recover` aborts startup.
Tests pass modules through `Options.Modules` (RegisterModule is
process-global).

### Agent loop hooks — `internal/runtime/agent`

`(*Services).AddHooks(h *agent.Hooks)` merges hooks into every
execution (`(*Hooks).Merge`). Fields (all optional, run in order):

| Field | Signature | Use |
|---|---|---|
| `ContextBuilders` | `func(ctx, TurnInfo) (string, error)` | system-prompt sections per call |
| `BeforeModelCall` | `func(ctx, *CallState) error` | rewrite `*providers.Request`; error aborts the turn |
| `AfterModelCall` | `func(ctx, *CallState, *ModelResult)` | adjust the response/`Usage` *before* `usage.recorded` and persistence |
| `BeforeToolCall` | `func(ctx, *ToolCallInfo) (*tools.Result, error)` | non-nil result short-circuits (block = `IsError` result) |
| `AfterToolCall` | `func(ctx, *ToolCallInfo, *tools.Result)` | rewrite results before persistence |
| `OnTurnEnd` | `func(ctx, TurnEnd)` | once per turn, every path |
| `ToolFilters` | `func(ctx, TurnInfo, []tools.Definition) []tools.Definition` | narrow offered tools (plan mode via `Effects`) |
| `ItemMappers` | `map[conversation.ItemType]func(conversation.Item) ([]providers.Message, bool)` | render area item types into model history |
| `AtToolRoundBoundary` | `func(ctx, *CallState) ([]providers.Message, error)` (`RoundBoundaryHook`) | inject input before a provider call, once every tool result of the previous iteration is stored (iteration 1: after the user message). Runs before `BeforeModelCall`. Core steering (`turn.steer`) runs first, then module hooks in registration order (inter-session messages). The hook **must persist** what it injects as items first; returned messages are appended to the running conversation; an error aborts the turn |
| `Sections` | `[]Section{Kind, Build ContextBuilder}` | labelled system-prompt sections; `Kind` (`instructions`, `memory`, other = `system`) attributes them in `session.context` |
| `HistoryViews` | `func(ctx, sessionID, []conversation.Item) ([]conversation.Item, error)` | filter the stored items before mapping (rewind hides items, compaction replaces ranges) |
| `ToolEvents` | `func(sessionID, eventType string, payload map[string]any)` | observe live tool events (`tool.output`) before publication |

`CallState.ReloadHistory` (set by a `BeforeModelCall` hook) rebuilds the
running messages from storage through `HistoryViews` before the call
(automatic compaction uses it). `(*Loop).Preview` assembles the next
request without calling the model (context accounting, side queries).

The model, provider, effort and system prompt are re-resolved from the
session config before every model call, so `session.configure` applies
from the next call of a running turn.

### Turn lifecycle — `internal/application`

```go
func (s *Services) RegisterTurnStartHook(h TurnStartHook)
type TurnStartHook func(ctx context.Context, t TurnStart) (TurnStartDecision, error)
type TurnStart struct{ SessionID, TurnID, WorkspacePath, Input, Source string; Meta map[string]string }
type TurnStartDecision struct{ Block bool; Reason string; AdditionalContext string }
var TurnStartHookTimeout = 2 * time.Minute

func (s *Services) EnqueueInput(ctx, sessionID, input, source string, meta map[string]string) (*turn.Turn, error)
func (s *Services) TurnSubmitWith(ctx, SubmitOptions{SessionID, Input, IdempotencyKey string; Queue bool; Source string; Meta map[string]string}) (*turn.Turn, error)
```

Turn-start hooks run on the session actor when a turn is about to start
(submitted or drained from the queue), before anything of the turn is
persisted. `Block` ends the turn `CANCELLED` with error
`blocked: <reason>` and writes no `user_message`; a hook error ends it
`FAILED` (`turn start hook: …`); `AdditionalContext` (joined across
hooks) is stored as a `context` item right after the user message and
reaches the model as an extra text block of that message. Keep hooks
short: the session processes no other command meanwhile (submits wait
up to `10s + TurnStartHookTimeout` when hooks are registered). Sources:
`SourceUser`, `SourceMonitor`, `SourceMessage`, `SourceSchedule`,
`SourceSystem`.

### Events — `internal/application`, `internal/domain/event`

```go
func event.RegisterEphemeral(names ...string)               // init(): never persisted, droppable
func (e *EventService) Commit(ctx, sessionID string, fn func(tx *sqlite.Tx) error, evs ...Event) ([]events.Envelope, error)
func (e *EventService) Durable(ctx, sessionID, typ string, payload map[string]any) error
func (e *EventService) Ephemeral(ctx, sessionID, typ string, payload map[string]any)
func NewEvent(typ string, payload map[string]any) Event

// Commit hooks: transactional enrichment / side tables.
type CommitHook = sqlite.AppendHook // func(ctx, r sqlite.Runner, sessionID string, payload map[string]any) error
func (e *EventService) RegisterCommitHook(eventType string, h CommitHook)

// Listeners: in-process, after delivery, best-effort.
type EventListener func(ctx context.Context, env events.Envelope)
func (s *Services) OnEvent(eventType string, fn EventListener) // "*" = all types
```

- **Commit hooks** run inside the transaction that appends an event of
  their type, on *every* append path (including the permissions
  service), just before the row is written. They may change the
  payload (numbers arrive as `json.Number`) and write rows through `r`;
  an error aborts the whole transaction. They hold SQLite's write lock:
  no network, no slow work, and be idempotent (busy retries re-run
  them). Example: the usage area prices `usage.recorded`, adds
  `cost_micro_usd`/`priced`/`session_totals` and inserts its ledger row
  atomically with the event.
- **Listeners** get committed durable events after the dispatcher
  delivered them to the live bus, on their own goroutine per
  registration, in order. They may block and call back into
  `Services`. Delivery is best-effort: not replayed across restarts,
  bounded backlog (65 536), and the outbox may redeliver (dedupe on
  `Envelope.ID`). Use them for side effects such as `SessionStart`
  hooks on `session.created` or notifications on
  `permission.requested`; use a commit hook or read the log in
  `Recover` when nothing may be missed.

### Session configuration — `internal/application`

```go
func (s *Services) RegisterConfigValidator(key string, v ConfigValidator) // key becomes settable
type ConfigValidator func(ctx context.Context, c ConfigCheck) error
type ConfigCheck struct {
    Session *session.Session
    Key, Value string           // Value "" clears the key
    Pending map[string]string   // the whole call
    Current map[string]string   // config before the call
}
func (c ConfigCheck) Effective(key string) string // value after the call
func (s *Services) RegisterPermissionMode(mode string)
func (s *Services) RegisterEffortLevel(levels ...string) // defaults: low medium high xhigh max
func (s *Services) ConfigKeys() []string
func (s *Services) SessionConfigure(ctx, sessionID string, changes map[string]string, by string) (*session.Session, error)
```

All validators of a key must accept or nothing is applied. Validators
can check keys against each other (`Effective`) and the requester
(`CallerFrom(ctx)`). Over the protocol, `session.configure` accepts any
key with a registered validator; non-string JSON values arrive as
compact JSON text. Validator errors map to `invalid params` unless they
are a `CodedError`.

### Sessions, callers and errors — `internal/application`

```go
func (s *Services) RegisterSessionCreateCheck(c SessionCreateCheck)
type SessionCreateCheck func(ctx context.Context, opts CreateOptions) error // opts.WorkspacePath is resolved
func (s *Services) SessionCreateWith(ctx, CreateOptions{Name, WorkspacePath, IdempotencyKey string; Lineage session.Lineage; Config, Metadata map[string]string}) (*session.Session, error)
func (s *Services) SessionListFiltered(ctx, SessionFilter{Statuses; Kind; ParentSessionID; WorkspacePath; Limit}) ([]*session.Session, error)

type Caller struct{ ClientID string; TransportRole attachment.Role; SessionID string; Role attachment.Role }
func WithCaller(ctx, Caller) context.Context
func CallerFrom(ctx) (Caller, bool) // set by the server for every protocol request

type CodedError struct{ Code int; Message string; Data any }
func NewCodedError(code int, msg string, data any) error // the server answers with exactly this code/message/data
```

Error codes for areas are listed in [protocol.md](protocol.md#errors).

### Protocol routes — `internal/server`

```go
type RouteSpec struct {
    Method       string
    Role         attachment.Role   // attachment role required on the resolved session (observer = read)
    Transport    attachment.Role   // minimum connection role ("" = observer)
    Session      SessionResolver   // required when Role > observer
    NoAttachment bool              // attach/detach style methods
    Handler      methods.Handler   // func(ctx, params json.RawMessage) (any, *jsonrpc.Error)
}
type RouteModule func(s *Server) []RouteSpec
func RegisterRoutes(name string, m RouteModule)  // init(); duplicate methods panic
func RegisterFeatures(names ...string)           // runtime.capabilities features
// resolvers: SessionParam, SessionFromApproval, SessionFromTurn, SessionFromExecution
// helpers: (*Server).App(), (*Server).Logger(), MapError(err), DecodeParams(params, &v),
//          ConnFrom(ctx), ClientIDFrom(ctx)
```

Add the method name constant in your area (or `internal/protocol/methods`)
and the route's row to the authorization table in protocol.md;
`TestRouteContract` fails on a method without a spec or a mutation
without a resolver.

### Tools — `internal/tools`, `internal/tools/builtin`

```go
type Definition struct{ ...; Effects []Effect; ResourceKey string } // EffectRead|Write|Shell|Network|Agent
func builtin.RegisterToolProvider(name string, p ToolProvider)      // init(): stateless tools
func (s *Services) RegisterToolProvider(p builtin.ToolProvider)     // Module.Init: tools needing services
type ToolProvider func(ws *workspace.Workspace, info SessionInfo) ([]tools.Tool, error)
type SessionInfo struct{ SessionID, TurnID, WorkspacePath string; Config map[string]string }
func tools.CallFrom(ctx) (CallContext, bool) // {SessionID, TurnID, CallID, Tool; Emit(type, payload)}
type Summarizer interface{ Summary(input json.RawMessage) string } // optional: human summary for approvals
```

Providers run when a session's registry is built (each turn), so their
tools may depend on session config. `Effects` drive permission defaults
and tool filters; `CallContext.Emit` streams ephemeral progress (as
`tool.output` does for shell).

### Domain registries

```go
func conversation.RegisterItemType(t ItemType) // init(); pre-registered: user_shell, question, plan,
                                               // todo_list, compaction, inbound_message, subagent, steer, context
func config.RegisterValidator(name string, v config.Validator) // init(); func(*Config) error, run in name order
// config area sub-structs: Config.Hooks, MCP, Agents, Workspace, Debug (config/areas.go; each area fills its own struct)
```

### Test harness

`internal/testutil/daemontest` starts a real daemon (all registered
modules) on a short Unix socket: `Start(t, opts)`, `d.Client(t)`,
`d.Fake()`, `d.Restart(t)`, `d.Stop()`. Prefer it for end-to-end tests
of an area; script the fake provider with `fake.ScriptStep` (holds,
expectations, usage, reasoning) or `SXH_FAKE_SCRIPT`.
