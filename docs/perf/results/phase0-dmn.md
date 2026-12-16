# Phase 0, stream P0-DMN: daemon state quick wins (results)

PRD: `docs/perf/prd-03-daemon-state.md` (PERF-DMN-01..07), with
PERF-WIRE-07 (query side) and PERF-GUARD-02. Study:
`docs/perf/research/daemon.md`. Branch `worktree-agent-p0-dmn`, base
`d4f225d1`.

## How it was measured

- `scripts/perf/build-daemon.sh` builds the daemon with pprof and with
  the counting SQL driver; `scripts/perf/daemonload` drives it with the
  stub provider. Runs: 3 turns of 20 `Read` calls (4 KB), 12 no-tool
  turns, 30 s idle, and the same 20-tool and no-tool runs on the counting
  build. "Before" is `d4f225d1`, "after" is this branch; the two were run
  one after the other, twice (base, new, base, new), on the shared
  8-core machine. Load average during the runs: 4.8–38.7 (it changed
  within runs; wall times are given as ranges for that reason, CPU and
  counts are the primary evidence).
- The counting overlay (`scripts/perf/overlay/zz_sqlcount.go.txt`) now
  also counts executions of prepared statements (it counted only
  unprepared `Exec`/`Query` calls, which would have hidden every
  statement once PERF-DMN-01 prepares them) and prints the statements
  run while idle.
- Per tool call = (20-tool turn − no-tool turn) / 20.

## Results against the PRD budgets

