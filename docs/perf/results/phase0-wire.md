# Phase 0, stream P0-WIRE: results

Requirements PERF-WIRE-01..05, PERF-GUARD-03, -04, -05
([PRD-02](../prd-02-wire.md), [PRD-06](../prd-06-perf-guards.md));
study: [research/wire.md](../research/wire.md). Measured on 2026-12-16
on the shared study machine (8 vCPUs), "before" on the tree of commit
d4f225d1 and "after" on this branch, alternately, with the same
commands.

**Machine caveat.** The load average was 6 to 55 during the runs and
`BenchmarkWireCalibrate` (SHA-256 of 1 KiB) took 22 to 131 µs, where a
current laptop takes 1 to 2 µs: wall times are 10 to 60× a laptop's
and vary between runs. Allocations, bytes, counts and CPU time
(`cpu-ns`, from `getrusage`) are the primary evidence; wall times are
given as ranges.

## Results per requirement

| Requirement | Metric | Before | After | PRD-02 budget |
|---|---|---|---|---|
| PERF-WIRE-01 read lane | `runtime.health` behind `session.context` of a 5,000-item session, same connection (`TestWirePerfHeadOfLine`) | p50 1.50 s, max 2.59 s (n=6: every health waited for the whole context computation) | p50 0.12 ms, p95 1.15 ms, p99 83 ms, max 588 ms (n=6,895) | ≤ 20 ms |
| PERF-WIRE-01 | `runtime.health` alone, same daemon | p50 0.11 ms | p50 0.16 ms | |
| PERF-WIRE-02 SDK decode | `BenchmarkClientDoHistory/sdk` vs `direct`, 5,000 items (4.2 MB) | 150,557 allocs, 62–67 MB, 760–821 ms CPU vs direct 10,065 allocs, 13.3 MB, 48–352 ms CPU: **4.7–5.0× the bytes, 15× the allocations** | 10,090 allocs, 13.25 MB, 100–246 ms CPU vs direct 10,065 allocs, 13.25 MB, 108–185 ms CPU: **1.00× bytes, 1.003× allocations**, CPU ratio 0.9–1.3 (noise) | ≤ 1.2× |
| PERF-WIRE-02 | same, 1,000 items | 30,258 allocs, 11.9 MB (4.7× direct) | 2,057 allocs, 2.54 MB (1.00×) | ≤ 1.2× |
| PERF-WIRE-02 | read loop per `message.delta` frame | 4 allocs, 865 B (`BenchmarkWireDecodeDelta`, the old probe + frame decode) | 2 allocs, 449 B, 28–30 µs CPU here (`BenchmarkReadLoopDelta`, the real `handleFrame`) | |
| PERF-WIRE-03 typed merge | `BenchmarkWireCoalesce/128` per delta | 63 allocs, 2.65 KB, 246–4,497 µs wall | **1.3 allocs, 158 B, 8.5–18 µs CPU** (≈ 0.5–1 µs on a laptop by the calibration factor) | ≤ 5 µs, < 3 allocs |
| PERF-WIRE-03 | `BenchmarkWireCoalesce/16` / `/1024` per window | 949 allocs, 29.7 KB / 88,812 allocs, 9.6 MB | 36 allocs, 2.9 KB / 1,838–9,165 allocs, 0.19–0.49 MB | |
| PERF-WIRE-03 flush on empty | publish → TUI `EventsMsg`, paced stream 1,500 × 2 ms (`TestWirePerfStream`, direct dial) | p50 79.5 ms, p95 189 ms, p99 272 ms | **p50 0.16 ms, p95 2.07 ms**, p99 76 ms | ≤ 1 / ≤ 5 ms |
| PERF-WIRE-03 | same run: raw socket reader (daemon side, unchanged code) | p50 0.13 ms, p95 24.7 ms | p50 0.10 ms, p95 2.9 ms | |
| PERF-WIRE-03 | `EventsMsg` batches for 1,500 paced deltas | 351 | 1,433 (one per delta when the link keeps up; see "Found" below) | |
| PERF-WIRE-04 runTap | payload decodes per ephemeral of a type runTap does not read | 1 map decode each | 0; the types it reads decode into a struct (`tapPayload`), `provider.retrying` keeps its map | |
| PERF-WIRE-05 queue | ephemeral frames queued per connection | 256 | 1,024 (`server.EphemeralQueueFrames`; responses and durable frames stay at 256) | |
| PERF-WIRE-05 + -02/-03 | 4,000-chunk flood (`TestWirePerfStream`, 0 ms per chunk): text the TUI link received | 8,310 of 15,893 B (**48 % lost**); 2,437 frames reached the socket | 14,994 B (**6 % lost**); 3,680 frames | 0 % (phase 2, PERF-WIRE-13) |
| PERF-GUARD-04 | same flood to a reader that reads only after the turn (`TestFloodTextLossBound`, deterministic) | 555 deltas, **86 % lost** (fails the guard) | 1,370 deltas, **65 % lost**; the TUI link in the same test: 0 % lost | bound 75 %, tightened to 0 % in phase 2 |
| PERF-GUARD-03 | TUI RPCs, start-up (`TestTUIRPCCountGuard`) | 31 | 31 (stable over 5 runs) | ≤ 3 before the first frame (after PRD-04) |
| PERF-GUARD-03 | TUI RPCs, one turn | 14: `conversation.get` 7, `session.context` 3, `model.list`, `session.presence`, `turn.get`, `turn.submit` | 14 (same) | ≤ 3 non-delta |
| PERF-GUARD-05 | routes with a declared lane | none | 222 of 222 (`TestRouteLanesDeclared`): 9 read, 17 concurrent, 196 ordered | all |

