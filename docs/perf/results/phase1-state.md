# Phase 1, stream P1-STATE: session runtime state (results)

PRD: `docs/perf/prd-03-daemon-state.md` (PERF-DMN-10, -11, -12), with
PERF-GUARD-02. Study: `docs/perf/research/daemon.md`. Phase 0:
`docs/perf/results/phase0-dmn.md`. Branch `worktree-agent-p1-state`,
base `505d07e9`. Owner decision O-DMN-1 holds: every durable write stays
immediate; nothing here buffers or batches a write.

## How it was measured

- `scripts/perf/build-daemon.sh` builds the daemon with pprof and the
  counting SQL driver; `scripts/perf/daemonload` drives it with the stub
  provider. New flags: `-seedturns`/`-seedtools` (grow a session first),
  `-session` with `-dir` (reuse a stored session, followed from its
  latest event), `-ctxprobe N` (N `session.context` calls after each
  turn, p50/p90 and the daemon CPU per call).
- Runs: fresh session (3 turns of 20 `Read` 4 KB, 12 no-tool turns, the
  counting build), 300 items (seeded, 8 turns of 5 tools and 8 no-tool
  turns), 2,000 items (a stored fixture of 1,980 items, 8 turns of
  5 tools, 300 `session.context` calls). "Before" is `505d07e9`,
  "after" is this branch; they ran one after the other.
- The machine is shared (8 cores, load average 9–75 during the runs).
  A runtime trace (`go tool trace -pprof=sched`) shows the agent loop
  waiting 2.8 s of 6 s for a CPU: wall times (pre-request, gap) move
  in ~100 ms steps with the host's scheduler, not with the daemon (no
  cgroup throttling: `nr_throttled 0`). CPU, counts and the SQL guard
  are the primary evidence; wall times are given as ranges.

## Results against the PRD budgets

| Requirement | Metric | Before | After | PRD target | Status |
|---|---|---|---|---|---|
| DMN-12 | History mapping of an appended round, 2,000–4,000 items (benchmark) | 175–650 ms (`HistoryToMessages` from scratch) | 1.7–2.0 ms, 64 allocations (`MessageCache`, resumed) | flat in session length | met |
| DMN-12 | `session.context` at 2,000 items, daemon CPU per call | 252 ms | 38 ms | ≤ 5 ms (cached estimate) | −85 %; the rest is listed below |
| DMN-12 | `session.context` at 2,000 items, p50 / p90 | 297–380 ms / 521–904 ms | 15–18 ms / 95–174 ms | ≤ 5 ms | not met |
| DMN-12 | `session.context` at 300 items, CPU per call / p50 | 81 ms / 108 ms | 56 ms / 90 ms | ≤ 5 ms | not met |
| DMN-12 | `session.context` fresh session, CPU per call / p50 | 36 ms / 113 ms | 35 ms / 75 ms | ≤ 5 ms | not met |
| DMN-12 | Enter → first request at 2,000 items, p50 | 789 ms (p95 2.0 s) | 488 ms (p95 894 ms) | ≤ 80 ms | −38 %; not met |
| DMN-10/11 | Session rows worked out per tool call (sqlguard) | 23 | 2.2–5.2 over runs (guard: ≤ 8) | ≤ 1 SQL read | met for SQL (0 reads); 2 per call left (one per scope) plus listeners after a scope ends |
| DMN-10/11 | Settings snapshots worked out per tool call (sqlguard) | 47 | 2.3–2.7 over runs (guard: ≤ 8) | — | −95 % |
| DMN-11 | Session-row SQL reads per tool call (sqlguard) | 0 (phase 0 cache) | 0 | ≤ 1 | met (guarded) |
| all | Daemon CPU per 20-tool turn (fresh) | 3.1–4.9 s | 2.8–3.6 s | ≤ 20 ms per call | small change: homestore dominates (below) |
| all | SQL statements / write tx per 20-tool turn | 2,210–2,302 / 210–218 | 2,155–2,251 / 201–221 | ≤ 30 / ≤ 2 per call | unchanged: not this stream (homestore, PERF-DMN-13) |
| all | CPU per turn at 2,000 items (5 tools) | 5.3–7.6 s | 4.9–7.0 s | flat | homestore hashing is 45 % of it |
| all | Gap p50 / pre-request p50 (fresh, 300 items) | inside host noise | inside host noise | ≤ 30 / ≤ 50 ms | not measurable on this machine |

## What changed, per requirement

