# Phase 1, stream P1-WS: homestore, workspace facts, retention (results)

PRDs: `docs/perf/prd-03-daemon-state.md` §4 (PERF-DMN-14..17, owner
decision O-DMN-1: writes stay immediate, no debounce) and
`docs/perf/prd-06-perf-guards.md` (PERF-GUARD-09). Study:
`docs/perf/research/daemon.md`. Branch `worktree-agent-p1-ws`; "before"
is `505d07e9` (phase 1 start), "after" is this branch with origin/dev
merged (P1-BOOT, P1-WIRE).

## How it was measured

- `scripts/perf/build-daemon.sh` builds (pprof, counting SQL driver);
  `scripts/perf/daemonload` drives the daemon with the stub provider:
  2 turns of 20 `Read` calls (SQL counts on the counting build, the
  second turn reported), the same with `-hooks 3` (3 PreToolUse + 3
  PostToolUse command hooks per call), no-tool turns, and a long session
  of 52 turns of 20 calls without compaction (2,600 items) with a 25 s
  CPU profile at turn 46.
- File-system calls: `strace -f -e trace=%file,getdents64` around the
  daemon (2 turns × 20 calls minus 2 no-tool turns, / 40), and a
  measurement build whose `-overlay` hooks `os.Stat`/`os.Lstat`/`os.Open`
  and records the callers (`/debug/fsstacks`).
- Per tool call = (20-call turn − no-tool turn) / 20. The machine is a
  shared 8-core host (load 10–30 during the runs): wall times are given
  for completeness; counts and CPU are the evidence.

## Results against the PRD

