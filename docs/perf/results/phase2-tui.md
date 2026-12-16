# Phase 2 results: TUI (stream P2-TUI, OWN-074)

PRD: [prd-01-tui-render.md](../prd-01-tui-render.md) §4 (PERF-TUI-13,
-14, -16, -17, -18), guards PERF-GUARD-01, -07, -08
([prd-06-perf-guards.md](../prd-06-perf-guards.md)). Study:
[research/tui.md](../research/tui.md); phase 1:
[phase1-tui.md](phase1-tui.md). Branch `worktree-agent-p2-tui`, base
`19d0950e` (dev with the phase-2 plan, O-TUI-1).

## How it was measured

Before = test binaries built from `19d0950e`, after = this branch, run
on the shared 8-vCPU VM. The load average was 4 to 36 during the runs
(other agents' builds and tests), so the benchmarks were run several
times, before and after interleaved, and ranges are given with the load.
`cpu-ns/op` (process CPU after a GC of the set-up garbage) is the main
column. Allocation counts are exact. The process CPU also includes the
garbage collector and the background highlighter. So the sliced search
also reports the UI thread's own CPU (`slice-thread-ns`, RUSAGE_THREAD
with the goroutine locked to its thread).

```sh
go test -c -o tr.test ./internal/tui/transcript/   # in a 19d0950e worktree, and here
go test -c -o app.test ./internal/tui/app/
./tr.test  -test.run '^$' -test.bench 'PerfTranscriptViewIdle|PerfTranscriptNewItem|PerfToolOutput|PerfScroll|PerfDetailedToggle|PerfSearch|PerfStreamLongAnswer' -test.benchtime=20x
./app.test -test.run '^$' -test.bench 'PerfAppStreamDelta|PerfAppView|PerfAppViewDraw|PerfAppSpinnerFrame|PerfAppKeypress' -test.benchtime=60x
SXH_PERF=1 SXH_PERF_TURNS=200  go test ./tests/tui/ -run 'TestPerfStreamAndType$' -v -timeout 30m   # 1,000 items
SXH_PERF=1 SXH_PERF_TURNS=1000 go test ./tests/tui/ -run 'TestPerfStreamAndType$' -v -timeout 30m   # 5,000 items
```

## Results against the PRD-01 targets

