# Phase 2, stream P2-WIRE: results

Requirements PERF-WIRE-13, -14, -16 ([PRD-02](../prd-02-wire.md)) and
PERF-HIST-01, -02, -03, -07 on the daemon and SDK side
([PRD-05](../prd-05-history-paging.md)); studies:
[research/wire.md](../research/wire.md), [startup.md](../research/startup.md);
earlier phases: [phase0-wire.md](phase0-wire.md),
[phase1-wire.md](phase1-wire.md). Measured on 2026-12-16 on the shared
study machine (8 vCPUs). "Before" is the tree of dev 53f07f39 (v0.1.97
candidate, phases 0 and 1) run with the same commands, or phase 1's
published numbers where marked; the load average was 1.5 to 8 for the
attach runs and 15 to 30 for the streaming runs. Counts, bytes and
allocations are the primary evidence; wall times are ranges.

## Results per requirement

| Requirement | Metric | Before | After | Budget |
|---|---|---|---|---|
| PERF-WIRE-16 / PERF-HIST-01 | attach at 5,000 items, tail mode: `session.snapshot {tail_items: 200}` answered and decoded by the SDK (`SessionSnapshotTail`) | `link.Attach` (5 RPCs, whole history): p50 490 ms, p95 690 ms, 4.18 MB | **p50 11.7 ms, p95 12.5 ms**, 168 KB | ≤ 50 ms, ≤ 200 KB |
| PERF-WIRE-16 / PERF-HIST-01 | same at 1,000 items | `link.Attach` p50 82 ms, 836 KB | p50 8.2 ms (one outlier 76 ms at load 7), 168 KB | |
| PERF-WIRE-16 | RPCs of one attach (`link.Attach`) | 5 reads after `session.attach`: `events.latest`, `session.get`, `conversation.history`, `turn.list`, `permission.list` | **1**: `session.snapshot {tail_items: -1}` (same state, `TestAttachOneCallEqualsFiveCalls`) | one attach call |
| PERF-WIRE-16 | TUI RPCs at start-up (`TestTUIRPCCountGuard`) | 32 | **28** (budget lowered) | ≤ 3 (phase 3) |
| PERF-HIST-02 | `conversation.list {before_seq, limit: 200}` at 5,000 items (SDK `ConversationBefore`) | n/a (only `after_seq`; the last 200 by `after_seq` 4.5 ms) | p50 7.1 ms (5.0 ms at 1,000) | next page ≤ 100 ms |
| PERF-HIST-03 | `session.snapshot` at 5,000 items | 0.97 ms (phase 0, PERF-WIRE-07: the compaction by index) | 0.98 ms without a tail; the tail reads backwards through `(session_id, seq)`, the count through `(session_id, rewound_at)`, the turns through `(session_id, created_at)`; no whole-history scan | ≤ 5 ms |
| PERF-HIST-07 | `SessionSnapshotGet` decodes | 3 (map of raw members → re-encode → struct) | **1** (struct; module fields kept raw by a member scanner) | one decode |
| PERF-WIRE-13 | text lost by a reader that does not read during a 4,000-chunk flood (`TestFloodTextLossBound`) | 65 % (phase 0/1; guard bound 75 %) | **0 %**, every byte in order, indices increasing; 158 frames for 4,000 deltas; guard bound **0 %** | 0 % |
| PERF-WIRE-13 | the TUI link in the same flood | 0–6 % lost | **0 %** (asserted) | 0 % |
| PERF-WIRE-13 | 4,000-chunk flood to a reading TUI (`TestWirePerfStream`, 0 ms) | 3,680 frames reached the socket, 6 % of text lost (phase 0) | 823 delta frames on the raw tap (merged), 15,893 of 15,893 B at the TUI; 468 `EventsMsg` | frames ≤ deltas/4, no loss |
| PERF-WIRE-14 | bytes per streamed token on the TUI link (paced 1,500 × 2 ms, recording dial) | 478 B (`message.delta` avg, phase 1) | **≈ 98 B** (199 KB for the whole turn incl. 52 KB of durable frames); compact frame 96 B with 26-char ids (`BenchmarkDeltaFrame`), 112 B with 27-char item ids (`TestCompactFrame`) | ≤ 120 B compact |
| PERF-WIRE-14 | daemon encode per delta for 4 viewers (`BenchmarkDeltaFrame`, minus the event's own setup: 29 allocs, 1.1 KB) | legacy per-connection encode: 61 allocs, 7.1 KB | full frame encoded once: **7 allocs, 2.6 KB**; compact: **15 allocs, 0.6 KB** | encoded once per event |
| — | publish → TUI `EventsMsg`, paced 1,500 × 2 ms (direct dial) | p50 165 µs, p95 1.3 ms (phase 1) | p50 126–163 µs, **p95 451–464 µs**, p99 2.1–2.2 ms (load 15–18) | ≤ 1 / ≤ 5 ms |

## What changed

- **PERF-WIRE-16, PERF-HIST-01** `session.snapshot {tail_items}`
  (feature `session_snapshot_tail`): `tail_items` > 0 adds the newest N
  items, the turns they need (those they name, every turn created since
  the first item, all when nothing is older), their approvals plus the
  pending ones and those of no turn, `items_total`, `has_more`,
  `first_seq`, and the session in `session.get`'s form; `tail_items` -1
  adds every item, turn and approval (exactly `conversation.history`,
  `turn.list`, `permission.list`). Without it the answer is unchanged.
  Code: `internal/history/page.go` (`Tail`, `Before`),
  `internal/storage/sqlite/history_page.go` (`ListBeforeTx`, `CountTx`,
  `AnyBeforeTx`, `CreatedAtFromTx`, `TurnRepo.ListWindowTx`; no
  migration needed: the existing indexes serve every query),
  `internal/server/routes_snapshot.go`. `daemonlink.Attach` loads its
  snapshot with `tail_items: -1` (one request, same state, so no screen
  changes) and keeps the five calls for older daemons (no
  `items_total` in the answer, or method not found).
- **PERF-HIST-02** `conversation.list {before_seq, limit}` (feature
  `conversation_list_before`): the page before `before_seq` with its
  turns (those named, plus those created between the page's first item
  and the item at `before_seq`) and their approvals, `has_more`,
  `first_seq`. The tail and its pages together hold the whole history
  and every turn and approval (`TestConversationListBefore`, pages of 1,
  10, 25, 200).
- **SDK** (`pkg/client`): `SessionSnapshotTail(ctx, id, n)` (0:
  `DefaultTailItems` 200, < 0: all; `Tail` reports whether the daemon
  answered with the history), `ConversationBefore(ctx, id, before,
  limit)`, `ConversationPage`; `SessionSnapshotGet` decodes once
  (PERF-HIST-07). These are the API P2-HIST builds on.
- **PERF-WIRE-13** merged deltas (feature `merged_deltas`), at every
  queue: the agent loop (deltas waiting behind held hooks merge,
  `holdGate.publishDelta`), the bus (an ephemeral subscription whose
  buffer is full overflows into an ordered list where adjacent deltas
  of a stream merge; `internal/events/subscription`), the connection's
  outbound queue (a delta queued behind a delta of its stream merges
  into it and the frame is encoded again when the writer takes it;
  other ephemerals still drop at 1,024; deltas up to 4,096 entries),
  and the SDK stream (a consumer 1,024 events behind gets deltas merged,
  not dropped). The merged delta keeps the first index; texts are
  concatenated in order. Helpers in `internal/events/delta.go`
  (`ParseDelta` scans the payload without a map, `DeltaRun`,
  `SetStringMembers`, now shared with daemonlink's coalescing).
- **PERF-WIRE-14** compact delta frames (feature `compact_delta`):
  `session.attach` / `events.subscribe {accept: ["compact_delta"]}`; the
  first delta of a stream (and any change of turn, iteration or
  attempt) goes as a full frame, the rest as
  `{"jsonrpc":"2.0","method":"d","params":[sub,item_id,kind,index,"text"]}`
  built from the payload's own tokens. Every event frame is built once
  per event: the bus attaches an `events.Wire` cache to each event (its
  envelope JSON and delta fields), connections splice their
  subscription id around it (`internal/server/frames.go`; byte-identical
  to the old frame, `TestEventFrameBytes`). The SDK
  (`Options.CompactDeltas`) asks for them and turns them back into the
  `message.delta` / `agent.thinking` events they stand for
  (`pkg/client/compact.go`); daemonlink asks.
- `scripts/perf/wire-tui-rpc.sh`: a 0.7 s pause between `Escape` and
  `C-u` (one read of both bytes parsed as Alt+C-u, phase1-wire.md).

## Decisions taken (owner asleep)

- **Old clients get merged deltas too.** PRD-02 makes `merged_deltas`
  informational and says merge, never drop; a client cannot opt out.
  Before, the same deltas were dropped. Documented: `index` may skip.
- **Merging happens whenever a delta waits behind one of its stream**,
  not only when a queue is full: a queued frame means the reader is
  behind, the merge costs no latency and cuts frames (the 4,000-chunk
  flood reaches a reading TUI in 468 batches).
- **Compact frames need a full frame first.** PRD-02's frame has no
  turn id, iteration or attempt, which the TUI reducer needs; the first
  delta of each stream (and each change of those) is a full frame and
  the client remembers it. Encoding stays once per event (two cached
  forms at most).
- **Attach keeps the whole history for now.** `daemonlink.Attach` asks
  `tail_items: -1`: one request, identical state, no screen change.
  Asking for a tail and paging in is P2-HIST's (PERF-HIST-04/05/06/08),
  on the API above.
- **Ordering of ephemeral and durable frames is unchanged**: the writer
  still prefers responses and durable frames, so the last deltas of a
  turn may follow `turn.completed` on the wire (as before); tests read
  until the text is complete.

## Found (not in the PRD)

- The flood's remaining loss after phase 1 was all in the connection's
  queue; with merging the stalled reader gets 158 frames for 4,000
  deltas.
- `TestSessionMoveCdRules` (internal/server) fails when `GOTMPDIR`
  points under `$HOME` (the test's directory then prints as `~/...`);
  unrelated to this stream, it passes with the default temp dir.
- `sxh -p --output-format stream-json --include-partial-messages`
  writes one `content_block_delta` per received delta: under backlog it
  now writes merged ones (before: some were missing).
- PRD-05 §6 (does linear mode print the whole history at resume?) was
  not settled here: it is P2-HIST's.

## How each was measured

```sh
# guards and correctness (normal tests, in CI)
go test ./internal/server -run 'TestSnapshotTail|TestConversationListBefore|TestEventFrameBytes|TestCompactFrame|TestOutboundMergesDeltas'
go test ./internal/events/subscription -run TestEphemeralOverflowMergesDeltas
go test ./internal/runtime/agent -run TestHoldGateMergesWaitingDeltas
go test ./pkg/client -run TestCompactDeltasDecodeAsFullEvents
go test ./internal/tui/daemonlink -run 'TestFloodTextLossBound|TestAttachOneCallEqualsFiveCalls'
go test ./internal/tui/app -run TestTUIRPCCountGuard
# attach before/after (adds the tail and before_seq lines)
SXH_PERF=1 go test ./internal/tui/daemonlink -run TestWirePerfSnapshot -v
# streaming
SXH_PERF=1 SXH_PERF_CHUNKS=1500 SXH_PERF_DELAY_MS=2 SXH_PERF_RECORD=0 go test ./internal/tui/daemonlink -run TestWirePerfStream -v
SXH_PERF=1 SXH_PERF_CHUNKS=1500 SXH_PERF_DELAY_MS=2 go test ./internal/tui/daemonlink -run TestWirePerfStream -v   # TUI link bytes
SXH_PERF=1 SXH_PERF_RECORD=0 go test ./internal/tui/daemonlink -run TestWirePerfStream -v                         # flood
go test ./internal/server -run '^$' -bench DeltaFrame -benchmem -benchtime=20000x -count=2
```
