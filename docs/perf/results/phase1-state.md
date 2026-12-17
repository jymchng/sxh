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

## Second pass (P1-STATE2, 2026-12-16)

Measured in process (`daemontest`, fake provider), CPU from
`getrusage` per operation, `SXH_PROMPT_STATE_VERIFY=0` (the test
binary otherwise checks every cache hit against a fresh build). Wall
times are ranges at load average 1.7–16 on the shared 8-core host.

| Measure (2,000 items) | First pass | Second pass | Budget |
|---|---|---|---|
| `session.context` CPU per call | 35.9 ms (1.85 MB, 3,769 allocs) | 4.4 ms before P1-WS's fact cache, **2.1 ms** after (83 KB, 857 allocs) | ≤ 5 ms |
| `session.context` at 300 items | 28.8 ms | **2.1 ms** (98 KB, 926 allocs) | |
| Enter → first request, wall | 44 ms (homestore excluded) | **35–41 ms** (homestore included) | ≤ 80 ms |
| Turn CPU, whole daemon, one-word turn | 94 ms | 65 ms (300 items), 86 ms (2,000) | |
| Session rows worked out per tool call | 2.2–5.2 | **0.0–0.15** | guard ≤ 1 (was 8) |
| Settings snapshots per tool call | 2.3–2.7 | **2.0–2.2** | guard ≤ 3 (was 8) |

Benchmarks: `go test ./internal/history -run '^$' -bench
'SessionContext|FirstRequest' -benchtime 300x` (`context_bench_test.go`).

### PERF-DMN-10: request preview and context report in SessionState

- `internal/application/promptstate.go`: the request preview
  (`PreviewRequest`: system prompt, tools, user context, messages) and
  the `session.context` report are kept in the session's SessionState
  under a key of every input's generation: `DB.RowsGen` and the settings
  generation, a prompt generation bumped by every in-memory input that
  has no generation of its own (`BumpPromptState`: held skills, session
  hooks, deferred MCP tool set, plugin agents, load tracking, the pages
  address, mod changes), the session's instruction activations, the
  session's last event and item sequence (one SQL read), the date, the
  daemon's environment, the extensions module's input (its snapshot's
  content fingerprint and the MCP pool's new change counter
  `mcp.Pool.Generation`, bumped on connect, disconnect, tool and
  resource list changes, auth state), and the file inputs. A session with
  a mod loaded is never cached (mods may change the request at any
  time). A value is stored only if the key did not change while it was
  built.
- **The file-input seam** is `Services.fileInputs`: the answers
  themselves (the user context of the next call, the named workflows,
  the workspace's trust), not a generation. With P1-WS's fact cache the
  instruction files are cached answers, and this part now costs about
  0.7 ms of the 2.1 ms. It was not replaced by `facts.Generation()`
  alone: the generation does not move for an answer the cache cannot
  watch (a relative path, another file system, the watch limit) and
  workflow discovery does not go through the cache, so a key of the
  generation only could serve a stale prompt there. The switch needs
  `facts` to count the answers it could not cache (one counter next to
  the generation) and workflow discovery to read through `facts.Cached`;
  the seam is that one function.
- Verification: under `go test` every cache hit is compared with a fresh
  build and a mismatch under an unchanged key panics
  (`PromptStateMismatch`); it found the environment input
  (`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`, `TestL3CompactEnvironment`).
- Turn path: the loop's own assembly is not cached (each model call
  builds its request); Enter → first request is within budget, and the
  turn's remaining CPU is the homestore listener (see findings).

### PERF-DMN-11: session state for every reader

- `SessionGet` of a live session answers from `SessionState.row`, kept
  under `DB.RowsGen` (every write of a session row changes it), for every
  reader: hooks, notices, event listeners, watchers. Exact: the copy is
  what the row cache would return.
- Event listeners read through the session's call scope
  (`listenerScope`: the running call's, else the call that ran last)
  instead of whichever scope is current when they run, so their work no
  longer depends on timing. The settings snapshot stays one per call
  scope (two per tool call: the tool call's and the next model call's):
  its inputs include the plugin base (enabled plugins' settings files,
  read from disk without a generation), so a snapshot shared across
  calls could miss an edit that today takes effect at the next call.
- Guard budgets (`TestSQLCountGuard`): 1 row and 3 snapshots per tool
  call (8 and 8 before).

### PERF-WIRE-11 follow-up: records attached at commit

- Turn records (`turn.started`, `turn.queued`, status changes and
  endings) and approval records (`permission.requested`) are attached
  where they are committed (`Event.WithRecord`); `withRecord`
  (`internal/server/records.go`) uses them and reads by id only when an
  event carries none (`server.RecordReads` counts those reads).
- Permission decisions and resolutions hand their envelopes to the
  dispatcher instead of waking its outbox scan, which could deliver an
  event before the turn's own hand-off and without its record.
- `TestEventsCarryRecordsInline` compares the inline turn and approval
  byte for byte with `turn.get` and `permission.get` and asserts no
  fallback read (30 runs passed).

### Other changes

- `internal/usage`: a request's cache-diagnosis shape reuses the hashes
  of the system prompt, the tool list and every message it repeats from
  the session's previous request (`shapeAfter`; equality test
  `TestShapeReusesHashes`).
