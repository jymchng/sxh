# Phase 1, stream P1-WIRE: results

Requirements PERF-WIRE-10, -11, -12 ([PRD-02](../prd-02-wire.md));
study: [research/wire.md](../research/wire.md); phase 0:
[phase0-wire.md](phase0-wire.md). Measured on 2026-12-16 on the shared
study machine (8 vCPUs, load average 5 to 53 during the runs), "before"
on the tree of commit 505d07e9 (v0.1.96 + plan) and "after" on this
branch, with the same commands. Counts are exact; wall times are ranges
on a loaded machine.

## Results per requirement

| Requirement | Metric | Before | After | PRD-02 budget |
|---|---|---|---|---|
| PERF-WIRE-10 lanes | a read and a write of session B behind a running write of session A, same connection (`TestLanesOtherSessionNotBehindSlowWrite`) | waited for A's write (the reader was blocked) | answered in **1.05 ms** (91 ms under `-race` at load 30) | ≤ 20 ms |
| PERF-WIRE-10 | the twelve ordered start-up reads phase 0 left (real TUI, `scripts/perf/wire-tui-rpc.sh`, start phase) | 1.60–1.91 s each (`events.replay` 1.80 s, `session.tree` 1.80 s, `runtime.keys` 1.80 s, `session.messages` 1.80 s, `mods.list` 1.80 s, `process.list` 1.80 s, `events.subscribe_all` 1.80 s, `schedule.list` 1.91 s, `monitor.list` 1.91 s, `session.goal.get` 1.91 s, `config.rows` 1.71 s, `sandbox.status` 1.60 s) | 19–290 ms (`events.subscribe_all` 19 ms, `events.replay` 82–199 ms, `session.messages` 93 ms, `mods.list` 93 ms, `runtime.keys` 99 ms, `config.rows` 113 ms, `session.tree` 200–290 ms, `monitor.list`/`process.list`/`schedule.list` 285 ms); `sandbox.status` 0.5–1.2 s (its own first bwrap probe) | |
| PERF-WIRE-10 | `runtime.health` max at start-up / in the turn (real TUI) | 1,018 ms / 183 ms | 1.7–67 ms / 12–95 ms | |
| PERF-WIRE-10 | routes with a declared lane (`TestRouteLanesDeclared`) | 222: 9 read, 17 concurrent, 196 ordered | 222: **72 read**, 17 concurrent, 133 ordered | all |
| PERF-WIRE-11 | TUI RPCs for one turn (`TestTUIRPCCountGuard`, deterministic) | 12: `conversation.get` 7, `turn.get` 1, `model.list`, `session.context`, `session.presence`, `turn.submit` | **4**: `model.list`, `session.context`, `session.presence`, `turn.submit` | ≤ 3 non-delta (phase 3: PERF-WIRE-15) |
| PERF-WIRE-11 | real TUI, turn phase | `conversation.get` ×8 (p50 1.9 ms, max 15 ms), `turn.get` ×1 (16 ms) | **0 and 0** | 0 |
| PERF-WIRE-11 | TUI RPCs at start-up (`TestTUIRPCCountGuard`) | 32 | 32 (unchanged: PRD-04 / P3-BOOT) | ≤ 3 (phase 3) |
| PERF-WIRE-11 | inline record = the read's answer (`TestEventsCarryRecordsInline`) | — | `item` equals `conversation.get`, `approval` equals `permission.get` (deep equal); `turn` on every `turn.*` | |
| PERF-WIRE-12 | tool summary fields | — | `tool_call` items: `tool_name`, `call_id`; `tool_result` items: `call_id`, `exit_code`, `memory_kind` (same test) | optional |
| — | publish → TUI `EventsMsg`, paced stream 1,500 × 2 ms (`TestWirePerfStream`, direct dial) | p50 164 µs, p95 3.5 ms, p99 79 ms | p50 165 µs, p95 1.3 ms, p99 61 ms (load 29 → 50) | ≤ 1 / ≤ 5 ms |
| — | same run, raw socket reader | p50 108 µs, p95 4.0 ms | p50 104 µs, p95 0.9 ms | |

## What changed

