# Phase 1 results: TUI (stream P1-TUI, OWN-072)

PRD: [prd-01-tui-render.md](../prd-01-tui-render.md) (PERF-TUI-10, -11,
-12, -15), PERF-GUARD-08 ([prd-06-perf-guards.md](../prd-06-perf-guards.md)).
Study: [research/tui.md](../research/tui.md); phase 0:
[phase0-tui.md](phase0-tui.md). Branch `worktree-agent-p1-tui`, base
`505d07e9` (v0.1.96 plus the phase-1 plan).

## How it was measured

Before = test binaries built from `505d07e9`, after = this branch, run
back to back on the shared 8-vCPU VM (load average 7 to 85 during the
runs). `cpu-ns/op` (process CPU after a GC of the set-up garbage) is the
primary column; it still moves with the load, so single runs are given
with the load. Allocations are exact.

```sh
go test -c -o base-tr.test ./internal/tui/transcript/   # in a 505d07e9 export
go test -c -o base-app.test ./internal/tui/app/
./X-tr.test  -test.run '^$' -test.bench 'PerfTranscriptNewItem|PerfToolOutput|PerfTranscriptRebuild' -test.benchtime=20x -test.benchmem
./X-app.test -test.run '^$' -test.bench 'PerfAppStreamDelta|PerfAppStreamUpdateOnly' -test.benchtime=60x -test.benchmem
SXH_PERF=1 SXH_PERF_TURNS=200 go test ./tests/tui/ -run TestPerfStreamAndType -v   # 1,000 items
SXH_PERF=1 SXH_PERF_TURNS=1000 go test ./tests/tui/ -run TestPerfStreamAndType -v  # 5,000 items
```

`/tmp` on this machine is a 12 GB tmpfs that other agents fill: set
`GOTMPDIR` to a directory on disk, or builds fail with "no space left on
device" (which `go test` reports only as `[build failed]`).

## Results against the PRD-01 budgets

| Requirement | Benchmark (cpu-ns/op) | Before | After | PRD budget | Met |
|---|---|---|---|---|---|
| PERF-TUI-11, -12 | `PerfTranscriptNewItem` items=100 / 1,000 / 5,000 | 3.9 / 9.2 / 48.5 ms; 171 / 787 / 3,470 allocs | 0.13 / 0.11 / 0.14 ms; 97-98 allocs at every size | ≤ 2 ms at 5,000, flat | yes |
| PERF-TUI-11, -12 | `PerfToolOutput` items=100 / 1,000 / 5,000 | 0.24 / 1.8 / 43-45 ms; 174 / 790 / 3,474 allocs | 0.05 / 0.07 / 0.06 ms; 97 allocs at every size | ≤ 1 ms at 5,000, flat | yes |
| PERF-TUI-12 (full rebuild: attach, rewind, ctrl+o) | `PerfTranscriptRebuild` items=5,000 | 31-42 ms; 2.35 MB, 3,382 allocs | 20.7 ms; 0.86 MB, 3,338 allocs | (only on Reset) | - |
| PERF-TUI-12 | `TestIncrementalCostFlat` (items derived per event of a running turn) | every item of the session (5,000) | 1-8 items, the same at 100 and 5,000 items, no full rebuild | flat | yes (guard) |
| PERF-TUI-10 | decodes of a tool call or result | first sight in the transcript, cached in a global map cleared whole at 8,192 entries (re-decoding every call on every rebuild past ~8,000 tool calls) | once per content, at arrival (`state.DecodeCount`), kept on the item | - | yes |
| PERF-TUI-11 | `Session.ActiveTurn` with no current turn; `Session.QueuedTurns` | scan of every turn on each call (`busy`, `arm`, the queue placeholder hook, per message) | one scan per change of the turns, cached | O(1) per message | yes |
| PERF-TUI-15 | `TestHookCost` (every update, deadline, frame, event and change hook, `arm`, `afterUpdate`, `syncDialogs`, `busy`), running and idle, 5,000 items | allocations and decodes only (phase 0) | also CPU per call: ≤ 1 µs for every hook; fails a hook over 50 µs, or above 5 µs and 8x its 100-item cost | ≤ 50 µs each | yes |
| (unchanged) | `PerfAppStreamDelta` items=100 / 1,000 / 2,000 | 0.22 / 0.23 / 0.33 ms; 210 allocs | 0.20 / 0.19 / 0.24 ms; 210 allocs | ≤ 1.5 ms, flat | yes (phase 0) |

End to end (`TestPerfStreamAndType`, pty): see the table below.