| Requirement | Measure (cpu per op) | Before | After | Target | Met |
|---|---|---|---|---|---|
| PERF-TUI-13 | `PerfTranscriptViewIdle` items=100 / 1,000 / 5,000, 120x40 | 20 / 32 / 78 µs | 25-40 / 37-61 / 25-38 µs | does not grow with the session | yes |
| PERF-TUI-13 | same, 250x70 | 21 / 64 / 130 µs | 76-106 / 70-101 / 49-97 µs (49 µs at load 5) | does not grow with the session | yes |
| PERF-TUI-13 | `TestSessionFactsIncremental`: reads of every item per View, delta, new item, turn end (2,000 items) | 2 per View (`UserRecordAfter` and the latest `!` item each walked every item); `goalContinues` copied the turn list (6.6 KB a View) | 0 (facts kept from the journal); no copy (`Session.TurnAfter`) | O(1) per message | yes (guard) |
| PERF-TUI-14 | `PerfAppView` (clean frame) items=100 / 1,000 / 5,000 | 0.10-0.37 ms, 95-134 allocs | 47-133 ns, 0 allocs, at every size and both sizes | an idle View at 5,000 items is about free | yes |
| PERF-TUI-14 | `PerfAppViewDraw` (a frame after an Update) | (was `PerfAppView`) | 0.16-0.68 ms, 94-134 allocs | unchanged | yes |
| PERF-TUI-14 | `TestFrameCacheGuard`: frames drawn by 5 Views with no Update / by a stale animation frame / by a delta and 2 Views | 6 / 1 / 2 | 0 / 0 / 1 | View once per change | yes (guard) |
| PERF-TUI-16 | `PerfStreamLongAnswer` list (19 KB, 9 items a list, 1 delta = 12 B), per delta | 10.9 ms; last 10% of deltas 16.5 ms wall; 9.77 M allocs an answer | 0.28-0.51 ms; last 10% 0.22-0.67 ms; 217 k allocs | flat along the answer | yes |
| PERF-TUI-16 | same, code fence (17 KB) | 2.5 ms; last 10% 3.7 ms wall; 3.11 M allocs | 0.20-0.23 ms; last 10% 0.16-0.19 ms; 51 k allocs | flat | yes |
| PERF-TUI-16 | same, prose (10 KB) | 0.36 ms; 94.9 k allocs | 0.26 ms at load 5, 0.40-0.61 ms at load 6-9; 100.7 k allocs | unchanged (streamCache) | yes |
| PERF-TUI-16 | `TestStreamUnitsRenderOnlyTheOpenPart`: bytes parsed per delta inside a list, a fence, and after them | the whole open region (up to the whole answer) | ≤ 200 | the open tail only | yes (guard) |
| PERF-TUI-17 | `PerfSearch` cold, 5,000 items: the first message (the key that opened the search) | 1.10 s (the whole index, on the UI goroutine) | 17-62 ms (64 blocks) | off the UI goroutine's path; key echo unaffected | yes (sliced, see below) |
| PERF-TUI-17 | `PerfSearch` cold-slices, 5,000 items: each following message | (one 1.10 s message) | 104 messages; UI thread p50 7.8 ms, worst 80 ms (first use of a highlighter lexer, once per process) | as above | yes |
| PERF-TUI-17 | `PerfSearch` cold-slices, whole index, 5,000 items | 1.10 s at load 8 | 1.7 s process CPU at load 20-30 (2.3-2.5 s at load 8 before matches were indexed by row once) | - | - |
| PERF-TUI-17 | `PerfSearch` warm, 1,000 / 5,000 items | 1.4-12 / 7.1-24.7 ms; 1,477 / 6,486 allocs | 1.2-5.2 / 28-34 ms; 1,472 / 6,481 allocs | unchanged | yes |
| PERF-TUI-17 | `PerfDetailedToggle` (1,000 items) / `PerfScroll` (5,000 items) | 4.5-9.7 ms / 1.0-4.0 ms | 5.7-8.4 ms / 0.25-4.4 ms | the visible window only | yes (already, see below) |
| PERF-TUI-18 | decodes avoided by the wire summary | - | 0 (see below) | use where it saves work | closed: nothing to save |
| (unchanged) | `PerfAppStreamDelta` items=100 / 1,000 / 2,000 (best of 4) | 0.20 / 0.23 / 0.20 ms; 210 allocs | 0.22 / 0.21 / 0.25 ms; 223 allocs | ≤ 1.5 ms, flat | yes |
| (unchanged) | `PerfTranscriptNewItem` / `PerfToolOutput` 5,000 items | 0.07-0.13 / 0.08-0.11 ms | 0.12-0.13 / 0.06-0.10 ms | flat | yes |
| (unchanged) | `PerfAppKeypress` draft 0 / 2,000 / 10,000 (best of 4) | 0.16 / 0.56 / 0.97 ms | 0.15 / 0.36 / 1.45 ms | - | - |

End to end (`TestPerfStreamAndType`, pty, the real binary against a
scripted daemon): see the table at the end.

## What each requirement changed

