# Phase 0 results: TUI (stream P0-TUI, OWN-071)

PRD: [prd-01-tui-render.md](../prd-01-tui-render.md) (PERF-TUI-01..05),
PERF-WIRE-06 (TUI side, [prd-02-wire.md](../prd-02-wire.md)),
PERF-GUARD-01 and -07 (TUI paths, [prd-06-perf-guards.md](../prd-06-perf-guards.md)).
Study: [research/tui.md](../research/tui.md). Branch `worktree-agent-p0-tui`,
base `d4f225d1`.

## How it was measured

Before = test binaries built from `d4f225d1`, after = this branch, run
back to back with the study's benchmarks on the shared 8-vCPU VM
(load average 5 to 35 during the runs). `cpu-ns/op` (process CPU,
after a GC of the set-up garbage) is the primary column; it still moves
by up to 2x with the load, so values are given as the range of the runs.
Allocations are exact.

```sh
go test -c -o base-tr.test ./internal/tui/transcript/   # in a d4f225d1 export
go test -c -o base-app.test ./internal/tui/app/
./X-tr.test  -test.run '^$' -test.bench 'PerfTranscriptViewIdle|PerfTranscriptNewItem|PerfToolOutput|PerfTranscriptRebuild' -test.benchtime=20x -test.benchmem
./X-tr.test  -test.run '^$' -test.bench 'PerfSearch' -test.benchtime=3x
./X-app.test -test.run '^$' -test.bench 'PerfAppStreamDelta|PerfAppStreamUpdateOnly|PerfAppSpinnerFrame|PerfAppKeypress|PerfAppSlashMenu|PerfAppView' -test.benchtime=60x -test.benchmem
./X-app.test -test.run '^$' -test.bench 'PerfAppHooks' -test.benchtime=30x
SXH_PERF=1 SXH_PERF_TURNS=100 go test ./tests/tui/ -run TestPerfStreamAndType -v
```

**One message per delta.** `BenchmarkPerfAppStreamDelta` already sends
each delta as its own `EventsMsg` (one `Update` and one `View` per
delta), which is what the TUI receives once P0-WIRE flushes the
coalescing queue as soon as it is empty (about 1,433 messages for 1,500
deltas). The per-delta figures below are therefore the per-message
cost after P0-WIRE.

## Results against the PRD-01 budgets