- Per-call file-system questions answered from the fact cache:
  `memoryFileHook`, `isGitRepo`/`isGitWorktree`, `memory.Store.resolve`,
  `extensions.GitRoot`/`MainCheckout`, the plan file (`interactions`).
  Follow-up (P1-CIFIX): `memoryFileHook`'s `EvalSymlinks` of the
  call's path missed the cache at every Write and Edit (the atomic
  write renames a temp file over the entry, which drops the answer):
  ~7.5 `lstat` per write, 77 seam calls for a turn of 20 tool calls
  against PERF-GUARD-09's 6. Read, Write and Edit now report the file
  they touched (`tools.Result.Real`, `workspace.Location.Real`) and the
  hook asks only for other tools: 2 seam calls for that turn (the
  global state file), 0 per tool call.

### Tests (second pass)

- `TestContextCachedEqualsFresh` (history) also compares the cached
  request with a fresh one and asserts cache hits, after trust,
  agents, workflows, permission mode and model changes.
- `TestPreviewCachedEqualsFresh` (extensions module): settings, skills,
  MCP server connected, tool list changed, disabled and enabled again,
  plugin enabled and disabled, trust withdrawn and given back.
- `TestShapeReusesHashes` (usage), `TestEventsCarryRecordsInline`
  (server), `TestSQLCountGuard` (budgets above).

### Findings (second pass)

- **homestore is still about a third of a turn's CPU** in
  `BenchmarkFirstRequest` (`onEvent` 2.1 s of 6.5 s sampled:
  `mirrorSession` → `writeSessionMeta` → `withViews` 0.95 s, `syncPass`
  0.66 s), more than the 5 % measured by P1-WS under the load driver.
- `builtin.RegisterMonitorPromptSuffix` is process-global: in a test
  binary that starts several daemons, every Monitor description asks
  every daemon's push module (and the other daemons' databases).
  Harmless in production (one daemon), noisy in counting tests.

### Flake fix (CTXFLAKE, 2026-12-17)

`TestContextCachedEqualsFresh` failed in about a third of the runs
(2 of 6 on 66af8c89, one of each of the first two causes below; with
the first fix alone, the second still failed 4 of 32 runs). No cause
was an input the cache key missed:

- **"cached … differs from a fresh one", skill `source` `project`
  then missing** (at "workspace untrusted" or "in a fork"): the
  extensions module kept the workspace snapshot read under the old
  trust decision for `snapshotTTL` (3 s) after `workspace.trust.set`.
  The key was exact (the snapshot's fingerprint includes `trusted`),
  but the cached and the fresh read straddled the snapshot's expiry;
  a user saw the project's skills, hooks and MCP servers of a
  withdrawn trust (and `session.context` reporting them) for up to
  3 s. `WorkspaceTrustChanged` now tells trust observers
  (`RegisterTrustObserver`); the extensions module drops its
  snapshots at once, and a load that spans a drop is returned but not
  kept. Test: `TestTrustDecisionReachesExtensionsAtOnce` (extensions
  module).
- **"the second read built the request again (no hit)"** (early
  steps): the scheduler's first tick prunes ended schedules, and
  `PruneEndedTx` marked a schedules write, which changed `RowsGen`, a
  key of every session's preview: every session rebuilt its preview
  and report then, and hourly. Ended schedules are in no cached value
  (the due cache covers live ones), so the prune no longer marks a
  write. Test: `TestSchedulePruneKeepsRowsGen` (sqlite).
- **"no hit" at "skill added" or "MCP server added"** (under `-race`:
  2 of 40 runs at the MCP step, 1 of 12 at the skill step, after the
  two fixes above): the skill watcher applies a new skill folder after
  its resync and 300 ms debounce, and its apply drops the held folders
  (`dropHeld`), which bumps the prompt generation, a key of every
  session's preview: the apply landed between the two reads of the
  skill step's check or of the next one, the MCP step (logged: the
  workspace is not trusted there, so `.mcp.json` does not join the
  view and the snapshot's fingerprint stayed the same across the MCP
  poll's reload). The key was right to change; the test claimed the
  skill counts at the very next call. It now waits for the apply
  (`extensions.reloaded` `files_changed`) before comparing, as it
  waits for the settings poll.

After: 40 of 40 runs pass, with and without `-race`, while other
agents' test suites loaded the machine.