## The real TUI (scripts/perf/wire-tui-rpc.sh)

The real `sxh` and `sxh-daemon` in tmux through the frame-logging proxy,
1,500 chunks at 2 ms, 120×40, load average 3 to 11. Same requests in
both runs (counts unchanged); latencies of the turn phase:

| Request (turn phase) | Before p50 / max | After p50 / max |
|---|---|---|
| `runtime.health` (heartbeat, ×13–15) | 0.54 / **116.6 ms** | 0.62 / **2.8 ms** |
| `conversation.get` (enrich, ×8) | 0.95 / 206 ms | 4.0 / 79 ms |
| `model.list` | 309 ms | 0.09 ms |
| `commands.list` | 216 ms | 10 ms |
| `settings.get` | 217 ms | 10 ms |
| `session.overview` (×2) | 111 ms | 11 ms |
| `session.context` (×2, slow on the daemon) | 309 ms | 296 ms |

At start-up `runtime.health` max went from 422 ms to 1.7 ms. The ordered
start-up reads that still queue (≈ 0.5 s each here: `events.replay`,
`sandbox.status`, `session.tree`, `runtime.keys`, `session.messages`,
`mods.list`, `monitor.list`, `process.list`, `session.goal.get`,
`schedule.list`, `config.rows`, `events.subscribe_all`) are candidates
for the read lane in phase 1 (PERF-WIRE-10).

## How each was measured

```sh
# micro benchmarks (CPU time in cpu-ns/*)
go test ./internal/tui/daemonlink -run '^$' -bench 'WireCoalesce|WireDecodeDelta|WireCalibrate' -benchmem -benchtime=200ms -count=3
go test ./pkg/client -run '^$' -bench 'ClientDoHistory' -benchmem -benchtime=1x -count=3
go test ./pkg/client -run '^$' -bench 'ReadLoopDelta' -benchmem -benchtime=200ms -count=3
# probes (SXH_PERF=1 only)
SXH_PERF=1 go test ./internal/tui/daemonlink -run TestWirePerfHeadOfLine -v
SXH_PERF=1 SXH_PERF_CHUNKS=1500 SXH_PERF_DELAY_MS=2 SXH_PERF_RECORD=0 go test ./internal/tui/daemonlink -run TestWirePerfStream -v
SXH_PERF=1 SXH_PERF_RECORD=0 go test ./internal/tui/daemonlink -run TestWirePerfStream -v
# the real TUI, before and after (tmux -S private socket; builds into a temp dir)
scripts/perf/wire-tui-rpc.sh
# guards (normal tests, in CI)
go test ./internal/server -run 'TestRouteLanesDeclared|TestReadLane'
go test ./internal/tui/daemonlink -run 'TestFloodTextLossBound|TestStreamSendsBatchesWithoutHold|TestCoalesce'
go test ./internal/tui/app -run TestTUIRPCCountGuard
```

