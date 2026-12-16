# Daemon runtime and storage: performance study (OWN-070)

Scope: the work `sxh-daemon` does during a session outside the wire
encoding: storage (SQLite), the agent loop, the application modules that
run per turn, call and event, extensions (skills, commands, workflows,
plugins), hooks, permissions, homestore (the Claude Code-shaped mirror),
background goroutines and timers. The wire (daemon↔TUI), TUI rendering
and start-up/attach are studied by other agents; causes seen here that
belong there are listed in §5.

All numbers come from a real daemon (this worktree, v0.1.95) driven by
`scripts/perf/daemonload` against a local OpenAI-compatible stub that
answers instantly (scripted tool calls, then a streamed answer), plus Go
benchmarks, CPU/heap profiles, SQL statement counters and `strace`.

**Measurement caveat.** The machine (8 cores) is shared with other
agents: the load average moved between 1 and 31 during the study. Wall
times (ms) are inflated by 1.5-4x under load and vary between runs;
statement, transaction, event and syscall **counts are exact and
reproducible**, and daemon CPU time (utime+stime from `/proc`) is the
reliable cost measure. `go tool pprof` under-samples on this host (the
profiles saw 21-42 % of the CPU `/proc` reported), so profile figures are
used as proportions, not absolute times.

## 1. Summary: what makes the daemon feel slow

Ranked by user-visible impact. "Gap" is the time from the end of a model
response that asked for a tool to the next provider request leaving the
daemon, for a `Read` of a 4 KB file: pure daemon overhead.

| # | Cause | Measured |
|---|---|---|
| 1 | **Per-tool-call overhead.** A trivial tool call costs the daemon hundreds of SQL statements, a dozen write transactions and thousands of `stat` calls. | 20-tool turn: gap p50 **200-700 ms**, **330-500 ms daemon CPU per tool call**, 11,083-11,471 SQL statements, 246-264 write tx, 41,600 `newfstatat`. 50-tool turn: **27,247 statements, 601 write tx, 21-28 s daemon CPU**, gap p50 400-500 ms. |
| 2 | **Session row re-read storm.** `Services.SessionGet` has no cache; `SettingsForSession` and the extensions view call it in loops (once per bundled skill). | **477 session reads in a trivial turn, ~400 per tool call** (20,234 in a 50-tool turn); `SessionRepo.GetTx` = **31-37 % of daemon CPU**. |
| 3 | **No prepared-statement reuse.** modernc.org/sqlite parses every statement on every call. | SQL parser (`yy_reduce` …) = **18-21 % of daemon CPU**; `SessionGet` 310 µs → **107 µs** prepared (-65 %). |
| 4 | **Per-model-call rebuilds** of system prompt, tool list, skills/workflows views, 68 notices, settings and trust; some read the whole history. | Pre-request (Enter → first request) **300-1,100 ms** on a fresh session (p50 ~500 ms), ~600-900 ms daemon CPU for a no-tool turn; `announce` 15-20 % and `assemble` 8-9 % of CPU. |
| 5 | **homestore mirror on every event and model call**: a `"*"` listener syncs the transcript after every durable event; every model call canonicalises and SHA-256-hashes the whole request. | 172 sync passes (≈2,000 statements) per 20-tool turn; homestore = **9-18 % of CPU**, `afterModel` hashing = **14 %** in a long session. |
| 6 | **Long sessions: O(history) work per turn and per call.** homestore re-hashes the whole request every model call; the whole visible history (with contents) is loaded and JSON-decoded at turn start; `restoredFilesNotice` reloads it **every model call**; task reminders read the last 2,000 items with contents; compaction lookup scans. | Large outputs: pre-request **0.4-1.0 s (turns 1-30) → 1.8-2.7 s (turns 80-120, 3.3-3.8 MB requests)**, CPU per turn 2.4 → 5.3 s. Small outputs: CPU per 3-tool turn **1.8 s → 5.5 s at 2,286 items**, homestore hashing 23 % of CPU. `VisibleTx` 2,000 items: 120-600 ms; `HistoryToMessages` 4,000 items: 260 ms. |
| 7 | **Hooks multiply the write path**: each hook run stores a conversation item and events, each event re-runs homestore. | 3 Pre + 3 Post hooks: +330 write tx and +4,355 statements per 20 tool calls; gap **+0.5-0.9 s per tool call**; ~+250 ms daemon CPU per tool call. |
| 8 | **Idle daemon is not idle.** Polling timers (outbox discovery every 50 ms, marker every 10 ms, watchers every 0.2-2 s). | **3.7-8.6 % of a core**, **22 SQL statements/s**, **~230 context switches/s** with one idle session. |
| 9 | Per-token streaming. | ~**230 µs daemon CPU per token** (5,000-token answer ≈ 1.1 s CPU); no database write per token. Low priority. |
| 10 | SQLite contention, fsyncs, memory, goroutines. | Not a bottleneck: 27 fsyncs per 20-tool turn (WAL checkpoints), no busy/lock errors; 121-124 goroutines steady (no leak per turn); RSS 65 MB → 115-139 MB with a 3.8 MB history; GC ≈ 10-12 % CPU in long sessions. |

The common thread: **the daemon recomputes everything from the database
and the file system at every step** (each tool call, each notice, each
event), and SQLite statements are expensive in this driver (parse +
pure-Go VM). Volume, not locking, is the problem.

Live gateway (`gpt-6-luna`), for scale: turn.started arrives ~100 ms
after `turn.submit`; first delta 15-19 s (model time, with ~2 tool calls);
daemon CPU 1.4-1.6 s per live turn. With a slow model the daemon's
seconds per turn are hidden in model latency; with a fast model, many
tool calls or a long session they are the lag.