| Requirement | Benchmark (cpu-ns/op unless noted) | Before | After | PRD budget | Met |
|---|---|---|---|---|---|
| PERF-TUI-01 push hook | `PerfAppHooks/update/push.go` (2,000 items, turn running) | 10.1-15.7 ms, 4,927 allocs | 1.9 µs, 1 alloc | ≤ 50 µs per hook | yes |
| PERF-TUI-01 | `PerfAppStreamUpdateOnly` (2,000 items) | 16.6-18.5 ms | 0.028-0.035 ms | - | - |
| PERF-TUI-01..03 | `PerfAppStreamDelta` items=100 / 1,000 / 2,000 | 8.3 / 9.6 / 16.1 ms; 715 / 2,901 / 5,419 allocs | 1.0-1.6 / 0.9-1.4 / 0.9-1.5 ms; 206-217 allocs at every size | ≤ 1.5 ms at 2,000, flat 100→5,000 | yes (flat 100→2,000; the hook test checks 5,000) |
| PERF-TUI-01..03 | `PerfAppSpinnerFrame` items=100 / 2,000 | 3.1 / 17.4 ms | 0.16-1.4 / 0.31-0.50 ms | - | - |
| PERF-TUI-02, -03 | `PerfTranscriptViewIdle` 5,000 items, 120x40 / 250x70 | 4.4 / 4.5 ms; 680 / 1,191 allocs | 0.07 / 0.08-0.11 ms; 9 / 10 allocs | ≤ 1 ms | yes |
| PERF-TUI-02, -03 | `PerfTranscriptViewIdleBigRead` readLines=2,000 | 60.6 ms | 0.023-0.028 ms | ≤ 1 ms | yes |
| PERF-TUI-03 | `PerfAppView` 5,000 items, 250x70, idle | 2.0-5.6 ms | 0.86-1.43 ms | ≤ 1 ms | about (half the remaining cost is the final screen fit and the footer) |
| PERF-TUI-02 | `PerfTranscriptRebuild` 1,000 / 5,000 | 14.6 / 119 ms; 13,392 allocs | 4.7 / 48 ms; 3,382 allocs | (structural, PERF-TUI-12) | - |
| PERF-TUI-02 | `PerfTranscriptNewItem` 100 / 1,000 / 5,000 | 4.6 / 32 / 99 ms | 0.21 / 1.9 / 47 ms | ≤ 2 ms at 5,000 | no: needs PERF-TUI-12 |
| PERF-TUI-02 | `PerfToolOutput` 100 / 1,000 / 5,000 | 5.2 / 18 / 153 ms | 0.3 / 5.7 / 44 ms | ≤ 1 ms at 5,000 | no: needs PERF-TUI-11/12 |
| PERF-TUI-04 | `PerfAppKeypress` draft=0 / 2,000 / 10,000 | 2.8 / 15.3 / 11.8 ms; 2,404 allocs at 2,000 | 0.2-0.9 / 1.6-2.3 / 1.7-2.1 ms; 197 allocs | ≤ 1 ms at 10,000 chars | no (about 2x over; independent of the draft length up to the one layout per edit) |
| PERF-TUI-04 | `PerfAppSlashMenu` (69 commands) | 9.3 ms (study 5-6.4) | 0.64-2.1 ms | ≤ 1 ms at 500 commands | at 69 yes; 500 not measured |
| PERF-TUI-05 | `PerfSearch/warm` 1,000 / 5,000 | 100 / 477 ms | 2.6 / 33 ms | ≤ 5 ms (study budget) | 1,000 yes, 5,000 no |
| PERF-TUI-05 | `PerfSearch/cold` 5,000 | 4.5 s | 2.7 s | UI responsive (off the UI goroutine) | no: PERF-TUI-17 |
| PERF-WIRE-06 | `session.context` per turn (RPC guard of P0-WIRE, `TestTUIRPCCountGuard`) | 3 per turn (one per usage, compaction or turn change) | 1 per burst of usage within 150 ms (one per model call, as Claude Code); guard turn (one model call with usage) 14 → 12 calls, `session.context` budget 3 → 1 | merge bursts (owner decision: keep the per-model-call refresh) | yes |
| PERF-GUARD-07 | `AllocsPerRun` one streamed delta / one key | 5,419 / 2,404 | 234 / 197 | budgets 450 / 260 | - |

End to end (`TestPerfStreamAndType`, 100 turns, pty): see the table
below.

| `TestPerfStreamAndType`, 100 turns | Before (`d4f225d1`) | After |
|---|---|---|
| Stream 120x40: CPU of the TUI process | 17.0 s in 30.2 s (56 % of a core) | 7.9 s in 22.9 s (35 %) |
| Typing while streaming 120x40: echo p50 / p95 | 115 / 829 ms | 35 / 71 ms |
| Typing while streaming 120x40: first byte p50 / p95 | 102 / 404 ms | 34 / 66 ms |
| Stream 250x70: CPU | not measured (see below) | 7.1 s in 27.1 s (26 %) |
| Typing while streaming 250x70: echo p50 / p95 | not measured | 74 / 122 ms |
| Machine baseline (33 ms ticker lateness p95) | 67-76 ms | 54-63 ms |

Load average 15 to 48 during these runs: latencies are dominated by the
machine (the baseline ticker alone is 50-75 ms late at p95), the CPU
column is the comparable one. Two base runs failed at 250x70 before the
stream (the 100-turn session build timed out waiting for a turn under
load, a set-up step that does not involve this change); the after run
passed both sizes.

## What each requirement changed

- **PERF-TUI-01** (`internal/tui/app/push.go`). The PushNotification
  bell is a change hook over `ch.Items` with per-call-id state (pending
  calls of the session, calls already rung). The update hook is O(1): it
  rescans the session only when the item list changed without a change
  hook (length or last item pointer differ: a load, a session swap, a
  local item). Seeding on the first sight of a session and "one bell per
  call" are unchanged.
- **PERF-TUI-02** (`transcript/decode.go`, `group.go`). `memoryActivity`
  decodes only `data.memory` and is memoised per item revision (as
  `toolCall`/`resultOf` were); result decodes are cached by pointer, so a
  hit no longer copies (and heap-allocates) the 300-byte record: rebuild
  allocations fell from 13,392 to 3,382 at 5,000 items. `memberKind`
  inspects a call once instead of twice. `DecodeCount()` counts the
  decodes (the instrumented decoder of PERF-GUARD-01).