| Requirement | Metric | Before | After | Target | Status |
|---|---|---|---|---|---|
| DMN-14 | homestore SQL statements per tool call | 41.5 (924 per 20-call turn) | 3.7 (121 per turn: the new items' read, the state row, the file deltas) | near zero beyond what it must write | met: what is left is the write itself |
| DMN-14 | same, with 3+3 hooks per call | 113.6 (2,366 per turn) | 11.7 (280 per turn: one item read and one state row per hook row written) | — | met |
| DMN-14 | all SQL statements per 20-call turn | 2,235 (207 tx) | 1,410 (197 tx) | ≤ 30 per call (PRD-03 overall) | −37 %; the rest is P1-STATE's (events, sequences, outbox) |
| DMN-14 | all SQL per 20-call turn with hooks | 5,362 | 3,377 | — | −37 % |
| DMN-14 | `homestore.afterModel` share of daemon CPU, long session (turn 46, ~2,300 items) | 46.5 % (whole-request canonical JSON + SHA-256 per model call) | 3.3 % (only new messages hashed; digest built from the kept hashes) | — | met |
| DMN-14 | all homestore (event passes + request records), same profile | ~50 % | ~5 % | — | met |
| DMN-14 | daemon CPU per turn, long session turns 45–52 | 13.3–22.1 s (≈ 660–1,100 ms per call) | 4.5–6.4 s (≈ 225–320 ms per call) | ≤ 20 ms per call (PRD-03 overall) | −65…−77 %; the top item left is `usage.shapeOf`/`messageHash` (17 %, not P1-WS) |
| DMN-14 | turn wall time, long session turns 50–52 | 22–31 s | 3.4–3.6 s | — | |
| DMN-14 | JSONL output | — | byte-identical to a full pass after every event (golden test, ids aside) | identical | met |
| DMN-15 | file-system syscalls per tool call (strace) | ~868 | ~108 measured; ~113 as committed (see below) | no per-request walks | −87 % |
| DMN-15 | Go `os` stat/lstat/open per 20-call turn (fs hook) | 12,257 | ~2,270 (35-call window scaled) | — | −81 % |
| DMN-15 / GUARD-09 | stat/open through the fact-cache seam per tool call / per attach / per turn | (no seam: instructions, settings, trust walked every request) | 0 / 0 (≤ 3: a late re-read of the global state file may land in the attach window) / ≤ 6 (guarded) | — | met |
| DMN-16 | delivered outbox rows kept | all, forever (1 per event) | 0 (removed at delivery; the delivered count is derived) | pruned | met |
| DMN-16 | checkpoint rows per turn | all stages, forever (42 per 20-call turn) | ≤ 17 per turn while it runs, the newest and `turn_limit` kept | bounded | met |
| DMN-16 | outbox statements per 20-call turn | 149 UPDATE | 148 DELETE (no extra statement) | — | |
| DMN-17 | homestore statements per hook run | ~12.0 ((2,366 − 924) / 120) | ~1.3 ((280 − 121) / 120: the hook row it must write) | no resync per fact | met |
| DMN-17 | hook-turn daemon CPU (20 calls, 120 hook runs) | 4.1–4.4 s | 3.5–4.0 s | — | the rest is hook processes and P1-STATE's write path |

## What changed

### PERF-DMN-14 homestore (writes stay immediate, O-DMN-1)

- **Write marks** (`internal/storage/sqlite/marks.go`): every conversation
  item, durable event and file snapshot raises an in-memory per-session
  mark at write time (and at the end of its transaction); a database
  reset or a mark table overflow bumps an epoch. A homestore pass reads
  the marks first and runs only the queries whose marks moved: the items
  after its last one, the fact events after its last one, the file
  history links when a snapshot was taken. A pass after an event that
  wrote nothing for the transcript costs no statement.
- **State row in memory** (`internal/homestore/view.go`): the
  `home_transcripts` row is kept in memory and written only when it
  changes; the parent row of the next item, the tool names of earlier
  calls, are remembered from the pass that wrote them.
- **Request records** (`requests.go`): the messages the previous request
  had at the same places keep their hashes; only appended or changed
  messages are serialized and hashed; the request digest is assembled
  from the kept hashes (same bytes as the canonical JSON it replaced);
  the shape hash and the system prompt snapshot hash are kept while the
  system texts and tools are the same.
- **Golden test** (`TestTranscriptMatchesFullSync`): a reference view in
  the same daemon runs the old full pass (every query, every hash) from
  the same database state under the write gate with a frozen clock, and
  writes `<id>.jsonl.ref`; the files are compared byte for byte (random
  row/request ids normalized) over tool calls, file edits, hooks, a
  queued prompt, a rename, a compaction, a rewind, a fork, a removed
  transcript and a deleted session. Mutating the incremental path (for
  example treating every message as unchanged) fails it.

### PERF-DMN-15 workspace fact cache (`internal/workspace/facts`)

- `facts.FS` is the seam (Stat, Lstat, ReadFile, ReadDir, EvalSymlinks);
  `facts.OS` counts the calls that reach the file system
  (`facts.ReadCounts`); `facts.Cached` is the process cache.
- **Exact invalidation, not a poll.** On Linux the cache watches with
  inotify every folder an answer depends on (each component of the path,
  links followed) and the file or folder named itself; before every
  answer it drains the watch queue without waiting. The kernel queues an
  event inside the system call that changes an entry, so a change made
  before a question is asked is seen by that question, as when the
  question went to the file system. Edits, creations, removals, renames
  (of the file or of any folder above it), changed links, edits of a
  link's target, edits through another hard link, mode changes and
  folder modification times are covered by
  `TestCacheSeesEveryChangeAtOnce` (each kind checked against the file
  system right after the change; mutation-tested).
- Where it cannot watch it asks the file system every time, as before:
  other systems than Linux, file systems inotify does not report for
  (remote, FUSE: only known local file system types are watched), the
  watch limit, relative paths, devices.
- A miss costs about one lstat plus the operation: the walk of a
  folder is itself a cached fact, and a change during the walk is found
  in a change log instead of walking twice.
- Routed through it: instruction discovery (CLAUDE.md, AGENTS.md, rules,
  imports, nested instructions on touch, the repository layout),
  settings files and managed drop-ins (`settings.probe`,
  `ManagedDropIns`), trust (`Canonical`, repository root, the global
  state file), the network settings env files (`netx`), the transcript's
  git branch (homestore), the shell search
  (`shellenv`: PATH lookup and candidates) and the auto-memory roots.
- homestore's check that the transcript still exists stays a plain
  `os.Stat` per pass: through the cache it saved about 5 calls per tool
  call (the 108 measured above), but the file changes with every append
  of its own, so the count depended on how passes interleave with
  appends, which would make the seam budget nondeterministic.
- **API for P1-STATE** (SessionState): `facts.Cached` (an `FS`),
  `facts.Default().Generation()` / `facts.Generation()`: a counter that
  changes whenever a cached answer is dropped; a value derived from
  cached answers (an instruction bundle, a settings snapshot) may be
  kept while the generation is unchanged (read after a queue drain, so
  it is exact). `facts.ReadCounts()` for budgets.

### PERF-DMN-16 retention

- Migration `0057_outbox_prune_delivered.sql` deletes delivered outbox
  rows; `MarkDelivered` deletes the row instead of updating it (same
  number of statements). `Stats().Delivered` is derived: every event is
  enqueued with exactly one outbox row, so delivered = events − outbox
  rows (same values as before; a deleted session's count goes with its
  events as its rows did).
- Migration `0058_checkpoint_retention.sql` keeps, per turn, the newest
  checkpoint and every `turn_limit` one (the only stage read back:
  resume of a turn stopped at its limit); `CheckpointRepo.SaveTx` prunes
  the same way every 16th save of a turn (≤ 17 rows per running turn).
- Replay/gap semantics read events, not delivered outbox rows: pending
  rows and their order are unchanged (`TestOutboxDeliveredRowsArePruned`,
  `TestOutboxRetentionMigration`, `TestCheckpointsAreBounded`; dispatcher,
  replay and history (rewind) packages pass).

### PERF-DMN-17 hook write path

A hook run stores what it stored (its item and events, immediately).
The homestore pass each of its events triggers now finds its marks
unmoved except for the hook row, so it writes that row and nothing
else (≈ 1.3 statements per hook run, was ≈ 12).

## Not met / left to others

- `usage.shapeOf` / `usage.messageHash` (internal/usage) hash the whole
  request on every model call: 17 % of daemon CPU at 2,300 items after
  this branch (5 % before, behind homestore). The same prefix-reuse as
  homestore's request records applies.
- Remaining file-system calls per tool call (~108 by strace) are mostly
  the tools' own path checks (`workspace.RealPath`, which must stay live)
  and, outside P1-WS: `memoryFileHook` lstat (application),
  `memory.Store.resolve` (internal/memory), `extensions.GitRoot` /
  `MainCheckout` (internal/extensions), `isGitRepo`/`isGitWorktree`
  (application), plan-file stats (interactions). Each can take
  `facts.Cached` in one call site.
- The `home_transcripts` upsert is written once per pass that writes
  rows (it holds the resume position); a debounce was ruled out by
  O-DMN-1.