`BenchmarkClientDoHistory` (new, `pkg/client`) runs the real
`Client.Do` over an in-memory wire; the old `BenchmarkWireClientDoHistory`
in daemonlink replicates the former decode path and is kept as the
"before" reference.

## What changed

- **PERF-WIRE-01** `internal/server/lanes.go`: a `Lane` per route
  (`ordered`, `read`, `concurrent`); `RouteSpec.ReadOnly`; the nine
  routes the TUI waits on run on the read lane (own goroutine, at most
  `MaxReadsPerConn` = 8 per connection, separate from the 4 Concurrent
  slots, `DefaultRequestTimeout`, cancelled with the connection). An
  ordered request still blocks the reader, so a read sent after a write
  starts after the write's answer (`TestReadLaneKeepsReadAfterWrite`).
  Audit of the nine handlers: each only reads (caches at most, already
  shared by concurrent connections); every TUI call site waits for a
  write's answer before it reads (`call`, `link.Call` are synchronous),
  so no read-after-write sequence depends on the old ordering.
- **PERF-WIRE-02** `pkg/client/client.go`: a success response of
  sxh-daemon is cut without decoding (`fastResult`; any other shape, or
  a result that fails to decode, takes a full decode); other frames are
  decoded once (`inbound`, with the event, gap and closed params
  decoded in the same pass); `Result` is decoded once into the caller's
  type; params are marshalled once (`encodeRequest`, same bytes as
  before). Public API unchanged; large integers now keep their
  precision (the old float64 round trip lost them).
- **PERF-WIRE-03** `internal/tui/daemonlink/stream.go`: each delta is
  decoded once into a struct, its text appended to a buffer, and the
  merged payload built once when the run ends (same fields and values as
  the map merge: `TestCoalesceMatchesLegacyMerge`); the pump sends a
  batch as soon as the stream has nothing queued (`Coalesce` is now the
  longest hold under a continuous stream).
- **PERF-WIRE-04** `AgentsModule.runTap`: decodes only the payloads of
  the types it reads, into a struct.
- **PERF-WIRE-05** `internal/server/conn.go`: 1,024 ephemeral frames per
  streaming connection.

## Found (not in the PRD)

- **More `EventsMsg` per second.** Flushing on an empty stream turns a
  paced stream into one `EventsMsg` per delta (1,433 for 1,500 deltas,
  4× before). Each runs the TUI's `Update` and change hooks; until
  P0-TUI's per-message costs (`pushDesktopNotify`, block rebuilds) are
  gone, a long session could spend more CPU on the UI goroutine while
  streaming. PRD-02 leaves frame pacing to the TUI (PERF-TUI-14); the
  RPC guard shows no extra refetches from it (counts unchanged, and the
  guard runs with one event per batch, the worst case).
- **The study's flood loss was mostly the client.** With the faster
  client path alone the TUI link read 94–100 % of a 4,000-chunk flood
  (the queue only fills when the reader falls behind), against 52 %
  before.
- **Head-of-line tail.** With reads off the ordered lane, the remaining
  tail of `runtime.health` behind `session.context` (p99 83 ms, max
  0.6 s) follows the machine load (health alone reached 72 ms in the
  same run); the daemon-side cost of `session.context` (2–3 s at 5,000
  items here) is P0-DMN's.
- **Start-up still makes 31 requests and a turn 14** (7 `conversation.get`
  from `enrich`, 3 `session.context`): PERF-WIRE-06 (P0-TUI), -11 and
  PRD-04 lower them; lower the budgets in
  `internal/tui/app/perf_rpc_guard_test.go` as they land.