## 2. Findings

Each finding: what happens, where, evidence, why it costs, fix, expected
gain, risk, verification.

### 2.1 Per-tool-call overhead (findings 2.2-2.5 and 2.7 are its parts)

**What.** Between a tool-call response and the next request the daemon:
runs `preToolUse`/`postToolUse`/`skillPaths`/`postToolBatch` hooks of the
extensions module (each builds the session's extensions view), checks
permissions (settings snapshot, trust lookups, command rules), executes
the tool, persists ~12 facts in their own transactions (checkpoint ×2,
message.created ×2, tool.execution.started/completed, agent.progress,
usage.recorded, …), runs the event listeners for each (homestore sync),
then rebuilds the request: `resolve`, `assemble` (registry, system prompt,
tools), `announce` (68 notices), BeforeModelCall hooks (usage, request
meta, prompt snapshot, mods, auto-compaction estimate, skill
effort/model).

**Evidence** (`daemonload -tools 20 -tokens 100 -outbytes 4000`, SQL
counting build, see §4):

```
# sql turn 2: total statements 11083, total ms 1919.5, tx begins 246
   8334  SELECT … FROM sessions WHERE id = ?            (session reads)
          4584  SessionGet < SettingsForSession < extensions sessionSettings
           339  SessionGet < SettingsForSession < PagesModule.settings
           172  PermissionMode < homestore.syncPass
           172  SessionGet < homestore.syncPass
           170  SessionGet < SettingsForSession < DesignModule.StoreDir
           169  SessionGet < WorkflowExtras < extensions withWorkflows
    434  SELECT … FROM workspace_trust WHERE path=?       (trust.Get → nearest → exact)
    193  UPDATE sequences … / SELECT last FROM sequences   (one per durable fact)
    172  homestore: home_transcripts, MAX(events.sequence), file_snapshots,
         conversation_items after item_seq (one set per durable event)
    151  INSERT INTO events / INSERT INTO outbox
    100  outbox discovery (dispatcher poll)
```

Per tool call: ~550 statements, ~12 write transactions, ~2,080
`newfstatat`, ~80 `openat`, ~300 `pread64`, ~290 `pwrite64` (strace,
one 20-tool turn minus start-up). Daemon CPU per 20-tool turn: 6.5-9 s
(load-dependent); 30-tool turn: 9.9 s CPU over 8.2 s wall, i.e. the
daemon is CPU-bound between tool calls.

**Fix.** The parts below; together they target **< 20 SQL statements, ≤ 2
write transactions and < 50 stats per tool call**, and a gap < 20 ms on an
idle machine.

**Verify.** `daemonload -tools 50` with the counting build: statements per
turn ≤ 1,000 (today 27,247), tx begins ≤ 110 (today 601); gap p50 < 30 ms;
CI guard: a Go test driving the application layer with the fake provider
that counts statements through a counting driver (§3.3).

### 2.2 Session row re-read storm (`Services.SessionGet`)

**Where.** `internal/application/sessions.go:276` `SessionGet` →
`SessionRepo.GetTx` (`internal/storage/sqlite/sessions.go:43`), no
cache. `SettingsForSession` (`internal/application/settings.go:573`) calls
it on every call, and the extensions module calls `sessionSettings`
(`internal/extensions/module/settings_policy.go:37`) repeatedly inside one
view: `withBundled` (`internal/extensions/module/bundled.go:157`) calls it
5 times plus once per bundled skill (`bundledskills.All()`: 15 + gated)
for `gateOn`. `view`/`viewFor` (`internal/extensions/module/module.go:653,
720`) is reached from `preToolUse`, `postToolUse`, `skillPaths`,
`postToolBatch`, `skillNotice`, `mcpInstructionsNotice`,
`unavailableMCPToolsNotice`, `alwaysLoadServers`, `filterDeferred` … so a
single tool call builds the view several times over. Dozens of other modules call
`SessionGet` for one field (`PermissionMode`, `ConfigRoot`,
`ReducedMode`, `RunTrust`, `activeOutputStyle`, …).

**Evidence.** 477 session reads in a no-tool turn; 8,334 in a 20-tool
turn; 20,234 in a 50-tool turn. CPU profiles: `SessionRepo.GetTx` 31 %
(40-turn run), 34 % (50-tool turn), 37 % (no-tool turns), of which
`scanSession` (JSON decode of config/metadata) ≈ 25 %. Benchmark
`BenchmarkSessionGet`: 310-500 µs/op, 69 allocs.

**Why.** Each read is a prepared+parsed statement, a pure-Go SQLite step
and two JSON decodes; done ~400 times per tool call.

**Fix (quick win).** A per-process session cache in `Services`
(or `SessionRepo`), keyed by id, holding the decoded `*session.Session`;
readers get a clone (maps copied). Invalidation: every write to `sessions`
goes through `SessionRepo` (`InsertTx`, `UpdateTx`, delete) in this
process (the daemon owns the database: `sxh.db.lock`); the repository
drops the entry on write and again after the transaction ends (commit or
rollback; `DB.WithTx` knows), so no reader caches a row read while a write
transaction is open. Then hoist `sessionSettings` out of the loops in
`withBundled`/`withBundledSkills` (one snapshot per view) and memoise the
extensions view per (session, settings generation, extension snapshot
key) rather than rebuilding it in every hook.

**Gain.** -30 to -35 % daemon CPU per tool call from the cache alone;
the loop hoist removes ~20 settings lookups per view.

**Risk.** Stale session state if a write path bypasses the repository
(raw SQL on `sessions` elsewhere: grep shows none outside
`internal/storage/sqlite`); callers that mutate the returned struct
(clone protects). No visible behaviour change.

**Verify.** Counting build: session reads per tool call ≤ 2 (today ~400);
`BenchmarkSessionGet` with the cache: < 2 µs.

### 2.3 Statement parsing on every call (no prepared statements)

**Where.** All repositories call `ExecContext`/`QueryContext` with SQL
text on `*sql.DB`/`*sql.Tx`; `internal/storage/sqlite/db.go` opens
`modernc.org/sqlite`, which prepares (parses and plans) and finalises a
statement per call. `database/sql` has no statement cache.

**Evidence.** CPU profile of a 40-turn run: `sqlite3RunParser` 21 %,
`yy_reduce` 18 % of daemon CPU; the idle profile: parse = 30 % of idle
CPU. `BenchmarkSessionGet` 309,854 ns/op vs `BenchmarkSessionGetPrepared`
107,309 ns/op (same row, prepared once): parsing is ~65 % of a point
read. `BenchmarkDurableEvent` (4 statements) 0.97-1.9 ms/event; ten events
in one transaction cost 0.85-0.95 ms each, so the write cost is statement
work, not commits or fsyncs.

**Fix (quick win).** A statement cache in `sqlite.DB`: `Runner`
implementations that keep `*sql.Stmt` per SQL text (bounded LRU, a few
hundred entries) and use `tx.StmtContext` inside transactions; or a
thin driver wrapper caching `driver.Stmt` per connection (the overlay in
§4 shows the shape). Repositories keep their SQL text.

**Gain.** -50 to -65 % per statement; on today's volume ≈ -20 % daemon
CPU, more for the idle poll.

**Risk.** Prepared statements pin schema: after a migration in-process
the cache must be flushed (migrations run before serving). Statement
count bounded by the LRU.

**Verify.** `BenchmarkSessionGet` ≈ `BenchmarkSessionGetPrepared`;
`BenchmarkDurableEvent` < 0.4 ms on an idle machine.

### 2.4 Per-model-call rebuilds (pre-request overhead)

**Where.** `agent.(*Loop).Run` (`internal/runtime/agent/loop.go:183`)
per iteration: `resolve` (model settings), `assemble`
(`loop.go:1349`: tool registry `builtin.RegistryForSession`, filters,
system prompt sections), `hooks.held`, `roundBoundary` (steer and
mid-turn queries), `beforeModel` (usage, request meta, prompt snapshot,
mods, `history.autoCompact` estimate, skill effort/model), `announce`
(`loop.go:1123`, 68 registered notices). Before the loop the session actor
runs turn-start hooks and `newLoop` builds the executor and registry
(`application.(*Services).startExecutionWith`).

Notable per-call costs inside:

- `history.restoredFilesNotice` (`internal/history/restore.go:41`) loads
  the **whole visible history with contents** (`VisibleTx`) on every
  model call, only to find whether a compaction item exists;
- `tasksModule.reminderCounts` (`internal/application/tasklist.go:442`)
  reads `type, content` of the last **2,000** items every model call;
- `latestCompaction` (`internal/history/forkagent.go:166`): `WHERE
  session_id=? AND type=? ORDER BY seq DESC LIMIT 1` uses
  `idx_items_session_seq` and filters `type` row by row: a full walk of
  the session's items when there is no compaction;
- `workflowsModule.named` (`internal/application/workflows.go:480`)
  re-discovers and re-parses workflow files (`workflow.Discover`,
  `ParseMeta`, `Builtins`) on each call: 7-8 % of CPU;
- `trust.(*Service).Get` (`internal/trust/trust.go:181`) walks the path
  upwards with `EvalSymlinks` and one SQL lookup per level: 434 lookups
  per 20-tool turn, 5-7 % of CPU;
- settings snapshots are re-validated with `stat` of every settings file
  (user, project, local, managed, `.claude` equivalents in every parent
  directory: 237 stats each of `~/.claude/settings.json` and
  `/etc/claude-code/managed-settings.json` in a 5-tool turn);
- `instructions` discovery (`CLAUDE.md` and rules in every parent) on
  each `userContext`/`nestedNotice`/`activateOnTouch`;
- `EvalSymlinks` of the same workspace paths: each ancestor directory is
  `lstat`-ed ~1,500 times per 5-tool turn.

**Evidence.** No-tool turns (`-tools 0 -tokens 20`, 40 turns):
pre-request 290-1,090 ms (p50 ≈ 500-600 ms), 640-880 ms daemon CPU per
turn, 716-891 statements per turn. Profile: `Loop.Run` 41 %,
`announce` 17 %, session actor `startTurnWith` 16 % (turn-start hooks 8 %,
`newLoop` 6 %), `assemble` 8 %, event listeners (homestore) 15-22 %.
Syscalls: 41,600 `newfstatat` (9,165 failing) and 1,869 `openat` per
20-tool turn vs 575 for the whole start-up.

**Fix.** (a) Quick: replace `restoredFilesNotice`'s `VisibleTx` with the
latest-compaction id query; add an index `conversation_items(session_id,
type, seq)` (migration) for type lookups; make the task reminder count
from `todo_list`/task rows or cache per session and update on append.
(b) A per-session **turn context** computed once per turn start (or on a
change notification) holding the settings snapshot, trust status,
instructions, extensions view, workflows list, registry and the static
system-prompt parts; invalidated by the settings poller, the skill/file
watchers and session writes (generation counters). (c) Cache
`workflow.Discover` per directory keyed by the directory's mtimes (the
skills scan already has a 3 s cache; workflows have none). (d) Cache
`trust.Get` per canonical path, invalidated on trust writes. (e)
Canonicalise workspace paths once per session.

