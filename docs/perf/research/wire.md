# Perf study: the daemon ↔ client wire (OWN-070)

Scope: the protocol (docs/protocol.md, docs/protocol/*), `internal/server`
(transports, dispatch, subscription pumps), `internal/events` and
`internal/domain/event`, `pkg/client` and `internal/tui/daemonlink`.
TUI rendering, the daemon's storage and agent loop, and start-up have
their own studies. Causes in those areas that show up on the wire are
listed in §5.

All numbers come from the harness committed with this study (§7). **Machine
caveat:** the study machine was shared with other agents (load average
8 to 21 on 8 vCPUs). `BenchmarkWireCalibrate` (SHA-256 of 1 KiB) measured
**16 µs** here, where a current laptop takes about 1 to 2 µs. Go timers
also ran late: `time.Sleep(16ms)` averaged **66 ms** and `Sleep(1ms)`
averaged 4 to 6 ms. Read absolute times as roughly 5 to 10× a developer
laptop. Ratios, counts, bytes and allocations do not depend on the
machine and carry the argument.

## 1. Summary: the main causes of lag on the wire, by user-visible impact

| # | Finding | Measured |
|---|---|---|
| W1 | **Requests run one at a time on each connection, so a slow request blocks every request behind it.** `session.context` (200 ms to 1.6 s), `settings.get` (95 ms, 196 KB) and `conversation.history` (0.3 to 1.5 s at 5,000 items) block the TUI's other calls on the same socket. That includes the `conversation.get` that every streamed `message.created` waits for, and the 1 s heartbeat. | Real TUI, one turn: `conversation.get` p50 0.5 ms but **max 1.39 s**; `runtime.health` p50 1 ms, **max 1.1 s**; `session.context` 1.2 to 1.6 s (×3 per turn) |
| W2 | **Every turn refetches several expensive things, all in order on the connection.** Per turn the TUI calls `session.context` ×3, `session.overview` ×3, plus `model.list`, `commands.list`, `settings.get` (196 KB) and `config.rows`. At start-up it calls `settings.get` ×4 (785 KB) and about 35 other methods. | From the TUI driver: turn phase 1.0 MB in, 9.5 KB out. `settings.get` alone is 982 KB per start plus one turn. |
| W3 | **Opening a long session downloads the whole history, and the SDK decodes it three times.** `daemonlink.Attach` makes 7 sequential RPCs including `conversation.history` with every item, while the TUI shows only the last screen. | `link.Attach`: **0.61 s at 1,000 items**, **2.9 to 4.2 s at 5,000 items** (4.2 MB). The raw socket returns the 4.2 MB line in 0.3 s; the SDK's `Do` takes 1.6 to 2.2 s. Benchmark: SDK decode **2.4 to 3.7× slower** with **7× the bytes allocated** and 15× the allocations of one direct `Unmarshal`. |
| W4 | **The TUI's delta coalescing costs more than the rest of the client path.** For each delta it decodes both payloads into `map[string]any` and encodes the merged map again. It also holds the first delta of every batch for a 16 ms timer. | `BenchmarkWireCoalesce`: **88 to 290 µs per delta** here (947 allocations for 16 deltas, 88,893 for 1,024). In the flood profile it is 10.8 % of all process CPU (daemon included). Publish to TUI: **p50 19 to 23 ms, p95 90 to 100 ms** (the 16 ms timer stretched by this machine), against **p50 0.1 ms** at the raw socket. |
| W5 | **One frame per token, at about 478 B per frame for a 4-byte token.** Every frame repeats the envelope (event ID, session ID, timestamp, version), `turn_id`, `item_id`, `iteration`, `attempt`, `kind` and `index`. It is built through two `map[string]any` marshals. | 1,500 deltas = 719 KB. Wire overhead is about **100×** the text. Encode: 15 allocations and 1.5 KB per frame, plus 23 allocations and 768 B for the payload map. |
| W6 | **Fast streams lose text in flight.** Deltas are dropped when the per-connection ephemeral queue (256 frames) is full. The screen shows gaps until `message.created` replaces the text. | Flood (all chunks at once): **4,000 deltas published, 1,976 reached the socket (49 %)**; the TUI received 6,724 of about 15,900 text bytes (42 %). Publish-to-reader latency p50 0.19 to 0.30 s, max 1.2 s. |
| W7 | **Each `message.created` costs a round trip before the stream goes on.** `enrich` calls `conversation.get` (or `turn.get`, `permission.get`) synchronously inside the stream pump, because the event carries no content. Every event behind it waits, and W1 makes that wait unbounded. | 7 to 8 `conversation.get` per turn. `turn.get` took 92 to 168 ms in the turn measurements. |
| W8 | **`session.snapshot` reads the whole visible history to find the last compaction.** The TUI does not call it today. It is the natural attach primitive (see §4). | 9 ms at 1,000 items; **300 ms at 5,000 items** for a 361 B answer. |

Not a cause: bus contention. The mutex profile is dominated by runtime
locks (712 ms out of 926 ms total contention in a 5 s flood). `Bus.Publish`
costs 0.9 to 1.4 µs with 1 subscriber, 2.5 to 3 µs with 4, and 15 to 23 µs
with 16, with no allocations up to 4 subscribers. Deltas are **not**
persisted before they are sent: `message.delta` is ephemeral and goes
`EventService.Ephemeral` → bus → pump with no SQLite on the path. Durable
events commit first and are then handed to the dispatcher lane, which is
correct and not the bottleneck. The socket writer already coalesces
flushes: one `Flush` per drained queue in `unix.go`.

## 2. Findings in detail

### W1. One request at a time per connection (head-of-line blocking)

**What happens.** `UnixTransport.serveConn` (internal/server/unix.go:339)
reads a line, parses it, and calls `Server.dispatch`
(internal/server/dispatch.go:27). Only routes marked `Concurrent` (14
routes: model calls, mods, shell, side queries) get their own goroutine.
Every other handler runs on the reader goroutine, so request N+1 is not
even read until request N's handler returns. The TUI sends everything on
two connections: the control socket, and the session socket when session
sockets are on. The SDK pipelines requests, but the daemon serialises
them.

**Evidence.** `scripts/perf/wire-tui-rpc.sh` (real `sxh` and `sxh-daemon`,
fake provider, 1,500 chunks at 2 ms each, 120×40):

```
== turn: 28.2s, client->daemon 9487 B, daemon->client 1017899 B
   req  runtime.health      28  p50  1.04 ms  max 1107.60 ms
   req  conversation.get     8  p50  0.54 ms  max 1389.75 ms
   req  session.context      3  p50 1176.13 ms max 1592.89 ms
   req  session.overview     3  p50  305.12 ms max 1107.61 ms
   req  model.list           1  p50 1186.69 ms        (idle daemon: 0.5 ms)
   req  commands.list        1  p50 1014.65 ms        (idle daemon: 9 ms)
   req  settings.get         1  p50 1001.98 ms        (idle daemon: 94 ms)
```

On an idle daemon, `model.list` answers in 0.5 ms. Here it took 1.19 s
because it queued behind `session.context`. `TestWirePerfHandlers` times
these on an idle daemon with an empty session: `session.context` p50
214 ms (max 515 ms), `settings.get` 94 ms, `commands.list` 9 ms, all
others under 3 ms.

**Why it costs.** Anything slow, such as a context computation, a full
history, a settings document or a long SQL query, delays every later
answer. That includes the `conversation.get` that `enrich` blocks the
event pump on (W7), so streamed text stops arriving. A history call
longer than the heartbeat budget (5 s + 1 s) would make the TUI think
the link died.

**Fix.**
1. Run ordinary routes concurrently per connection, as `Concurrent` routes
   already do, with a per-connection limit of 8 to 16. Keep ordering only
   where it matters:
   - routes that mutate one session stay serialised **per session**, for
     example through a per-session ordered lane keyed by
     `RouteSpec.Session`;
   - read-only routes run freely.

   Responses already carry IDs, and the SDK matches them by ID
   (`pkg/client/client.go` `pending`). Clients that pipeline and expect
   in-order answers would see answers out of order. The SDK and the TUI
   do not. Advertise the change as the feature `concurrent_requests`.
2. Quick win, before item 1: mark the known slow read-only routes
   `Concurrent`: `session.context`, `settings.get`, `conversation.history`,
   `conversation.list`, `session.overview`, `commands.list`, `model.list`
   (`refresh` may call the provider) and `workspace.files`.

**Expected gain.** Answers that queued behind a slow call return in their
own time: `conversation.get` max goes from 1.39 s to about 1 ms, and the
heartbeat never stalls. Streamed text no longer freezes while the status
line refreshes.

**Risk.** Ordering assumptions of mutating calls, such as `turn.submit`
followed by `turn.cancel` from the same client. A per-session serial lane
keeps those in order.

**Verify.** New L3 test: issue `session.context` on a seeded 5,000-item
session, then `runtime.health` on the same connection. Budget: health
p99 below 5 ms. `scripts/perf/wire-tui-rpc.sh` turn phase: max latency
of `conversation.get` and `runtime.health` below 20 ms.

### W2. Refetch fan-out on every turn and at attach

**What happens.**
- `cmd_contextwarn.go:16` refreshes `session.context` on every state
  change with `Usage`, `Reset` or `Turns`, which fires 3 times per turn.
  `cmd_autocompact.go` and `cmd_context.go` add their own calls.
- Hub and status code refresh `session.overview`. The model picker data
  (`model.list`), `commands.list`, `config.rows` and `settings.get` are
  refetched after the turn's `settings.changed` and `extensions.reloaded`
  events.
- At start-up the TUI makes about 40 distinct calls (`start` phase in
  §7), including `settings.get` ×4 (196 KB each), `model.list` ×2 and
  `session.attach` ×2.
- During idle, the only calls are one `runtime.health` per second per
  stream and an occasional `session.presence`. Typing in the prompt sends
  nothing. The slash menu sends nothing (commands are cached). The `@`
  mention menu sends a debounced `workspace.files` per query change.

**Evidence.** Driver output (§7). `settings.get` response 196,465 B,
fetched 5 times (982 KB) over start-up plus one turn. `session.context`
costs 214 ms or more on an idle daemon (daemon-side cost, see §5).

**Fix.**
1. Make the expensive reads cheap to repeat: push results instead of
   polling. The daemon already emits `usage.recorded` and `session.updated`.
   - Add a `context.changed` ephemeral or durable event carrying the
     `ContextPressure` numbers. The TUI then stops calling
     `session.context` after turns.
   - Give `settings.get` a `fields` or `keys` filter, or a `prefs` view
     with only the client-visible values. The TUI's prefs store
     (`internal/tui/prefs/prefs.go:567,641`) needs a few keys, not the
     annotated document with diagnostics, scopes and tool aliases.
   - Return an `etag` (a hash of the snapshot) and accept `if_none_match`
     on `settings.get`, `commands.list`, `model.list` and
     `runtime.capabilities`. Unchanged answers become about 30 B.
2. Debounce change hooks in the TUI: one `session.context` per turn end,
   not one per `Change`.

**Expected gain.** About 1 MB less per start plus one turn. Removes 3 or
more calls of at least 200 ms each per turn from the session connection.

**Risk.** Low. The status line must keep the same numbers at the same
moments that Claude Code shows them (COMPACT-05 context warning).

**Verify.** Driver: turn phase at most 2 requests besides `turn.submit`,
heartbeat and enrich, and under 50 KB of non-delta bytes.

### W3. Attach fetches the whole history; SDK triple decode

**What happens.**
- `daemonlink.(*Client).snapshot` (internal/tui/daemonlink/client.go:509)
  makes these calls in sequence: `events.latest`, `session.get`,
  `conversation.history` (all items, client.go:524, no limit),
  `turn.list` and `permission.list`. Before them come `session.attach`
  on the control socket and then dial, `runtime.auth` and
  `session.attach` on the session socket.
- `pkg/client.(*Client).Do` (pkg/client/client.go:285) handles a
  response as follows:
  1. readLoop decodes the line once to probe its `id` (client.go:397);
  2. `Do` decodes it again into `jsonrpc.Response{Result any}`, which
     builds a tree of `map[string]any` and `[]any` (client.go:341);
  3. `json.Marshal` turns that tree back into bytes;
  4. `json.Unmarshal` decodes those bytes into the caller's type.

  A `json.RawMessage` result goes through the same path.
- The request side marshals `params` twice (`paramsRaw`, then the
  envelope map).

**Evidence.** `TestWirePerfSnapshot`:

```
1000 items: link.Attach p50=610ms p95=712ms  (836 KB, 8 frames)
            conversation.history 205 ms; session.snapshot 9.5 ms; list(last 200) 82 ms
            server handler (SQL+DTO) p50 11 ms; jsonrpc.Encode p50 8.5 ms
5000 items: link.Attach p50=2.9-4.2 s p95=4.9-5.3 s (4.18 MB)
            raw socket: first byte 217 ms, whole line 299 ms
            SDK Do into []state.Item 1.59 s; into json.RawMessage 2.20 s
            server handler p50 92-99 ms; Encode p50 101-195 ms; 0.8 KiB/item
```

`BenchmarkWireClientDoHistory` (decode only):

| | 1,000 items | 5,000 items |
|---|---|---|
| SDK (`Do` path) | 101 to 149 ms, 8.9 MB, 30,198 allocs | 505 to 692 ms, 62 MB, 150,542 allocs |
| one direct `Unmarshal` | 26 to 35 ms, 1.4 MB, 2,022 allocs | 184 to 213 ms, 8.6 MB, 10,050 allocs |

**Why it costs.** Opening or switching to a long session (resume, hub,
`/branch`) is a multi-second freeze before the first paint. Most of the
time is client-side decoding of content the screen never shows.

**Fix.**
1. Quick win in the SDK: decode responses as
   `struct{ID; Result json.RawMessage; Error *Error}` and unmarshal
   `Result` once into the caller's type. `json.RawMessage` results then
   cost nothing. The readLoop probe should keep the raw line and hand it
   over undecoded. Marshal `params` once.
2. Attach with one call and a tail: `session.snapshot` already returns
   the cursor, session, active turn, queued turns, approvals and steers.
   Add `tail_items: N` (the last N visible items plus `has_more`, `first_seq`)
   and use it in `daemonlink.Attach` in place of the 5 sequential calls.
   Page older items on scroll with `conversation.list {before_seq, limit}`;
   this needs a new `before_seq` parameter. Gate it as
   `session_snapshot_tail`.
3. Fix W8 (the snapshot's full-history read) at the same time.

**Expected gain.** Attach at 5,000 items goes from 3 to 4 s to under 100 ms
here (a 200-item tail is about 160 KB). SDK decode drops by about 3× and
allocations by about 7× for every large response.

**Risk.** Parity: Claude Code's resume shows the whole transcript in
scrollback. With a tail, the TUI must page in older items before the user
scrolls into them (ctrl+o / transcript mode, search). The TUI rendering
study owns that UX. On the wire this needs `before_seq` paging and an
item count.

**Verify.** `TestWirePerfSnapshot/5000` budget: `link.Attach` p95 under
150 ms here and under 50 ms on a laptop. `BenchmarkWireClientDoHistory`
SDK path within 1.2× of the direct path.

### W4. TUI delta coalescing: map decode and encode per delta, plus the 16 ms hold

**What happens.** `daemonlink.(*Client).pump` (stream.go:134) starts a
batch at the first event and holds it until `Coalesce` (16 ms) or 32 KiB.
For each ephemeral delta, `batch.appendEphemeral` (stream.go:323) does
the following:
1. `coalesceKey` decodes the new payload;
2. `coalesceKey(*last)` decodes the previous payload again;
3. `mergeField` (stream.go:341) decodes both payloads into
   `map[string]any`, concatenates the strings and re-marshals the map,
   with sorted keys.

The accumulated payload grows with every merge.

**Evidence.**
- `BenchmarkWireCoalesce`: 88 to 109 µs per delta at 16 deltas per
  window, 123 to 137 µs at 128, and 202 to 292 µs at 1,024. Allocations
  per window: 947, 8,007 and 88,893.
- The flood CPU profile puts `appendEphemeral` and `mergeField` at 0.18 s
  of 1.67 s total, more than the daemon's whole agent loop (0.23 s).
- Paced stream (1,500 chunks, 2 ms each, no proxy), publish to arrival:

  | | p50 | p95 | p99 |
  |---|---|---|---|
  | raw socket reader | 0.10 to 0.11 ms | 0.95 to 1.7 ms | |
  | TUI `EventsMsg` | 18.9 to 23.2 ms | 90 to 102 ms | 100 to 190 ms |

  The 16 ms timer fires late under load. On a laptop expect p50 of about
  16 ms and p95 of about 20 ms.

**Fix.**
1. Merge without JSON: decode each delta payload once into a small
   struct (`turn_id`, `item_id`, `kind`, `index`, `delta`). Keep per-key
   `strings.Builder` accumulators in the batch and build the merged
   `state.Event` once at flush, or hand the reducer an already-typed
   delta event. Cost: one struct decode per delta, about 2 to 5 µs here.
2. Drop the timer-based hold. Flush as soon as the stream channel is
   empty (non-blocking drain, then `Send`); bubbletea already limits
   rendering to its frame rate. A backlog still merges into one batch, so
   floods stay coalesced, but a lone token is no longer held for 16 ms.
   Optional: keep a 2 to 4 ms upper bound.

**Expected gain.** Client CPU per delta about 20 to 50× lower.
First-token-to-model latency goes from 16 ms or more to under 1 ms on an
idle link.

**Risk.** Ordering stays as today (only adjacent same-key deltas merge).
The reducer's handling of merged deltas (`reduce_message.go:93`) must
still get the `text` alias field (mergeField keeps `text` for older
daemons).

**Verify.** `BenchmarkWireCoalesce/128` under 5 µs per delta and under
3 allocations per delta. `TestWirePerfStream` paced: TUI p50 under 2 ms
here.

### W5. Event granularity and frame size for streamed tokens

**What happens.** The agent loop publishes one `message.delta` per
provider delta (internal/runtime/agent/loop.go:1622-1624). The payload is
`map[string]any{turn_id, iteration, item_id, kind, index, attempt, delta}`,
marshalled by `EventService.Ephemeral` (internal/application/events.go:168).
The envelope adds a fresh event ID, session ID, timestamp and version.
`jsonrpc.NewNotification` (jsonrpc.go:120) wraps the frame in another
`map[string]any` and marshals the whole thing again, re-validating the
`RawMessage` payload. Every subscriber connection encodes its own copy:
`forward` in subscribe.go runs per connection, so N viewers mean N
encodes. The SDK decodes every frame twice (probe, then frame).
`AgentsModule.runTap` (internal/application/agents.go:2290) decodes every
ephemeral payload of every session into a map, deltas included, only to
learn "responding".

**Evidence.**
- `message.delta` frames average **478 B** for a 4-byte token: 1,500
  deltas came to 719 KB in the real TUI run (§7).
- Per delta: encode 15 allocations and 1,561 B (`BenchmarkWireEncodeDelta`);
  payload map 23 allocations and 768 B (`BenchmarkWirePayloadDelta`);
  SDK decode 4 allocations and 865 B (`BenchmarkWireDecodeDelta`).
- Flood profile: `encoding/json.Unmarshal` 23 %, `json.Marshal` 19 % of
  process CPU; `runTap` 4.8 %.

**Fix.**
1. Encode once per event, not once per connection. Cache the encoded
   `params` bytes on the envelope (`sync.Once`) and splice the
   subscription ID in. Better: drop `subscription_id` from the hot
   frame, since a connection usually has one subscription per session.
2. Build frames with a hand-written appender for the fixed shapes
   (`event`, `message.delta`), with no map and no reflection.
3. Coalesce at the source: in `callProvider`, accumulate deltas for up to
   one scheduler tick, or while the previous publish is still queued, and
   publish one `message.delta` with the joined text and the first
   `index`. Providers already send multi-token chunks; this only merges
   under backlog, so latency is unchanged when idle.
4. In `runTap`, switch on `env.Type` first and decode only the types
   that need fields.
5. Structural option (§4): a compact delta frame.

**Expected gain.** About 3× fewer allocations per delta on the daemon,
N× fewer encodes with N viewers, and under backlog an order of magnitude
fewer frames.

**Risk.** `index` semantics: clients that check contiguity would see
jumps. The documented contract allows merging (deltas are ephemeral);
document `index` as the first merged index.

**Verify.** `BenchmarkWireEncodeDelta` at 2 allocations or fewer per
frame. Flood test: frames on the wire at most deltas/4 under flood, with
no text lost (see W6).

### W6. Dropped deltas on fast streams

**What happens.** `newConnInfo(..., 256)` (internal/server/unix.go:228)
gives each connection a 256-frame ephemeral queue. `outbound.push` drops
ephemeral frames when it is full. Separately, the bus subscription
(buffer = the client's `buffer`, 4,096 from the TUI) drops when full,
and the SDK stream drops ephemeral events when its backlog reaches 1,024.
The TUI shows what arrives; the final `message.created` replaces the text.

**Evidence.** `TestWirePerfStream` flood:

| deltas published | reached the raw socket | text received by the TUI (approx. total) |
|---|---|---|
| 4,000 | 1,976 | 6,724 B (about 15,900) |
| 8,000 | 4,613 | 13,263 B (about 31,800) |

That is 42 % of the text in both runs. During the flood,
publish-to-reader latency was p50 0.19 to 0.30 s, p95 0.29 to 1.1 s. The
writer does keep up at 2 ms per chunk (paced runs: 0 drops).

**Why it costs.** Under a fast model or a loaded machine, the streaming
answer jumps and has holes, then "snaps" when the item lands.
Claude Code never drops streamed text.

**Fix.** Make text deltas lossless but mergeable. When the ephemeral
queue is full, merge the new delta into the last queued delta of the
same `item_id` and `kind` instead of dropping it. That needs W5's
source-side merging or a merge-aware queue holding unencoded events.
Keep dropping for pure progress signals (`usage.estimated`,
`agent.progress`). Also raise the queue to 1,024: it holds pointers, so
memory is small.

**Expected gain.** No lost text at any rate; frame count adapts to the
consumer's speed.

**Risk.** None for parity, since this restores Claude Code's behaviour.
Document that deltas may merge.

**Verify.** Flood test: text received by the TUI equals the full answer
(15,900 B for 4,000 chunks), and wire frames stay under 1,000.

### W7. `enrich` round trips inside the event pump

**What happens.** `daemonlink.(*Client).add` calls `enrich`
(stream.go:258) for every durable event before batching it:
- `message.created` / `message.updated` → `conversation.get`;
- `turn.started` / `turn.queued` → `turn.get`;
- `permission.requested` → `permission.get`.

Each call is a synchronous RPC with a 15 s timeout. Nothing behind it in
the stream moves meanwhile, deltas of the next item included. Under W1
these calls queue behind slow requests.

**Evidence.**
- 7 to 8 `conversation.get` per turn.
- `turn.get` measured at 92 to 168 ms in three runs, `turn.submit` at
  190 to 275 ms. Those are daemon-side costs, see §5.
- Max `conversation.get` was 1.39 s in the TUI run.

**Fix.** Put the record in the event.
- `message.created` gets an `item` field with the DTO.
- `turn.started` and `turn.queued` get `turn`.
- `permission.requested` gets `approval`.

Gate it as `event_records_inline`. Items are already written in the same
transaction (`CommitMessage`), so the payload costs no extra query.
Large tool results could carry a truncated `content` plus `truncated:
true` and be fetched lazily. Until then, run `enrich` off the pump: emit
the event at once and fetch in a goroutine that delivers an update
message.

**Expected gain.** Removes 8 to 10 round trips per turn and every stall
of the stream behind them.

**Risk.** Event payload size grows; durable events are persisted. Store
only a reference in the stored payload, and have the dispatcher attach
the record when it delivers, since the item row is at hand.

**Verify.** Driver: turn phase has 0 `conversation.get` and 0
`turn.get`.

### W8. `session.snapshot` reads all visible history

`history.(*Module).Snapshot` (internal/history/snapshot.go:65) calls
`VisibleTx` and loads every visible item to find `LatestCompaction`.
Measured: 9.5 ms at 1,000 items and **299 ms at 5,000 items** for a 361 B
result. Fix: an indexed query for the latest `compaction` item
(`WHERE session_id=? AND type='compaction' ORDER BY seq DESC LIMIT 1`, then
a visibility check), or keep it in the session row. Owned with the storage
study; it matters on the wire once W3 makes `session.snapshot` the attach
call. Verify: under 5 ms at 5,000 items.

### Smaller items

- `outbound.push` allocates a `time.Timer` on every blocked durable push.
  This is fine.
- `jsonrpc.NewNotification` uses a map; switch to a struct as part of W5.
- `unixWire.send` calls `append(data, '\n')`, which can copy each request
  (small). The server checks each request line with `json.Unmarshal(line,
  &raw)` and then parses it again in `ParseRequest` (unix.go). That is
  two passes per request, small at today's request sizes.
- `event.IsEphemeral` takes an `RWMutex` read lock for every
  `Envelope.Kind()` call. It is called 2 to 3 times per frame per
  subscriber. Replace it with an atomic copy-on-write map. This is a
  micro-optimisation: no contention showed in the mutex profile.
- Heartbeat: one `runtime.health` per second per stream. It costs
  nothing in bytes (67 frames, 7 KB in 70 s). It only becomes a problem
  as a false "disconnected" under W1. With W1 fixed, keep it.

## 3. Quick wins and larger projects

**Quick wins (days, no protocol change):**
1. Mark slow read-only routes `Concurrent` (W1 item 2).
2. SDK `Do` decodes `Result` once as `RawMessage`; readLoop stops
   double-decoding; params marshalled once (W3 item 1). This is
   `pkg/client` only, and every SDK user benefits.
3. Coalescing without JSON maps, and flush when the channel is empty
   instead of after 16 ms (W4).
4. `runTap` decodes only the types it needs (W5 item 4).
5. Raise the ephemeral queue to 1,024 (W6, partial).
6. Debounce `session.context` refreshes in the TUI to one per turn end
   (W2 item 2).
7. Indexed latest-compaction lookup (W8).

**Larger projects (each needs a capability flag):**
- Concurrent dispatch with per-session ordered lanes (W1).
- Inline records in `message.created`, `turn.*` and `permission.requested`
  (W7).
- `session.snapshot` with a tail, plus `before_seq` paging, as the only
  attach call (W3).
- Lossless mergeable deltas and source-side coalescing (W5, W6).
- Push or etag for context, settings, commands and models (W2).

**Dependencies on the other areas:**
- **TUI rendering:** paging history in on scroll (W3), and a reducer
  that accepts typed or merged deltas (W4).
- **Daemon runtime and storage:** the cost of `session.context`
  (214 ms on an empty session); `turn.submit` (190 to 275 ms);
  `turn.get` (92 to 168 ms); `settings.get` building a 196 KB document
  (94 ms); `commands.list` (9 to 80 ms); W8's query.
- **Start-up and attach:** the start-up RPC list (§7, `start` phase:
  about 40 methods, `settings.get` ×4, `model.list` ×2,
  `session.attach` ×2, `model.list` and `session.context` at about
  800 ms each). The start-up study should own deduplicating these; the
  wire fixes W1 and W2 make them cheaper.

## 4. Structural causes and refactor options

### What makes the wire slow by construction

1. **A strictly ordered request/response transport.** One goroutine reads
   and handles requests per connection (W1). The protocol already has
   IDs, so ordering is not required by JSON-RPC. It is an implementation
   choice that turns every slow read into latency for everything else.
2. **Events that are notifications to fetch, not facts.**
   `message.created` and `turn.started` carry IDs only, so every event
   costs a follow-up RPC (W7). Combined with item 1, the event stream
   depends on the request queue.
3. **A snapshot model of "fetch everything, then subscribe".** Attach is
   5 to 7 sequential RPCs, and the history is unpaginated (W3).
   `session.snapshot` exists but is not used, and it scans all history
   too (W8).
4. **Polling for derived state.** Context pressure, overview, settings,
   commands and models are re-read after events instead of being pushed
   as changes (W2). The answers are large, non-incremental documents
   (`settings.get` 196 KB).
5. **Token-granular, self-describing JSON events.** One envelope per
   token, repeating IDs and a timestamp. They are built through
   `map[string]any` twice, encoded per connection and decoded twice per
   client (W5). Dropping them under pressure is how the design copes
   with a slow reader (W6).
6. **Generic decoding in the SDK.** `Result any` plus a re-marshal: the
   SDK treats every answer as untyped JSON (W3).
7. **Bus design.** It is sound: a lock-free send loop and non-blocking
   fan-out. But consumers each decode payloads (`runTap`) and each
   connection encodes its own frame. Fan-out cost scales as viewers ×
   (encode + decode).

### What a redesign looks like

**A. Concurrent dispatch with per-session ordered lanes.**
`internal/server/unix.go`, `ws.go` and `dispatch.go`, about 200 lines:
- the reader goroutine parses each request and hands it to a lane;
- mutating routes of session S go to S's FIFO lane;
- read-only routes go to a bounded worker pool per connection;
- the outbound queue is already safe for concurrent writers.

A new `RouteSpec.ReadOnly` flag is needed (or "mutates" on the existing
`Role`); every route spec gets annotated. That is about 400 specs, so
mark read-only routes first and default the rest to the lane.

**B. Self-contained events.** The dispatcher attaches records at
delivery time: item, turn and approval DTOs, held in the commit's memory.
The stored event keeps its IDs. Touches `internal/application/events.go`
(`Commit` returns the records), `internal/events/dispatcher`, and the
TUI reducer (`state/apply.go`; it already accepts `ev.Item`), with
`enrich` used only as a fallback. About 300 lines.

**C. One attach call.** `session.snapshot` (+ `tail_items`, + `turns`,
+ `approvals`, + `items_total`) and `conversation.list {before_seq}`.
`daemonlink.Attach` uses it when the feature is advertised and falls
back to today's sequence. Touches `internal/history/snapshot.go`,
`routes_core.go` (paging) and `daemonlink/client.go`, plus TUI scroll
paging (rendering study). About 400 lines plus the TUI work.

**D. Streaming frames.**
- The agent loop merges deltas under backlog.
- A compact ephemeral frame,
  `{"jsonrpc":"2.0","method":"d","params":[sub, item_id, kind, index, "text"]}`,
  is about 80 B instead of 478 B. It is sent only to clients that
  advertise it at `session.attach {accept:["compact_delta"]}`.
- Encode once per event; the subscription ID is spliced in.
- The outbound queue holds structured items and merges adjacent deltas
  when full, so nothing is dropped.

Touches `runtime/agent/loop.go` (publish), `internal/server/subscribe.go`
and `conn.go` (queue), `pkg/client` (decode) and `daemonlink` (no
coalescing needed). About 500 lines.

**E. Push derived state with etags.** `context.changed` event; `etag` and
`if_none_match` on settings, commands, models and capabilities; a
`settings.get {keys}` filter. Touches `routes_settings.go`,
`routes_core.go` and TUI change hooks. About 300 lines.

**F. SDK typed decode.** `pkg/client/client.go`, about 50 lines; no
protocol change.

### Rollout with protocol compatibility

Every server-side change is additive and advertised in
`runtime.capabilities.features`, following the existing gate mechanism
(`internal/tui/daemonlink/caps.go`, `gates_*.go`):
- `concurrent_requests` is informational, since answers carry IDs;
- `event_records_inline`;
- `session_snapshot_tail`;
- `conversation_list_before`;
- `compact_delta` (opt-in per connection);
- `merged_deltas` (documents that `index` may skip);
- `context_changed_event`;
- `settings_get_keys`;
- `etag`.

Old clients:
- they ignore the new payload fields (JSON objects grow);
- they never receive compact frames unless they ask;
- they still find every existing method;
- the old attach sequence keeps working.

New TUIs against old daemons fall back through the gates, as they do
today. Suggested order: F, A (quick part), B and W4 → C → D → E. Each step
is measured by the harness in §7.

### What must not change

- Durable events: per-session total order, persisted before delivery,
  exactly once, replay and gap semantics (`events.gap` and
  `events.closed`), and the stall-close rule for slow readers of durable
  frames (docs/protocol.md "Delivery and consistency guarantees").
- What the user sees: the streamed text in full and in order, as in
  Claude Code; the context warning and status line values at the same
  moments; the full transcript reachable on resume (paged, but complete).
- Session sockets (one socket per open session) and their auth.
- The existing methods and payload fields: additive changes only.

## 5. Causes in other areas seen from the wire

- `session.context` costs 214 ms or more on an empty session and
  0.8 to 1.6 s on the loaded machine (runtime study).
- `turn.submit` takes 190 to 275 ms before the TUI has its turn ID, and
  `turn.get` 92 to 168 ms (runtime and storage).
- A turn emits `settings.changed` and `extensions.reloaded`, which
  trigger refetches of settings, commands and models. Check whether these
  events fire for no real change (runtime: extensions and settings
  watcher).
- `AgentsModule.runTap` decodes every ephemeral payload of every session
  (W5 item 4).
- `session.snapshot`'s full-history read (W8, storage).
- Start-up issues about 40 RPCs, with duplicates (start-up study).

## 6. Budgets proposed for PRDs and CI guards

Times are on a laptop-class machine. Multiply by about 5 to 8 when
comparing with the study machine; check the machine factor with
`BenchmarkWireCalibrate`.

| Metric | Today (study machine) | Target |
|---|---|---|
| Publish → TUI `EventsMsg`, paced stream, p50 / p95 | 19-23 ms / 90-100 ms | ≤ 1 ms / ≤ 5 ms |
| Text lost in a 4,000-chunk flood | 58 % | 0 % |
| Bytes per streamed token on the wire | 478 B | ≤ 120 B (compact) or ≤ 300 B (JSON) |
| Client CPU per delta (`BenchmarkWireCoalesce/128`) | 123-137 µs | ≤ 5 µs |
| `link.Attach` at 5,000 items | 2.9-4.2 s | ≤ 50 ms (laptop) |
| SDK decode of a 4 MB result vs direct | 2.4-3.7× | ≤ 1.2× |
| Max latency of a 1 ms request behind a slow request | 1.1-1.4 s | ≤ 20 ms |
| Non-delta RPCs per turn (driver) | 20 | ≤ 3 |
| `session.snapshot` at 5,000 items | 300 ms | ≤ 5 ms |

## 7. How to reproduce

All commands run from the repository root, with `GOFLAGS=-buildvcs=false`.

```sh
# Micro benchmarks (only with -bench; never in normal CI test runs)
go test ./internal/tui/daemonlink -run '^$' -bench 'Wire' -benchmem -benchtime=200ms
#   BenchmarkWireEncodeDelta, WirePayloadDelta, WireDecodeDelta,
#   WireCoalesce/{16,128,1024}, WireClientDoHistory/{sdk,direct}/{1000,5000},
#   WireBusPublish/{1,4,16}, WireCalibrate

# In-process daemon + fake provider + raw socket tap + the TUI's link
SXH_PERF=1 go test ./internal/tui/daemonlink -run TestWirePerfStream -v              # flood, 4000 chunks
SXH_PERF=1 SXH_PERF_CHUNKS=1500 SXH_PERF_DELAY_MS=2 SXH_PERF_RECORD=0 \
  go test ./internal/tui/daemonlink -run TestWirePerfStream -v                       # paced latency
SXH_PERF=1 SXH_PERF_CHUNKS=8000 go test ./internal/tui/daemonlink -run TestWirePerfStream \
  -cpuprofile cpu.out -mutexprofile mutex.out -blockprofile block.out                # profiles
SXH_PERF=1 go test ./internal/tui/daemonlink -run TestWirePerfSnapshot -v            # 1000/5000-item attach
SXH_PERF=1 go test ./internal/tui/daemonlink -run TestWirePerfHandlers -v            # per-turn handler costs

# The real TUI in tmux, through the frame-logging proxy, per phase
scripts/perf/wire-tui-rpc.sh            # builds sxh, sxh-daemon and rpcproxy into a temp dir
CHUNKS=3000 CHUNK_MS=1 COLS=250 ROWS=70 scripts/perf/wire-tui-rpc.sh /path/to/bin
```

`SXH_PERF_RECORD=0` dials directly. By default the TUI link goes through
a recording proxy to count its RPCs, which adds one local hop.
`SXH_PERF_NO_SESSION_SOCKETS=1` puts all traffic on the control socket.
The driver runs the daemon with `SXH_NO_SESSION_SOCKETS=1` so that the
proxy sees the session traffic too. Its frame log format is documented
in `scripts/perf/rpcproxy/main.go`.

Excerpt of the driver run used above (120×40; 1,500 chunks at 2 ms each):

```
== start: 8.5s, client->daemon 10736 B, daemon->client 424881 B   (about 40 methods; settings.get x4)
== idle: 10.1s ... runtime.health x10 (heartbeat)
== typing: 8.2s ... runtime.health x8, session.presence x1    (no RPC per keystroke)
== turn: 28.2s, client->daemon 9487 B, daemon->client 1017899 B
   message.delta 1500 (718,913 B), usage.estimated 77, message.created 8
   conversation.get 8, session.context 3, session.overview 3, model.list, commands.list,
   settings.get, config.rows, turn.submit, turn.get
== slash: 4.2s ... no RPC (commands cached)
== mention: 3.4s ... workspace.files x4 (debounced), agent.definitions.list, mcp.resources
```
