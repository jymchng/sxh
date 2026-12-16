# PRD-03: In-memory session state, cheap writes, an idle daemon that sleeps

Owner instruction OWN-070. Evidence: [research/daemon.md](research/daemon.md)
(load driver `scripts/perf/daemonload`, pprof and SQL-counting builds via
`scripts/perf/build-daemon.sh` and `scripts/perf/overlay/`, EXPLAIN tool
`scripts/perf/explain`, benchmarks in
`internal/storage/sqlite/perf_bench_test.go` and
`internal/runtime/agent/perf_bench_test.go`). Start-up's per-request
recomputation (research/startup.md F3, F9) is the same cause and is
covered here.

## 1. Problem

The daemon treats SQLite and the file system as its only state and
recomputes everything at every step. With a pure-Go SQLite where one
point read costs 100–300 µs and every statement is parsed anew, volume
(not locking) is the problem.

| Finding | Measured | Effect |
|---|---|---|
| Per-tool-call overhead | 20-tool turn: gap p50 200–700 ms, 330–500 ms daemon CPU per call, ~11,100 SQL statements, ~250 write transactions, 41,600 `newfstatat`; 50-tool turn: 27,247 statements, 601 write tx, 21–28 s CPU | Tool-heavy turns crawl |
| Session row re-read storm: `Services.SessionGet` uncached; `SettingsForSession` and the extensions view call it in loops (once per bundled skill) | 477 reads in a no-tool turn, ~400 per tool call; `SessionRepo.GetTx` = 31–37 % of CPU | — |
| No prepared statements (modernc.org/sqlite) | parser 18–21 % of CPU (30 % idle); `SessionGet` 310 µs → 107 µs prepared | — |
| Per-model-call rebuilds: system prompt, tool list, 68 notices, settings (stat), trust (EvalSymlinks + SQL), workflows (re-parsed) | Enter → request 0.3–1.1 s on a fresh session (p50 ~500 ms); 600–900 ms CPU for a no-tool turn | Every turn starts late |
| `session.context` builds the whole model request to show a percentage | 110 ms min, 295 ms median on an empty session; 300–570 ms at 300 turns | Slow footer; blocks the wire (PRD-02 W1) |
| homestore syncs after every durable event and SHA-256s the whole request each model call | 9–18 % of CPU, 23 % at ~2,300 items | Grows with the session |
| O(history) per turn and per call: `restoredFilesNotice` reloads the visible history every call; the task reminder reads the last 2,000 items with contents; `VisibleTx` 120–600 ms at 2,000 items; `HistoryToMessages` 260 ms at 4,000 | pre-request 0.4–1.0 s → 1.8–2.7 s in long sessions; CPU per turn 1.8 s → 5.5 s at 2,286 items | Long sessions get slower every turn |
| Write amplification: one transaction per fact; hooks store items and events, each re-running homestore | 3 Pre + 3 Post hooks: +330 tx, +4,355 statements per 20 calls, +0.5–0.9 s per call; 2,286 items → 9,129 events, 9,129 outbox rows (never pruned), 2,280 checkpoints | — |
| Idle daemon: outbox poll every 50 ms, marker ticker every 10 ms, watchers 0.2–2 s, each querying the DB | 3.7–8.6 % of a core, 22 statements/s, ~230 context switches/s with one idle session | Battery and noise |
| Per-request file-system work | one TUI attach: 1,308 `stat`s, 180 opens, `.git` lookups up the tree 55 times, settings files re-read 13–44 times, 2 `git` and 2 `bwrap` spawns | — |
| Per-token streaming | ~230 µs CPU per token, no DB write | Low priority |
| Missing index `conversation_items (session_id, type, seq)`; ~54 MB allocated per turn, GC 10–12 % of CPU | — | — |

## 2. Goals

1. Daemon overhead per tool call and before each model call is small and
   independent of session length.
2. The daemon reads its own state from memory; SQLite is the durable
   log, written in batches at step boundaries.