| Requirement | Metric | Before | After | PRD target | Status |
|---|---|---|---|---|---|
| all quick wins | Daemon CPU per tool call | 410–500 ms (turn 8.8–10.6 s) | 115–225 ms (turn 2.4–4.6 s) | ≤ 20 ms; quick wins ≥ 60 % less | −64 % (median 450 → 160 ms); 20 ms needs PERF-DMN-10..14 |
| DMN-01, -02, -04 | SQL statements per tool call | ~550 (turn 11,736–12,437) | ~100 (turn 2,198–2,276) | ≤ 30 | −82 %; the rest is listed below |
| (later: DMN-13) | Write transactions per tool call | ~11.5 (turn 241–267) | ~9.5 (turn 204–212) | ≤ 2 | not a phase 0 item (batched writes) |
| DMN-02 | Session-row reads from SQLite per tool call | ~405 (8,560 per turn) | 0 (3–5 per turn, all cache misses after a write) | ≤ 1 | met |
| DMN-02 | No-tool turn statements / write tx / session reads | 751–942 / 17–32 / ~480 | 200–296 / 15–28 / 4–10 | — | |
| all | Gap between tool calls, p50 | 495–1,418 ms (2.1–3.3 s at load 35–63) | 83–682 ms | ≤ 30 ms | better; needs PERF-DMN-10..13 |
| all | Enter → first provider request, p50 (no-tool turns) | 592–1,112 ms | 79–306 ms | ≤ 50 ms | better; PRD-04 owns the rest |
| DMN-07 | `session.context` through the socket, 60 turns | 4–99 ms (the preview was built twice per call, the whole history read each time) | p50 5.9 ms, p90 81 ms (load 7–22) | ≤ 5 ms (cached estimate) | close; exact by construction, see below |
| DMN-07 | the same, 300 turns | — | p50 8–11 ms (load 11–35); CPU 8.8 ms per call, 81 % the request preview | ≤ 5 ms | not met: the rest is the agent's prompt assembly and history mapping (PERF-DMN-12) |
| DMN-03 | Idle daemon CPU, one session, 30 s | 3.0–7.5 % (910–2,240 ms) | 0.17–1.33 % (50–400 ms; 0.17–0.20 % at load < 7) | ≤ 0.2 % | met when the machine is quiet |
| DMN-03 | SQL statements while idle | 667–737 per 30 s (22–25/s) | 0 periodic (31 in the first seconds: the turn's tail, see below) | 0/s | met (guarded) |
| DMN-01 | `SessionGet` (benchmark) | 220–370 µs | 3 µs cached, 99–160 µs uncached (prepared) | — | |
| DMN-05 | trust lookups per 20-tool turn | 834 statements + a parse of `~/.sxh.json` each | 0 statements; file parsed once while unchanged | — | |
| DMN-03 | outbox discovery queries per 20-tool turn | 635 | 1 | — | |
| DMN-06 | compaction / type lookups | scan of the session's items | `idx_items_session_type_seq` (plan test) | — | met |

The idle CPU left (0.17 % when quiet, more under load) is the Go
runtime and the remaining timers (scheduler tick 1 s, dispatcher
fallback 2 s, stall check 5 s, skill watcher) that now run without SQL.

## What changed, per requirement

- **PERF-DMN-01 statement cache** (`internal/storage/sqlite/stmtcache.go`,
  `db.go`): the pool opens its connections through a connector that keeps
  a bounded LRU (256) of prepared statements per connection. `Exec` and
  `Query` of a known text reuse it; a statement in use by an open `Rows`
  is not shared (the call runs unprepared); a schema change re-prepares
  (driver error is retried unprepared); the statements close with their
  connection. `Runner` users do not change. `DB.SetObserver` counts
  statements and write transactions (the guard uses it).
- **PERF-DMN-02 session-row cache** (`rowcache.go`, `sessions.go`): pool
  reads of a session row come from an in-memory copy; every write marks
  the row, drops it, and drops it again when the transaction ends
  (commit or rollback, `Tx.AfterEnd`); a read that overlapped a write
  never stores (generation check), so no stale row is served and a
  rolled back write leaves the old row. Reads inside a transaction always
  go to SQLite. Copies in and out (callers may change what they get).
  The extensions view reads the session settings once per view
  (`withViewSettings`), and `withBundled` once per view instead of once
  per bundled skill.
- **PERF-DMN-03 event-driven delivery**
  (`internal/events/dispatcher/dispatcher.go`): commits wake the lanes
  (as before); the fallback poll is 2 s and only runs a discovery after
  activity (a dirty flag set by commits and wakes); startup recovery
  still discovers everything pending; the marker has no ticker: it arms
  a timer when the first id arrives and stops when its queue is empty.
  Replay, gap and redelivery semantics unchanged (dispatcher tests,
  including restart redelivery and a new idle test). The other idle
  pollers found by the counting build were made SQL-free too: the
  scheduler's due check keeps the next due time (`schedules.go`), the
  session sockets' pending approvals and interactions lists and the stall
  check's active-session list are cached in storage until their table is
  written (`approvals.go`, `interactions.go`, `sessions.go`), and trust
  and session reads of the skill watcher hit the caches.
- **PERF-DMN-04 metadata-only notices**: the task reminder counts from
  `(seq, type, tool name / notice kind)` and only reads items appended
  since its last call (`internal/application/tasklist.go`);
  `restoredFilesNotice` reads the compaction items only, and the tool
  calls after the latest compaction only when that compaction is new
  (`internal/history/restore.go`); the fork agent's compaction lookup is
  one indexed row (`forkagent.go`). Notice texts unchanged (equivalence
  test against the old full scan on random sessions with compactions,
  malformed contents and more than the 2,000-item window).
- **PERF-DMN-05** `workflow.Discover` is cached per argument set behind a
  fingerprint of the folders it reads (entry names and types, and size,
  mtime and inode of each `*.js`), so an edit, a rename or a removal is
  seen at the next call, as before (`internal/workflow/discover_cache.go`);
  built-ins are parsed once. The trust service keeps the parsed
  `~/.sxh.json` while its inode, size, mtime and mode are unchanged
  (`internal/trust/trust.go`), and the `workspace_trust` table is cached
  in storage, dropped by every trust write (`trust.go` in storage).
- **PERF-DMN-06** migration `0056_items_session_type.sql`:
  `conversation_items (session_id, type, seq)`, and `events (session_id,
  type, sequence)` for the newest events of a type (session.context's
  last real input read and sorted every `usage.recorded` of the session:
  4.3 ms of 12.6 ms per call at 300 turns).
- **PERF-DMN-07** `session.context` builds one request preview per call
  instead of two (`internal/history/context.go`, `compact.go`), and the
  history behind every preview and every model call is read
  incrementally: `HistoryRepo.VisibleTx` keeps each session's visible
  items and fetches only those appended since (items commit in sequence
  order); rewinds, unrewinds, content rewrites, deleted and copied
  sessions start it over (`internal/storage/sqlite/history.go`,
  `rowcache.go`). Nothing outside the session is cached for it: the
  preview's prompt (instructions files and rules, skills, MCP tools,
  settings, date, deferred tools) is assembled anew at every call, so an
  outside edit counts at the very next call exactly as before. A first
  version kept the whole preview behind a stamp with a 10 s age limit;
  it was replaced because an outside edit could show up to 10 s late,
  and a stat fingerprint of every outside input cannot be complete (MCP
  servers connecting, `@` imports of instructions files, the date,
  deferred-tool state are not files to stat). Test: the report with the
  caches equals one with every cache dropped after turns, configure, a
  CLAUDE.md created, edited and removed, a rule file created, a skill
  added, a settings change and a rewind, and each outside edit changes
  the very next answer.