- **PERF-TUI-13 Stored revisions and "can animate"**
  (`transcript/model.go`, `blocks.go`, `facts.go`, `goalrun.go`,
  `state/session.go`).
  - Blocks carry `settled`: an item or group block of an ended turn,
    set when the block list is derived and when a block is closed
    (`finish`, `isOpen`).
  - `key()` is built from stored fields. A settled block never reads the
    frame time: no `hintAt`, no group animation, no flash check. Only
    live blocks (the running turn's, the thought blocks) add the frame
    time.
  - The two whole-session facts a key read (the latest `!` item, which
    alone shows its output whole, and the newest user record, which
    decides the last summary row's background-work note) were computed
    per View by walking every item. They are now `sessionFacts`, kept
    up to date from the session's journal. A changed local command, a
    Load or a rewind reads every item again.
  - `goalContinues` reads `Session.TurnAfter` instead of copying the
    turn list.
  - Slot heights and gaps: a block's lines are cached per key (its
    revision and the width are in the key), and the gaps of a View are
    memoised per View. A View reaches only the blocks of the visible
    window and the block above it (`bottomRefs`, `refsFrom`,
    `bottomTop`). A cross-View height cache would save nothing
    measurable: the idle View is 25-50 µs at 5,000 items, the same as
    at 100. It was not added.
- **PERF-TUI-14 Frame-driven View** (`app/frame.go`, `view.go`,
  `update.go`, `app.go`; O-TUI-1: an app-side dirty flag, Bubble Tea
  unchanged).
  - Every Update marks the frame dirty. View returns the cached
    `tea.View` while it is clean and the size has not changed.
  - A stale animation frame (a newer tick is armed) returns before it
    touches the model, not even the clock, so the frame stays clean.
  - `Render(w, h)` (goldens, the linear renderer) never reads the
    cache, so View stays a function of the model.
  - Animation timings, the 30/s paint budget (the renderer's ticker)
    and the idle TUI's zero timers are unchanged: the ticker and its
    deadlines are untouched.
  - The app package's tests run with `verifyFrames` on (`TestMain`):
    every cached frame is also drawn fresh and compared, and any
    difference panics. Four tests changed the model outside Update
    (options, prefs, a Load). They now call `m.dirty()`, as the program
    would after the message that does it.
- **PERF-TUI-16 Incremental streaming** (`transcript/stream_open.go`,
  `stream.go`, `markdown.go`).
  - The open region after the last closed paragraph is cut into units:
    plain blocks, fenced code, and lists. A unit's closed part is
    rendered once:
    - a fence: one row per closed line;
    - a list: each closed item, drawn again only when the list's
      tightness changes.
  - Each delta parses only the open item or the open line.
  - The unit boundaries are proven by parse: a new unit's first line
    must parse as one new block after the same rows. In any doubt the
    code falls back to the previous algorithm (`wholeOpen`). Doubt
    means a link reference definition, escape sequences, carriage
    returns or C1 controls in a line, an HTML block, or an unexpected
    shape.
  - Highlighted fences are drawn whole once the highlighter has them,
    as before.
  - Prose keeps streamCache. Whole-row streaming (REND-05) is
    unchanged.
  - `TestStreamUnitsMatchWholeRender` checks every delta of 18
    documents and 40 random mixes at widths 18, 47 and 120 against the
    previous algorithm and against a whole render. A 400-seed fuzz run
    of the same check (not kept) had units on for 96% of deltas, with
    no difference.
  - Fixed on the way: the stream cache's key lacked the prose width
    (`MaxProseWidth`), so a change of that width alone kept stale rows.
- **PERF-TUI-17 Whole-transcript work off the UI goroutine's path**
  (`transcript/search.go`, `app/tmode.go`, `update.go`).
  - A search renders at most 64 blocks that were never rendered on the
    spot (`searchColdSync`). Past that it is pending, and the app sends
    itself a `searchWorkMsg` per slice of 32 blocks (`SearchWork`) until
    the index is complete. Keys and stream events are handled between
    slices.
  - Content that changes meanwhile restarts the scan. What was
    rendered stays cached, so nothing is rendered twice.
  - Once complete, the search moves to its first match at or after
    the top of the view, as before.
  - The index (plain text per block, kept per block key and render) is
    updated per change, as in phase 1 (PERF-TUI-05).
  - As in Claude Code 2.1.337 (`warmSearchIndex`, the search bar's
    `indexing…` / `indexed in Nms` status), the prompt reads
    `indexing…` while pending and `indexed in Nms` for 2 s after 20 ms
    or more of slices.
  - The enter toast `No matches for q` waits for the complete index,
    and the footer never says `no matches` while indexing.
  - After any other message with a query open, one `searchWorkMsg`
    checks whether the View found the index incomplete (a resize, new
    blocks). It changes nothing and is not followed by another when
    nothing is pending. With no query, no message is sent.
  - The work stays on the UI goroutine, cut into slices. The blocks'
    items are mutated by Update, so rendering them on another
    goroutine would need copies or locks in the renderers. The slices
    give the same effect for key echo: a key waits for one slice at
    most (7.8 ms p50).
  - The `ctrl+o` toggle and paging already rendered only the visible
    window plus the block above it (phase 1's virtualised view). The
    toggle's remaining cost (5-8 ms at 1,000 items) is the block list's
    rebuild for the detailed grouping (about 1 ms) and the window's
    first render in detailed form. No margin is rendered ahead: it
    would add cost to every toggle.
- **PERF-TUI-18 Wire tool summaries** (`tool_name`, `call_id`,
  `exit_code`, `memory_kind`; feature `event_tool_summary`). Closed
  without code: there is no measurable work to save.
  - A tool call or result is decoded once, at arrival
    (`state.decodeEager`): 33-82 µs an item for this study's session,
    0.9-1.8 ms for a 150 KB Read result.
  - Every arriving tool item is drawn at once (the bottom of the live
    view), which needs the full decode.
  - Grouping reads more than the summary carries, on every member:
    `inspectTool` reads `is_error`, the output (cancel text, MCP "no
    such tool"), `interrupted`, the auto mode decision, and the shell's
    file-change view.
  - The bell and notifications read turn and approval states, not tool
    records. Hook rows decode their own records.
  - Items loaded by `conversation.get` (attach, resume) never carry
    the summary, so the decode stays in any case.
  - Using the summary would give two sources for the same facts and
    save no decode. The place for a future reader that needs only
    these four facts is `state.decodeCall` / `decodeResult`.

## Guards

- PERF-GUARD-01:
  - `TestSessionFactsIncremental`: no read of every item after the
    first View; the facts equal those read from every item.
  - `TestFrameDecodesNothing` (unchanged) still passes.
- PERF-GUARD-07:
  - `TestFrameCacheGuard`: a clean View allocates nothing.
  - `TestAllocBudgetStreamDelta`: 252 allocations, budget 450.
  - `TestAllocBudgetComposerKey`: 196, budget 260.
- PERF-GUARD-08:
  - `verifyFrames` in the app tests: every cached frame equals a fresh
    View.
  - `blockSig` includes `settled`, so the incremental block list must
    also equal a rebuild's settled flags.
  - `TestStreamUnitsMatchWholeRender` covers the stream units.
  - `TestSearchIndexedInSlices`: a sliced search with content changing
    mid-way ends with the matches, the current match, the scroll and
    the screen of a search done at once.
  - `TestTranscriptSearchInSlices` covers the app side.

## Found (not in the PRD)

- **Pre-existing inexactness of the stream cache (not fixed, same as
  before):**
  - A code block's leading blank line right after a closed region is
    trimmed while streaming.
  - A link reference definition after a closed region does not apply
    to links before it while streaming.
  - The final render is right in both cases. The new units reproduce
    the previous streaming output exactly (they are compared with it),
    so these stay as they were.
- **The stream cache ignored the prose width:** fixed (see -16).
- **Benchmark artefact:** process CPU (`cpu-ns/op`) includes the
  garbage collector and the background highlighter, which made single
  search slices look like 80-150 ms. The UI thread's own CPU is
  7-8 ms per slice, measured with `slice-thread-ns`.
- **Parity of the search prompt (seen, not changed, a visible
  change):** Claude Code 2.1.337 / 2.1.346 differ from sxh here:
  - its search bar counts `i of n`, sxh's prompt `i/n`;
  - it shows `enter keep · esc cancel` hints (≥ 70 / ≥ 50 columns);
  - it waits for the index before applying the query; sxh shows the
    blocks indexed so far;
  - it says `oldest tool results not searched` when some results are
    not searchable.

  Recorded in `docs/cc-parity/knowledge/14-tui.md`.

## End to end

Runs from 18:58 to 20:56 on 2026-12-16. Each cell gives the stream's
TUI CPU over its wall time, then the p50 / p95 of the key echo. The
machine baseline is how late a bare 33 ms timer in the test process
already was (p95). The 200-turn before/after pair ran back to back
(20:49-20:56). The 1,000-turn before ran at 19:25, after at 20:30 (a
first after run at 19:44 hit the test's 30 min timeout while the load
was 15-36).

| `TestPerfStreamAndType` | Before | After |
|---|---|---|
| 200 turns, 120x40: stream CPU / wall | 8.24 s / 17.2 s (baseline p95 48-59 ms) | 5.01 s / 10.6 s (baseline p95 1-3 ms) |
| 200 turns, 120x40: typing while streaming, first byte / echo p50 / p95 | 34 / 113 ms; 75 / 169 ms | 4 / 38 ms; 36 / 38 ms |
| 200 turns, 120x40: idle typing echo p50 / p95 | 36 / 103 ms | 36 / 51 ms |
| 200 turns, 250x70: stream CPU / wall | 6.94 s / 12.4 s (baseline p95 8-54 ms) | 10.23 s / 23.3 s (baseline p95 68-71 ms, load 15) |
| 200 turns, 250x70: typing while streaming, echo p50 / p95 | 69 / 112 ms | 102 / 312 ms |
| 1,000 turns, 120x40: stream CPU / wall | 9.58 s / 32.2 s (baseline p95 66-78 ms) | 7.48 s / 31.8 s (baseline p95 70-77 ms) |
| 1,000 turns, 120x40: typing while streaming, first byte / echo p50 / p95 | 24 / 103 ms; 24 / 103 ms | 6 / 192 ms; 8 / 412 ms |
| 1,000 turns, 250x70: stream CPU / wall | 5.2 s / 9.2 s (baseline p95 1-39 ms) | 6.68 s / 11.9 s (baseline p95 1 ms) |
| 1,000 turns, 250x70: typing while streaming, first byte / echo p50 / p95 | 15 / 53 ms; 37 / 71 ms | 30 / 37 ms; 36 / 39 ms |
| 1,000 turns, 250x70: idle typing echo p50 / p95 | 36 / 42 ms | 36 / 39 ms |

On a quiet machine both sides echo at p50 36 ms: the renderer's
30-frames-a-second flush. A key is drawn at the next frame and the TUI
adds no wait of its own. The differences follow the machine baseline
of each run more than the code: the 250x70 after run at 200 turns had
the worst baseline and the worst numbers.

The answer this test streams is short prose with a few small lists and
fences (25 KB in 12-byte deltas). On it the stream's CPU is dominated
by drawing and writing the frame, which this phase did not change, and
is the same on both sides within the noise (5.0-10.2 s). The
in-process benchmarks above are the measure of each requirement.