**Gain.** Pre-request target < 30 ms on an idle machine (from ~300-600
ms), no-tool turn CPU < 50 ms (from 600-900 ms).

**Risk.** Claude Code parity of *when* changes are noticed: Claude Code
re-reads settings/skills between turns and on watcher events; the cache
must be invalidated by the same watchers (the skill watcher and the
settings poll already exist) so a file edited between two model calls is
still seen at the next call. Notices must stay byte-identical (golden
tests in `internal/runtime/agent/notice_*_test.go`).

**Verify.** `daemonload -tools 0`: pre_ms p50 < 30 ms and statements per
turn < 60; strace: `newfstatat` per tool call < 50.

### 2.5 homestore: a full sync after every event, a full hash every call

**Where.** `internal/homestore/module.go:119` registers `OnEvent("*",
m.onEvent)`; each durable event runs `syncSession → syncPass`
(`internal/homestore/transcript.go:583`): `SessionGet`, `loadState`,
`os.Stat` of the transcript, `gitBranch` (walks up to `.git`, reads
`HEAD`), `ConversationListWith` after the stored item seq,
`latestEvent` (`MAX(sequence)`), `factEvents`, `linkFileHistory`
(`file_snapshots` anti-join), `saveState` upsert, append to the JSONL
file. `afterModel` (`internal/homestore/requests.go:155`) builds the
Claude Code `api-request` records: for **every message of every request**
it builds a map, canonicalises it to JSON and SHA-256-hashes it
(`hashOf`, `canonical`), plus the tools shape (all schemas).