- **PERF-WIRE-07** (query side): `session.snapshot`'s latest compaction is
  read through the type index (`internal/history/snapshot.go`).
- **PERF-GUARD-02** `internal/application/sqlguard`: the full daemon
  (every area, as `sxh-daemon`), fake provider, one no-tool turn and one
  turn of 20 `Read` calls through `DB.SetObserver`; budgets per no-tool
  turn (300 statements, 20 write tx, 15 session reads) and per tool call
  (100 statements, 10 write tx, 1 session read), and no statement once
  the turn's tail is over (a quiet period longer than every loop period,
  then a second one). Measured: 199–237 / 13–16 / 4–10 per turn, 79–81 /
  7.5–8.1 / 0 per call. It lives in its own package because linking every
  area into the `internal/application` tests changes them (the trust area
  gates `session.create`).

## What the statements per tool call are now (after, ~100)

| Source | Per call | Owner / requirement |
|---|---|---|
| homestore sync pass (`home_transcripts` read and upsert, `MAX(sequence)` of events, `file_snapshots`, conversation items since, fact events, `parentOf`) | ~60 | PERF-DMN-14 (homestore as a debounced consumer) |
| `sequences` read + increment (two per event and item) | ~19 | PERF-DMN-13 (in-memory counters behind the batched writer) |
| events + outbox inserts, delivered marks | ~22 | PERF-DMN-13 (batched writes) |
| `instruction_activations` (three readers per call) | 3 | PERF-DMN-10/15 (session state, workspace fact cache) |
| `turns` by id for command rules | 1 | PERF-DMN-11 (turn context) |

## Things the PRD did not list

- The idle pollers were more than the outbox and the marker: the
  scheduler read `schedules` every second, the session sockets listed a
  session's pending approvals and interactions every 2 s, the stall
  check listed the active sessions (and their turns) every 5 s, the
  skill watcher re-read the session and trust every tick. All are SQL
  free now; the guard keeps it so.
- The counting overlay did not count prepared statements; with
  PERF-DMN-01 it would have reported almost nothing. Fixed.
- Write transactions per call barely move with phase 0 (11.5 → 9.5):
  they are the durable event commits themselves, so the ≤ 2 target is
  entirely PERF-DMN-13.
- `homestore` is now the largest statement source (~60 % per call) and
  also the only source of database work right after a turn (its
  `writeJobState` and sync pass on the last events): PERF-DMN-14 matters
  more than the PRD's ordering suggests.
- The in-memory shared-cache SQLite the unit tests use takes table
  locks: a pool read of a table another connection is writing in an open
  transaction waits for it. Production (file, WAL) does not; tests that
  read through the pool inside a transaction must use a file database.
- `TestDispatcherIsolation` (p99 delivery latency of a lane) fails under
  `-race` at load ~60 on the base commit too: a load flake, not a
  regression of this stream.

## Learnings for PERF-DMN-10..17

- One generation counter per database with per-row writer marks
  (`rowcache.go`) was enough to make every cache rollback-safe without
  hooking the commit path; `SessionState` (PERF-DMN-10) can take over the
  session row with the same rule (reads in a transaction see SQLite).
- Every cache added here depends on the daemon being the only writer of
  its database (it is: the `<database>.lock` single-instance lock of `cmd/sxh-daemon`, and nothing else opens it). Raw SQL writes
  of the cached tables outside the repositories would bypass them; there
  are none (session deletion goes through `SessionRepo.DeleteTx`, which
  also drops the cascaded approvals, interactions and schedules).
- The `sequences` table is read and incremented inside each commit; an
  in-memory counter seeded at startup (single writer) removes two
  statements per event before any batching.
- `session.context` at ≤ 5 ms on long sessions needs the agent side:
  the prompt assembly (~2.4 ms, mostly the instructions context and the
  tool list) and the history-to-messages mapping (grows with the
  session) run at every call. PERF-DMN-12 (incremental mapped history)
  can key the mapped messages on what `VisibleTx` now knows (newest
  sequence, history generation); the prompt side needs change
  notifications from its sources (instructions, skills, MCP, settings)
  rather than a fingerprint.