- **PERF-TUI-03** (`transcript/model.go`, `group.go`, `app/view.go`).
  A per-View memo holds each block's lines and gap (and the latest "!"
  item), so `key()` runs once per block per View instead of 2-3 times per
  row. `groupAnimating` returns false at once for a group whose members'
  turns all ended (`groupSettled`; an ended turn's call is never pending,
  running or ticking, by `inspectTool`'s phase order). `HintDeadline`
  looks only at blocks of turns not ended at the last rebuild instead of
  every block on every message. The transcript `View` no longer
  re-measures its rows (each is a cached line `render` already fitted);
  the app's final `layout.Fit` measures only rows whose cheap upper bound
  (`widthBound`: escape sequences 0, ASCII 1, other runes 2) exceeds the
  width.
- **PERF-TUI-04** (`composer/mention.go`, `menu.go`, `slashview.go`,
  `virtual.go`, `buffer.go`, `view.go`). The `@` token is found by a
  backward scan from the caret (no regexp over the draft, no
  `[]rune`→`string` copy of the draft); a property test checks it against
  Claude Code's pattern on 20,000 random drafts at every caret. Within a
  frame (`Composer.Frame()`, opened around the app's pure `Render`) the
  token, the menu items, the slash rows and the name column are computed
  once. The draft's layout is kept while the draft, width and margin are
  the same (a frame asked for it 3-4 times); ASCII graphemes and widths
  take a fast path. `oneLine` no longer builds a `strings.Replacer` per
  row.
- **PERF-TUI-05** (`transcript/search.go`, `model.go`). Per block key the
  index keeps the plain text of the rendered lines and the block's
  matches for the last query; a refresh re-reads only blocks whose
  rendering changed; a growing query re-checks only the lines that
  matched the shorter one; a stream delta marks only the live block (and
  those below it) for re-reading instead of the whole search. Match
  widths on ASCII lines are byte offsets.
- **PERF-WIRE-06** (`app/cmd_contextwarn.go`). Usage and compaction mark
  the context level stale; one `session.context` read follows 150 ms
  later (app clock, deadline and frame hooks), turn running or not, so
  the figures still refresh after each model call as in Claude Code
  (owner decision, 2026-12-16). Marks within the debounce make one read;
  turn start and end no longer read by themselves; nothing marked reads
  nothing. Attach and `Reset` still read at once. Tests:
  `TestContextRefreshDebouncedPerModelCall` (N model calls spaced beyond
  the debounce give N reads, a burst gives one, a turn without usage
  none), `TestContextWarningRefresh`, and `TestTUIRPCCountGuard`, whose
  turn now reports usage (as a real provider does) and lets the debounced
  read run before counting.
- **PERF-GUARD-01** (`app/perf_guard_test.go` `TestHookCost`,
  `transcript/perf_guard_test.go` `TestFrameDecodesNothing`). Every
  registered update, deadline, frame, event and change hook, plus `arm`,
  `afterUpdate` and `syncDialogs`, runs over a 5,000-item and a 100-item
  session: no transcript decode, and no allocation that grows with the
  session (≤ 8 more at 5,000). Checked to fail on the old push hook
  (12,511 allocations per call at 5,000 items against 232 at 100).
- **PERF-GUARD-07** (`TestAllocBudgetStreamDelta`,
  `TestAllocBudgetComposerKey`): 234 and 197 allocations measured,
  budgets 450 and 260.

## Behaviour notes

- The context warning and the status line's context figures update
  150 ms after a model call's usage (or a compaction) instead of at
  once; a burst within 150 ms updates them once.
  `TestContextWarningRefresh` advances the clock by the debounce before
  reading the screen.
- No golden or capture changed. Equivalence tests:
  `TestMentionTokenMatchesPattern`, `TestGraphemeBoundsASCII`,
  `TestSearchIndexIncremental` (every step against a fresh search,
  including stream deltas, new items, widths and growing/shrinking
  queries), `TestFitScreenMatchesFit` (30,000 random styled screens).

## What the PRD missed (found while measuring)

- `HintDeadline` (called from `arm` on every message) walked every block
  of the session; with `BackgroundHint` set (the real app) it was O(blocks)
  per message. Fixed here.
- `resultOf` heap-allocated its 300-byte record on every cache hit
  (`&d.shell` passed to `json.Unmarshal` moves `d` to the heap): about
  70 % of the rebuild's allocations. Fixed here.
- The composer re-laid out the whole draft 3-4 times per frame and
  measured each grapheme through a `[]rune`→`string` conversion; this,
  not the `@` regexp, was the larger part of a key with a long draft
  once the regexp was gone.
- The app's final `layout.Fit` measured every row of the screen by
  grapheme cluster on every frame: half of an idle app `View` at 250x70.
- `Session.ActiveTurn` scans every turn when the session is idle;
  `busy()` and `arm()` call it per message (outside this stream:
  `internal/tui/state`).
- The app package's test run takes 12-28 minutes on this machine under
  load (default `go test` timeout is 10 minutes).

## What phase 0 taught for phase 1 (PERF-TUI-10..12)

- **Decoded item model (PERF-TUI-10).** The memo key (item pointer,
  revision, content length) is enough: after phase 0 no frame and no
  stream delta decodes anything (`TestFrameDecodesNothing`). What still
  decodes on the UI goroutine is `state.Item.ToolCall`/`ToolResult`,
  called directly by `state.linkItem` (every upsert), by app features
  (push.go, chat.go, tool_repl.go) and by `resultOf` itself (first
  sight). The typed record should be built in `state` at upsert, which
  already decodes the call id; `transcript.DecodeCount()` should then
  count the record builds so PERF-GUARD-01 keeps working.
  `resultOf` decodes a result 4 times on first sight (`ToolResult`,
  exit code, shell data, extras): one struct would do once the
  "extras only when the whole decode succeeds" rule is kept.
  The global cache is cleared whole when one of its maps reaches 8,192
  entries: a session with more than ~8,000 tool calls re-decodes on
  every rebuild (a cliff above ~25,000 items). PERF-TUI-10 removes it.
- **Typed change events (PERF-TUI-11).** `state.Change.Items` was
  enough for the push notifications, but many paths change the mirror
  without the change hooks: `Session.Load` in app start, `cmd_hub`,
  `cmd_resume` and `model_fallback`, `PutLocalItem`, `SetToolFull`,
  `Rewound`. They call `tr.Sync` directly, so a change hook misses them;
  push.go keeps an O(1) "item list unchanged" check (length and last
  item pointer) to catch them. Phase 1 should route every mirror change
  through one function that runs the change hooks with the typed event.
  `Touch` (live tool output) reports the call in `Items`, which the
  transcript treats as structural: a `Changed(id, rev)` event would let
  it skip the rebuild.
- **Incremental block list (PERF-TUI-12).** After phase 0 the rebuild no
  longer decodes, but it still walks every item and regroups every turn
  on each `tool.output` chunk and each new item (`PerfToolOutput`,
  `PerfTranscriptNewItem` stay linear, 2-3x cheaper, with a quarter of the allocations). Turn-local
  facts that blocks recompute by scanning the session and that a per-
  turn block list should store: `reasoningTime` (scans items up to the
  reasoning item), `lastStepOfTurn`, `turnAnchor`, `latestItemOf`
  ("!" output; now once per View), and `HintDeadline`'s open blocks
  (now the blocks of turns not ended at the last rebuild, `Model.open`).
  `Session.ActiveTurn` scans every turn when the session is idle
  (no `CurrentTurnID`); `busy()` and `arm()` call it per message.
- **Groups of ended turns never animate** (`groupSettled`): every
  member's turn is terminal and no observed thought is open. A stored
  "can animate" flag per block (PERF-TUI-13) can be set from this rule.
- **Search index.** Per block key: the plain text of the rendered lines,
  valid while the rendered slice is the same cached one (the stream
  block is always re-read); matches per block for the last query; a
  growing query re-checks only the lines that matched. The cold build
  is still on the UI goroutine (PERF-TUI-17).
- **Composer.** The draft has no revision counter (`buf` is assigned at
  about 15 sites), so the menu memo is scoped to a frame (`Frame()`,
  opened around the app's pure `Render`), not to a draft revision.
  Building the menu items once per change of their sources needs the
  app to know when they change: they depend on gates, each command's
  `Enabled` and `Describe` (app state), custom commands and skills.
  The remaining per-key cost is the `Update` side (the key handler asks
  for the token and the rows a few times) and one layout of the draft.
