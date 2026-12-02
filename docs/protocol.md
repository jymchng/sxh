# Protocol specification (sxh JSON-RPC 2.0)

All transports (Unix socket, HTTP, WebSocket) share the same methods,
DTOs and error codes. The protocol never exposes internal domain
structures; every payload is a versioned DTO. **(PRD normative)**

- Protocol version: `1.0` (see `runtime.capabilities`)
- Wire encoding: UTF-8 JSON
- Unix socket: newline-delimited JSON-RPC frames, both directions
- HTTP: `POST /rpc` (single request/response; live push is a WebSocket
  feature — HTTP clients poll `events.replay`)
- WebSocket: `GET /ws` text frames; server pushes notifications with
  method `event`

## Framing

Request: `{"jsonrpc":"2.0","id":<string|number|null>,"method":"...","params":{...}}`.
Requests without `id` are notifications (no response). Responses carry
exactly one of `result` / `error`.

## Error codes

| Code | Meaning |
|---|---|
| -32700 | parse error |
| -32600 | invalid request (bad `jsonrpc`, missing method) |
| -32601 | method not found |
| -32602 | invalid params |
| -32603 | internal error |
| -32000 | unauthorized (transport auth, not attached) |
| -32001 | not found |
| -32002 | conflict (invalid transition, role dominance) |
| -32003 | timeout |
| -32004 | denied (attachment role insufficient) |
| -32005 | unavailable (shutting down) |

## Methods

### runtime
- `runtime.auth {token}` → `{role}` — upgrade the connection role (auth-enabled daemons)
- `runtime.health {}` → `{status, version, uptime_ms, database}`
- `runtime.status {}` → sessions by status, active turns, workers, outbox backlog, bus subscribers, providers, tools, policy
- `runtime.capabilities {}` → `{protocol_version, version, methods[], transports[], roles[], features[]}`
- `runtime.shutdown {}` — requires admin transport role

### session
- `session.create {name, workspace_path, idempotency_key?}` → `Session`
- `session.list {status?, limit?}` → `{sessions: [Session]}`
- `session.get {session_id}` → `Session`
- `session.update {session_id, name?, metadata?, pause?}` → `Session` (controller)
- `session.archive {session_id}` → `Session` (admin attachment)
- `session.delete {session_id}` → `{deleted}` — archived sessions only (admin)
- `session.attach {session_id, client_id?, role}` → `Attachment` — binds the
  connection identity on first use; role dominance applies under auth
- `session.detach {session_id, client_id?}` → `{detached}`

`Session = {id, name, workspace_path, status, current_turn_id?, config, metadata, version, created_at, updated_at}`

### turn
- `turn.submit {session_id, input, idempotency_key?}` → `Turn` (controller)
- `turn.cancel {session_id, turn_id}` → `Turn` (controller)
- `turn.get {session_id, turn_id}` → `Turn`
- `turn.list {session_id, limit?}` → `{turns: [Turn]}`

`Turn = {id, session_id, input, status, result?, error?, execution_id?, started_at?, completed_at?, created_at, updated_at, metadata}`
Statuses: `PENDING RUNNING WAITING_FOR_APPROVAL COMPLETED FAILED CANCELLED INTERRUPTED`.

### conversation
- `conversation.list {session_id, after_seq?, limit?}` → `{items: [Item]}`
- `conversation.get {item_id}` → `Item`
- `conversation.history {session_id}` → `{items: [Item]}`

`Item = {id, session_id, turn_id, type, content, seq, created_at}` with
`type ∈ user_message | assistant_message | tool_call | tool_result | system | reasoning`.

### events
- `events.subscribe {session_id, cursor?, buffer?}` → `{subscription_id, cursor}`
  — Unix/WS: race-free replay-to-live pump pushing `event` notifications.
  HTTP: returns the current page + cursor for polling (no live push).
- `events.unsubscribe {subscription_id}`
- `events.replay {session_id, after, limit?, types?}` → `{events: [Envelope], cursor}`
- `events.latest {session_id}` → `{sequence, exists}`

`event` notification params:
`{subscription_id, session_id, kind: durable|ephemeral, envelope}` where
`Envelope = {id, type, version, session_id, sequence, occurred_at, correlation?, causation?, payload}`.

Client-side gap detection: durable envelopes carry strictly increasing
`sequence` per session. On a gap (dropped frame), call `events.replay`
with your last-seen cursor. Ephemeral envelopes have `sequence == 0`.

### permissions
- `permission.list {session_id?, state?}` → `{approvals: [Approval]}`
- `permission.get {approval_id}` → `Approval`
- `permission.approve {approval_id, note?}` → `Approval` (approver attachment; session resolved via the approval record)
- `permission.deny {approval_id, note?}` → `Approval`

`Approval = {id, session_id, turn_id, tool, operation, resource, state, requested_by, resolved_by?, resolution_note?, created_at, updated_at, resolved_at?, expires_at}`
States: `PENDING APPROVED DENIED EXPIRED CANCELLED`. Duplicate decisions fail with -32002.

### workers
- `worker.list` → `{workers: [Worker]}`
- `worker.get {worker_id}` → `Worker`
- `worker.cancel {execution_id}` → `{cancelled}`

### tools
- `tools.list` → `{tools: [{name, description, input_schema}]}`
- `tools.get {name}` → tool descriptor

## Delivery and consistency guarantees

- Durable events: per-session total order, persisted before ack, replayable.
- Ephemeral events: best-effort, droppable, never persisted.
- Subscriptions: no lost durable events across the replay→live handoff;
  buffer overflow closes streaming connections (client reconnects and
  replays) rather than silently dropping durable frames.
- Idempotency: `session.create` / `turn.submit` accept client keys;
  replays return the original entity.