**Evidence.** 172 sync passes per 20-tool turn (= durable events);
`homestore.onEvent` 8-15 % of CPU; long session (3.4 MB history):
`afterModel` 14 %, `hashOf` 12.7 %, `canonical` 10.4 %, SHA-256 5 %.

**Fix.** Debounce/coalesce the sync per session (one pass per batch of
events, e.g. on `message.created`/turn end, or after 50-100 ms of quiet);
keep the state in memory instead of reloading it from
`home_transcripts`; cache the branch per workspace (watch `.git/HEAD`).
In `afterModel`, keep the per-message hashes of the previous request
(`rs.last`) and only hash new messages (the prefix is shared; compare by
item id or by pointer to the shared message list), and hash the tools
shape only when the tool list changes.

**Gain.** -10 to -18 % CPU in all sessions; the per-call O(history)
hashing goes to O(new messages).

**Risk.** The JSONL files are Claude Code-compatible artefacts
(`docs/cc-parity/`): contents and order must not change; only timing of
the write (batched) changes. Crash safety: a debounced sync must still
flush on turn end and shutdown.

**Verify.** Counting build: home_* statements per tool call ≤ 3;
profile: homestore < 2 % in the long-session run.

### 2.6 Long sessions: O(history) per turn and per call

**Where.** Turn start: `Loop.loadView` (`loop.go:1108`) →
`EventService.History` → `HistoryRepo.VisibleTx` (all non-rewound items
**with contents**) → `viewHistory` (compaction view) →
`HistoryToMessagesWith` (`internal/runtime/agent/history.go:56`), which
JSON-decodes every item and its result text. Per model call:
`restoredFilesNotice` (full `VisibleTx` again), the task reminder (2,000
items), homestore hashing (2.5), `autoCompact` estimate (`EstimateMessages`
over the request), provider JSON encoding of the whole request (expected),
and `PreviewRequest` users (`/context`, side queries, insights, hook
models) rebuild everything again. Within a turn the message list is kept
in memory and appended (good): the reload happens once per turn plus on
compaction/media-strip.

**Evidence.**

- Benchmarks (2 KB items): `VisibleTx` 500 items 34-82 ms, 2,000 items
  120-600 ms, 8,000 items 0.48-1.05 s (wall, load-dependent; 37 MB and
  96k allocations at 8,000); `HistoryToMessages` 800 items 78-85 ms,
  4,000 items 264-277 ms, 16,000 items 0.94-1.1 s (65 MB).
- Long run 1 (`-turns 300 -tools 3 -tokens 300 -outbytes 20000`):

  | turn | request KB | pre-request ms | tool gap p50 ms | daemon CPU ms/turn |
  |---:|---:|---:|---:|---:|
  | 1 | 118 | 1,189 | 797 | 2,410 |
  | 30 | 2,103 | 430 | 717 | 3,680 |
  | 50 | 3,450 | 2,693 | 2,100 | 6,360 |
  | 80 | 2,471 | 2,693 | 1,497 | 5,270 |
  | 120 | 3,799 | 2,695 | 1,192 | 5,190 |

  (Compaction ran at turn ~55; it failed later against the stub, which
  cannot summarise: turns after 125 are not comparable.)