3. An idle daemon sleeps (no polling of the database).
4. Nothing the model or the user sees changes, and stored data stays
   compatible.

## 3. Budgets (laptop-class; counts are CI-enforced, PRD-06)

| Metric | Today | Target |
|---|---|---|
| SQL statements per tool call (20-tool turn) | ~550 | ≤ 30 |
| Write transactions per tool call | ~12 | ≤ 2 |
| Session-row reads from SQLite per tool call | ~400 | ≤ 1 (cache miss only) |
| `stat` calls per tool call | ~2,000 | ≤ 50 |
| Daemon CPU per trivial tool call | 330–500 ms | ≤ 20 ms |
| Gap between tool calls (Read 4 KB), p50 | 200–700 ms | ≤ 30 ms |
| Enter → first provider request, fresh session | 0.3–1.1 s | ≤ 50 ms |
| … at 2,000 items | 1.8–2.7 s | ≤ 80 ms |
| `session.context` | 110–688 ms | ≤ 5 ms (cached estimate) |
| Idle daemon CPU, one session | 3.7–8.6 % | ≤ 0.2 %; 0 SQL statements/s |
| Allocation per tool call | ~2.7 MB | ≤ 300 KB |

## 4. Requirements

**Quick wins (no interface change; ≥ 60 % less CPU per tool call together):**

- **PERF-DMN-01 Statement cache.** `internal/storage/sqlite` keeps
  prepared statements per connection for every query text it runs
  (bounded LRU); `Runner` uses them transparently.
- **PERF-DMN-02 Session row cache.** `Services.SessionGet` reads through
  an in-memory cache invalidated on every write of the row (and at
  transaction end); `SettingsForSession` and the extensions view hoist
  their session and settings reads out of loops (`withBundled` once per
  view, not per bundled skill).
- **PERF-DMN-03 Event-driven delivery.** The outbox dispatcher is woken
  by commits, with a 1–5 s fallback poll; the marker ticker stops when
  its queue is empty; watchers use fsnotify where available.
- **PERF-DMN-04 Metadata-only notices.** `restoredFilesNotice`, the task
  reminder and the compaction lookup read item metadata, not contents,
  and only what changed since the last call.
- **PERF-DMN-05 Cache `workflow.Discover` and `trust.Get`**, invalidated
  by their file watchers and trust writes.
- **PERF-DMN-06 Index** `conversation_items (session_id, type, seq)` by a
  forward migration.
- **PERF-DMN-07 Cached context estimate.** `session.context` returns the
  estimate computed at the end of the last model call (and updated on
  appends), not a fresh request build; an equality test compares it with
  the fresh computation in tests.

**Structural:**

- **PERF-DMN-10 Session runtime object.** One `SessionState` per live
  session, owned by the session actor: the session row, the decoded
  conversation (items and mapped messages), sequences, settings snapshot,
  trust, instructions, extensions view, tool registry, static prompt
  parts, homestore state, context estimate. Readers in the daemon read
  it; writes go through it (write-through). Invalidation by generation
  counters bumped by the existing watchers and writers (settings poll,
  skill watcher, hook file watcher, trust writes, plugin enable/disable,
  ConfigChange, session configure).
- **PERF-DMN-11 Turn and call context for hooks.** `agent.TurnInfo` /
  `CallState` carry that state (or accessors on it), so the 68 notices,
  `BeforeModelCall`, `Before/AfterToolCall` and the modules stop calling
  `SessionGet` / `SettingsForSession`. First through `ctx`, then
  migrated module by module (~30 files, mostly mechanical).
- **PERF-DMN-12 Incremental history.** The mapped message list is
  append-only per session and rebuilt only on rewind, compaction or
  fork; request assembly reuses the static prefix.
