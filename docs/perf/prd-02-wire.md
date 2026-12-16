# PRD-02: A non-blocking, lossless, compact wire

Owner instruction OWN-070; owner decisions D1–D3. Evidence:
[research/wire.md](research/wire.md) (benchmarks in
`internal/tui/daemonlink/wire_perf_bench_test.go`, the frame-logging
proxy `scripts/perf/rpcproxy`, `scripts/perf/wire-tui-rpc.sh`).

## 1. Problem

| Finding | Measured | Effect |
|---|---|---|
| W1 One request at a time per connection: every non-`Concurrent` request runs in order on the socket's reader goroutine (`internal/server/dispatch.go`) | `conversation.get` p50 0.5 ms but max 1.39 s, `runtime.health` max 1.1 s, both behind `session.context` (1.2–1.6 s) | Any slow read stalls the whole UI: first frame, footer, menus, approvals |
| W2 Refetches per turn and at attach | per turn: `session.context` ×3, `session.overview` ×3, `model.list`, `commands.list`, `settings.get`, `config.rows`; `settings.get` = 196 KB, 5× over start-up plus one turn (982 KB); ~40 RPCs at start with duplicates | Bytes and daemon work for unchanged data |
| W3 Attach downloads the whole history; the SDK decodes it three times (`pkg/client` `Do`: untyped tree → re-encode → decode) | `link.Attach` 0.61 s at 1k items, 2.9–4.2 s at 5k (4.2 MB); raw socket 0.3 s for the same bytes; SDK 2.4–3.7× slower than one decode, 7× the bytes allocated | Slow resume, `/resume`, reconnect |
| W4 TUI delta coalescing decodes both payloads into maps and re-encodes them, then holds 16 ms | 88–290 µs per delta, 10.8 % of process CPU in a flood; publish → TUI p50 19–23 ms, p95 90–100 ms (raw socket p50 0.1 ms) | Added latency and CPU per token |
| W5 One frame per token | 478 B per ~4-byte token (1,500 deltas = 719 KB); 15 + 23 allocations to encode; encoded again per viewer; decoded twice by the client; `AgentsModule.runTap` decodes every ephemeral payload into a map | CPU and bytes scale with tokens × viewers |
| W6 Fast streams lose text: the 256-frame ephemeral queue drops deltas when full | 49 % of 4,000 deltas reached the socket; the TUI showed 42 % of the text until `message.created` replaced it | Visible text gaps on fast models (not Claude Code behaviour) |
| W7 `message.created`, `turn.*`, `permission.requested` carry ids only; the pump makes a synchronous `conversation.get`/`turn.get`/`permission.get` before delivering anything further | 7–8 round trips per turn, serialised behind W1 | Event delivery waits on the request queue |
| W8 `session.snapshot` reads the whole history to find the last compaction | 299 ms at 5,000 items for a 361 B answer | Slow snapshot |

Not causes (measured): the event bus (0.9–3 µs per publish, no
contention, no allocations); deltas are not persisted; the socket writer
already batches flushes.

## 2. Goals

1. No request waits behind an unrelated slow request.
2. Streamed text is never lost, and reaches the TUI within a millisecond
   of publication, at a fraction of today's bytes and CPU.
3. An event is enough to update the client: no follow-up round trip.
4. Attach costs O(screen), and decoding a large answer costs one decode
   (D1).
5. Derived state (context, settings, commands, models) is pushed or
   validated, not re-downloaded.
6. Every change is additive and gated; old clients and old daemons keep
   working.

## 3. Budgets (from research/wire.md §6; laptop-class)

| Metric | Today (study machine) | Target |
|---|---|---|
| Publish → TUI, paced stream, p50 / p95 | 19–23 / 90–100 ms | ≤ 1 / ≤ 5 ms |
| Text lost in a 4,000-chunk flood | 58 % | 0 % |
| Bytes per streamed token | 478 B | ≤ 120 B compact, ≤ 300 B JSON |
| Client CPU per delta (`BenchmarkWireCoalesce/128`) | 123–137 µs | ≤ 5 µs |
| SDK decode of a 4 MB result vs one direct decode | 2.4–3.7× | ≤ 1.2× |
| Latency of a 1 ms request behind a slow one | 1.1–1.4 s | ≤ 20 ms |
| Non-delta RPCs per turn (TUI) | 20 | ≤ 3 |
| `session.snapshot` at 5,000 items | 300 ms | ≤ 5 ms |
| `settings.get` bytes for the values the TUI uses | 196 KB | ≤ 8 KB |

## 4. Requirements

**Quick wins (no protocol change):**

- **PERF-WIRE-01** Mark the read-only routes the TUI waits on
  `Concurrent` now: `session.context`, `settings.get`,
  `conversation.history`, `conversation.list`, `session.overview`,
  `commands.list`, `model.list`, `workspace.files`, `runtime.health`.