- Long run 2 (`-turns 400 -tools 3 -tokens 60 -outbytes 600 -nocompact`,
  ~8.3 items per turn, stopped at turn 275):

  | turn | items (≈) | request KB | pre-request ms | tool gap p50 ms | daemon CPU ms/turn |
  |---:|---:|---:|---:|---:|---:|
  | 1 | 8 | 54 | 517 | 483 | 1,820 |
  | 50 | 415 | 207 | 621 | 699 | 2,710 |
  | 100 | 830 | 364 | 676 | 493 | 2,700 |
  | 150 | 1,245 | 521 | 622 | 989 | 4,120 |
  | 200 | 1,660 | 678 | 997 | 797 | 4,160 |
  | 275 | 2,286 | 913 | 1,094 | 1,204 | 5,500 |

  SQL statements per turn stay flat (2,284-2,434: the count is per step,
  not per item), but daemon CPU per turn grows 3x over 2,286 items: the
  growth is in-memory work over the whole request. Profile at turn 275:
  homestore `afterModel` **23 %** (`hashOf` 21 %) of daemon CPU, now above
  the session reads (18 %); `VisibleTx` 4.5 %, `restoredFilesNotice`
  3.8 %, GC 10.6 %. Write amplification in the same database: 2,286
  conversation items produced **9,129 events, 9,129 outbox rows (never
  pruned) and 2,280 checkpoints**.

**Fix.** (a) Keep a per-session in-memory **conversation cache** of
decoded items and the mapped provider messages, appended on
`CommitMessage` and invalidated on rewind/compaction/fork (events that
already exist); turn start then costs O(new items). (b) Never load full
contents for metadata questions: id/type/seq-only queries for
compaction, reminders and counts. (c) Store the decoded result text next
to the JSON (or a typed column) so mapping does not decode twice. (d) Let
`PreviewRequest` reuse the turn context and conversation cache.

**Gain.** Turn-start cost flat in the history length (target < 10 ms at
10,000 items); per-call work O(1) in history except the provider encoding.

**Risk.** Cache coherence with rewind/unrewind, compaction views,
`session.fork`, media stripping and mappers registered by modules; the
existing history tests (`internal/history`, `internal/runtime/agent`)
cover the views and must pass unchanged. Stored data is unchanged.

**Verify.** `BenchmarkVisibleHistory`/`BenchmarkHistoryToMessages` stay
as regression guards; a new benchmark "turn start at 10,000 items" < 10
ms; `daemonload` long run: pre_ms at turn 400 within 2x of turn 1.

### 2.7 Write amplification: one transaction per fact, plus hooks

**Where.** `EventService.Durable`/`Commit`/`CommitMessage`/`Checkpoint`
(`internal/application/events.go:105-165`): each call is its own
`WithTx` with `nextSequence` (UPDATE + SELECT on `sequences`,
`internal/storage/sqlite/conversation.go:84`), the event row, the outbox
row, then the dispatcher marks it delivered (`UPDATE outbox`, batched
every 10 ms). Checkpoints are written twice per iteration (`StageModel`
plus tool stages). Hooks (`internal/hooks`, extensions `preToolUse`/
`postToolUse`) store each run as a conversation item (`message.created`)
and `hook.executed`/`hook.progress` events.

**Evidence.** 20-tool turn: 151 events + 42 items + 42 checkpoints in 246
transactions. With 3 Pre + 3 Post command hooks: 594 transactions,
15,826 statements (vs 264 / 11,471), `message.created` 48 → 168,
`hook.executed` 120, `hook.progress` 160; gap +0.5-0.9 s per tool call.
The hook processes themselves are cheap in the profile (`runCommand`
4 %, `exec.Cmd.Start` 2 %); the cost is the persistence and the
listeners each stored fact triggers. fsyncs: 27 per 20-tool turn (WAL
checkpoints; `synchronous=NORMAL` does not fsync on commit), so
durability is not the cost.

**Fix.** (a) Group the facts of one step into one transaction (tool
started + checkpoint; tool completed + result item + checkpoint + usage)
with one `nextSequence` call for N events (`UPDATE … SET last = last + N
RETURNING last`, SQLite ≥ 3.35). (b) Drop the separate checkpoint rows
where the event already carries the state, or write checkpoints in the
same transaction. (c) Keep sequences in memory (the daemon is the only
writer) and persist them with the rows. (d) Hooks: keep the item and
event (parity: Claude Code records hook attachments) but write them with
the tool's own transaction.

**Gain.** Write transactions per tool call 12 → 2-3; statements per
durable fact 5 → ~2; with 2.3 ≈ -10 % CPU per tool call and lower
dispatcher/listener churn.

**Risk.** Event ordering and the outbox protocol (replay, cursors,
`docs/protocol.md`) must keep the same sequences and payloads; crash
recovery relies on checkpoints (`internal/runtime/agent/resume.go`).

**Verify.** Counting build: tx begins per tool call ≤ 3; hook runs add ≤ 1
transaction per tool call.

### 2.8 Idle CPU and wakeups

**Where.** `internal/events/dispatcher/dispatcher.go:52,57`: outbox
discovery every **50 ms** (`OutboxStore.PendingSessions`: a join with
`GROUP BY`, parsed each time) and the delivery marker ticking every
**10 ms** even with nothing to mark; `extensions/module/skills_watch.go`
resync every 1 s (calls `SessionGet` and `trust.Get` per session);
`hooks_files.go` 500 ms / 1 s / 200 ms; settings poll 1 s
(`application/settings.go:339`); MCP scope and events watchers 2 s;
session-socket check 2 s (`SessionGet`, approvals and interactions list
per session); scheduler tick (`schedules` query); stall loop.

**Evidence.** Idle daemon with one session after one turn: 22 statements
per second (301 outbox discoveries in 20 s, 53 session reads, 42 trust
lookups, 21 schedule queries, 11 approvals + 11 interactions lists);
**~228 context switches per second**; CPU 3.7 % (quiet host) to 8.6 %
(loaded host) of a core. Idle profile: outbox discovery 34 %, SQL parse
30 %, session sockets 9 %, skill watcher 7.5 %.