- **PERF-DMN-10 SessionState** (`internal/application/sessionstate.go`):
  one object per live session (bounded at 512, dropped with the session
  tree), reached by `Services.sessionState(id)`. It holds:
  - the mapped history (`agent.MessageCache`, below);
  - the instruction activations (`activatedPaths`), read once from
    SQLite and kept write-through by `activateInstructions`
    (`recordActivations` after the commit);
  - the session's current call scope (below), which carries the
    session row and the settings snapshots for the call.
  The session row itself stays in the phase 0 row cache
  (`internal/storage/sqlite/rowcache.go`); `DB.RowsGen()` exposes its
  generation. The settings snapshot is invalidated by
  `settingsModule.gen`, bumped on every path that changes what a snapshot
  answers: the settings poll when a file changed, `SettingsUpdate`, the
  frozen-settings hold and its release, trust writes
  (`WorkspaceTrustChanged`), `forget`. Edits take effect when they did
  before: a call reads them at its start, the next call sees a change.
- **PERF-DMN-11 call scope** (`sessionstate.go`, `loop.go`,
  `execution.go`, `sessions.go`, `settings.go`): `agent.Config.CallScope`
  installs a scope at each model call and each tool call
  (`withCallScope`), and it becomes the session's current one until the
  next call or the turn's end (`endCallScope` in `reportTurnEnd`). Every
  reader of the session during the call shares it, with or without the
  scope in its `ctx` (event listeners, helpers that build settings with
  `context.Background()`): `SessionGet` and `SettingsForSession` answer
  from it while `stateGen{rows, settings}` is the same, so a write is
  seen at once. `PreviewRequest` uses a local scope (`withLocalScope`)
  and does not disturb a running turn's. Notices, `BeforeModelCall`,
  `Before/AfterToolCall` and the hook modules (`internal/extensions/module`,
  `internal/modules/**`) keep their calls; the calls no longer reach
  SQLite or rebuild the snapshot. Counters: `ReadStateCounters()`.
- **PERF-DMN-12 incremental history** (`internal/runtime/agent/history.go`,
  `messagecache.go`, `mediastrip.go`): the history mapper is a resumable
  state machine (`historyMapper`: open assistant message, pending tool
  results, compaction and media-removal marks). `MessageCache.Map` keeps
  the keys of the items it mapped (id, seq, type, content) and the
  mappers' identity; an unchanged prefix resumes the state and maps only
  the appended items; any other change (rewind, compaction, fork,
  content rewrite, different mappers) maps from scratch. The result is a
  private copy (`slices.Clip`), so callers cannot change the cache. The
  loop (`loadView`) and `Preview` use the session's cache.
  `history.View` copies the items without work when there is no
  compaction.

## Tests

- `internal/runtime/agent`: `TestMessageCacheEqualsFullMapping` (40
  random histories × 120 steps: appends, rewinds, dropped ranges, content
  rewrites, mapper changes, caller mutation; cache == scratch at every
  step), `TestMessageCacheMapsOnlyAppended`, `BenchmarkMessageCache`.
- `internal/history`: `TestContextCachedEqualsFresh` extended: turns,
  rewind, a turn after the rewind, compaction, a turn after it, fork;
  configuration, settings, instructions, skill and MCP server changes; each
  step compares the cached `session.context` and request with a daemon
  state rebuilt from SQLite (`ForgetSessionStates`).
- `internal/application/sqlguard`: `TestSQLCountGuard` now also bounds
  the session rows and settings snapshots worked out per tool call (≤ 8
  each; 23 and 47 before).
- Package runs: `internal/application`, `internal/history`,
  `internal/storage/sqlite`, `internal/runtime/agent`,
  `internal/application/sqlguard` pass.

## Findings and what is left

- **homestore is the largest cost left in every run** (P1-WS):
  `homestore.(*Module).afterModel` SHA-256s the canonical JSON of the
  whole request after each model call (45 % of daemon CPU at 2,000
  items, 2 s of 4 s sampled); `syncPass` runs per durable event with a
  `SessionGet` and `PermissionMode` (now served by the call scope) and is
  the top SQL source. `usage.shapeOf`/`messageHash` hash the request
  again per call (6 %).
- **`session.context` ≤ 5 ms** needs the estimate cached in
  SessionState (the PRD's "cached estimate"): today each call still
  builds the system prompt, the tool registry (`RegistryForSession`,
  agent discovery with `EvalSymlinks`, workflows) and runs the notices
  through `PreviewRequest`. Caching the whole extensions view per call
  was tried and dropped: the view reads MCP pool state that changes
  without a generation (`internal/mcp`, not owned here), so a cached view
  could serve a stale skill list.
- **Pre-request ≤ 80 ms at 2,000 items** has the same remaining parts
  (assembly, registry, notices) plus homestore and the host's scheduler.
- Write transactions per call are unchanged by design (O-DMN-1).
