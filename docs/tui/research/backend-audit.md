# sxh (Go) backend audit for `sxh`: capability inventory and gap analysis

Workstream 2. Audited 2026-12-02 at commit `edca6af` of `github.com/sxh-io/sxh`, about 14.6k LOC of non-test Go.

Scope: the protocol surface, domain model, agent loop, SDK and CLI in the Go repo, plus a gap analysis against the Claude Code (CC) parity capability list. The `docs/cc-parity/*` files describe a *different* (Rust) sxh. None of their claims count as evidence here; every claim below cites Go code.

Evidence notation is `path:line`. All paths are relative to `/root/golang_projects/sxh`. "Verified" means I reproduced the behaviour with a probe test that ran against a *scratch copy* of the repo (`/tmp/claude-1000/-root-golang-projects-sxh/aac94be4-0d1f-4887-9120-5a7aeb77568c/scratchpad/sxhcopy/tests/probe/probe_test.go`). No repo file was modified.

---

## 0. TL;DR

- **Baseline:** `go build ./...` and `go test ./...` both pass (exit 0, every package `ok`). The `-race -count=1` result is in section 8.
- **What exists:**
  - JSON-RPC 2.0 runs over a Unix socket (NDJSON), HTTP (`POST /rpc`, no push) and WebSocket. There are 33 methods across `runtime`, `session`, `turn`, `conversation`, `events`, `permission`, `worker` and `tools`.
  - There is a durable, per-session-sequenced event log with a transactional outbox, plus race-free replay-to-live subscriptions.
  - Assistant text deltas stream as the ephemeral `message.delta` event.
  - There is a durable approval workflow (`ask`), driven by a tool-name-glob policy engine.
  - The tool set is 12 workspace-confined built-ins. The provider set is fake, OpenAI and Anthropic.
  - Attachments carry the roles observer < controller < approver < admin.
  - There is a Go SDK (`pkg/client`) and a thin CLI.
- **What is missing (nearly all of the CC-parity surface):**
  - permission modes, grant scopes, and rule listing or editing;
  - questions and plan approval;
  - workspace file listing, git status/diff RPCs, and workspace trust;
  - user `!` shell commands;
  - instruction files (AGENTS.md / CLAUDE.md);
  - model listing or switching, which is stored in `session.config` but *not settable through the protocol*;
  - effort, compaction, and usage/cost (usage is computed and then discarded at `internal/runtime/agent/loop.go:136`);
  - rewind/fork and file snapshots (checkpoints are write-only stage markers);
  - background processes and monitors, todos, subagents, messaging, memory, custom commands, skills, hooks, MCP and schedules;
  - live tool output (`tool.output` is declared but never emitted);
  - steering, queued input, and SDK reconnect.