- **PERF-WIRE-02** `pkg/client`: decode `Result` once as
  `json.RawMessage` into the caller's type; stop decoding each line
  twice in the read loop; marshal params once (D1 "make decoding
  faster"; every SDK user benefits).
- **PERF-WIRE-03** `daemonlink` coalescing without JSON maps: append
  delta text to a typed buffer; flush as soon as the event channel is
  empty instead of holding 16 ms (frame pacing is the TUI's job,
  PRD-01 PERF-TUI-14).
- **PERF-WIRE-04** `AgentsModule.runTap` decodes only the event types it
  needs, by peeking at the type before decoding the payload.
- **PERF-WIRE-05** Raise the ephemeral queue to 1,024 frames as a stop
  gap until PERF-WIRE-13.
- **PERF-WIRE-06** The TUI refreshes `session.context` at most once per
  turn end (debounced), and only when the turn changed the context.
- **PERF-WIRE-07** Latest-compaction lookup by an indexed query
  (W8; index per PRD-03 PERF-DMN-06).

**Structural:**

- **PERF-WIRE-10 Concurrent dispatch with per-session ordered lanes
  (D3).** Each connection has: an ordered lane per session for mutating
  routes (today's semantics per session), a bounded pool for read-only
  routes, and today's `Concurrent` long calls. Every route spec declares
  its lane (`RouteSpec.ReadOnly` or a lane enum); a test lists all
  routes and fails when one has no declared lane. Answers may arrive out
  of order across sessions and for reads; JSON-RPC ids already allow it.
  Feature `concurrent_requests` (informational).
- **PERF-WIRE-11 Self-contained events.** `message.created`,
  `turn.started/completed/...` and `permission.requested` carry the full
  record (item, turn, approval DTO) taken from the commit, in memory; the
  stored event keeps its ids; `enrich` remains only as the fallback for
  older daemons. Feature `event_records_inline`.
- **PERF-WIRE-12 Pre-decoded summary fields.** Tool events carry optional
  `tool_name`, `call_id`, `exit_code`, `memory_kind` so clients need not
  decode full results (PRD-01 PERF-TUI-18). Optional fields only.
- **PERF-WIRE-13 Lossless merged deltas (D2).** Under backlog the source
  (agent loop publish) and the per-connection outbound queue merge
  adjacent deltas of the same item instead of dropping them; nothing is
  dropped. A merged delta covers several indices, so `index` may skip;
  `docs/protocol.md` says so. Feature `merged_deltas`. The stall-close
  rule for slow readers of *durable* frames is unchanged.
- **PERF-WIRE-14 Compact delta frames, encoded once.** A client that
  sends `session.attach {accept: ["compact_delta"]}` receives
  `{"jsonrpc":"2.0","method":"d","params":[sub, item_id, kind, index, "text"]}`
  (~80 B). Each event is encoded once and the subscription id spliced in,
  for every viewer. Feature `compact_delta`.
- **PERF-WIRE-15 Pushed and validated derived state.** A
  `context.changed` event carries the context level the footer shows;
  `settings.get {keys}` returns only the named keys, and the full
  catalogue (descriptions, notes) only on request; `etag` /
  `if_none_match` on settings, commands, models and capabilities.
  Features `context_changed_event`, `settings_get_keys`, `etag`.
- **PERF-WIRE-16 One attach call** (with PRD-05): `session.snapshot`
  gains `tail_items`, `turns`, `approvals`, `items_total` and
  `conversation.list {before_seq, limit}` pages older items. Features
  `session_snapshot_tail`, `conversation_list_before`.
- **PERF-WIRE-17 Check spurious change events.** A turn emits
  `settings.changed` and `extensions.reloaded`; each must be sent only
  when something actually changed (each triggers refetches). Add a test
  that a turn with no settings or extension change emits neither.

## 5. Rollout and compatibility

Order: PERF-WIRE-02, -01, -03..07 (quick wins) → PERF-WIRE-10 →
PERF-WIRE-11/12 → PERF-WIRE-16 (with PRD-05) → PERF-WIRE-13/14 →
PERF-WIRE-15, -17. Each step is advertised in
`runtime.capabilities.features` and used through the TUI's existing
gates (`internal/tui/daemonlink/caps.go`, `gates_*.go`). Old clients
ignore new fields, never receive compact frames unless they ask, and
keep every method; new TUIs fall back on old daemons. Each protocol
change is documented in `docs/protocol.md` / `docs/protocol/<area>.md`.

## 6. Must not change

- Durable events: per-session total order, persisted before delivery,
  exactly once, replay and gap semantics (`events.gap`, `events.closed`),
  the stall-close rule for slow durable readers.
- What the user sees: streamed text in full and in order (now
  guaranteed, as in Claude Code), context warning and status line values
  at the same moments, the full transcript reachable (PRD-05).
- Session sockets and their auth; existing methods and fields (additive
  changes only).

## 7. Owner decisions

- D1, D2, D3 decided (README). No further decision is needed for this
  PRD; third-party clients are informed through the capability flags and
  the protocol docs.

## 8. Verification

- Benchmarks: `BenchmarkWireEncodeDelta`, `WirePayloadDelta`,
  `WireDecodeDelta`, `WireCoalesce/{16,128,1024}`,
  `WireClientDoHistory/{sdk,direct}/{1000,5000}`, `WireBusPublish`,
  calibrated by `WireCalibrate`.
- Deterministic tests (PRD-06): RPCs per turn and at start through a
  counting client; bytes per token; zero lost text in a 4,000-chunk
  flood; a 1 ms read answered while a slow read runs; a route-lane
  completeness test.
- The in-process daemon + fake provider + socket tap harness of
  research/wire.md §7 for latency percentiles.