**Fix (quick win).** Make the dispatcher event-driven: `Commit` already
hands envelopes to the lane (`Handoff`) and calls `Wake`; poll the outbox
only as a fallback every 1-5 s. Stop the marker ticker when its queue is
empty (wake it on enqueue). Replace per-second resync polls with
fsnotify where available (watchers exist) and back off when idle. Cache
session/trust reads in the watchers (2.2).

**Gain.** Idle CPU < 0.3 %, wakeups < 10/s, statements < 1/s.

**Risk.** The outbox poll is the recovery path for events committed by a
crashed handoff: keep a slow poll and the start-up recovery
(`ResetDelivering`).

**Verify.** `daemonload -turns 1 -idle 60s`: idle CPU < 0.5 %; a test
with a counting driver asserting < 1 statement/s idle.

### 2.9 Per-token streaming

**Where.** `Loop.callProvider` (`loop.go:1509`): each delta becomes an
ephemeral `message.delta` (`EventService.Ephemeral`: a `map[string]any`
payload marshalled to JSON, bus publish to subscribers), rune counting
and a throttled `usage.estimated`. No database write per token.

**Evidence.** `-tools 0`: 100 tokens 510-720 ms CPU per turn; 5,000 tokens
1,620-1,850 ms → **≈ 230 µs CPU per token** (includes the provider's SSE
parse and the subscriber's socket write; the wire encoding is the wire
agent's area).

**Fix.** Typed delta struct with a hand-written encoder (no map, no
reflection); coalesce deltas into ~16-33 ms frames for subscribers (the
TUI renders at frame rate anyway: wire/TUI dependency).

**Gain.** -50 to -80 % per token. Low user impact today.

**Risk.** Wire protocol shape of `message.delta` (`docs/protocol.md`).

**Verify.** `daemonload -tools 0 -tokens 5000`: < 50 µs CPU per token.

### 2.10 SQLite configuration, contention, memory, goroutines

- **Pragmas** (`internal/storage/sqlite/db.go:85`): WAL,
  `synchronous=NORMAL`, `busy_timeout`, `_txlock=immediate`, pool of 8,
  plus a process-wide FIFO write gate. Appropriate. Indices cover the hot
  queries (`scripts/perf/explain`): every hot statement is an index
  `SEARCH`; exceptions: type lookups on `conversation_items` (no `(session_id,
  type, seq)` index) and the `ORDER BY seq DESC LIMIT 2000` reminder.
- **Contention.** No `database is locked`/busy retries in any run; the
  write gate serialises one session's writes. With many parallel
  subagents the write volume of 2.7 (not locking) will be the limit.
- **fsync.** 15 during start-up, 27 per 20-tool turn (WAL checkpoints).
- **Growth.** 12 MB database + 4.6 MB WAL and 21 MB of `projects/` JSONL
  after 120 turns with 20 KB outputs; `outbox` rows are never deleted
  (311 rows for 311 events): add a retention sweep for delivered rows.
- **Goroutines.** 121-124 steady; 86 of them are one goroutine per
  `OnEvent` registration (`application/seams.go:220`). No per-turn leak
  (an apparent +1/turn growth was the measurement's own pprof
  connections). Could be one dispatcher goroutine per event type.
- **Memory.** RSS 61-70 MB fresh, 115-139 MB with a 3.4-3.8 MB history;
  in-use Go heap only ~16 MB after 150 turns, but **~54 MB allocated per
  3-tool turn** (8.15 GB over ~150 turns of long run 2): homestore
  `hashOf`/`canonical` 27 %, extensions view 25 %, `withWorkflows` 13 %,
  `announce` 21 %; `HistoryToMessages` allocates 16 MB per turn at 4,000
  items; GC ≈ 10-12 % of CPU in the long run. The allocation churn is a
  symptom of 2.2-2.5: fixing those removes most of it.
- **Mutex/block profiles.** Contended-mutex delay is mostly the
  `database/sql` pool lock (`QueryContext` 21.5 %, `BeginTx` 4 % of 21 s
  over 20 minutes): many tiny concurrent queries fighting for the pool;
  it disappears with the statement volume. Block profile: idle selects
  only (no lock waits in storage).

### 2.11 Not measured here / owner decisions

- **Auto mode classifier**: each action the policy would ask about costs a
  classifier model round trip (Claude Code parity, `internal/permissions/
  automode.go`). With a live model that is seconds per such call. Caching
  verdicts for identical calls would change behaviour: owner decision.
- **Code Mode VM** (`internal/codemode`): not exercised by the default
  configuration; its 100 ms realm ticker runs only during a script.
- **MCP servers, plugins**: the runs had none; `alwaysLoadServers`,
  `mcpInstructionsNotice` and `unavailableMCPToolsNotice` still cost
  4-5 % each via the extensions view (2.2).

## 3. Structural causes and refactor options

### 3.1 What makes the daemon slow by construction

1. **Database as the only state.** Every module asks SQLite for the
   current session, history, settings-derived facts and trust at the
   moment it needs them; nothing is held in memory between calls. With a
   pure-Go SQLite where one point read costs 100-300 µs, "just read it"
   repeated hundreds of times per step dominates.
2. **Pull-based modules with no per-turn context.** Hooks
   (`agent.Hooks`: 68 notices, BeforeModelCall, Before/AfterToolCall …)
   each take `(ctx, sessionID)` and rebuild their inputs (session,
   settings snapshot, extensions view, trust, instructions). There is no
   shared object for "this session, this turn, this call" that is
   computed once and invalidated on change.
3. **Rebuild instead of append.** History is reloaded and re-mapped at
   each turn start, re-read by notices each call, and re-hashed by
   homestore each call; the request is assembled from scratch each
   iteration. Costs grow with session length.
4. **One transaction per fact, and listeners per fact.** The event-sourced
   write path (event + outbox + sequence per fact) plus a wildcard
   listener that resyncs a mirror after each fact multiplies writes and
   reads per step.
5. **Scanning instead of caching for files.** Settings, instructions,
   workflows and trust are recomputed by walking directories and
   `stat`-ing every candidate file, ~2,000 syscalls per tool call; only
   skills have a cache (3 s) and a watcher.
6. **Polling timers.** Delivery and watchers poll on short timers (10-50
   ms, 0.2-2 s) and each poll queries the database.

### 3.2 Redesign

- **Session runtime object (in-memory state, write-through).** One
  `SessionState` per live session owned by the session actor: the session
  row, the decoded conversation (items + mapped messages), sequences,
  settings snapshot, trust, instructions, extensions view, registry,
  static prompt parts, homestore state. Writes go through it (write-through
  to SQLite in batched transactions); readers in the daemon read it, not
  the database. Invalidation by generation counters bumped by the existing
  watchers (settings poll, skill watcher, hook file watcher, trust writes,
  plugin enable/disable, ConfigChange).
- **Turn/call context passed to hooks.** Extend `agent.TurnInfo` /
  `CallState` with that state (or accessors on it) so notices and hooks
  stop calling `SessionGet`/`SettingsForSession`; keep the hook signatures
  source-compatible by adding the context to `ctx` first, then migrate
  modules one by one.
- **Incremental history.** Append-only message list per session (already
  kept within a turn), rebuilt only on rewind/compaction/fork; homestore
  hashes only appended messages.
- **Batched durable writes.** A per-session write buffer flushed at step
  boundaries (after a tool result, before a model call, at turn end) in
  one transaction, with sequences allocated in memory; ephemeral events
  stay ephemeral. Same events, same sequence order, fewer transactions.
- **Prepared statements everywhere** (statement cache in `sqlite.DB`).
- **Event-driven delivery and watchers**; homestore as a debounced
  consumer, not a synchronous per-event sync.

### 3.3 What it touches and how to do it incrementally

| Step | Packages | Size (rough) | Guard |
|---|---|---|---|
| 1. Statement cache | `internal/storage/sqlite` (db.go, Runner) | S (200-400 lines) | existing storage tests; `BenchmarkSessionGet` |
| 2. Session cache + loop hoists in extensions | `internal/application` (sessions.go), `internal/storage/sqlite` (sessions.go, db.go), `internal/extensions/module` (bundled.go, settings_policy.go) | S-M | application/extensions tests; counting test (below) |
| 3. Dispatcher event-driven, marker idle | `internal/events/dispatcher` | S | dispatcher tests, `tests/tui` replay scenarios |
| 4. Metadata queries instead of full history (restoredFilesNotice, task reminder, compaction lookup) + index migration | `internal/history`, `internal/application` (tasklist.go), `internal/storage/sqlite/migrations` | S | history tests; notice golden tests |
| 5. homestore debounce + incremental hashing | `internal/homestore` | M (500-800) | homestore tests comparing JSONL output byte for byte |
| 6. Caches for workflows, trust, instructions, settings validation | `internal/application`, `internal/trust`, `internal/instructions`, `internal/settings`, `internal/workflow` | M | parity tests for when edits are noticed |
| 7. Batched durable writes, in-memory sequences | `internal/application` (events.go and callers), `internal/storage/sqlite` (events.go, conversation.go), `internal/runtime/agent` (checkpoints) | L (1-2k) | protocol replay tests, crash/resume tests |
| 8. SessionState object + turn context for hooks; incremental conversation cache | `internal/application`, `internal/runtime/agent`, every module implementing hooks (~30 files) | L-XL (3-5k, mostly mechanical) | full suite; `daemonload` budgets |

Order: 1-4 are quick wins with no interface change (expected ≥ 60 %
less daemon CPU per tool call together); 5-6 are local; 7-8 are the
refactor proper, done module by module behind the existing tests.

A permanent guard for every step: a Go test in `internal/application`
(fake provider, in-process daemon services) that runs a 20-tool turn
through a counting `database/sql` driver (the overlay in
`scripts/perf` shows the wrapper) and asserts budgets: statements per
tool call, write transactions per tool call, session reads per tool call.
Counts are deterministic, so the test is stable in CI, unlike timings.

### 3.4 What must not change

- Claude Code parity of everything the model and the user see: system
  prompt and notice texts and order, tool results, hook semantics (hooks
  still run per call, in order, with the same inputs), auto-mode
  behaviour, when settings/skill/CLAUDE.md edits take effect (at the next
  call at the latest), homestore JSONL contents (`docs/cc-parity/`,
  `docs/differences-from-cc.md`).
- Stored data: existing databases must open; schema changes only by
  forward migrations (new index; optional outbox retention); event
  payloads, sequences and replay semantics of the protocol unchanged.
- Crash safety: a fact acknowledged to clients is durable; resume after a
  crash mid-turn still works (batching must flush before anything is sent
  to clients or the provider).

## 4. Quick wins vs larger projects; dependencies

**Quick wins** (days, no visible change):

1. Session cache + `sessionSettings` hoist in `withBundled` (2.2):
   ≈ -30 % CPU per tool call.
2. Statement cache (2.3): ≈ -20 % CPU overall, -30 % idle.
3. `restoredFilesNotice` and the task reminder stop reading contents;
   `(session_id, type, seq)` index (2.4a, 2.6b).
4. Dispatcher discovery 50 ms → event-driven with a 2 s fallback; idle
   marker (2.8): idle CPU and wakeups ≈ -90 %.
5. Cache `workflow.Discover` and `trust.Get` (2.4c-d).

**Larger projects**: homestore debounce and incremental hashing (2.5),
batched writes (2.7), the session runtime object / turn context and the
conversation cache (3.2).

**Dependencies on the other areas**

- *Wire*: `message.delta` per token and the subscriber fan-out (2.9);
  delta coalescing must be agreed with the TUI's frame pacing.
- *TUI*: the TUI's own polling of daemon methods (session-socket
  registry status, approvals/interactions lists every 2 s) adds daemon
  queries; caching on the daemon side (2.2) covers them.