| `TestPerfStreamAndType`, 200 turns (1,000 items) | Before | After |
|---|---|---|
| 120x40 stream: TUI CPU for a 150-paragraph answer | 9.22 s (26% of a core), 35.5 s wall | 7.69 s (22%), 34.2 s wall |
| 120x40 typing while streaming, first byte p50 / p95 | 94 / 224 ms | 28 / 170 ms |
| 120x40 typing while streaming, echo p50 / p95 | 104 / 297 ms | 103 / 213 ms |
| 120x40 idle typing, echo p50 / p95 | 81 / 202 ms | 71 / 206 ms |
| machine baseline (33 ms ticker late by, p50 / p95) | 42-48 / 67-94 ms | 42 / 74-77 ms |
| 250x70 stream: TUI CPU | 8.61 s (13%), 64.3 s wall | 12.17 s (20%), 60.5 s wall |
| 250x70 typing while streaming, echo p50 / p95 | 316 / 801 ms | 212 / 712 ms |

At 1,000 turns (5,000 items), 120x40, after the merge of dev (P1-WIRE's
inline records included), on a quieter machine (load 8 to 17, timer
baseline p50 0.1 ms, p95 0.8-33 ms): stream 4.51 s CPU (44% of a core)
over 10.2 s wall; typing while streaming first byte p50 2.9 ms, p95 36
ms, echo p50 36 ms, p95 39 ms; idle typing echo p50 36 ms, p95 75 ms.
The "before" run at 5,000 items could not be had: twice the base
daemon timed out building the 1,000-turn session ("timeout waiting for
turn ... to end", after 4 and 21 minutes, load 20 to 35), before the TUI
started; the in-process benchmarks above give the before/after at 5,000
items (a tool-output chunk 43-45 ms before, 0.06 ms after).

One run each on the loaded VM (load 18 to 48); the machine baseline says
how late a bare 33 ms timer already was, so latencies within ~100 ms of
it are the machine, not the TUI. The stream's CPU is the comparable
number. The 250x70 runs were noisier (baseline p95 155-167 ms before) and
disagree on CPU: at 1,000 items the per-event transcript cost was
already small before (about 2 ms a chunk, `PerfToolOutput`), so the
stream's CPU is dominated by the view and the terminal, which this work
did not change; the in-process benchmarks are the measure of PERF-TUI-11
and -12.

## What each requirement changed

- **PERF-GUARD-08** (`transcript/equiv_test.go`, `fixtures_test.go`).
  After every event of every fixture that syncs a model (the transcript
  package's tests: every session of up to 400 items checks its block
  list), of every golden scenario (`TestIncrementalMatchesRebuildScenarios`,
  then the View at every golden size) and of 60 random sequences of 220
  events (`TestIncrementalMatchesRebuildRandom`: prompts, answers,
  reasoning, deltas and thinking, tool calls with live output, results
  and approvals, Agent calls, local notices, touches of calls of old
  turns, turn ends of every kind, rewinds, reloads, width, detailed,
  chat and focus changes), the model's block list, key index and open
  blocks equal a full rebuild's, and every block renders the same at
  widths 40, 120 and 250 through per-width render caches kept across the
  events (against a reference model that rebuilds everything before each
  comparison, the pre-PERF-TUI-12 model). Written and run green on the
  old model first.
- **PERF-TUI-10** (`state/decoded.go`, `state/types.go`,
  `transcript/decode.go` and the renderers). A tool call or result is
  decoded once per content into `state.ToolCallInfo` / `ToolResultInfo`
  (call id, name, arguments; output and the output as shown, error,
  exit code, interruption, truncation with artifact and size, memory
  kind, edit/read/notebook data, the auto mode decision, the shell data
  with its file-change view), kept on the item (valid while the
  content's first byte and length are the same; a revision bump keeps
  it). The session decodes at arrival (`upsertItem`); the result decode
  is one pass over the JSON, falling back to the old per-group decodes
  when a field has the wrong type (`TestDecodedRecords` checks both give
  the same record, wrong types included). `Item.ToolCall`/`ToolResult`
  and the transcript's `toolCall`, `toolResult`, `resultOf`,
  `resultExitCode`, `toolArg`, `memoryOf` keep their signatures and read
  the fields. Removed: the transcript's global mutex-guarded `decodes`
  cache (and its 8,192-entry cliff), the state's global `toolCallMemo`,
  and the transcript's per-model call-id memo. `transcript.DecodeCount`
  reads `state.DecodeCount`, so PERF-GUARD-01 keeps working.
- **PERF-TUI-11** (`state/journal.go`, `apply.go`, `session.go`,
  `reduce_turn.go`, `reduce_misc.go`, `reduce_message.go`, `rewound.go`).
  The session keeps a journal of every change to the conversation: an
  item added (and the index it went to), an item changed in place (every
  `Touch`, also those a reducer does not list in `Change.Items`, such as
  a call when its result links to it), a turn touched or ended. Every
  item and turn revision bump goes through it. A Load, a rewind that
  takes items out, or an item whose sequence changed starts the journal
  over (readers rebuild). `Change` gains the typed events `Appended`,
  `Changed` (id and revision, once each), `TurnsEnded` and
  `Restructured`, filled from the journal by every Apply and by
  `PutLocalItem`; `Reset` keeps its meaning (Load). Readers that must see
  every change whatever path made it (the transcript: `Session.Load` in
  app start, `cmd_hub`, `cmd_resume`, `model_fallback`, `PutLocalItem`,
  `SetToolFull`, which call `tr.Sync` directly) read the journal itself
  (`Session.Journal(pos)`), so no change hook can be bypassed. An item
  arriving after local notices is inserted before them (the list stays
  sorted) instead of sorting the whole list on each such item.
  `ActiveTurn` without a current turn caches its scan per change of the
  turns. Tests: `TestChangeTypedEvents`, `TestJournal`,
  `TestInsertKeepsSortOrder`, `TestActiveTurnCached`.
- **PERF-TUI-12** (`transcript/blocks.go`, `model.go`, `chat.go`,
  `group.go`). The block list is derived in segments: a segment starts
  at an item where no turn spans the cut and the running turn has not
  begun (and at the end of the list), so the blocks before a cut do not
  depend on the items after it; groups never join two turns, so each
  segment is grouped alone. `Sync` reads the journal since its last
  position: new items and the running turn's changes derive the last
  segment again (the running turn's items, normally a handful); a change
  in place in an older turn (a background agent's progress on its call)
  derives that turn's segment alone and puts its blocks in place when
  their number is the same (else from there to the end); blocks of
  finished turns are not touched. A full rebuild happens on Load
  (`Reset`), when the journal started over (rewind, reorder), for another
  session, and for a change of the view (header, focus, chat, detailed);
  the width changes only the layout. The key index, the open blocks of
  `HintDeadline` and the focus view are updated for the derived part
  only. Guard: `TestIncrementalCostFlat` (items derived per event: 1, 2,
  6, 3, 3, 8, 6, 5, 5 for a turn start, a note, a tool call, two output
  chunks, the result, a touched call of an old turn, the answer and the
  turn end, the same at 100 and 5,000 items, no full rebuild).
- **PERF-TUI-15** (`app/perf_guard_test.go`). `TestHookCost` runs with a
  turn running and with the session idle (no current turn, where
  `ActiveTurn` used to scan), adds `busy` to the per-message steps, and
  measures each step's CPU per call (least of 7 rounds of 200 calls, at
  100 and at 5,000 items back to back). A hook fails over 50 µs, or when
  its cost at 5,000 items is above 5 µs and eight times its cost at 100.
  Checked to fail on an update hook that only walks the item pointers
  (14 µs against 0.13 µs) and to pass three runs in a row without it.
  It found one: the queue's update hook (`queue.go`, the composer's
  placeholder) asked `QueuedUserTurns`, which walked every turn on each
  message (5.4 µs at 5,000 items against 0.47 µs at 100);
  `Session.QueuedTurns` now keeps its list per change of the turns, like
  `ActiveTurn`. Every registered hook then measures ≤ 1 µs at 5,000
  items. The change hooks
  receive the typed events (the test's change names its item in
  `Changed` too).

## Found while doing it (not in the PRD)

- A render-cache key gap that is older than this work: the summary row
  of a cancelled or interrupted turn ("∷ Interrupted · What should sxh do
  instead?") depends on `turnShowedInterrupt` (whether a call of the turn
  showed the interruption), which can change without the turn's or its
  items' revisions changing; a cached render then stays (the row stays
  hidden, or a call's row keeps "Error: …" where a fresh render says
  "Interrupted"). It shows only in unusual orders of events (random
  sequences: a permission denied or a result after the turn's end). The
  equivalence guard compares cached renders of both models, so it does
  not flag it; a fresh render does. Left as is (a visible change);
  reported.
- `/tmp` fills up (see above): the phase-0 "app package build failed"
  reports on this machine are likely this.
- `Session.endTurn` still walks every item of the session once per turn
  end (to stop the turn's running calls): O(items) per turn end, not per
  message; a per-turn index of calls would make it O(turn).
- Items arriving after a local notice re-sorted the whole item list
  (`sortItems`) on every such item: a session with one notice at the end
  paid O(n log n) per new item. Fixed (insertion in place).

## Not used: the daemon's tool summaries (PERF-WIRE-12)

P1-WIRE adds `tool_name`, `call_id`, `exit_code` and `memory_kind` to
the `item` of tool events (feature `event_tool_summary`, event records
only, not in `conversation.get`). The TUI does not read them, by choice:
every tool call or result the TUI keeps is rendered, and rendering needs
the full decode (arguments, output, truncation, edit and shell data), so
the summary would save no decode; it is now one decode per content, at
arrival. Using them would also give two sources for the same facts,
and items loaded by `conversation.get` (attach, resume) never carry
them, so the decode stays in any case. If a later need
reads only these four facts without rendering, the place is
`state.decodeCall` / `decodeResult`.