- **PERF-DMN-13 Batched durable writes.** A per-session write buffer
  flushed in one transaction at step boundaries (after a tool result,
  before a model call, at turn end), with sequences allocated in memory.
  Same events, same order, fewer transactions. A fact is flushed before
  anything that depends on it is sent to a client or the provider.
- **PERF-DMN-14 homestore as a debounced consumer.** It syncs on a short
  debounce and at turn end, and hashes only appended messages; its JSONL
  output stays byte-identical (owner decision O-DMN-1).
- **PERF-DMN-15 Workspace fact cache.** Git root, settings file
  locations and contents, managed drop-ins, sandbox probe results are
  cached per workspace and invalidated by file watchers; no per-request
  directory walks.
- **PERF-DMN-16 Outbox and checkpoint retention.** Delivered outbox rows
  are pruned; checkpoints are bounded. Forward migration only.
- **PERF-DMN-17 Hook write path.** A hook run stores what it stores
  today, but through the batched writer (PERF-DMN-13) and without
  triggering a homestore resync per fact.

## 5. Rollout

| Step | Packages | Size | Guard |
|---|---|---|---|
| 1 PERF-DMN-01 | `internal/storage/sqlite` | S | storage tests; `BenchmarkSessionGet` |
| 2 PERF-DMN-02 | `internal/application`, `internal/storage/sqlite`, `internal/extensions/module` | S–M | statement-count test (PRD-06) |
| 3 PERF-DMN-03 | `internal/events/dispatcher` | S | dispatcher tests; `tests/tui` replay scenarios |
| 4 PERF-DMN-04, -06, -07 | `internal/history`, `internal/application`, migrations | S | notice goldens; context equality test |
| 5 PERF-DMN-05, -15 | `internal/application`, `internal/trust`, `internal/instructions`, `internal/settings`, `internal/workflow` | M | parity tests for when edits are noticed |
| 6 PERF-DMN-14, -16 | `internal/homestore`, migrations | M | JSONL byte-for-byte tests |
| 7 PERF-DMN-13, -17 | `internal/application` (events and callers), `internal/storage/sqlite`, `internal/runtime/agent` | L (1–2k lines) | protocol replay and crash/resume tests |
| 8 PERF-DMN-10..12 | `internal/application`, `internal/runtime/agent`, every hook module | L–XL (3–5k, mostly mechanical) | full suite; `daemonload` budgets |

## 6. Must not change

- Claude Code parity of everything the model and user see: system prompt
  and notice texts and order, tool results, hook semantics (every hook
  still runs per call, in order, with the same input), auto-mode
  behaviour (every action the policy asks about still costs a classifier
  call; verdicts are **not** cached), when settings, skill and CLAUDE.md
  edits take effect (at the next model call at the latest).
- Stored data: existing databases open; forward migrations only; event
  payloads, sequences and replay semantics unchanged.
- Crash safety: a fact acknowledged to a client is durable; resume after
  a crash mid-turn works (batches flush before anything is sent out).

## 7. Owner decisions

- **O-DMN-1 Write timing.** Batching durable writes and debouncing the
  homestore mirror change *when* files and rows are written, not *what*
  is written. Recommendation: accept, with the rule "flushed before
  anything depending on it leaves the daemon, and at turn end"; the
  homestore JSONL is identical at turn end.
- Not proposed: caching auto-mode classifier verdicts (would change
  behaviour against Claude Code).

## 8. Verification

- A deterministic counting test in `internal/application` (fake provider,
  in-process services, counting `database/sql` driver as in
  `scripts/perf/overlay/zz_sqlcount.go.txt`): a 20-tool turn asserts
  statements, write transactions and session reads per tool call
  (PRD-06 PERF-GUARD-02).
- `daemonload` budgets for gap, pre-request, CPU per call, idle CPU, with
  and without hooks, fresh and at 2,000 items.
- Benchmarks `BenchmarkSessionGet` (prepared vs not), request assembly,
  `VisibleTx`, `HistoryToMessages`.
- homestore JSONL byte-for-byte comparison before and after.