- *Start-up*: the first turn after start overlaps start-up background
  work (shell snapshot, skill scans, plugin and MCP setup); the start-up
  study should report it; daemon health took 0.4-5.2 s here under load.

## 5. How to reproduce

Builds (scratch directory `$S`, nothing in the repository changes):

```sh
# a daemon with net/http/pprof on $SXH_PERF_PPROF (overlay, no source change)
cat > $S/zz_pprof.go <<'EOF'
package main
import ("net/http"; _ "net/http/pprof"; "os"; "runtime")
func init() {
	if a := os.Getenv("SXH_PERF_PPROF"); a != "" {
		runtime.SetMutexProfileFraction(5); runtime.SetBlockProfileRate(100000)
		go func() { _ = http.ListenAndServe(a, nil) }()
	}
}
EOF
printf '{"Replace":{"%s/cmd/sxh-daemon/zz_pprof.go":"%s/zz_pprof.go"}}' "$PWD" "$S" > $S/overlay.json
GOFLAGS=-buildvcs=false go build -overlay $S/overlay.json -o $S/sxh-daemon ./cmd/sxh-daemon
go build -o $S/daemonload ./scripts/perf/daemonload
```

The SQL-counting build adds a second overlay file in
`internal/storage/sqlite` that registers a `database/sql` driver
wrapping `modernc.org/sqlite` (counts and times each statement, records
the first three application callers, serves `/debug/sqlcount[?reset=1]`)
and a copy of `db.go` opening `"sqlite-count"` instead of `"sqlite"`;
`daemonload -pprof` prints its per-turn totals and the last turn's table.