- **PERF-WIRE-10** `internal/server/dispatch.go`: a streaming
  connection's reader only reads; every request runs on its own
  goroutine, scheduled by the connection's lanes. Ordered requests of
  one session (`params.session_id`, or the session of a session socket)
  run one at a time in arrival order, and each request's turn ends once
  its answer is queued, so a session's answers leave in order. An
  ordered request without `session_id` (or naming its target by another
  id: `approval_id`, `turn_id`) is a connection-wide barrier: it waits
  for every ordered request before it and every later request waits for
  it (today's semantics for those). Reads and Concurrent calls wait for
  the ordered requests of their session (and the connection-wide ones)
  read before them, then run in their pools (8 reads, 4 long calls);
  a read without `session_id` waits only for the connection-wide lane.
  At most 64 ordered requests per connection are unanswered (then the
  reader waits). When the client closes, the ordered requests already
  read still run (`drainOrdered`, as the blocked reader used to finish
  them). Feature `concurrent_requests`.
- **PERF-WIRE-10 audit** (`internal/server/lanes.go` `concurrentReads`,
  `lanes_test.go`): 63 more routes are read-only and run on the read
  lane. Kept ordered after the audit, because they change something:
  `events.subscribe_all` (registers a subscription on the connection),
  `session.presence` (presence state), `session.messages` (expires due
  messages: a commit and an event), `session.tasks` (tracks the list,
  arms a reset timer), `plan.get` (may assign the plan slug: a session
  write), `plugin.list` and `mcp.read_resource` (plugin-usage file
  write; the second also calls the MCP server), `mcp.list`,
  `mcp.resources`, `skills.list`, `hooks.list` (the extension view
  registers the session, may start watchers, MCP servers and plugin
  auto-update), `storage.status` (with a session: syncs the transcript
  file), `config.rows` and `config.check` (mods state and mod JS),
  `tools.list` with a session (mod tool filters run mod JS),
  `workspace.git_status` (git may take `index.lock`; mod VCS hooks),
  `workspace.git_diff` (mod VCS hooks).
- **PERF-WIRE-11** `internal/events` (`Envelope.InlineItem`,
  `InlineTurn`, `InlineApproval`, wire `item`/`turn`/`approval`; the
  in-memory `Record`, never encoded), `internal/events/dispatcher`
  (`SetAttachFn`: the record is attached once per event on the
  session's delivery lane, before every subscriber), `internal/server`
  `records.go` (the attach: the commit's in-memory item when the
  committing code handed it over, else one read by id; the turn and the
  approval in the `turn.get` / `permission.get` form; replayed and
  backfilled subscription frames get it too; `events.replay
  {records: true}`), `internal/tui/daemonlink` (`inlineRecord`: enrich
  asks nothing when the event carries the record; it still fetches from
  older daemons). Seam in `internal/application/events.go`
  (`Event.WithRecord`, `CommitMessage` hands over its item). Feature
  `event_records_inline`.
- **PERF-WIRE-12** `records.go` `inlineItem`: the item of a tool event
  carries `tool_name`, `call_id`, `exit_code`, `memory_kind` decoded
  once by the daemon (the TUI's own decode rules). Feature
  `event_tool_summary`. The TUI does not read them yet (PERF-TUI-18,
  phase 2).

## Found (not in the PRD)

- **The start-up reads did not wait on one slow read but on the queue:**
  with every read in the ordered lane, each of the ~25 requests the TUI
  sends at once waited for all the ones before it (1.8 s for the last).
  After, the remaining start-up latencies (80–290 ms) are the
  handlers' own times under load and the read pool's 8 slots (the TUI
  sends ~25 reads at once); `sandbox.status`'s first call probes bwrap
  (0.5–1.2 s) and is now off every other request's path.
- **`turn.started` used to be fetched (`turn.get`) at receipt.** The
  inline turn is the record at delivery; the reducer keeps the same
  final state (it only moves a non-terminal turn to running), so screens
  are unchanged.
- **Driver race in `scripts/perf/wire-tui-rpc.sh`:** in the slash phase
  it sends `Escape` and `C-u` back to back; when both bytes reach the
  TUI in one read they parse as Alt+C-u and the input keeps `/com`, so
  the mention phase types `/com@scr` and measures nothing. It happened
  in the "after" runs only, but with a 0.7 s pause between the keys both
  builds show identical screens at every step (`Escape` closes the menu
  and keeps `/com`, `C-u` clears it). Add a short pause between the two
  keys (scripts/perf is not this stream's).
- Start-up is 32 calls over 31 methods (`events.replay` twice), as
  before; it is PRD-04's (one `session.open`, phase 3).

## How each was measured

```sh
# guards (normal tests, in CI)
go test ./internal/server -run 'TestRouteLanesDeclared|TestReadLane|TestLane|TestEventsCarryRecordsInline'
go test ./internal/tui/daemonlink -run 'TestInlineRecord'
go test ./internal/tui/app -run TestTUIRPCCountGuard -v
# the real TUI, before and after (bin dirs built from each tree)
bash scripts/perf/wire-tui-rpc.sh /path/to/bin
# publish -> TUI latency
SXH_PERF=1 SXH_PERF_CHUNKS=1500 SXH_PERF_DELAY_MS=2 SXH_PERF_RECORD=0 go test ./internal/tui/daemonlink -run TestWirePerfStream -v
```
