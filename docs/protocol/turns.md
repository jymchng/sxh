# Protocol: turn control and streaming

Status: **implemented** (BE-B). Area of `internal/application/steer.go`,
`internal/runtime/agent` (loop), `internal/history` (tails) and
`internal/server/routes_turns.go`. SDK helpers: `pkg/client/turns.go`.

Capability strings (`runtime.capabilities.features`):

| Feature | Meaning |
|---|---|
| `turn_steer` | `turn.steer`, `turn.steered`, leftovers become a queued turn |
| `tool_output_stream` | ephemeral `tool.started` / `tool.output`, `tool.output_tail` |
| `artifacts_read` | `artifact.get` |

The turn queue itself (`turn.submit {queue:true}`, `turn.queue.list`,
`turn.queue.remove`, `turn.queued`) is core (feature `turn_queue`, see
[protocol.md](../protocol.md#turn)).

## 1. Steering ("send now")

### `turn.steer`

Params: `{session_id?, turn_id, input, idempotency_key?}`
Role: **controller** on the session of `turn_id` (a `session_id` that does
not own the turn is rejected with -32001).

Result:

```json
{"input_id": "inp_…", "session_id": "ses_…", "turn_id": "trn_…",
 "outcome": "pending" | "queued", "queued_turn_id": "trn_…"}
```

- `outcome: "pending"`: the turn is active (`PENDING`, `RUNNING`,
  `WAITING_FOR_APPROVAL`); the input is stored and injected at the turn's
  next tool-round boundary (below). Durable `turn.steer_accepted`.
- `outcome: "queued"`: the turn already ended (or is `QUEUED` /
  `INTERRUPTED`); the input became a queued turn at once
  (`queued_turn_id`, durable `turn.queued`; it starts immediately when the
  session is free). Input is never lost to the race between "the turn is
  running" on the client and the turn ending in the daemon.
- A repeated `idempotency_key` (per turn) returns the first result.

Errors: -32602 empty `input` or missing `turn_id`; -32001 unknown turn;
-32002 session paused or terminal; -32000/-32004 not attached / observer.

### Delivery (tool-round boundary)

Before **every** model call of the turn (iteration 1 included), once every
tool result of the previous iteration is stored, the daemon drains the
turn's pending inputs in arrival order. Each becomes a `user_message` item

```json
{"text": "…", "steered": true, "input_id": "inp_…"}
```

with durable `message.created` and `turn.steered`, in one transaction per
input. Steered input therefore never lands between a `tool_call` and its
`tool_result`. It is delivered before inter-session messages of the same
boundary (`AtToolRoundBoundary` order: steering, then messages).

### Leftovers

When the turn ends (`COMPLETED`, `FAILED`, `CANCELLED`, `INTERRUPTED`)
with undelivered inputs, they are joined (blank line between them) into
**one QUEUED turn** (source `user`, metadata `steered_from=<turn id>`,
`input_ids`), durable `turn.queued`. A daemon restart converts the
leftovers of interrupted turns the same way before queued turns drain.
The queued turn can be taken back into the composer with
`turn.queue.remove`.

### Taking a queued turn back

`turn.queue.remove {turn_id}` → `Turn` (controller). The returned
`Turn.input` is the text to put back into the composer; the turn ends
`CANCELLED` with `error: "dequeued"` and never enters the conversation.

## 2. Streaming

### Ephemeral events

| Type | Payload |
|---|---|
| `message.delta` | `{turn_id, iteration, item_id, kind: "text", index, attempt, delta}` — `item_id` is the id the persisted `assistant_message` will have |
| `agent.thinking` | same shape with `kind: "thinking"` (reasoning text) |
| `tool.started` | `{turn_id, iteration, item_id, call_id, name, index, attempt, streamed}` — a tool call of the response `item_id`, announced before it is persisted or run. `streamed: true`: sent while the response streams, as soon as the provider reports the call (OpenAI and Anthropic adapters); `streamed: false`: sent when the response completed, for calls the provider did not announce. Exactly one per call and attempt; a retried attempt (`attempt` > 1) may announce the same `call_id` again |
| `tool.output` | `{turn_id, call_id, tool, stream: stdout\|stderr, chunk, offset}` — live output (shell), line-oriented chunks of at most 4 KiB; `offset` is the chunk's byte offset **within its stream**. Live output stops at 2 MiB per call with one event `{chunk: "", truncated: true}` (the tool result is unaffected) |

### Durable tool events

`tool.execution.started {turn_id, tool, call_id, resource}`,
`tool.execution.completed {turn_id, tool, call_id, resource, duration_ms, is_error: false, exit_code?}`,
`tool.execution.failed {turn_id, tool, call_id, reason, is_error: true, exit_code?}`.
`exit_code` is present for tools that report one (shell).

### `tool_result` items

```json
{"call_id": "c1", "output": "model-visible text", "is_error": false,
 "exit_code": 0, "truncated": true, "full_size": 123456,
 "artifact": {"id": "art_…", "sha256": "…", "size": 123456, "content_type": "text/plain"}}
```

`output` is a JSON **string**. Rows written before this change hold
`{"output": "<text>", "is_error": bool}` in that field; readers accept
both. When the output exceeded the model-visible cap, `truncated` is set
and `artifact` references the full output (`artifact.get`).

### `tool.output_tail`

Params: `{session_id, call_id}` — role observer (read).
Result:

```json
{"call_id": "c1", "turn_id": "trn_…", "tool": "execute_shell",
 "data": "…newest output…", "offset": 0, "total": 5120, "done": false,
 "streams": {"stdout": 5000, "stderr": 120}}
```

The daemon keeps the newest output of recent calls in memory (64 KiB per
call, 256 calls; config `history.tail_bytes`, `history.tail_calls`), so a
client attaching mid-call paints what already streamed. `data` holds both
streams interleaved in arrival order; `offset` is the position of its
first byte in that combined output and `total` the bytes seen so far
(`offset > 0` means the beginning was dropped). To continue live, skip
every `tool.output` event of stream `s` whose `offset` is below
`streams[s]` (the stream offset just past the last chunk in the tail).
`done` is true once the call finished; finished tails stay until newer
calls push them out. Not found (-32001) when the call is unknown or the
daemon restarted (the tail is a cache; the durable record is the
`tool_result` item). `session.snapshot` includes the tails of the active
turn's calls as `tool_tails`.

## 3. Artifacts

### `artifact.get`

Params: `{artifact_id, offset?: 0, max_bytes?: 262144}` — role observer
(read); `max_bytes` is capped at 4 MiB.

Result:

```json
{"artifact_id": "art_…", "session_id": "ses_…", "content_type": "text/plain",
 "size": 123456, "sha256": "…", "offset": 0, "length": 65536,
 "encoding": "text" | "base64", "data": "…", "eof": false}
```

`encoding` is `text` when the content type is textual and the slice is
valid UTF-8 (the slice end is moved back to a rune boundary), `base64`
otherwise. Page with `offset += length` until `eof`. Errors: -32602 bad
offset; -32001 unknown artifact.

## 4. Concurrency of requests

A connection processes requests in order, except methods marked
concurrent (`session.side_query`): they run on their own goroutine
(at most 4 per connection; further ones wait for a slot) and answer when
done, so a slow model call never stalls approvals or other requests on
the same connection.