Runs (`daemonload` starts the daemon with a private home, an
OpenAI-compatible stub provider and permissions allowing all tools):

```sh
# per-tool-call overhead: 20 / 50 tool calls in one turn
$S/daemonload -daemon $S/sxh-daemon -turns 2 -tools 20 -tokens 100 -outbytes 4000 -pprof 127.0.0.1:16061
$S/daemonload -daemon $S/sxh-daemon -turns 1 -tools 50 -tokens 100 -outbytes 4000 -pprof 127.0.0.1:16061
# pre-request overhead: no-tool turns
$S/daemonload -daemon $S/sxh-daemon -turns 40 -tools 0 -tokens 20 -every 10
# per-token cost: compare
$S/daemonload -daemon $S/sxh-daemon -turns 4 -tools 0 -tokens 100
$S/daemonload -daemon $S/sxh-daemon -turns 4 -tools 0 -tokens 5000
# hooks: 3 PreToolUse + 3 PostToolUse command hooks
$S/daemonload -daemon $S/sxh-daemon -turns 1 -tools 20 -tokens 50 -hooks 3
# long session without compaction, then 60 s idle
$S/daemonload -daemon $S/sxh-daemon -turns 400 -tools 3 -tokens 60 -outbytes 600 -nocompact -every 25 -idle 60s
# live gateway (time to turn.started and first delta)
$S/daemonload -daemon $S/sxh-daemon -turns 3 -live http://localhost:4000/v1
# syscalls (strace follows only children here: ptrace_scope=1)
$S/daemonload -daemon $S/sxh-daemon -turns 1 -tools 20 \
  -wrap "strace -f --seccomp-bpf -c -e trace=newfstatat,openat,fsync,fdatasync,execve,clone,clone3,pwrite64,pread64 -o $S/st.txt"
# profiles while a run is going
curl -o $S/cpu.pprof "http://127.0.0.1:16061/debug/pprof/profile?seconds=30"
go tool pprof -top -cum $S/sxh-daemon $S/cpu.pprof
```

Benchmarks and query plans (run only with `-bench`; no CI cost):

```sh
go test ./internal/storage/sqlite -run '^$' -bench . -benchmem
go test ./internal/runtime/agent -run '^$' -bench HistoryToMessages -benchmem
go run ./scripts/perf/explain <data dir>/sxh.db
```

Output columns of `daemonload`: `pre_ms` (turn.submit → first provider
request), `tool_gap_p50_ms`/`max` (tool-call response end → next request),
`tail_ms` (final answer end → turn.completed), `req_kb_last` (size of the
last request body), `cpu_ms` (daemon utime+stime during the turn), `rss_mb`,
`goroutines` (pprof build).

Suggested budgets for the PRDs (idle 8-core machine, fake/stub provider):
pre-request p50 < 30 ms; tool gap p50 < 20 ms; < 20 statements and ≤ 3
write transactions per tool call; < 60 statements for a no-tool turn;
idle < 0.5 % CPU, < 1 statement/s, < 10 wakeups/s; turn start at 10,000
items < 10 ms; per-token < 50 µs CPU.