- **Verified defects that a TUI will hit immediately** (full list in section 1.6):
  1. Entering or leaving `WAITING_FOR_APPROVAL` emits **`turn.completed`**, with `status` set to `WAITING_FOR_APPROVAL` or `RUNNING` (`internal/application/actors.go:257-259`, `:291-305`).
  2. **Pause, then resume, then `turn.submit` fails** with "version conflict" and leaves a PENDING turn behind (`actors.go:151-152`, `internal/storage/sqlite/sessions.go:86-97`).
  3. **A session is permanently wedged** after a hard crash mid-turn, or after a restart while a turn waits for approval. `turn.submit` returns "already has an active turn" and `turn.cancel` is a no-op (`internal/application/daemon.go:279-292`, `actors.go:140-143`).
  4. A rejected concurrent `turn.submit` leaves an **orphan PENDING turn plus a `user_message` item wedged between a `tool_call` and its `tool_result`** (`sessions.go:281-306`).
  5. A leftover **`println("AUTHZ-DEBUG ...")` on every mutating RPC** writes to the daemon's stderr (`internal/server/routes.go:100,104`). It will corrupt a TUI's screen if `sxh-daemon` shares the terminal.
  6. **The daemon's fake provider has no script.** Every turn fails with "script exhausted", and nothing short of in-process Go code can script it (`daemon.go:204`).
  7. `execute_shell` runs with an **empty environment** (no HOME; PATH falls back to the shell's built-in default), because of `internal/execution/process.go:60` combined with `internal/tools/builtin/shell.go:41`.
  8. **Zombie connections on long replays.** Subscribing over Unix to a long history overflows the server queue. The server "closes" the connection logically but leaves the socket open, so every later RPC on it hangs. Separately, the SDK silently drops replayed events when its buffer is small: 16 of 100 delivered with the default (B14, B14b).
  9. The approval record carries **no tool input**. For `execute_shell`, `resource` is `""`, so a TUI cannot show the command it is asking about (`internal/tools/executor.go:76`).
- **Hot files** (single owner, or split them first):
  - `internal/server/routes.go`, which holds every handler *and* the authorization switch;
  - `internal/protocol/dto/dto.go` and `internal/protocol/methods/methods.go`;
  - `internal/domain/event/types.go`, whose ephemeral map is *load-bearing*: an unregistered ephemeral type is routed as durable and silently dropped;
  - `internal/application/{sessions.go,actors.go,daemon.go}`, `internal/runtime/agent/loop.go` and `internal/tools/builtin/builtin.go`;
  - `internal/storage/sqlite/{repos.go,migrations/}`, where migrations are max-version based, so two branches that both add `0002_*` collide;
  - `internal/domain/conversation/item.go`, whose ItemType switch is hot;
  - `go.mod`.

  Section 7 proposes a Phase-0 seam refactor so that later workstreams append new files instead of editing these.

---

## 1. Existing protocol surface

### 1.1 Transports and framing

| Transport | Code | Framing / identity | Live push | Notes |
|---|---|---|---|---|
| Unix socket | `internal/server/unix.go` | NDJSON both ways. Client id is `unix-<nanos>` (`unix.go:102`) until the first `session.attach` with `client_id` adopts it (`conn.go:112-129`). | yes (`event` notifications) | **Requests on one connection are handled serially** (`unix.go:136-167`) with a 30s per-request timeout. Responses share the 256-slot outbound queue with events (`unix.go:102`). If the queue is full, `ci.Send` returns false and **the response is silently dropped** (`unix.go:164` ignores the result). |
| HTTP | `internal/server/http.go` | `POST /rpc` carries one request. Client id comes from the `X-Sxh-Client` header, else random. Role comes from `Authorization: Bearer`. | no | `connFrom(ctx)` is nil for HTTP, so `events.subscribe` returns one page (`routes.go:420-429`). Also serves `/healthz`, `/metrics` and `/`. |
| WebSocket | `internal/server/ws.go` | Text frames. `?client_id=` and `?token=` or a Bearer header. 25s ping, 60s read deadline. | yes | Responses are written directly under `writeMu`; notifications go through the queue. Origin check is disabled (`ws.go:19`). |

Error codes are defined at `internal/protocol/jsonrpc/jsonrpc.go:16-28`: the standard -32700..-32603, plus -32000 unauthorized, -32001 not found, -32002 conflict, -32003 timeout, -32004 denied and -32005 unavailable.

### 1.2 Authorization model, as enforced

- **Transport role** (`internal/server/auth.go`):
  - With auth disabled (empty `auth.tokens`, the default), every connection is **admin** (`auth.go:46-51`).
  - With auth enabled, anonymous connections are observers and upgrade through `runtime.auth {token}` (`routes.go:141-158`; upgrade only, never downgrade: `conn.go:136-140`).
  - `SXH_AUTH_TOKEN` in the daemon's environment adds an admin token, which *enables* auth (`internal/config/config.go:245-250`). The Unix SDK never sends a token: `DialUnix` ignores `Options.Token`, and the CLI never calls `runtime.auth`. So setting that variable breaks the CLI.
- **Attachment role** (`routes.go:64-134`):
  - `runtime.auth`, `session.attach` and `session.detach` skip checks.
  - `runtime.shutdown` needs an admin *transport* role.
  - For everything else the server extracts `session_id` from params. `permission.approve` and `permission.deny` resolve the session through the approval record (`routes.go:84-94`).
  - Required roles come from `attachmentRoleFor` (`routes.go:123-134`):
    - **controller**: `turn.submit`, `turn.cancel`, `session.update`;
    - **approver**: `permission.approve`, `permission.deny`;
    - **admin**: `session.archive`, `session.delete`;
    - **every other method is "observer"**, which means *no check at all* (`routes.go:96-98`).
- **Consequences:**
  - Reads are never attachment-gated.
  - `worker.cancel {execution_id}` (no `session_id`) can be called by **any** connection, including an observer when auth is on. That is an authz hole.
  - `session.create` is unrestricted.
  - `permission.list` without `session_id` returns every pending approval in the daemon.
- **Attach dominance:** when the transport role is not admin, it cannot attach above its own level (`internal/application/sessions.go:224-226`). Re-attaching replaces the role (`internal/storage/sqlite/approvals.go:159-171`). Attachments are durable rows keyed by `(session_id, client_id)`. A reconnecting client must re-send `session.attach` with the *same* `client_id` before mutating, because the server adopts identity only on attach.
- **Even with auth disabled, mutations require an attachment.** The TUI must call `session.attach {role: "admin"}` (or approver) before `turn.submit` or `permission.approve`.

### 1.3 Method catalogue

All handlers live in `internal/server/routes.go` (`buildRoutes`, lines 137-629). Results are DTOs from `internal/protocol/dto/dto.go` unless marked "map". "Role" is the attachment role checked on the params' `session_id`.

| Method | Params | Result | Role | Notes |
|---|---|---|---|---|
| `runtime.auth` | `{token}` | map `{role}` | none | Upgrades the connection's transport role. |
| `runtime.health` | `{}` | map `{status, version, uptime_ms, database(bool)}` | none | `daemon.go:334-346` |
| `runtime.status` | `{}` | map `{health, sessions_by_status, active_turns, workers_total, workers_active, outbox, bus_subscribers, ephemeral_dropped, providers[], tools[], actors_running, permission_policy{default_effect, rules(count)}}` | none | `daemon.go:349-385`. **Does not match** `dto.RuntimeStatus` (that DTO is unused) or `docs/protocol.md`. |
| `runtime.shutdown` | `{}` | map `{shutting_down:true}` | admin transport | Only sets a flag (`routes.go:611`). Every later RPC returns -32005, but **the `sxh-daemon` process keeps running**: `cmd/sxh-daemon/main.go:97` waits only on signals. |
| `runtime.capabilities` | `{}` | map `{protocol_version:"1.0", version, methods[], transports[], roles[], features[...]}` | none | The features list is hard-coded (`routes.go:621-624`). |
| `session.create` | `{name*, workspace_path*, idempotency_key?}` | `Session` | none | **Creates the workspace dir if it is missing** (`internal/workspace/workspace.go:50-56`). There is no `config` param. |
| `session.list` | `{status?, limit?}` | `{sessions:[Session]}` | none | |
| `session.get` | `{session_id}` | `Session` | none | |
| `session.update` | `{session_id, name?, metadata?, pause?}` | `Session` | controller | `pause:true/false` pauses or resumes; otherwise it renames or *replaces* metadata. **`config` is silently ignored (verified)**, so `session.config` cannot be set through the protocol. |
| `session.archive` | `{session_id}` | `Session` | admin | |
| `session.delete` | `{session_id}` | `{deleted}` | admin | Archived sessions only. Deletes items, turns, attachments, approvals, checkpoints, artifacts rows (not files), outbox, events and sequences (`sessions.go:174-195`). |
| `session.attach` | `{session_id, client_id?, role="observer"}` | `AttachmentInfo{id, session_id, client_id, role, attached_at}` | dominance | Adopts `client_id` for the connection (`routes.go:278`). |
| `session.detach` | `{session_id, client_id?}` | `{detached}` | none | |
| `turn.submit` | `{session_id, input*, idempotency_key?}` | `Turn` | controller | See section 3.1. Fails if the session is paused or archived, or another turn is active (with garbage left behind: section 1.6). |
| `turn.cancel` | `{session_id, turn_id}` | `Turn` | controller | PENDING turns are cancelled directly. Otherwise the call is asynchronous through the actor and the worker; the returned turn may still be RUNNING. |
| `turn.get` | `{session_id, turn_id}` | `Turn` | none | |
| `turn.list` | `{session_id, limit?}` | `{turns:[Turn]}` | none | |
| `conversation.list` | `{session_id, after_seq?, limit?}` | `{items:[Item]}` | none | `limit` 0 means unlimited. |
| `conversation.get` | `{item_id}` | `Item` | none | |
| `conversation.history` | `{session_id}` | `{items:[Item]}` | none | Equivalent to `conversation.list` with no paging. |
| `events.subscribe` | `{session_id, cursor?, buffer?}` | `{subscription_id, cursor}` (Unix/WS) or `{subscription_id:0, events:[EventFrame], cursor}` (HTTP) | none | Starts a durable replay-to-live pump plus a separate ephemeral pump (`internal/server/subscribe.go:60-132`). |
| `events.unsubscribe` | `{subscription_id}` | `{unsubscribed}` | none | |
| `events.replay` | `{session_id, after, limit?=256, types?[]}` | `{events:[Envelope], cursor}` | none | **The cursor bug is verified:** when the page is cut short, `cursor` comes back equal to `after` instead of the last returned sequence (`subscribe.go:49-53`). Clients must compute the cursor from envelopes. |
| `events.latest` | `{session_id}` | `{sequence, exists}` | none | |
| `permission.list` | `{session_id?, state?}` | `{approvals:[Approval]}` | none | |
| `permission.get` | `{approval_id}` | `Approval` | none | |
| `permission.approve` / `permission.deny` | `{approval_id, note?}` | `Approval` | approver (resolved via the approval) | A duplicate decision returns -32002. There is **no scope or "don't ask again"**. |
| `worker.list` | `{}` | `{workers:[Worker]}` | none | The worker table grows by one row per execution (`internal/workers/manager.go:116`). |
| `worker.get` | `{worker_id}` | `Worker` | none | |
| `worker.cancel` | `{execution_id}` | `{cancelled}` | **none (hole)** | Execution id equals turn id (`sessions.go:299,372`). |
| `tools.list` | `{}` | `{tools:[{name, description, input_schema}]}` | none | Builds a temporary workspace on every call (`internal/tools/builtin/builtin.go:77-92`). |
| `tools.get` | `{name}` | `ToolDefinition` | none | |

DTO shapes, from `dto.go`:

- `Session{id, name, workspace_path, status, current_turn_id?, config(map[string]string), metadata(map[string]string), version, created_at, updated_at}`
- `Turn{id, session_id, input, status, result?, error?, execution_id?, started_at?, completed_at?, created_at, updated_at, metadata}`
- `Item{id, session_id, turn_id, type, content(raw JSON), seq, created_at}`
- `Approval{id, session_id, turn_id, tool, operation("execute"), resource(path arg or ""), state, requested_by("agent"), resolved_by?, resolution_note?, created_at, updated_at, resolved_at?, expires_at}`
- `Worker{id, type, status, current_execution?, last_heartbeat?, last_error?, metadata, created_at, updated_at}`
- `EventFrame{subscription_id, session_id, kind: durable|ephemeral, envelope}`
- `Envelope{id, type, version(1), session_id, sequence(0 for ephemeral), occurred_at, correlation?, causation?, payload}` (`internal/events/events.go:35-45`). Correlation and causation are **never populated**: `application/events.go:61` always builds `NewEvent` without them.

Conversation item `content` shapes (`internal/domain/conversation/item.go:57-90`):

- `user_message`: `{text}`
- `assistant_message`: `{text}`
- `tool_call`: `{call_id, name, arguments}`
- `tool_result`: `{call_id, output, is_error}`. **`output` is itself an object `{output, is_error}`** (`loop.go:194-196`, verified).
- `system`: `{text}`
- `reasoning`: `{summary}`

`system` and `reasoning` are never produced.

### 1.4 Event catalogue (emitted today)

Kind is decided by type name: `event.IsEphemeral` (`internal/domain/event/types.go:63-73`) and `Envelope.Kind()` (`internal/events/events.go:48-53`). **An ephemeral type that is not in the map is routed as durable.** It then reaches durable subscribers with `sequence=0` and is dropped as a duplicate by `replay.Stream.Next` (`internal/events/replay/replay.go:109-111`).

Durable events are committed in the state transaction (`EventService.Commit`, `internal/application/events.go:58-82`). They go to the outbox and the dispatcher publishes them (default 50ms poll plus a wake).

| Type | Kind | Payload | Emitted at |
|---|---|---|---|
| `session.created` | D | `{session_id, status}` | `sessions.go:109` |
| `session.updated` | D | `{session_id, status}` (no name or metadata) | rename/metadata `actors.go:243`; turn start `:160-171`; turn finish `:206` |
| `session.paused` / `session.resumed` | D | `{session_id, status}` | `actors.go:268-281` |
| `session.archived` | D | `{session_id, status}` | `sessions.go:159` |
| `session.completed` / `session.failed` | D | | Referenced only in a mapping (`actors.go:312-323`). Never reached. |
| `turn.started` | D | `{turn_id, session_id}` | `actors.go:287-289` |
| `turn.completed` / `turn.failed` / `turn.cancelled` / `turn.interrupted` | D | `{turn_id, session_id, status, error?}` | `actors.go:291-306`. **Also emitted as `turn.completed` with status `WAITING_FOR_APPROVAL` or `RUNNING`** on approval-window transitions (`actors.go:257-259`, verified). **Clients must key on `payload.status`, not on the type.** |
| `message.created` | D | `{item_id, turn_id, type}` (no content: fetch it with `conversation.get`) | `sessions.go:292` (user); `events.go:92-99` (assistant, tool_call, tool_result) |
| `agent.started` | D | `{turn_id, provider, model}` | `loop.go:99` |
| `agent.completed` | D | `{turn_id, iterations}` | `loop.go:211` |
| `agent.failed` | D | `{turn_id, error, iteration?}` | `loop.go:117,131` |
| `checkpoint.taken` | D | `{checkpoint_id, turn_id, stage: model\|tools\|complete}`. **`checkpoint_id` is always `""`** (verified): the payload is built before `SaveTx` assigns the id (`events.go:107-110`, `internal/storage/sqlite/misc.go:110-112`). | `loop.go:126,151,162` |
| `tool.execution.started` | D | `{tool, turn_id, resource}`. **No `call_id` and no input.** | `internal/tools/executor.go:106` (through `EventService.Audit`, `events.go:145-157`) |
| `tool.execution.completed` | D | `{tool, turn_id, resource, duration_ms}`. **No output.** | `executor.go:126` |
| `tool.execution.failed` | D | `{tool, turn_id, reason}` | `executor.go:94,98,124` |
| `permission.requested` | D | `{approval_id, session_id, turn_id, tool, operation, resource, state, expires_at(unix **nanos** int)}` | `internal/permissions/service.go:90-100`. **Republished as a new event on every restart** (`service.go:262-268`). |
| `permission.approved` / `permission.denied` | D | Same shape, with the new state. No `resolved_by` or note in the payload. | `service.go:201-226` |
| `permission.expired` | D | Same shape. **Also used for CANCELLED** approvals (state `CANCELLED`) (`service.go:178`). | `service.go:163-179,277-279` |
| `artifact.stored` | D | `{artifact_id, sha256, size, content_type}` | `sessions.go:448-450` |
| `message.delta` | E | `{turn_id, delta}` | `loop.go:265-268` (one per provider text delta) |
| `agent.progress` | E | `{phase:"tool_call", tool, call_id}` or `{phase:"awaiting_approval", approval_id, tool}` | `loop.go:165-167`, `service.go:103-106` |

Declared but **never emitted**:

- `message.updated`
- `worker.started`, `worker.stopped`, `worker.failed`, `worker.recovered`
- `agent.thinking`, `tool.output`, `process.output`, `worker.heartbeat` (all ephemeral)

### 1.5 Streaming answers

| Question | Answer |
|---|---|
| Assistant text deltas? | **Yes.** Ephemeral `message.delta {turn_id, delta}`, droppable. There is no item id, iteration or block index, so the TUI must reconcile on the durable `message.created` and fetch the item. The fake `ToolCallStep.Thinking` text is emitted as an ordinary `message.delta` (`internal/providers/fake/fake.go:132-135`). |
| Thinking/reasoning deltas? | **No.** Neither adapter parses thinking. `agent.thinking` is never emitted. |
| Tool-call streaming (name or args while streaming)? | **No.** Tool uses only appear in the final message. The durable `message.created(type=tool_call)` is the first signal, preceded by ephemeral `agent.progress{phase:tool_call}`. |
| Tool output? | **No live output.** The result arrives as `message.created(type=tool_result)`, whose content must be fetched. Shell output is buffered until exit (`internal/execution/process.go:65-69`). |
| Turn status? | Yes, durably (`turn.*` and `session.updated`), with the misleading types noted above. |
| Usage/tokens? | **No.** Providers report usage, but the loop discards it (`loop.go:136`). |
| Approval requested/resolved? | Yes, durably: `permission.requested`, `.approved`, `.denied` and `.expired`, plus ephemeral `agent.progress{awaiting_approval}`. |

### 1.6 Verified protocol and runtime defects (probe results)

Each item below was reproduced against a scratch copy, unless marked "code".

| # | Defect | Evidence | Impact on TUI |
|---|---|---|---|
| B1 | The approval wait emits `turn.completed` with `status:"WAITING_FOR_APPROVAL"`, then again with `"RUNNING"`. | `actors.go:249-261` uses `turnFinishedEvent` | A spinner or "done" state flips wrongly. Key on `payload.status`. |
| B2 | Pause, resume, then submit fails: `sqlite: session ... update: storage: version conflict`, and the turn is left PENDING. | `actors.go:151-152`: when the session is already ACTIVE no Transition happens, so the version is not bumped, and `UpdateTx` expects `version-1` (`sessions.go:86-97`). The same latent bug exists in `finishTurn` when the session is not ACTIVE (`actors.go:193-198`). | Resume is broken. |
| B3 | After a hard crash mid-turn, the turn becomes INTERRUPTED but the session stays ACTIVE with `current_turn_id` still set. The next submit returns "already has an active turn", and cancel is a no-op. | `daemon.go:279-292` does not clear the session. `turn.Terminal()` excludes Interrupted (`internal/domain/turn/turn.go:30-32`). `actors.go:140-143`. | The session is dead forever. |
| B4 | After a restart while WAITING_FOR_APPROVAL, approving does nothing (no waiter), cancel does nothing, and every new submit is rejected. | `daemon.go:280-281`, `service.go:234-246` (no waiter is ever re-created) | The session is dead forever. |
| B5 | A concurrent `turn.submit` is rejected, but the turn row (PENDING forever) and the `user_message` item have already been committed. The item lands between `tool_call` and `tool_result`. | `sessions.go:281-301`: the insert happens before the actor's active-turn check. | History corruption. Anthropic rejects a `tool_use` that is not followed immediately by its `tool_result`. |
| B6 | `println("AUTHZ-DEBUG ...")` fires on every mutating RPC, on stderr. | `routes.go:100,104` | Corrupts the terminal if the TUI spawns `sxh-daemon` attached to it. |
| B7 | The daemon's fake provider is unscripted, so every turn fails with `fake: script exhausted`. | `daemon.go:204` | Deterministic TUI E2E against a real `sxh-daemon` is impossible. |
| B8 | `execute_shell` env is empty: `HOME=` and `PATH` is the `/bin/sh` default. | `shell.go:41` passes a non-nil empty slice, so `process.go:60` replaces the environment. The docs claim it appends. | Commands that need HOME or PATH tweaks behave oddly. |
| B9 | An approval for `execute_shell` has `resource:""` and no command or input. | `executor.go:72-76` only extracts `path` | The TUI cannot render "Run `rm -rf x`?". |
| B10 | `events.replay` returns `cursor == after` when `limit` cuts the page short. | `subscribe.go:49-53` | HTTP or poll clients loop forever. The SDK poll mode is affected. |
| B11 | `checkpoint.taken.checkpoint_id` is always `""`. | `events.go:107-110` | Checkpoints cannot be referenced. |
| B12 | Setting `data_dir` or `SXH_DATA_DIR` does **not** move `socket.path`, `database.path` or `artifacts.dir` (they stay under `~/.local/share/sxh`). | `config.go` `Default()` computes the paths once; `Load` never re-derives them | Test isolation and socket discovery break. |
| B13 | A live durable gap (bus buffer overflow) makes the server pump **exit silently**. No more events arrive and there is no error frame. | `subscribe.go:109-117` returns on any `stream.Next` error, including `replay.ErrGap` (`replay.go:112-115`) | A stalled UI with no signal. |
| B14 | **Zombie connection (verified).** A durable-event overflow of the 256-slot outbound queue calls `ci.closeConn()` (`subscribe.go:90-94`). That cancels the context and closes the queue, **but the Unix socket stays open**, and `serveConn` keeps reading and handling requests (`unix.go:136-167`). Their responses are dropped (`unix.go:164` ignores `Send`'s result), so the client never sees EOF and every later RPC hangs. Probe: subscribing from 1200 events back delivered only 319 or 420 events, after which `runtime.health` timed out on the same connection. | `subscribe.go:90-94`, `unix.go:136-167`, `conn.go` `closeConn` | Resuming a long session over Unix hangs the TUI. |
| B14b | **The SDK drops replayed durable events (verified).** `EventStream.C` has capacity `max(buffer,16)`, and `enqueue` drops silently when the channel is full (`client.go:421-431`). With `buffer=0`, a consumer draining in a tight loop received **16 of 100** replayed events, and **68 of 300** with gaps. | `pkg/client/client.go:390,421-431` | Missing transcript entries with no error. Use a large buffer and check sequences until D24 lands. |
| B15 | (code) `workers.Submit` blocks on a semaphore of size `workers.embedded`=4 using the daemon context (`manager.go:108-112`, called with `s.execCtx` at `sessions.go:372`). A fifth concurrent turn blocks the `turn.submit` RPC, and with it that Unix connection's whole serial request loop. | | Subagents and multi-session use will deadlock or stall. |
| B16 | (code) The permission request insert does not wake the dispatcher (`service.go:90-100` uses `repos.Events.AppendTx` directly). It relies on the 50ms poll. | | Up to 50ms of extra approval latency. Minor. |
| B17 | (code) `runtime.shutdown` does not exit the process (see the method table). `sxh-daemon` has **no single-instance lock**, and `UnixTransport.Start` unconditionally unlinks an existing socket (`unix.go:40`). | | A TUI daemon autostart race can orphan a running daemon. |
| B18 | (code) Permission rules are first-match-wins and the default config ships `execute_shell→ask` first. Rules appended after it can never override it (observed in a probe). | `internal/permissions/engine.go:93-100` | Grant and rule design must define precedence. |

---

## 2. Domain model

### 2.1 State machines

- **Session** (`internal/domain/session/session.go:37-46`):
  - `CREATED→{ACTIVE,FAILED,ARCHIVED}`
  - `ACTIVE→{IDLE,PAUSED,INTERRUPTED,COMPLETED,FAILED,ARCHIVED}`
  - `IDLE→{ACTIVE,PAUSED,COMPLETED,FAILED,ARCHIVED}`
  - `PAUSED→{ACTIVE,INTERRUPTED,FAILED,ARCHIVED}`
  - `INTERRUPTED→{ACTIVE,FAILED,ARCHIVED}`
  - `COMPLETED→{ARCHIVED}` and `FAILED→{ARCHIVED}`; ARCHIVED is terminal.

  In practice only CREATED, ACTIVE, IDLE, PAUSED and ARCHIVED are used. A turn start sets ACTIVE; a finish sets IDLE. Every update is guarded by an optimistic `version` (`sessions.go:80-99`); `Transition` and `Touch` bump the version.
- **Turn** (`turn.go:34-42`):
  - `PENDING→{RUNNING,FAILED,CANCELLED}`
  - `RUNNING→{WAITING_FOR_APPROVAL,COMPLETED,FAILED,CANCELLED,INTERRUPTED}`
  - `WAITING_FOR_APPROVAL→{RUNNING,FAILED,CANCELLED}`
  - `INTERRUPTED→{RUNNING,FAILED,CANCELLED}`

  Terminal states are COMPLETED, FAILED and CANCELLED. **INTERRUPTED is not terminal and has no resume path.** The INTERRUPTED→RUNNING edge exists in the table, but no code path ever takes it.
- **Approval** (`internal/domain/permission/approval.go:29-35`): `PENDING→{APPROVED,DENIED,EXPIRED,CANCELLED}`, all terminal. TTL is `workers.approval_wait_timeout` (5m). There is no periodic expiry sweeper; expiry happens only in the waiting goroutine or at startup.
- **Worker** (`internal/domain/worker/worker.go:32-39`): STARTING, IDLE, BUSY, STOPPING, STOPPED, FAILED. Each execution gets one worker record, with a fenced lease (`worker_leases`). **The agent job never validates its fencing token** (`sessions.go:344`), so fencing is unused for loop writes.
- **Attachment**: active while `detached_at IS NULL`. Each client holds one role per session.

### 2.2 SQLite schema

The schema is in `internal/storage/sqlite/migrations/0001_init.sql`, the only migration. Timestamps are INTEGER unix nanos and JSON is stored as TEXT.

| Table | Columns |
|---|---|
| `sessions` | id PK, name, workspace_path, status, current_turn_id, config(JSON map), metadata(JSON map), version, created_at, updated_at |
| `turns` | id PK, session_id FK, input, status, result, error, execution_id, started_at, completed_at, created_at, updated_at, metadata |
| `conversation_items` | id PK, session_id FK, turn_id, type, content, seq (per-session, scope `itm:<sid>`), created_at |
| `sequences` | scope PK (`evt:<sid>`, `itm:<sid>`), last |
| `events` | id PK, session_id, type, version, sequence (UNIQUE with session_id), occurred_at, correlation, causation, payload |
| `outbox` | id, session_id, event_id FK, status (pending/delivering/delivered/dead), attempts, next_attempt_at, last_error, created_at, delivered_at |
| `workers` | id, type, status, current_execution, last_heartbeat, last_error, metadata, created_at, updated_at |
| `worker_leases` | id, execution_id UNIQUE, worker_id, fencing_token, expires_at, heartbeat_at, created_at |
| `approvals` | id, session_id, turn_id, tool, operation, resource, state, requested_by, resolved_by, resolution_note, created_at, updated_at, resolved_at, expires_at |
| `attachments` | id, session_id FK, client_id, role, attached_at, detached_at |
| `artifacts` | id, session_id, sha256, size, content_type, path, created_at. The bytes live under `artifacts.dir`. **There is no RPC to read an artifact.** |
| `checkpoints` | id, session_id, turn_id, stage, state(JSON `{iteration, pending_call?, tool?}`), created_at. **Write-only; nothing reads them.** |
| `idempotency_keys` | (scope, key) PK, result, created_at, expires_at (24h) |
| `actors` | id, kind, state, restarts, last_error, updated_at (unused by the daemon) |
| `schema_migrations` | version PK, name, applied_at |

### 2.3 How to add a migration

1. Drop `internal/storage/sqlite/migrations/NNNN_name.sql` into the directory. It is embedded with `//go:embed migrations/*.sql` (`internal/storage/sqlite/migrate.go:13`).
2. The filename must match `^(\d+)_.*\.sql$`.
3. The file runs in one transaction, as multi-statement Exec, and is recorded in `schema_migrations`.

**Caveat:** `Migrate` applies only versions **greater than `MAX(version)`** (`migrate.go:71-86`). Two parallel branches that both add `0002_*.sql` will collide on the primary key. A lower number merged after a higher one has been applied is **silently skipped** on existing databases. Either pre-assign numbers per workstream (section 7) or, preferably, change `Migrate` in Phase 0 to apply every version that is absent from `schema_migrations`.

Repositories are stateless value types (`ItemRepo{}` and so on) that take a `Runner` (`internal/storage/sqlite/db.go:36`). New repos can live in new files and be used as `sqlite.FooRepo{}` without touching `repos.go`. `WithTx` retries BUSY (`db.go:94-108`). Rule: never span network calls or tool execution inside a transaction.

### 2.4 Idempotency

`session.create` (scope `session.create`) and `turn.submit` (scope `turn.submit:<sid>`) accept `idempotency_key`. The key is stored in the same transaction as the entity, with a 24h TTL, and a replay returns the original entity (`sessions.go:86-91,266-272`). Nothing else is idempotent. The approve and deny calls rely on "duplicate fails with -32002" instead.

---

## 3. Agent loop

### 3.1 How a turn runs

1. **`TurnSubmit`** (`sessions.go:258-307`):
   - It rejects a terminal or paused session.
   - It checks the idempotency key.
   - It inserts the turn (PENDING) and the `user_message` item, plus `message.created`, in **one** commit.
   - It sends `msgStartTurn` to the session actor. `startTurn` (`actors.go:124-174`) checks that no non-terminal current turn exists, moves the turn to RUNNING and the session to ACTIVE, sets `current_turn_id`, and commits `turn.started` plus `session.updated`.
   - `startExecution` (`sessions.go:310-373`) then resolves the provider and model:
     - `sess.Config["provider"]`, else the registry default;
     - `sess.Config["model"]`, else the provider's configured model;
     - `sess.Config["system_prompt"]`.

     It builds a **fresh tool registry per turn** bound to the workspace and an executor gated by `permissions.Service`, then submits a job to the worker manager with execution id = turn id.
2. **The job** runs `agent.Loop.Run`, maps the outcome, and *Tells* `msgFinishTurn` to the actor (`sessions.go:344-371`). The outcome mapping is:
   - nil error: COMPLETED;
   - context cancelled during shutdown: INTERRUPTED;
   - context cancelled otherwise: CANCELLED;
   - any other error: FAILED.

   `finishTurn` (`actors.go:176-209`) clears `current_turn_id`, sets the session IDLE, and commits `turn.<status>` plus `session.updated`.
3. **`Loop.Run`** (`loop.go:98-217`):
   - It emits `agent.started` and loads the **whole** history (`HistoryToMessages`, `loop.go:313-347`). The `system` and `reasoning` item types are skipped. There is no truncation or compaction.
   - It then iterates up to `max_turn_iterations` (25). Each iteration takes a checkpoint (model), runs `callProvider` (streaming deltas as ephemeral events), and persists the assistant text item if the message has text.
   - If there are tool uses, each runs **sequentially**: checkpoint (tools), ephemeral `agent.progress`, persist the `tool_call` item, `executor.Execute`, spill output to an artifact if it exceeds `max_output_bytes`, then persist the `tool_result` item.
   - It stops when a model message has no tool uses, then emits `agent.completed`. The final text becomes `turn.result`.
4. The system prompt is the optional `session.config.system_prompt` plus a fixed preamble that lists the workspace root and tool names (`loop.go:297-309`). There is **no instruction-file or memory injection**.

### 3.2 Tools

- The interface is `Tool{Definition() Definition; Execute(ctx, input json.RawMessage) (Result, error)}` (`internal/tools/tool.go:34-37`). `Result{Output, Data map, IsError}`.
- **A tool receives no session, turn or call context**, and has no way to emit progress.
- The 12 built-ins (`builtin.go:33-55`) are `read_file`, `write_file`, `edit_file`, `list_directory`, `search_files`, `search_text`, `execute_shell`, `git_status`, `git_diff` (`--stat` only), `git_commit`, `create_worktree` and `remove_worktree`.
- Input is decoded strictly, with `DisallowUnknownFields` (`builtin.go:58-62`). Paths go through `Workspace.Resolve`, which rejects traversal and symlink escape (`workspace.go:75-105`).
- Git runs with a scrubbed environment (`internal/workspace/git.go:41-46`): no global config, `HOME=`.
- The executor (`executor.go:67-132`) does the following:
  - it turns an unknown tool into an error result;
  - it calls `Gate.Check{SessionID, TurnID, Tool, Operation:"execute", Resource: input.path, RequestedBy:"agent"}`;
  - it audits started, completed and failed;
  - it applies a timeout equal to `tools.shell_timeout` for **all** tools.

### 3.3 Approvals

- Policy (`engine.go:93-100`) is a **tool-name glob only**, first match wins, else `default_effect`. The default config is `allow`, plus `execute_shell→ask`. Resource is not considered, and there is no risk classification.
- `Service.Check` (`service.go:80-161`) works like this:
  - **allow** or **deny** returns immediately; a denial becomes the error result "denied by permission policy: ..." that the model sees.
  - **ask** inserts the approval and `permission.requested` in one transaction, emits ephemeral `agent.progress`, and calls the turn hook, which moves the turn to WAITING_FOR_APPROVAL through the actor.
  - It then **blocks the tool goroutine** on an in-memory waiter channel until one of four things happens:
    - a decision arrives, so the turn hook sets RUNNING;
    - the TTL expires: EXPIRED, and the model sees "approval timed out";
    - a context cancel arrives: CANCELLED (recorded as event `permission.expired`);
    - shutdown arrives: the approval stays PENDING.
- `Decide` (`service.go:201-248`) is DB-transactional and wakes the waiter if one exists in the same process.

### 3.4 Providers

- The interface is in `internal/providers/provider.go:142-148`. `Request{Model, System, Messages, Tools, MaxTokens, Temperature}`. Stream events are `EventDelta` (text), `EventMessageComplete{Message, Usage{InputTokens, OutputTokens}}` and `EventError`.
- **Anthropic** (`internal/providers/anthropic/anthropic.go`): `/v1/messages` over SSE, `max_tokens` default 4096 (`:114-117`). There is no thinking, prompt caching, `effort` or `cache_*` usage. It does not merge consecutive same-role messages; each tool result is sent as its own `user` message (`:121-145`).
- **OpenAI** (`internal/providers/openai/openai.go`): `chat/completions` with stream and usage.
- `Models()` returns only the single configured model (`anthropic.go:68`, `openai.go:63`).
- Retries: only retryable classified errors, `RetryAttempts=2` with a 300ms backoff (`sessions.go:337-342`, `loop.go:232-290`).
- Registry: `providers.Registry.Register` keys on `p.Name()`. **`fake.Fake.Name()` is hard-coded to `"fake"`** (`fake.go:73`), so a registry entry with a different name and `type: fake` is unreachable by its configured name.

### 3.5 What the fake provider can script

Scripting is Go-API only (`internal/providers/fake/fake.go`). Each `CreateResponse` call consumes one step in order:

| Step | Fields | Behaviour |
|---|---|---|
| `TextStep` | `Chunks []string`, `Usage` | Each chunk becomes an `EventDelta`. Completes with the concatenated text. |
| `ToolCallStep` | `CallID, Tool, Args json.RawMessage, Thinking, FinalText, Usage` | An optional delta (the Thinking text, as an ordinary text delta), then completion with **one** `ToolUseBlock`, plus a text block if `FinalText` is set. |
| `ErrorStep` | `Err error` | The stream fails. Use a `*providers.Error{Kind, Retryable}` to test retry classification. |
| `StreamInterruptStep` | `Deltas []string, Err` | Deltas, then the error. |

- Controls: `New(model, steps...)`, `SetSteps(...)` (which resets the cursor), `Remaining()`, and `Requests()` (a recorded `providers.Request` for asserting context assembly).
- When the script runs out, `CreateResponse` returns the error `fake: script exhausted`.
- **Limitations:**
  - no per-chunk delay (it cannot exercise spinners, cancel-mid-stream or steering);
  - no multiple tool calls per step;
  - no thinking blocks;
  - no input-matched responses;
  - no file or config loading.

How tests script it today: they start the daemon in-process (`application.New` plus `server.New` plus `server.NewUnixTransport`; see `tests/e2e/e2e_test.go:37-70`), then call `app.Providers().Get("fake")`, type-assert `*fake.Fake`, and call `SetSteps`. A TUI's Go integration tests can reuse this pattern in the same module. A tmux or out-of-process `sxh-daemon` test cannot.

### 3.6 Cancellation

- `turn.cancel`, the actor's `msgCancelTurn` and `workers.Cancel(turnID)` together cancel the job context (`actors.go:211-218`).
- The loop checks `ctx.Err()` before every iteration and tool, and inside provider stream reads (`loop.go:122,159,254`).
- A blocked approval wait becomes CANCELLED.
- Shell runs kill the whole process group on context cancel (`process.go:77-84`).
- The job then reports CANCELLED. A PENDING turn is cancelled directly (`sessions.go:381-390`).
- On shutdown, executions report INTERRUPTED. Approvals persist, but nothing can resume them (B4).

### 3.7 Checkpoints, compaction, usage, model selection

- **Checkpoints**: stage markers only (`model`, `tools` with `pending_call`, `complete`). They are never read back, so there is no resume (`architecture.md` says so) and no file snapshots.
- **Compaction**: none. The full history is resent on every call.
- **Usage**: the providers parse it, `loop.go:136` discards it, and nothing stores it.
- **Model per session**: supported by the *runtime* (`sess.Config["provider"]`, `["model"]` and `["system_prompt"]`, read at turn start), but **no RPC can write `session.config`** (verified). It is also fixed per turn. There is no effort setting.

---

## 4. SDK (`pkg/client/client.go`)

- **Connect:**
  - `DialUnix(ctx, path, Options{Token, ClientID})`. The token is ignored on Unix.
  - `DialWS(ctx, url, opts)`, which uses a Bearer header and `?client_id=`.
  - `DialHTTP(ctx, baseURL, opts)`, which pings `runtime.health` first and uses polling mode.
  - The default `ClientID` is `sdk-<nanos>`. Pass a stable id so a reconnect can re-attach.
- **Call:** `Do(ctx, method, params, result)` is generic and concurrency-safe: a pending-map keyed by int id, plus `sendMu` on the wire. It returns `*RPCError{Code, Message, Data}`. `IsNotFound(err)` is the only error predicate.
- **Typed helpers** (all return `map[string]any`, untyped): `Health`, `SessionCreate`, `SessionAttach` (sends `c.opts.ClientID`), `TurnSubmit`, `TurnCancel`, `Approve`, `Deny`.
- **Events:** `Subscribe(ctx, sessionID, cursor, buffer)` returns `*EventStream{C chan events.Envelope}`, with `Next(ctx)`, `Cursor()` and `Unsubscribe()`.
  - Frames that arrive before registration are buffered as "orphans", up to 4096 (`client.go:282-288,399-405`).
  - Ephemeral and durable events arrive on the same channel; tell them apart with `Sequence == 0` or `Kind()`.
- **Gap detection and replay: none.**
  - On local channel overflow, `enqueue` **drops silently** (`client.go:421-431`), durable events included. The cursor advances on the next delivered event, so a reconnect from `Cursor()` will *skip* the dropped events. A consumer has to check `seq == last+1` itself and call `events.replay`.
  - Server-side gap termination (B13) is invisible to the client.
- **Reconnect: none.**
  - When `readLoop` fails, `closed` is set and pending calls are released (`client.go:234-243`), but **event streams are not closed**. `Next` blocks until its context ends.
  - There is no state or disconnect callback.
- **HTTP poll mode:** a 150ms ticker on `events.replay`, keyed under subscription id 0, so only one poll subscription is possible. It is affected by the cursor bug B10, although it also advances by the envelope sequence (`client.go:521-528`).
- **Public-API hygiene:** `pkg/client` imports `internal/events` and `internal/protocol/jsonrpc` (`client.go:22-23`). That compiles only for packages inside `github.com/sxh-io/sxh`. It is fine for `cmd/sxh` in this module, but it is not a real public SDK. There are **no typed DTOs or event payload structs**.

---

## 5. CLI, configuration and discovery

- **`cmd/sxh/main.go` commands:**
  - `daemon start` runs `sxh-daemon` from beside the binary or from PATH as a child process, without setsid. Its stdout and stderr are inherited and it polls health for 10s.
  - `daemon stop` sends SIGTERM to the pid in `<data_dir>/sxh.pid`. `daemon status` calls health.
  - `session create|list|get|attach|archive`. `attach` uses the fixed `client_id "cli"` and tails events from the latest sequence.
  - `turn submit|cancel` attaches as controller first.
  - `events replay|subscribe`, `worker list`, `permission list|approve|deny`, `config validate`, `version`.
  - A missing subcommand panics on `args[0]`, as in `sxh session`.
- **Daemon autostart:** none. The CLI tells the user to run `sxh daemon start`.
- **`cmd/sxh-daemon/main.go`:**
  - Flags: `--config`, `--db`, `--socket`, `--http`, `--log-level`, `--version`.
  - It writes `sxh.pid`, starts the Unix transport and then HTTP (on by default at `127.0.0.1:7600`).
  - SIGINT or SIGTERM triggers a graceful close.
  - There is no single-instance lock (B17), and the default log format is JSON on stderr.
- **Config precedence:** defaults < JSON file (`--config` for sxh-daemon; the CLI reads **only `SXH_CONFIG`**) < `SXH_*` env < flag overrides (`config.go` `Load`). Unknown JSON fields are rejected. There is **no automatic user config file discovery**: no `~/.config/sxh/...` and no project `.sxh/`.
- **Socket discovery:** `cfg.Socket.Path`, which defaults to `~/.local/share/sxh/sxh.sock`. It can be overridden with `SXH_SOCKET_PATH`, `socket.path` or `--socket` (sxh-daemon only). It is not derived from `data_dir` (B12).
- **Validation** requires the fake provider to remain configured, `api_key_env` for real providers, and a non-empty rule tools list (`config.go:315-404`).

---

## 6. Gap analysis

Status legend:

- **E**: exists and usable.
- **P**: partial.
- **M**: missing.

The "Design" column points to the numbered sketches in section 6.1. The hook points named there assume the Phase-0 seams from section 7.

| # | Capability | Status | Evidence | Design |
|---|---|---|---|---|
| 1 | Permission modes (default, acceptEdits, plan, bypassPermissions, dontAsk), durable per session, with plan enforcement | M | `engine.go:93-100` (tool-name only); no mode anywhere | D1 |
| 2 | Grant scopes (once, session, workspace) and "don't ask again" rules | M | `routes.go:518-540` (approve takes only `{approval_id, note}`) | D2 |
| 3 | Permission rule listing | P | `runtime.status` exposes only `default_effect` and a rule *count* (`daemon.go:361-364`) | D2 |
| 4 | Question request and answer (AskUserQuestion) | M | No interaction type besides approvals | D3 |
| 5 | Plan approval item (ExitPlanMode) | M | | D3 |
| 6 | Workspace trust record | M | `session.create` even creates missing dirs (`workspace.go:50-56`) | D4 |
| 7 | Workspace file listing for `@` completion | P | `Workspace.SearchFiles` and `ListDir` exist (`workspace.go:181-236`) but have no RPC, no gitignore handling and no cap | D5 |
| 8 | Workspace git status and diff | P | `Git.Status` and `Diff` (`--stat` only) exist only as agent tools (`git.go:64-71`) | D5 |
| 9 | User `!` shell command into context | M | `execution.RunShell` is reusable (`process.go:114`) | D6 |
| 10 | Instruction files (AGENTS.md, CLAUDE.md chain, user file), listing, `/init` | M | `loop.go:297-309` (fixed preamble) | D7 |
| 11 | Model list and per-session model or effort switch | P | Runtime reads `sess.Config` (`sessions.go:311-321`), but nothing writes it. `Models()` returns one model. No effort. | D8 |
| 12 | Manual compaction and context accounting | M | Full history every call (`loop.go:104-108`) | D9 |
| 13 | Usage and cost per session | M | Discarded at `loop.go:136` | D10 |
| 14 | Checkpoints and rewind (conversation fork at a turn, file snapshot restore) | M | Checkpoints are write-only markers (`loop.go:126-164`, `misc.go:106-148`) | D11 |
| 15 | Session fork or branch | M | | D11 |
| 16 | Session rename and export | P | Rename exists via `session.update{name}` (`actors.go:229-245`); its event carries no name. Export: none, but a client can assemble it from `conversation.history`. | D12 |
| 17 | Process manager (background shells: start, list, logs, stop) | M | `process.output` is declared ephemeral (`types.go:57`) but unused. `execution.Run` is synchronous. | D13 |
| 18 | Monitors (output-line triggers that wake the agent) | M | | D13 |
| 19 | Todo or task checklist tool, plus item kind | M | | D14 |
| 20 | Subagents (delegate tool, child sessions, result to parent, tree) | M | Worker semaphore blocks (B15) | D15 |
| 21 | Inter-session or agent messaging | M | | D16 |
| 22 | Memory (agentic memory tool) | M | | D17 |
| 23 | Custom slash command templates | M | | D18 |
| 24 | Skills | M | | D18 |
| 25 | Hooks | M | The executor `Audit` hook is observation-only (`executor.go:44,82-86`) | D19 |
| 26 | MCP | M | | D20 |
| 27 | Scheduled or loop turns | M | | D21 |
| 28 | Streaming assistant deltas | P | `message.delta {turn_id, delta}` (`loop.go:265`). No item, iteration or thinking correlation. | D22 |
| 29 | Live tool output | M | `tool.output` is declared but unused. Output is buffered (`process.go:65-69`). | D22 |
| 30 | Turn steering (inject input into a running turn) | M | | D23 |
| 31 | Queued input | M | A second submit errors and corrupts history (B5) | D23 |
| 32 | Reconnect and resume for clients | P | Server has a cursor, replay-to-live and durable attachments. Server gap handling is broken (B13). The SDK has no reconnect and no gap detection. | D24 |
| 33 | Deterministic fake scripting for an out-of-process daemon (test infrastructure) | M | B7 | D25 |
| 34 | Approval context (tool input, command, diff preview) | M | B9 | D2 |
| 35 | Artifact read (oversized tool output) | M | Store exists (`internal/artifacts/store.go:143`), no RPC | D22 |

### 6.1 Design sketches

The following conventions apply to every sketch.

- New methods live in `internal/server/routes_<area>.go`. Method constants go in `internal/protocol/methods/<area>.go`, DTOs in `internal/protocol/dto/<area>.go`, and event names in `internal/domain/event/<area>.go`; ephemeral types register through `event.RegisterEphemeral` (Phase 0).
- Durable writes always go through `EventService.Commit`, so the state and the event share one transaction.
- Session-ordered mutations go through the session actor, using the Phase-0 `sessionCommand` interface so the `handleRequest` switch never grows.
- Every new feature advertises a `runtime.capabilities.features` string so the TUI can feature-detect.

**D1: Permission modes.**
- Storage: `sessions.config["permission_mode"]` uses the existing JSON map, so **no migration is needed**. The default is `"default"`.
- Methods:
  - `session.configure {session_id, permission_mode?, model?, provider?, effort?, system_prompt?}` returns `Session`. Role: controller. The change goes through a new actor command, then `Touch()` and `UpdateTx`, and emits durable `session.config_changed {session_id, changed:{key:value}, by}`. D8 and D7 share this method, so a single owner (W-A) should own `session.configure`.
  - `session.update` stays as is.
- Enforcement lives inside `permissions.Service.Check`, which is the single choke point (`service.go:80`). Load the mode per call; one indexed read per tool call is fine.
- Tool metadata: Phase 0 adds `Definition.Effects` (one of `read`, `edit`, `execute` or `network`). Each mode then behaves as follows:
  - `plan`: deny `edit` and `execute` with reason `"plan mode: <tool> is not allowed; use exit_plan_mode"`.
  - `acceptEdits`: an `edit` tool's `ask` becomes `allow`.
  - `bypassPermissions`: everything is allowed except explicit `deny` rules.
  - `dontAsk`: `ask` becomes `deny`.
  - `default`: the engine result stands.
- Plan mode also sets the tool filter: hide edit and execute tools from the provider, or keep them and rely on denial (CC keeps them visible). It also adds a ContextBuilder system-prompt fragment through a loop hook.
- `exit_plan_mode` is the D3 plan item.
- Config: `permissions.default_mode`. Guardrail: `bypassPermissions` requires an admin attachment, or `permissions.allow_bypass: true`.
- Events: `session.config_changed`. The TUI renders the mode badge from `Session.config.permission_mode`.

**D2: Grants, rule listing and approval context.**
- Migration `0002_permissions.sql`:
  - `CREATE TABLE permission_grants(id PK, scope TEXT CHECK(scope IN('session','workspace')), session_id, workspace_path, tool_pattern, resource_pattern, effect, created_by, source_approval_id, created_at, expires_at NULL)`
  - `ALTER TABLE approvals ADD COLUMN input TEXT NOT NULL DEFAULT '{}'`
  - `ADD COLUMN call_id TEXT NOT NULL DEFAULT ''`
  - `ADD COLUMN kind TEXT NOT NULL DEFAULT 'tool'`
  - `ADD COLUMN summary TEXT NOT NULL DEFAULT ''`
- Executor: pass `CallID` and the raw `Input` in `CheckRequest`. Derive `Resource` per tool through `Definition.ResourceKey` (for example `command` for `execute_shell`, `path` for fs tools).
- `permission.approve` gets new params `{scope: once|session|workspace = once, rule?: {tool_pattern, resource_pattern?}}`. When the scope is not `once`, insert the grant in the same transaction as the decision.
- Evaluation order in `Check`:
  1. explicit config `deny`;
  2. mode (D1);
  3. session grants;
  4. workspace grants;
  5. config rules;
  6. the default.

  This fixes B18 by making precedence explicit.
- Methods:
  - `permission.rules.list {session_id}` returns `{mode, rules:[{source: config|workspace|session|mode, tool_pattern, resource_pattern?, effect, id?}]}`;
  - `permission.rules.add {session_id, scope, tool_pattern, resource_pattern?, effect}` (approver);
  - `permission.rules.remove {rule_id}` (approver).
- Events: durable `permission.grant_added` and `permission.grant_removed`. Add `input`, `call_id` and `summary` to `permission.requested`, and emit `resolved_by` and `note` on resolution.
- Fix the `permission.expired` versus cancelled typing with a new `permission.cancelled`.
- Files: `internal/permissions/{modes.go,grants.go}`, `internal/storage/sqlite/grants.go`, plus small edits to `service.go`, `executor.go` and `approval.go`.

**D3: Questions (AskUserQuestion) and plan approval.**
- Generalise the approval waiter rather than build a second one. Migration `0003_interactions.sql` creates `interactions(id PK, session_id, turn_id, call_id, kind TEXT ('question'|'plan'), payload TEXT, state ('PENDING','ANSWERED','CANCELLED','EXPIRED'), answer TEXT, answered_by, created_at, resolved_at, expires_at)`.
- Tools, registered through the Phase-0 ToolProvider seam:
  - `ask_user_question {questions:[{question, header, options:[{label, description}], multi_select}]}`;
  - `exit_plan_mode {plan}`.

  Both block on an `interactions.Service.Wait` that reuses the waiter, TTL and restart pattern from `service.go:114-160`. The tools need session and turn context, provided by Phase-0 `tools.CallContext`.
- Turn state: add `WAITING_FOR_INPUT` (`turn.go` transitions) and use a new **`turn.status_changed {turn_id, from, to, reason}`** durable event. That event also replaces B1's misuse of `turn.completed`.
- Methods:
  - `interaction.list {session_id, state?}`;
  - `interaction.get`;
  - `interaction.answer {interaction_id, answer}`. For a question the answer is `{answers:{q:label|[labels]|free_text}}`. For a plan it is `{approved: bool, next_mode?: acceptEdits|default, feedback?}`. Role: controller for questions, approver for plans.
- Plan approval switches the mode through D1's code path in the same actor command.
- Events: `interaction.requested`, `interaction.answered` and `interaction.cancelled`.
- Items: new ItemTypes `question` and `plan` (content holds the payload and the answer) so transcripts render without the events.

**D4: Workspace trust.**
- Migration `0004_workspace.sql` creates `workspace_trust(path PK, trusted INTEGER, decided_by, decided_at)`.
- Methods: `workspace.trust.get {path}` returns `{path, trusted, decided_at?}` (canonicalised with `filepath.EvalSymlinks`); `workspace.trust.set {path, trusted}` requires admin transport.
- Enforcement (config `workspace.require_trust`, default false):
  - `session.create` on an untrusted path returns a new error code, `-32006 untrusted_workspace`, carrying `data:{path}`.
  - Hooks, MCP servers and project commands are only loaded for trusted workspaces (D18-D20). Without this gate, project files can execute code.
- Ancestor trust: a trusted parent covers its subdirectories (a longest-prefix lookup).

**D5: File listing and git.**
- File listing, in a new `internal/workspace/files.go`:
  - `ListFiles(ctx, opts{Query, Limit, IncludeDirs})`. Prefer `git ls-files -co --exclude-standard -z` when inside a repo, which is fast and honours gitignore. Otherwise walk, skipping `.git`, `node_modules` and the like, with a hard cap (default 5000) and a time budget.
  - Do fuzzy subsequence ranking server-side for `query`.
- Method `workspace.files {session_id, query?, limit?=200, include_dirs?}` returns `{files:[{path, kind, size?}], truncated}`. Role: observer.
- Git: add `Git.DiffFull(ctx, staged bool, paths...)` with a byte cap, `Git.StatusEntries()` (parses porcelain v2 with branch and ahead/behind), and `Git.DiffNumstat()` in `internal/workspace/git_status.go`.
- Methods:
  - `workspace.git_status {session_id}` returns `{is_repo, branch, upstream?, ahead, behind, entries:[{path, orig_path?, index, worktree}]}`.
  - `workspace.git_diff {session_id, staged?, path?, stat_only?, max_bytes?}` returns `{diff, files:[{path, added, removed}], truncated}`.
- Keep the scrubbed git environment, but **do not** drop `safe.directory` concerns: the daemon user and the repo owner may differ.

**D6: User `!` shell command.**
- Method `session.shell {session_id, command, timeout_ms?, idempotency_key?}` returns `{item_id, exit_code, output, truncated}`. Role: controller. It is user-initiated, so there is **no approval**.
- It runs `execution.RunShell` in the workspace with the parent environment (fix B8) and streams ephemeral `process.output {shell_id, stream, chunk}`. It persists an ItemType `user_shell` item `{command, output, exit_code}` with `message.created`.
- `HistoryToMessages` maps it to a user text block: `<bash-input>cmd</bash-input><bash-stdout>…</bash-stdout>`. That is CC's convention, so the next turn sees it.
- Ordering: if a turn is running, **do not** append mid-turn, because that splits tool_use from tool_result (B5). Either reject it with a conflict, or attach the item to the queue (D23) so it lands before the next turn starts.

**D7: Instruction files.**
- Package `internal/instructions`:
  - `Discover(workspaceRoot, userDir) []File{Path, Scope(user|project|local|ancestor), Bytes, Content}`.
  - It walks from the workspace root up to the git root (or `/`), collecting `AGENTS.md`, `CLAUDE.md`, `CLAUDE.local.md` and `.sxh/AGENTS.md`, plus the user files `~/.config/sxh/AGENTS.md` and `~/.claude/CLAUDE.md` (the latter is configurable).
  - It supports `@path` imports with depth 5 and a byte cap.
- Injection: a Phase-0 ContextBuilder hook appends the files to the system prompt at each turn start. Instruction files must not land in history.
- Method `instructions.list {session_id}` returns `{files:[{path, scope, bytes, loaded}]}`.
- `/init` stays client-side: the TUI submits a canned prompt template. Optionally, a daemon `instructions.init_prompt {session_id}` returns the template so every client shares it.
- Event: emit `instructions.loaded {files:[path]}` with `agent.started` so the TUI can show what was loaded.

**D8: Models, effort and provider switching.**
- Config: `ProviderConfig.Models []ModelConfig{ID, Display, ContextWindow, MaxOutput, SupportsEffort, Pricing{InPerMTok, OutPerMTok, CacheRead, CacheWrite}}`. `Model` stays the default.
- `Provider.Models()` returns the list, using the configured entries or a single-model fallback.
- Method `model.list {}` returns `{default:{provider, model}, models:[{provider, model, display, context_window, supports_effort}]}`.
- Switching goes through `session.configure {provider?, model?, effort?: low|medium|high|max}`, which validates against the list. It takes effect at the **next model call**: move the provider and model resolution from `startExecution` into a per-iteration `ModelResolver` hook, or accept "next turn" semantics; document whichever is chosen.
- Provider plumbing: add `providers.Request.Effort` and `ThinkingBudget`. Anthropic maps them to `thinking:{type:"enabled", budget_tokens}` and parses `thinking_delta` into a new `EventThinkingDelta`. OpenAI maps them to `reasoning_effort`.

**D9: Compaction and context accounting.**
- Method `session.compact {session_id, instructions?}` requires controller, and is rejected while a turn is active (or it gets queued). It runs as a special turn (`turns.metadata.kind="compaction"`) through the worker. The provider is asked to summarise the history. The result persists as ItemType `compaction` `{summary, through_seq, tokens_before, tokens_after}`.
- `HistoryToMessages` starts from the latest `compaction` item, rendering its summary as a user/system preamble, and skips items with `seq <= through_seq`. Nothing is deleted, so rewind stays possible.
- Auto-compaction: a loop pre-call hook checks the token estimate against `context_window * workers.auto_compact_ratio`.
- Method `session.context {session_id}` returns `{context_window, estimated_tokens, last_input_tokens, breakdown:{system, instructions, tools, messages, compaction_summary}}`. Estimate with `len/4` per segment, and calibrate with the last real `usage.input_tokens` (D10).
- Events: `session.compacted {through_seq, tokens_before, tokens_after}`.

**D10: Usage and cost.**
- Migration `0005_usage.sql` creates `usage_records(id PK, session_id, turn_id, iteration, provider, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_micro_usd, created_at)` with an index on `(session_id)`.
- Extend `providers.Usage` with the cache fields, and parse them in Anthropic (`message_start.usage.cache_*`) and OpenAI (`prompt_tokens_details.cached_tokens`).
- Loop: replace `_ = usage` (`loop.go:136`) with a `Store.RecordUsage` call (a Phase-0 `AfterModelCall` hook), and compute cost from D8 pricing.
- Events: durable `usage.recorded {turn_id, iteration, model, input, output, cache_read, cache_write, cost_micro_usd, session_totals:{...}}`. Session totals ride along so the status line needs no extra query.
- Methods: `session.usage {session_id}` returns `{totals, by_model:[...], by_turn?:[...]}`; `runtime.usage {since?}` gives the daemon-wide figure.

**D11: Checkpoints, rewind and fork.**
- Conversation rewind or fork. Migration `0006_history.sql`:
  - `ALTER TABLE sessions ADD COLUMN parent_session_id TEXT NOT NULL DEFAULT ''`
  - `ADD COLUMN forked_from_turn_id TEXT NOT NULL DEFAULT ''`
  - `ADD COLUMN kind TEXT NOT NULL DEFAULT 'primary'` (`primary|fork|subagent`, shared with D15)
  - `ALTER TABLE conversation_items ADD COLUMN rewound_at INTEGER`
- `session.fork {session_id, at_turn_id?, name?}` returns the new `Session`. It copies the items whose `seq` is at or below the last item of `at_turn_id` into the new session, with new ids and the same content, inside one transaction. The new session uses the same workspace. Event: `session.forked` in both sessions.
- `session.rewind {session_id, to_turn_id, restore_files?: bool}` requires controller and no active turn. It soft-hides items after the end of that turn (`rewound_at`), and the hidden items are excluded by `HistoryToMessages` and by `conversation.list` unless `include_rewound`. Event: `session.rewound {to_turn_id, hidden_from_seq, files_restored:[...]}`.
- File snapshots. Migration adds `file_snapshots(id PK, session_id, turn_id, call_id, path, existed INTEGER, artifact_id, created_at)`.
  - A Phase-0 `BeforeToolCall` hook for tools with `Effects=edit` reads the current file and stores it in the artifact store (deduplicated by sha), recording a row.
  - Restoring to before turn N replays the earliest snapshot per path from turns at or after N, in reverse.
  - Shell side effects are not tracked; document that, as CC does.
- Method `session.checkpoints {session_id}` returns `{turns:[{turn_id, input_preview, files_changed:[...], created_at}]}` for the rewind picker.
- Remove or repurpose the stage `checkpoints` table writes, and fix B11.

**D12: Rename and export.**
- Rename exists. Add `name` and `metadata` to the `session.updated` payload (`actors.go:243`).
- Export: `session.export {session_id, format: markdown|jsonl, include_tools?}` returns `{content, truncated}`, or `{artifact_id}` when it is large. The format is simple enough that this could be client-side. Put it in the daemon only if remote clients need it.

**D13: Process manager and monitors.**
- New package `internal/procs`. A `Manager` owns per-process goroutines. Each child runs in its own pgid and inherits the parent environment. Output is tee'd to `<data_dir>/procs/<id>.log` (size-capped ring) and to the bus as ephemeral `process.output {process_id, stream, offset, chunk}`. The `process.output` type is already registered as ephemeral.
- Migration `0007_procs.sql`:
  - `processes(id PK, session_id, turn_id, started_by(agent|user), command, cwd, pid, status(running|exited|killed|lost), exit_code, started_at, ended_at, log_path)`
  - `monitors(id PK, session_id, process_id, pattern, action('wake'|'notify'), message, once, state, created_at, fired_count)`
- Methods:
  - `process.start {session_id, command, name?}` returns `{process}` (controller);
  - `process.list {session_id}`;
  - `process.logs {process_id, offset?, tail_lines?, max_bytes?}` returns `{chunk, next_offset, eof}`;
  - `process.stop {process_id, signal?}` (controller);
  - `monitor.create {session_id, process_id, pattern, message?, once?}`;
  - `monitor.list`;
  - `monitor.delete`.
- Events: durable `process.started` and `process.exited {exit_code}`, and `monitor.triggered {monitor_id, line}`.
- Agent tools: an `execute_shell` param `run_in_background:true` returns a process id immediately. Add `process_output {process_id}` and `process_stop {process_id}`.
- Monitor action `wake` takes a matched line and enqueues a turn input `"[monitor <id>] <message>: <line>"` through D23's queue. If the session is idle, it starts immediately.
- Recovery: on startup, mark `running` rows `lost`. Optionally kill a surviving pgid recorded in the row.
- Shutdown: SIGTERM, then SIGKILL, for process groups.

**D14: Todo list.**
- Tool `todo_write {todos:[{id?, content, active_form, status: pending|in_progress|completed}]}` has full-replace semantics. Validate that at most one item is `in_progress`.
- Persist it as ItemType `todo_list` (the full snapshot) plus a durable `todo.updated {turn_id, todos}` event. No table is needed; the latest list is the newest `todo_list` item.
- Method `session.todos {session_id}` returns the latest snapshot. The tool result tells the model "Todos updated".

**D15: Subagents.**
- Sessions get columns (D11 migration) `kind='subagent'`, `parent_session_id`, plus `parent_turn_id` and `parent_call_id`.
- Tool `task {description, prompt, subagent_type?, tools?}`:
  1. creates a child session on the same workspace, inheriting `permission_mode`, provider and model;
  2. submits the turn through the same service path;
  3. **waits without holding a worker slot**: the parent's tool goroutine waits on a completion channel, and the workers manager must give child jobs their own semaphore or make `Submit` non-blocking and queued (fix B15);
  4. returns the child's final text, truncated, as the tool result.
- Events in the parent: durable `subagent.started {child_session_id, call_id, description}` and `subagent.completed {child_session_id, status, result_preview}`. Child approvals and questions are **mirrored** into the parent as `subagent.attention {child_session_id, approval_id|interaction_id}`, so a TUI subscribed only to the parent can still prompt the user.
- Methods: `session.list {parent_session_id?, kind?}` and `session.tree {session_id}`, which returns the nested `{session, children:[...]}`.
- Cancelling the parent turn cascades to child turns, through a `turn_id` to children index.
- Config: `agents.max_depth` (default 1) and `agents.max_parallel`.

**D16: Inter-session messaging.**
- Migration creates `session_messages(id PK, from_session_id, to_session_id, body, state(pending|delivered), created_at, delivered_at)`.
- Method `session.send_message {to_session_id, text, from_session_id?, wake?: bool}` (controller on the target). Agent tool `send_message {to, text}`, scoped to the session tree or allow-listed peers.
- Delivery becomes an ItemType `inbound_message` at the next turn boundary. When `wake` is set and the target is idle, the message starts a turn; when it is busy, it is queued (D23).
- Event: `message.received {from_session_id, message_id}`.

**D17: Memory.**
- Directory store: `<data_dir>/memory/user/` and `<workspace>/.sxh/memory/`, or a per-workspace hash under `data_dir`.
- Tool `memory {command: view|create|str_replace|insert|delete|rename, path, ...}` follows the Anthropic memory-tool semantics and stays confined to the memory roots.
- A ContextBuilder hook injects a memory index, or `MEMORY.md`, into the system prompt.
- Methods `memory.list`, `memory.get`, `memory.put` and `memory.delete` back the TUI's `/memory` editor. Event: `memory.updated {path}`.

**D18: Custom commands and skills.**
- Package `internal/extensions`. It discovers, **only for trusted workspaces** (D4):
  - commands under `.sxh/commands/**/*.md`, `.claude/commands/**/*.md`, `~/.config/sxh/commands`;
  - skills under `.sxh/skills/*/SKILL.md`, `.claude/skills/*/SKILL.md`, `~/.config/sxh/skills`.

  Each file has YAML frontmatter (`description`, `argument-hint`, `allowed-tools`, `model`).
- Methods:
  - `commands.list {session_id}` returns `[{name, description, argument_hint, source, path}]`;
  - `commands.render {session_id, name, arguments}` returns `{prompt, allowed_tools?, model?}`. It substitutes `$ARGUMENTS` and `$1..$9`. Expanding `` !`cmd` `` would need approval, so leave it out of v1.
  - `skills.list {session_id}`.
- Skills inject `name` and `description` into the system prompt through ContextBuilder. A tool `skill {name}` returns the body on demand.

**D19: Hooks.**
- Config `hooks` covers `{PreToolUse, PostToolUse, UserPromptSubmit, Stop, SessionStart, Notification}`, each a list of `{matcher: tool-glob, command, timeout}`. Sources are user config plus a trusted project `.sxh/settings.json`.
- The runner `internal/hooks` executes each hook with a JSON payload on stdin. Exit code 0 continues. Exit code 2 blocks, and stderr is fed to the model (PreToolUse) or to the user (UserPromptSubmit). JSON on stdout may carry `{decision, reason}`.
- Hook points:
  - executor pre and post;
  - `TurnSubmit`;
  - the loop's `OnTurnEnd`;
  - session create.
- Event: durable `hook.executed {event, matcher, exit_code, blocked, duration_ms}`. Method `hooks.list {session_id}`.

**D20: MCP.**
- Package `internal/mcp` is a client for stdio and streamable HTTP, built on an MCP Go SDK or hand-rolled JSON-RPC.
- Config: `mcp.servers{name:{command,args,env}|{url,headers}}`, plus a trusted project `.mcp.json`.
- A daemon-level pool keyed by `(name, workspace)` handles lazy start, restart with backoff, and status.
- Tools register as `mcp__<server>__<tool>` through the Phase-0 ToolProvider seam, so permission globs work (`mcp__*`).
- Methods: `mcp.list {session_id}` returns `[{name, status, tools:[...], error?}]` and `mcp.restart {name}`. Event: `mcp.status_changed`.

**D21: Scheduled and loop turns.**
- Migration creates `schedules(id PK, session_id, prompt, cron TEXT, interval_ms, next_run_at, enabled, created_by, last_run_at, last_turn_id)`.
- A scheduler goroutine in the daemon ticks every second, claims due rows transactionally, and enqueues through D23. If the session is idle, it starts a turn.
- Methods: `schedule.create {session_id, prompt, cron|interval}`, `schedule.list`, `schedule.update {enabled}` and `schedule.delete`. Event: `schedule.fired {schedule_id, turn_id}`.

**D22: Streaming enrichment and tool output.**
- Provider events gain `EventThinkingDelta`, `EventToolUseStart {call_id, name}` and `EventToolInputDelta`, mapped in Anthropic (`content_block_start`/`delta`) and OpenAI.
- The loop pre-allocates the assistant item id per iteration and emits `message.delta {turn_id, iteration, item_id, block_index, kind: text|thinking, delta}`.
- New ephemeral `tool.started {call_id, name}` (it fires at stream time, before durable persistence) and `tool.output {call_id, stream, chunk, offset}`, emitted from `tools.CallContext.Emit` (Phase 0). `execution.Run` gets `Options.OnOutput func(stream string, p []byte)` through a tee writer.
- Durable `tool.execution.*` events add `call_id`, plus `exit_code` and `is_error` on completion. The tool_result item content should store `output` as a **string**, not a nested object (`loop.go:194-196`, `:342`).
- Method `artifact.get {artifact_id, offset?, max_bytes?}` returns `{content_type, size, data(base64|text), eof}`. Role: observer on the artifact's session.

**D23: Queued input and steering.**
- Queue:
  - Add turn status `QUEUED`, with `PENDING→QUEUED→RUNNING`.
  - `turn.submit {…, queue?: true}`: when the session has an active turn, insert the turn as QUEUED **without** appending the `user_message` item. The item moves into `startTurn` (this fixes B5 for everyone). Append durable `turn.queued {turn_id, position}`.
  - `finishTurn` dequeues the oldest QUEUED turn of the session and starts it in the same actor message.
  - Methods: `turn.queue.list {session_id}`, and `turn.queue.remove {turn_id}` (which marks it CANCELLED).
- Steering:
  - `turn.steer {session_id, turn_id, input}` (controller) inserts a row into `pending_inputs(id, session_id, turn_id, text, created_at, consumed_at)`. That table is migration `0008_inputs.sql`, or it can share D16's table.
  - A loop `BeforeModelCall` hook drains the unconsumed inputs for the turn **after all tool results of the iteration are appended**, persists each as a `user_message` item with `{steered:true}`, and appends it to `messages`.
  - Event: durable `turn.steered {turn_id, item_id}`.
  - If the turn finishes before draining, convert the leftovers into a queued turn.

**D24: Reconnect and resume.**
- Server:
  - `closeConn` must really close the socket, which fixes the zombie in B14.
  - On `replay.ErrGap`, the pump should *not* exit silently. It should either send `{"method":"subscription.gap","params":{subscription_id, expected, got}}` and continue, or close the connection deliberately.
  - Responses must never be dropped: give them a separate unbounded or blocking priority path in `unix.go`.
  - Optionally process requests concurrently per connection, bounded, so a slow method cannot stall approvals.
  - Fix B10.
- New method `session.snapshot {session_id}` returns `{session, active_turn?, queued_turns, pending_approvals, pending_interactions, latest_todos, usage_totals, processes, cursor}`, so a resuming TUI can paint immediately and then subscribe from `cursor` instead of replaying the full log. A full replay into memory is what happens now (`replay.go:67` uses limit 0).
- SDK (`pkg/client`):
  - `type Session struct` wraps one session subscription with sequence checking (`seq != last+1` triggers a backfill through `events.replay`).
  - `Options{Reconnect: true, Backoff}` adds: auto-redial; re-`session.attach` with the same `ClientID` and role; re-subscribe from the last durable sequence; and synthetic local events `client.disconnected`, `client.reconnected` and `client.backfilled` on the stream.
  - `Client.Done() <-chan struct{}` and `Err()`.
  - Close streams when `readLoop` dies.
  - Typed result and event payload structs live in `pkg/client/types.go`. Stop leaking `internal/*` types publicly: alias them or copy `Envelope` into `pkg`.
- Daemon autostart, owned by the TUI or CLI:
  - Dial; on `ECONNREFUSED` or `ENOENT`, spawn `sxh-daemon` with `setsid`, stdout and stderr going to `<data_dir>/sxh-daemon.log`.
  - Poll `runtime.health`.
  - In the daemon, add a `flock(<data_dir>/sxh-daemon.lock)` and refuse to unlink a live socket (dial it first) (B17).
  - Make `runtime.shutdown` actually stop the process (cancel the main context).

**D25: Deterministic fake for out-of-process tests.**
- Config `providers.registry.<name>.script` (a path) or the env var `SXH_FAKE_SCRIPT`, holding a JSON script. Example:

  ```json
  {"on_exhausted": "echo"|"error", "steps": [
    {"text": ["Hello ", "world"], "chunk_delay_ms": 40, "usage": {"input": 12, "output": 5}},
    {"tool_calls": [{"id": "c1", "name": "write_file", "args": {"path": "a.txt", "content": "x"}}], "thinking": "…", "text": "…"},
    {"error": {"kind": "rate_limit", "retryable": true}},
    {"interrupt": {"deltas": ["par"], "error": "network"}},
    {"when": {"last_user_regex": "^/plan"}, "text": ["…"]}
  ]}
  ```

- Implementation changes:
  - add `fake.Options{ChunkDelay, OnExhausted}`;
  - allow multiple tool calls per step;
  - add a thinking event;
  - support matchers, either cursor-based or matched against the last user message;
  - make `Name()` return the configured name, which fixes the registry-key bug.
- An admin-only `debug.fake.script {provider, script}` RPC, behind `debug.enabled`, lets a tmux harness reseed a live daemon.
- `on_exhausted: "echo"` replies with a deterministic text, so manual TUI development against an unconfigured daemon does not fail every turn.

---

## 7. Recommendations: minimal backend change set, in dependency order

### 7.0 Hot files and how to split them

| Hot file | Why it is hot | Split proposal (Phase 0, one owner) |
|---|---|---|
| `internal/server/routes.go` | Every handler, plus the `authorize` switch and `attachmentRoleFor` | Add `type RouteSpec{Name; Role attachment.Role; SessionFrom func(context.Context, json.RawMessage) (string, error); Handler methods.Handler}`. Then `var routeModules []func(*Server) []RouteSpec`, appended from `init()` in each `routes_<area>.go`. `buildRoutes` iterates the modules once. `authorize` consults the spec's Role and SessionFrom instead of the switch. Existing routes move to `routes_core.go`. Afterwards **nobody edits `routes.go`**. Also delete the `println` lines (B6). |
| `internal/protocol/methods/methods.go`, `internal/protocol/dto/dto.go` | Single constant and DTO lists | Both are already package-scoped, so new constants and DTOs go in `methods/<area>.go` and `dto/<area>.go`. Rule: never edit the existing files except to fix bugs. |
| `internal/domain/event/types.go` | The ephemeral map is load-bearing | Add `func RegisterEphemeral(names ...string)`. New areas declare constants and register them in `event/<area>.go` `init()`. Add `turn.status_changed`. |
| `internal/domain/conversation/item.go` | Closed `ItemType` switch in `Validate` | Phase 0 adds the planned types in one edit: `user_shell, question, plan, todo_list, compaction, inbound_message, subagent`. Alternatively, a `RegisterItemType`. |
| `internal/application/actors.go` | The `handleRequest` type switch | Add `type sessionCommand interface{ message.Message; run(ctx context.Context, a *sessionActor) error }` and a default branch `case sessionCommand: handlerErr = m.run(ctx, a)`. New commands live in new files. |
| `internal/application/sessions.go` (the `Services` struct) and `daemon.go` (`New`, `Recover`, `Close`) | Wiring for everything | Add `type Module interface{ Name() string; Init(*Services) error; Recover(context.Context) error; Close(context.Context) error }`, registered through an append-only list (`modules = append(modules, procs.Module{})` in `modules.go`, one line per area), plus `Services.Module(name)` lookup. `New`, `Recover` and `Close` iterate the modules. |
| `internal/runtime/agent/loop.go` | Usage, deltas, steering, compaction, modes, hooks and subagents all touch it | Add `agent.Hooks{ContextBuilders []func(ctx, TurnRequest) (string, error); BeforeModelCall []func(ctx, *CallState) error; AfterModelCall []func(ctx, *CallState, providers.Message, *providers.Usage); BeforeToolCall/AfterToolCall []func(ctx, ToolCallState) error; OnTurnEnd []func(ctx, TurnRequest, error)}`. `Loop.Run` calls them. `HistoryToMessages` becomes pluggable (`ItemMappers map[ItemType]func(Item) []providers.Message`). After Phase 0, the loop file is owned by **W-D only**; everyone else registers hooks from their module. |
| `internal/tools/builtin/builtin.go`, `internal/tools/tool.go`, `executor.go` | Tool registration; the tool receives no context | Add `tools.CallContext{SessionID, TurnID, CallID, Emit func(type string, payload map[string]any)}` through `tools.WithCall(ctx, cc)` and `tools.CallFrom(ctx)`. The executor sets it. Add `Definition.Effects` and `ResourceKey`. Add `builtin.ToolProviders []func(ws *workspace.Workspace, sess SessionInfo) []tools.Tool` consulted by `RegistryFor`, so new tools register from their own files. |
| `internal/storage/sqlite/migrations/` and `migrate.go` | Max-version semantics | Phase 0 changes `Migrate` to "apply every embedded version not in `schema_migrations`, in order", and adds a test. Even so, **pre-assign numbers**: 0002 permissions (W-A), 0003 interactions (W-D), 0004 workspace (W-B), 0005 usage (W-C), 0006 history/sessions (W-F), 0007 procs (W-E), 0008 inputs and messages (W-D/W-H), 0009 schedules (W-H), 0010-0019 reserved. |
| `internal/storage/sqlite/repos.go` | The `Repos` struct | Do not add fields. New repos are stateless types used directly (`sqlite.GrantRepo{}`). |
| `internal/config/config.go` | Single struct and `Validate` | Phase 0 adds the empty sub-structs `Hooks`, `MCP`, `Agents` and `Workspace`, plus `Debug`. Each area's own validation lives in `config/<area>.go` and is called from `Validate` through a registered validator list. Fix B12 (derive paths from `data_dir` unless they are set explicitly). |
| `pkg/client/client.go` | The SDK | W-I owns it. Other areas add typed helpers in `pkg/client/<area>.go` only. |
| `go.mod` and `go.sum` | TUI libraries (bubbletea, lipgloss), possibly MCP or cron libraries | Merge dependency additions early, in one PR per workstream, and rebase. |

### 7.1 Phases and ownership

**Phase 0: foundation and blocker fixes.** One implementer, merged before anything else. It is small: about 600 to 900 LOC.

1. Bug fixes:
   - **B6:** remove the debug `println`.
   - **B1:** add `turn.status_changed` and stop using `turnFinishedEvent` in `turnApprovalState`.
   - **B2:** `startTurn` and `finishTurn` call `sess.Touch()` when the status does not change.
   - **B3 and B4:**
     - `Recover` sets `INTERRUPTED` on turns *and* clears `session.current_turn_id`, putting the session into IDLE or INTERRUPTED.
     - WAITING_FOR_APPROVAL turns whose executor is gone become INTERRUPTED, and their approvals become CANCELLED with a reason.
     - Treat INTERRUPTED as non-blocking in `startTurn`.
     - `turn.cancel` on INTERRUPTED becomes CANCELLED.
   - **B5:** check for an active turn inside the actor *before* inserting the turn and the item, or move the item insert into `startTurn`.
   - **B7:** add D25's JSON script loading and `on_exhausted: "echo"`, the minimum needed for TUI tests.
   - **B8:** pass the parent environment.
   - **B9:** add `input`, `call_id` and `summary` to approvals. This touches the migration, so coordinate it with W-A, or do it here as `0002`.
   - **B10, B11, B12, B13:** fix them all.
   - **B14 and B14b:** `closeConn` must close the actual `net.Conn` or WS conn, through a close callback per transport. Responses are never dropped. The SDK must not drop durable events: block or backfill instead.
   - **B17:** add the lock, the safe socket unlink, and a real shutdown.
2. Seams: `RouteSpec` modules, `RegisterEphemeral`, ItemTypes, `sessionCommand`, application `Module`s, agent `Hooks`, `tools.CallContext`, `Effects` and `ToolProviders`, the migration set semantics, and config sub-structs. Also `session.configure`, with config keys `permission_mode`, `provider`, `model`, `effort` and `system_prompt` plus the `session.config_changed` event, because W-A, W-C and W-D all need it.
3. Test harness: `internal/testkit` (or `tests/harness`) with `StartDaemon(t, opts) (*Daemon, *client.Client)` and `Fake(t)` helpers. It extracts the duplicated `startDaemon` from `tests/e2e/e2e_test.go:37-70` and `tests/resilience`. Coverage gate: `make check-coverage` expects 90% (`Makefile:5`). New code needs tests or the gate fails.

**Phase 1: parallel workstreams.** These are disjoint file sets, and each registers routes, events and tools through the seams.

| WS | Scope (from section 6) | Owns (new files unless noted) | Touches (small, shared) |
|---|---|---|---|
| **W-A Permissions** | D1, D2, approval context | `internal/permissions/{modes.go,grants.go,rules.go}`, `internal/storage/sqlite/grants.go`, `migrations/0002_permissions.sql`, `server/routes_permissions.go`, `dto/permissions.go`, `methods/permissions.go`, `event/permissions.go` | `permissions/service.go` (owner), `tools/executor.go` (the CheckRequest fields) |
| **W-B Workspace** | D4, D5, D6, D7 | `internal/workspace/{files.go,git_status.go,trust.go}`, `internal/instructions/*`, `storage/sqlite/trust.go`, `migrations/0004_workspace.sql`, `routes_workspace.go`, `application/workspace.go` (module) | Registers a ContextBuilder hook (instructions). D6 depends on the W-D queue for the busy case; until then, reject with a conflict while busy. |
| **W-C Models and usage** | D8, D9 (accounting), D10 | `providers/models.go`, adapter changes (`anthropic.go` and `openai.go` owner), `storage/sqlite/usage.go`, `migrations/0005_usage.sql`, `routes_models.go`, `application/usage.go` | Registers AfterModelCall and ModelResolver hooks. Config `ProviderConfig.Models` lives in `config/providers.go`. |
| **W-D Turn control and interactions** (owns `loop.go`, `actors.go` and `turn.go` after Phase 0) | D3, D22 (loop and provider-event side), D23, D9 (the compaction-run part, with W-F) | `internal/interactions/*`, `storage/sqlite/{interactions.go,inputs.go}`, `migrations/0003_interactions.sql`, `0008_inputs.sql`, `routes_turns.go`, `routes_interactions.go`, `tools/builtin/{ask.go,plan.go}` | `execution/process.go` `OnOutput` (coordinate with W-E) |
| **W-E Processes and monitors** | D13, plus the `tool.output` tee | `internal/procs/*`, `storage/sqlite/procs.go`, `migrations/0007_procs.sql`, `routes_process.go`, `tools/builtin/process.go` | `execution/process.go` (owner of `OnOutput`) |
| **W-F History ops** | D11, D12, D9 (the compaction item and `HistoryToMessages` mapper) | `internal/history/*` (fork, rewind, snapshots, export), `storage/sqlite/history.go`, `migrations/0006_history.sql`, `routes_history.go` | Registers a BeforeToolCall snapshot hook and ItemMappers |
| **W-G Extensibility** | D17, D18, D19, D20, D14 | `internal/{memory,extensions,hooks,mcp}/*`, `tools/builtin/{todo.go,memory.go,skill.go}`, `routes_ext.go` | Gated on W-B trust. Uses ToolProviders and ContextBuilders. |
| **W-H Multi-agent** | D15, D16, D21 | `internal/agents/*`, `internal/scheduler/*`, `storage/sqlite/{messages.go,schedules.go}`, `migrations/0009_*`, `routes_agents.go`, `tools/builtin/{task.go,send_message.go}` | **Depends on** W-D (queue), W-F (the sessions columns in 0006), and the workers semaphore fix (B15, `workers/manager.go`; whoever lands first owns it, ideally Phase 0) |
| **W-I SDK and resume** | D24 (SDK and `session.snapshot`) | `pkg/client/{session.go,reconnect.go,types.go,<area>.go}`, `routes_snapshot.go` | `pkg/client/client.go` (owner). Snapshot reads every area's repos, so it should land late in Phase 1 or tolerate missing modules. |

**Minimal set for a first usable TUI** (the critical path):

1. Phase 0, including B1-B14 and `session.configure`.
2. W-I reconnect and snapshot.
3. W-D queue, enriched deltas and tool output.
4. W-A modes and approval context.
5. W-B files, git and instructions.
6. W-C model list and usage.

Everything else (W-E through W-H) can follow independently.

### 7.2 Parallel-safety rules for implementers

1. Do not edit `routes.go`, `methods.go`, `dto.go`, `types.go`, `repos.go`, `item.go` or `daemon.go` after Phase 0. Register instead.
2. Only W-D edits `loop.go`, `actors.go` and `turn.go`. Others ask for a hook if the existing ones are insufficient.
3. Use pre-assigned migration numbers, and use additive `ALTER TABLE` / `CREATE TABLE` only.
4. Every new ephemeral type is registered with `event.RegisterEphemeral`, or it will be silently dropped (section 1.4).
5. Every durable state change goes through `EventService.Commit`, in the same transaction as the event. No transaction may span a provider call or a tool execution.
6. Advertise a feature string in `runtime.capabilities`.
7. Tests use the shared in-process harness plus the fake script. There must be no real network or keys.

---

## 8. Baseline build and test

`cd /root/golang_projects/sxh && go build ./... && go test ./...` exited 0. Every package with tests reported `ok`, served from the test cache:

- `internal/actor/*`, `internal/application`, `internal/artifacts`, `internal/config`, `internal/domain/*`, `internal/events/{dispatcher,replay,subscription}`, `internal/execution`, `internal/observability`, `internal/permissions`
- `internal/providers{,/anthropic,/fake,/openai}`, `internal/runtime/agent`, `internal/server`, `internal/storage/sqlite`, `internal/tools{,/builtin}`, `internal/workers`, `internal/workspace`
- `pkg/client`, `tests/e2e`, `tests/resilience`

These packages have no test files: `internal/domain/agent`, `internal/events{,/outbox,/store}`, `internal/protocol/*`, `internal/version`.

The full output is in `/tmp/claude-1000/-root-golang-projects-sxh/aac94be4-0d1f-4887-9120-5a7aeb77568c/scratchpad/research/test-baseline.txt`.

I also ran `go test -race -count=1 ./...`, uncached, on a heavily loaded host (load average about 32 from unrelated builds):

- 36 packages passed.
- **1 failed:** `internal/actor/runtime` `TestRestartLimitExhaustionStops` (`runtime_test.go:461`: "terminated actor must not be Get-able"). No `DATA RACE` was reported.
- Re-running that test alone passed 5/5 with `-race` and 10/10 without. It is a **timing flake**: the registry flips to FAILED before the engine entry is removed.
- A related risk is **not verified**. If a session actor exhausts its restart budget, `EnsureSessionActor` swallows the "duplicate" spawn error (`sessions.go:465-470`), so `askActor` might fail for that session forever.

The full output is in `/tmp/claude-1000/-root-golang-projects-sxh/aac94be4-0d1f-4887-9120-5a7aeb77568c/scratchpad/research/test-race.txt`.

**Long-history subscribe probe** (Unix transport plus SDK; the session had 1200 durable events; `/tmp/claude-1000/-root-golang-projects-sxh/aac94be4-0d1f-4887-9120-5a7aeb77568c/scratchpad/research/probe-longhist.txt`):

| history replayed | SDK `buffer` | received | gaps | same-connection `runtime.health` afterwards |
|---|---|---|---|---|
| 100 | 0 (16) | 16 | 0 | ok |
| 100 | 4096 | 100 | 0 | ok |
| 300 | 0 (16) | 68 | 2 | ok |
| 300 | 4096 | 300 | 0 | ok |
| 1200 | 0 (16) | 420 | 12 | **timeout (zombie connection)** |
| 1200 | 4096 | 319 | 0 | **timeout (zombie connection)** |

Implication for the TUI until D24 and B14 are fixed: subscribe with a large buffer from a recent cursor. Load older history with paged `events.replay` and `conversation.list`. Put a deadline on every RPC.

Existing E2E coverage:

- `tests/e2e/e2e_test.go`: complete workflow (write, read, answer), approval flow, cancel running turn.
- `tests/resilience/resilience_test.go`: crash recovery marks INTERRUPTED (it does **not** test a later submit, which is why B3 went unnoticed); approvals survive restart (it does **not** test resolution after the restart; see B4).
- `internal/server/{server,conformance,auth}_test.go`: transports, auth, conformance.

The probe tests that verify B1-B12 and the long-history behaviour are in `/tmp/claude-1000/-root-golang-projects-sxh/aac94be4-0d1f-4887-9120-5a7aeb77568c/scratchpad/sxhcopy/tests/probe/probe_test.go`, which is **not in the repo**. They can be adopted as regression tests in Phase 0.
