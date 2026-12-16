# Performance study: TUI rendering (OWN-070)

Area: everything the terminal client does between an input or a daemon
event and the screen: `internal/tui` (app, transcript, composer, state,
dialogs) and `cmd/sxh`, on Bubble Tea v2.2.0 (cursed renderer, alternate
screen). Study date 2026-12-16, branch `worktree-agent-perf-tui`.

Machine and measurement caveat. The study ran on a shared 8-vCPU
Broadwell VM while three other study agents ran builds and tests; the load
average moved between 1 and 38. Wall-clock numbers are inflated and noisy
under that load (a plain 33 ms Go ticker was late by p50 41 ms, p95 73 ms
at load 27). Every benchmark added here therefore also reports
`cpu-ns/op`: the process CPU time (getrusage, after a GC of the set-up
garbage) divided by the operations. CPU numbers are given as the range of
2-3 runs; scaling with session size is consistent across runs, absolute
values vary by up to 2x with the load.

## 1. Summary: what makes sxh feel laggy, ranked

The root cause class: **per-message work that scales with the session**,
on the one goroutine that also echoes keys. Bubble Tea calls `Update` and
then `View` for *every* message (daemon event batch, key, animation
frame, command result); the 30 FPS cap only limits terminal flushes, not
`View` calls. During a turn the daemon link delivers up to ~60 event
batches a second (16 ms coalescing), so any per-message cost above ~16 ms
saturates the UI goroutine and keys queue behind the events.

| # | Finding | Measured (CPU) | User-visible effect |
|---|---------|----------------|---------------------|
| 1 | `pushDesktopNotify` update hook JSON-decodes **every** tool call and result of the session on every message while a turn runs | 10.5 ms of the 15-19 ms per streamed delta at 2,000 items (56% of the profile); 14-19 ms per spinner frame at 2,000 items vs 1.7 ms at 100 | Streaming into a long session uses > 1 core; typing while streaming: echo p50 ~100 ms, p95 170-300 ms (idle: 24-36 ms) |
| 2 | Any item change, including **every `tool.output` chunk** of a running command, rebuilds the whole block list (`rebuild` + `groupBlocks`), which JSON-decodes every tool result (`memoryActivity`, unmemoised) | rebuild 0.5 / 26 / 96 ms at 100 / 1,000 / 5,000 items; one tool-output chunk 6-10 / 26-36 / 109-136 ms; one new item 3-6 / 17-26 / 82-128 ms | A chatty `make`/`pytest` in a long session freezes the screen and the keyboard |
| 3 | The per-frame cache key of a group block runs `inspectGroup` (full JSON decode of each member's result) and is computed 2-3 times per visible row (`slotLine` → `gapBefore` → `lines` → `key`) | idle transcript `View` 3.5-7 ms at 120x40/250x70; **80 ms** when the session's Read results are 2,000 lines (150 KB) each | Every frame costs tens of ms in sessions that read big files; scrolling and typing stutter |
| 4 | Streaming a long Markdown block without split points re-parses and re-wraps the whole open block on every delta (quadratic) | long list (19 KB): 18 ms per delta on average, 40 ms per delta in the last 10%; long code fence (17 KB): 5.9 ms average and growing; prose: flat 1.3 ms | Long lists and big code blocks stream ever slower |
| 5 | Transcript-mode search renders the **whole** transcript on the first query and rescans every block on each keystroke | first query 0.64 s (1,000 items) / 3.55 s (5,000); each further keystroke 78 ms / 447 ms | `ctrl+o` then `/` hangs for seconds in long sessions |
| 6 | `ctrl+o` (detailed view) toggle and paging rebuild and re-render | toggle 36-38 ms at 1,000 items; PageUp/PageDown 6-12 ms at 5,000 | Visible hitch on toggle |
| 7 | Composer: the `@`-mention regexp scans the whole draft before the caret several times per key; the `/` menu rebuilds, re-sorts and re-measures every command several times per frame | key with a 2,000-char draft 7-8.5 ms (vs 1.6 ms empty); key with the `/` menu open 5-6.4 ms (69 commands) | Typing slows with long drafts and with many skills/plugins |
| 8 | `View` runs after every message even when nothing visible changed (rejected stale frames, hook results, RPC replies) | app `View` 0.4-3.2 ms per call (120x40 / 250x70) | Multiplies findings 3 and 7 by the message rate |

What is fine (measured, no action needed):

- Idle: a quiet sxh over a 500-item session uses **0.28% (120x40) / 0.53%
  (250x70) of a core** and writes 30 bytes in 60 s: no timers run while
  nothing animates (deadline-driven `anim.Ticker`; Claude Code: 1.2%).
- Terminal output: the cursed renderer diffs cells; a 25 KB streamed
  answer wrote **41 KB in total (1-2 KB/s)** at both 120x40 and 250x70.
  No full-screen repaints during streaming.
- In-process key handling: key press to its `Update` p50 0.25 ms, p95
  0.7 ms (real program, vt emulator); idle echo in the pty harness p50
  24 ms (120x40) / 34 ms (250x70), i.e. the next frame tick.
- Prose streaming is incremental (`streamCache`): flat 1.3 ms per delta.
- Code-block highlighting runs on a background worker (REND-04).

## 2. Findings in detail

### F1. `pushDesktopNotify` scans and decodes the whole session on every message while busy

- **Where:** `internal/tui/app/push.go:37` registers an `UpdateHook`
  that calls `pushDesktopNotify` (`push.go:92`). While `m.busy()` it loops
  over `m.s.Items()` and calls `it.ToolCall()` and `it.ToolResult()`
  (`internal/tui/state`, `json.Unmarshal` of the raw content, not the
  transcript's memoised `decode.go`) for every tool call and result, to
  find `PushNotification` calls.
- **Evidence:**
  `BenchmarkPerfAppHooks` (each hook alone, turn running, 2,000 items):
  `update/push.go:37` = **10.5-11 ms** per call; the next most expensive
  update hook costs 1.7 µs, all 36 update, 16 deadline, 12 frame and 29
  event hooks together < 50 µs. Profile of `BenchmarkPerfAppStreamDelta`
  (2,000 items): `pushDesktopNotify` 56% cum, `state.(*Item).ToolResult`
  55%, `encoding/json` 56%. `BenchmarkPerfAppStreamDelta` CPU per delta:
  1.9-3.4 ms (100 items), 9.7-10.5 ms (1,000), 15-19 ms (2,000);
  `BenchmarkPerfAppStreamUpdateOnly` (no View) 9.6-10 ms at 2,000.
  `BenchmarkPerfAppSpinnerFrame`: 1.7 ms (100) vs 14-19 ms (2,000).
  The pre-existing `BenchmarkStreamDeltas5kInto2kItems` measures
  **22.8 ms per delta**, 5,160 allocations and 356 KB per delta.
  End to end (`TestPerfStreamAndType`, 100-turn session, pty): the 25 KB
  stream used 15-16.5 s of CPU (51-69% of a core) and typing during it
  echoed at p50 98-100 ms, p95 171-298 ms.
- **Why it costs:** O(session items) JSON decoding per message; while a
  turn runs there are 30-60 delta batches plus spinner frames per second.
- **Fix:** make it incremental: remember the index of the last item
  scanned and the set of pending `PushNotification` call ids; on each
  message look only at items appended since, and at results of the pending
  calls (`s.ToolResult(id)`). Better, move it from `RegisterUpdateHook`
  to `RegisterChangeHook` (runs only when events were applied) and react
  to `ch.Items`. Use the memoised decoders (`transcript.toolCall`/
  `resultOf`) or decode only the `name` field.
- **Expected gain:** −10 ms per message at 2,000 items (−55-65% of the
  streaming cost); spinner frames back to ~1.5 ms.
- **Risk:** none visible; notification semantics (seeding on attach, one
  notification per call) must be kept: `push_test.go` covers them.
- **Verify:** `BenchmarkPerfAppHooks/update/push.go` < 20 µs at 2,000
  items; `BenchmarkPerfAppStreamDelta/items=2000` < 4 ms CPU.

### F2. Every item change rebuilds the block list; the rebuild decodes every tool result

- **Where:** `transcript.(*Model).Sync` (`internal/tui/transcript/model.go:153`)
  treats `len(ch.Items) > 0` as structural (`model.go:173`) and calls
  `rebuild` (`model.go:183`), which walks every item, then `groupBlocks`
  (`group.go:341`) → `memberKind` (`group.go:293`) → `toolKind` →
  `memoryActivity` (`group.go:150`): a `json.Unmarshal` of the **whole
  tool result content** of every tool call in the session, not memoised.
  `reduceToolOutput` (`internal/tui/state/reduce_tool.go:142`, return at
  line 193) returns `Change{Items: [call]}` for every live output chunk;
  so do item revisions (`Touch`).
- **Evidence:** `BenchmarkPerfTranscriptRebuild`: 0.5-2.3 / 17-33 /
  95-257 ms at 100 / 1,000 / 5,000 items (13,392 allocations at 5,000).
  `BenchmarkPerfToolOutput` (one `tool.output` chunk + View): 6-10 /
  26-36 / 109-136 ms. `BenchmarkPerfTranscriptNewItem`: 3-6 / 17-26 /
  82-128 ms. Rebuild profile (1,000 items): `groupBlocks` 80% of rebuild,
  `memoryActivity` 49%, `encoding/json` 55%.
- **Why it costs:** O(items) work, dominated by decoding every result,
  for a change to one item.
- **Fix (quick):** memoise `memoryActivity` per (item pointer, rev,
  len) in `decode.go`'s `decodes` cache (as `toolCall`/`resultOf`
  already are), or decode only `data.memory` with a tiny struct over the
  memoised `resultOf`. This alone removes ~50% of rebuild.
  **Fix (proper):** split `state.Change` into *structural* changes (new
  item, turn start/end, hidden/shown, reasoning observed) and *content*
  changes (an item's rev bumped). Content changes need no rebuild: the
  block cache key already carries the item rev (`key()`, `model.go:468`).
  Only re-group the tail (the active turn) when a structural change is at
  the end, which is the normal case while streaming.
- **Expected gain:** tool-output chunk at 5,000 items from ~120 ms to
  < 2 ms; new item from ~100 ms to < 3 ms (tail regroup).
- **Risk:** grouping rules (`groupBlocks`, popsOutOnError, Bash edit-diff
  rows) depend on results arriving; a result arrival must still regroup
  its group. Goldens must stay identical: add a property test that after
  every event of every golden scenario the incremental block list equals
  a full `rebuild()` (same approach as
  `TestStreamIncrementalMatchesWholeRender`).
- **Verify:** `BenchmarkPerfToolOutput/items=5000` < 3 ms CPU;
  `BenchmarkPerfTranscriptNewItem/items=5000` < 5 ms.

### F3. Per-frame cache-key computation re-inspects groups, per row

- **Where:** `transcript.(*Model).View` → for every visible row
  `slotLine(i, off)` (`model.go:684`) → `gapBefore(i)` (`model.go:642`)
  → `lines(i)` and `lines(j)` for the block above → `key(b)`
  (`model.go:468`). For group blocks `key` calls `groupAnimating`
  (`group.go:1071`) → `inspectGroup` (`group.go:458`) → per member
  `inspectTool` + `toolKind` → `memoryActivity` (full JSON decode of the
  result) and, for Bash, `parseGitOps` over the output. This runs even
  for finished groups of old turns. `key` for user-shell items also calls
  `latestItemOf` (`model.go:1004`), an O(items) scan. `fitStrings`
  (`tool.go:904`) re-measures every row's display width every frame.
- **Evidence:** `BenchmarkPerfTranscriptViewIdle` (nothing changed):
  3.5-6.4 ms CPU at 120x40, 6.8-12.7 ms at 250x70, about the same at 100,
  1,000 and 5,000 items (the work is per row, not per item).
  `BenchmarkPerfTranscriptViewIdleBigRead` (300 items, each turn reads a
  file): 1.5-3.3 ms with 2-line results, 6.9-7.2 ms with 200 lines,
  **61-80 ms with 2,000 lines**. App `View` profile (1,000 items,
  250x70): transcript.View 83% of the app View, `key` 64%, `inspectGroup`
  50%, `memoryActivity` 33%, `ansi.StringWidth` 22%.
- **Why it costs:** the key is recomputed for the same block 2-3 times
  per row (40-70 rows), and the group part decodes results whose size is
  unbounded.
- **Fix:** (a) compute each visible block's key once per View (a
  per-View memo keyed by block index), and cache `gapBefore` per block
  for the View; (b) short-circuit `groupAnimating` for groups whose turn
  is terminal (nothing can animate) and memoise `inspectGroup` per
  (block rev sum, now-second, motion); (c) memoise `memoryActivity`
  (as F2); (d) `latestItemOf`: keep the latest user-shell id in
  `state.Session`; (e) let `render` return lines already fitted (it
  does: `fitStrings` at the end of `render`) and skip `fitStrings` in
  `View` for cached rows (only the overlay and pill rows need it).
- **Expected gain:** idle transcript View < 0.5 ms at 250x70, independent
  of result sizes; app View < 1 ms.
- **Risk:** animation boundaries (blink, elapsed seconds, flash, the
  background hint) must still invalidate: keep the time-derived fields in
  the key, only stop re-deriving the static parts. Goldens unaffected.
- **Verify:** `BenchmarkPerfTranscriptViewIdle/items=5000/250x70` < 1 ms;
  `BenchmarkPerfTranscriptViewIdleBigRead/readLines=2000` < 1 ms.

### F4. Streaming: open blocks without a split point are re-rendered whole on every delta

- **Where:** `renderStream` (`stream.go:67`) keeps the closed region and
  re-renders `raw[sc.closed:]` with goldmark on each call; split points
  are only found after a blank line before a non-indented, non-list,
  non-quote line outside a fence (`scan`, `splitSafe`, `stream.go:136`,
  `stream.go:209`). A long list, quote, table or code fence is one open
  region until it ends.
- **Evidence:** `BenchmarkPerfStreamLongAnswer` (100-item session, 16-byte
  deltas, background highlighting on as in the app): prose 10 KB:
  1.26-1.37 ms per delta, flat (last 10%: 1.4-2.9 ms wall). Code fence
  17 KB (300 lines): 5.9 ms average, 11.7 ms wall per delta, 14 ms in the
  last 10%. List 19 KB (300 items): **18.4 ms average, 40 ms per delta in
  the last 10%**, 1.3 GB allocated per answer. Without the background
  worker (synchronous highlighting, as in unit tests) the code fence costs
  160 ms per delta: the app must keep the live fence unhighlighted.
- **Why it costs:** O(open region) per delta = quadratic over a long
  block; and it runs for every delta batch that reaches `View` (up to
  ~60/s), not once per painted frame.
- **Fix:** (a) extend the split logic to list items at the top level
  (a new top-level list item whose previous item is complete can close
  the previous item when the list is tight, keeping the list's loose/tight
  decision and numbering: render items as separate cached runs, or cache
  the rendered prefix of a list and re-render only the last item); (b)
  inside a code fence, cache the wrapped rows of the complete lines and
  only wrap the new lines (a fence's rendering is line-local while
  unhighlighted); (c) render the stream block at most once per paint
  frame (see F8).
- **Expected gain:** long list and code fence back to the prose figure
  (~1.3 ms per delta, flat).
- **Risk:** Markdown semantics (loose vs tight lists, lazy continuation,
  list numbering) must be preserved exactly; `TestStreamIncrementalMatchesWholeRender`
  is the guard (extend its documents with 300-item lists and long fences).
- **Verify:** `BenchmarkPerfStreamLongAnswer/list` and `/code`:
  ns/delta-last10% within 1.5x of the average.

### F5. Transcript-mode search renders and scans everything

- **Where:** `refreshSearch` (`search.go:94`), called from `overlay`
  (`navigate.go:373`) on every View while a query is set, walks every
  block: `m.lines(i)` (renders blocks never shown, cold), `gapBefore`,
  then `ansi.Strip` + `strings.ToLower` per line. The search is marked
  dirty by every structural change and **every stream change**
  (`Sync`, `model.go:176`), so a query left open while a turn streams
  rescans everything per message.
- **Evidence:** `BenchmarkPerfSearch`: cold first query 0.64 s (1,000
  items) / 3.55 s (5,000); warm, one query keystroke 78 ms / 447 ms.
- **Fix:** keep a plain-text, lower-cased index per block keyed by its
  cache key (built lazily, reused across keystrokes); refine the match
  list when the query grows (only blocks that matched the shorter query
  can match the longer); run the cold build off the UI goroutine in
  chunks (results streamed into the match list, "searching…" while it
  runs); do not mark dirty on stream changes unless the stream block
  itself is indexed.
- **Expected gain:** keystrokes < 5 ms; first query non-blocking.
- **Risk:** match positions must stay identical (highlight overlay);
  Claude Code's `/` search counts matches the same way.
- **Verify:** `BenchmarkPerfSearch/warm/items=5000` < 5 ms.

### F6. Detailed-view toggle and paging

- **Where:** `View` with a changed `Detailed` option calls `rebuild`
  (F2) and invalidates every visible key; `ScrollBy` → `move` → `slot`
  renders blocks walked over (cold).
- **Evidence:** `BenchmarkPerfDetailedToggle` 36-38 ms (1,000 items);
  `BenchmarkPerfScroll` 6-12 ms per page at 5,000 items.
- **Fix:** follows from F2 (rebuild without decoding) and F3; for
  paging, render the blocks of the next page ahead in the idle time.
- **Verify:** toggle < 5 ms; page < 3 ms.

### F7. Composer: regexp over the whole draft, menus rebuilt per call

- **Where:** `composer.(*Model).mentionToken` (`mention.go:318`) runs
  `mentionBefore` (`(?:^|\s)@(...)$`, unanchored at the start) over
  `string(m.buf[:m.cur])` (a []rune → string copy) each time
  `activeToken` (`menu.go:113`) is called; `MenuOpen`, `selectedRow`,
  `MenuView`, `MentionQuery`, `syncMentions` and the footer each call it,
  several times per key. The `/` menu: `MenuItems` (`menu.go:84`) merges
  every source and the app's `menuItems` re-runs `commandEntries` and
  `commands.MenuOrder` (a stable sort) on each call; `slashNameWidth`
  (`slashview.go:41`) measures every command each frame.
- **Evidence:** `BenchmarkPerfAppKeypress` (2,000 items, idle): empty
  draft 1.6-3.8 ms, 2,000-char draft 7-9 ms, 10,000 chars 6.4-6.9 ms
  (profile: `mentionToken` 42%, regexp backtracking 35%).
  `BenchmarkPerfAppSlashMenu`: 5-6.4 ms per key with the menu open and 69
  commands (profile: `SlashMenuView` 44%, `MenuItems` 27%, sort 14%);
  it grows linearly with skills, plugins and MCP prompts.
- **Fix:** find the token by scanning back from the caret to the previous
  whitespace (bounded) instead of a `$`-anchored regexp over the prefix;
  memoise `activeToken` per (buffer revision, caret). Build the menu item
  list once per change of its sources (skills/plugins/MCP events) and the
  ranked rows once per query; cache `slashNameWidth`.
- **Expected gain:** key echo work independent of draft length (< 1.5 ms);
  `/` menu key < 1 ms at 300 commands.
- **Risk:** token boundaries (quoted mentions, mid-input `/`) must stay
  identical: composer tests cover them.
- **Verify:** `BenchmarkPerfAppKeypress/draft=10000` within 20% of
  `draft=0`; `BenchmarkPerfAppSlashMenu` < 1 ms.

### F8. View is computed per message, not per frame

- **Where:** Bubble Tea v2.2.0 `eventLoop` calls `p.render(model)` →
  `model.View()` after every `Update` (`tea.go:954`), and the renderer
  only flushes the latest view at 30 FPS (`app.go:377` `PaintFPS`,
  `tea.go:1614` ticker). sxh's `Update` returns early for stale animation
  frames (`update.go` `anim.FrameMsg`) but `View` still runs.
- **Evidence:** app `View` alone 0.4-3.2 ms CPU (`BenchmarkPerfAppView`);
  with F3's big results 60-80 ms. During streaming 30-60 messages per
  second plus spinner frames each pay a full `View`.
- **Fix:** keep a dirty flag in the app model (set by any Update that
  changed state, by time-derived deadlines reached, by resize) and return
  the previously built `tea.View` when clean; or render lazily: compute
  the frame only when the renderer flushes (Bubble Tea has no such hook;
  it needs a small fork or an upstream change: `View` called from
  `flushFrame` instead of after each `Update`). Claude Code's Ink renderer
  throttles renders the same way (paint grid ~100 ms measured,
  docs/cc-parity/knowledge/14-tui.md §animation).
- **Expected gain:** `View` calls drop from per message (30-60+/s while
  streaming) to ≤ 30/s; together with F1-F4 the UI goroutine stays below
  ~10% of a core while streaming into a 5,000-item session.
- **Risk:** `View` must stay a pure function of the model (goldens are
  rendered by calling `View`/`Render` directly, so they do not change).
  A missed dirty mark would show a stale frame: make "dirty" the default
  (opt-out for known no-op messages: stale `FrameMsg`, `HighlightReady`
  with no visible change) rather than opt-in.
- **Verify:** a counter test: streaming 1,000 deltas at 2 ms intervals
  calls `View` ≤ 35 times per second (extends `TestL2PaintBudget`).

### Other observations (smaller)

- `daemonlink` coalescing (`stream.go` `appendEphemeral`/`mergeField`,
  `internal/tui/daemonlink/stream.go:323,341`) re-decodes and re-encodes
  the growing merged delta JSON for each event of a batch (quadratic in
  the batch, capped at 32 KiB). Belongs with the wire study.
- The 25 KB stream took 24-30 s end to end in the pty harness for ~2,100
  chunks scripted 4 ms apart (≥ 8.4 s); about 4 s of that were the typing
  probes. The rest is either daemon-side pacing or back-pressure from the
  saturated TUI (F1): the wire/daemon studies should check whether the
  daemon slows a turn down when a client reads slowly.
- Key echo floor: the echo is painted at the next 30 FPS tick (p50 7-24
  ms idle in-process and in the pty). Under the study's machine load the
  tail is dominated by OS scheduling (a 33 ms ticker is late by up to
  165 ms), not by sxh. On an unloaded machine expect ≤ 33 ms + work.
- The full-output check (`full_output.go:39`) schedules a 100 ms tick on
  every key, mouse event and resize when the daemon has `artifacts_read`;
  each tick is one more `Update` + `View`. Harmless once F8 lands;
  meanwhile it doubles the `View` calls while typing.
- No CPU profiling hook in sxh: add `SXH_CPUPROFILE=<file>` (dev-only,
  documented) so field reports of lag can be diagnosed; `/heapdump`
  exists for memory only.

## 3. Quick wins vs larger projects

Quick wins (small, local, no visible change; each guarded by a benchmark
added in this study):

1. F1: make `pushDesktopNotify` incremental / a change hook. ~30 lines.
   Biggest single win while streaming in long sessions.
2. F2/F3: memoise `memoryActivity` in `decode.go` (and decode only the
   `data.memory` field). ~20 lines. Halves rebuild and idle View.
3. F3: per-View memo of block keys and `gapBefore`; terminal-turn
   short-circuit in `groupAnimating`. ~60 lines.
4. F7: bounded backward token scan for `@`/`/`; memoise `activeToken`;
   build menu items once per source change. ~100 lines.
5. F5: do not mark the search dirty on stream changes; incremental
   refine when the query grows. ~50 lines.

Larger projects:

6. F2: structural vs content changes in `state.Change`; tail-only
   regrouping (incremental block list) with a full-rebuild equivalence
   property test. ~400-600 lines in `state` and `transcript`.
7. F8: View per frame (dirty flag, or a renderer hook in a Bubble Tea fork).
8. F4: incremental rendering of long lists and code fences in the stream.
9. F5: searchable plain-text index per block, cold build off the UI
   goroutine.

Dependencies on other areas:

- Daemon↔TUI wire: event batch rate and size, `mergeField` re-encoding,
  whether payloads could carry pre-decoded fields (tool name, call id,
  memory kind) so the TUI never decodes full results on the UI goroutine.
- Daemon runtime: whether slow clients slow the turn (see "Other
  observations"); tool-output event rate (a chatty command can emit
  hundreds of chunks per second; F2 multiplies each by O(session)).
- Start-up/attach: `Load` of a long snapshot does one rebuild and decodes
  every result once (F2's memo also speeds attach/resume).

## 4. Structural causes and refactor options

What makes this area slow by construction, and what a redesign looks
like.

### 4.1 Causes

1. **Pull-based rendering with derived state recomputed on read.** The
   transcript keeps raw `state.Item`s (JSON content) and derives
   everything (tool kind, group membership, phase, animation, git ops,
   memory kind) on each read: in `rebuild`, in `key`, in `render`. Some
   decodes are memoised in a global, mutex-guarded cache
   (`decode.go`), others are not; nothing owns "the decoded view of an
   item".
2. **One undifferentiated change signal.** `state.Change.Items` means
   both "a new item" and "an item's content moved"; the transcript must
   assume the structure changed and rebuilds O(items).
3. **Per-message View with O(session) hooks.** Bubble Tea calls `View`
   after each message; feature seams (`RegisterUpdateHook`, 36 of them;
   deadline and frame hooks) run on every message with no contract on
   their cost, and one of them (F1) is O(session).
4. **Cache keys computed, not stored.** The block cache is correct but
   its key is recomputed per row from the session (maps, decodes,
   `inspectGroup`), so a cache hit costs nearly as much as a render for
   group blocks.
5. **Whole-transcript operations on the UI goroutine** (search, detailed
   toggle, paging over cold blocks).

### 4.2 Redesign

- **A decoded item model.** When `state` applies an item (or a new
  revision), decode once into a typed record (`ToolCallInfo{ID, Name,
  Args summary, Kind, Memory}`, `ToolResultInfo{CallID, IsErr, Output
  excerpt, ExitCode, Truncated, ArtifactID}`); the transcript reads the
  typed fields only. Remove the global `decodes` cache. Touches
  `internal/tui/state` (item reducers, ~500 lines), `transcript/decode.go`
  and its ~40 call sites (~800 lines changed, mostly mechanical).
- **Structural change events and an incremental block list.** `state`
  emits `Appended(items)`, `Changed(item)`, `TurnEnded(turn)`; the
  transcript keeps blocks per turn and regroups only the affected turn
  (normally the last). Old turns' blocks become immutable once their turn
  is terminal. Touches `state/apply.go` (`Change`), `transcript/model.go`
  (`Sync`, `rebuild`), `transcript/group.go` (`groupBlocks` per turn),
  `transcript/chat.go`, `focus.go` (~1,000 lines).
- **Stored block revisions.** Each block stores its own revision (bumped
  by the change events) and a "can animate" flag computed once (false for
  terminal turns); `key()` becomes a struct of stored fields plus the
  frame time for animating blocks only. Per-View layout (slot heights,
  gaps) is cached and invalidated by block revisions and width.
- **Frame-driven rendering.** The app marks the model dirty in `Update`;
  `View` returns the cached frame when clean. Optional follow-up: a thin
  Bubble Tea fork that calls `View` from the renderer tick (one `View`
  per paint), which also coalesces deltas without app logic.
- **Hook contract.** Update/deadline/frame hooks must be O(1) in session
  size; anything that needs to look at items becomes a `ChangeHook` over
  the changed ids. A test runs every registered hook against a
  5,000-item session and fails above a budget (as
  `BenchmarkPerfAppHooks` measures today).
- **Background work for whole-transcript scans** (search index, export,
  `/context`-style summaries) with results posted back as messages.

### 4.3 Incremental path behind the existing tests

1. Land the quick wins (F1, F2/F3 memo, F7) with the new benchmarks as
   budgets; no golden changes.
2. Add the equivalence property test: after every event of every golden
   scenario (`internal/tui/transcript/scenarios_test.go`,
   `golden_test.go`) and every `tests/tui` script, the incremental block
   list and rendering equal a full rebuild at 3 widths.
3. Introduce typed decoded records behind the existing accessor functions
   (`toolCall`, `resultOf`, `inspectTool` keep their signatures, read the
   record), then delete the global cache.
4. Split `state.Change`; switch `Sync` to per-turn regrouping guarded by
   step 2's test.
5. Stored block revisions and per-View layout cache; then the dirty-flag
   `View`.
6. Search index and background scans.

### 4.4 What must not change

- Every screen: `internal/tui/**/testdata` goldens and `tests/tui`
  captures stay byte-identical; Claude Code parity rules
  (docs/differences-from-cc.md, docs/cc-parity/) on grouping, whole-row
  streaming (REND-05), animation timings (spinner 2.0 s loop, blink,
  flash), paint budget ≤ 30/s (ARCH-10), idle with zero timers.
- The daemon protocol: the redesign is client-side; if the wire adds
  pre-decoded fields (tool name, memory kind) they must be optional
  (old daemons), so the TUI keeps a decode fallback.
- View purity: `Render(w, h)` stays a pure function of the model (tests
  and the linear renderer call it directly).

## 5. How to reproduce

All benchmarks run only with `-bench` (nothing added to CI's suite); the
end-to-end scenarios run only with `SXH_PERF=1`. Use
`GOFLAGS=-buildvcs=false`. Report `cpu-ns/op` on a shared machine.

```sh
# Transcript model (internal/tui/transcript/perf_bench_test.go)
go test -run '^$' -bench 'Perf' -benchmem -benchtime=30x ./internal/tui/transcript/
#   PerfTranscriptViewIdle        idle View, 100/1,000/5,000 items, 120x40 and 250x70   (F3)
#   PerfTranscriptViewIdleBigRead idle View with 2/200/2,000-line Read results          (F3)
#   PerfTranscriptRebuild         block-list rebuild alone                              (F2)
#   PerfTranscriptNewItem         a durable item arrives                                (F2)
#   PerfToolOutput                one live tool-output chunk                            (F2)
#   PerfStreamLongAnswer          prose / code fence / list streamed in 16-byte deltas  (F4; -benchtime=1x)
#   PerfSearch                    transcript search, cold and per keystroke             (F5)
#   PerfScroll, PerfDetailedToggle                                                      (F6)

# App model (internal/tui/app/perf_study_bench_test.go, perf_test.go)
go test -run '^$' -bench 'PerfApp|StreamDeltas|Keypress10k' -benchmem -benchtime=60x ./internal/tui/app/
#   PerfAppStreamDelta      one delta (Update+View) at 100/1,000/2,000 items        (F1, F8)
#   PerfAppStreamUpdateOnly the delta's Update alone at 2,000 items                  (F1)
#   PerfAppView             View alone, idle and busy, two sizes                    (F3, F8)
#   PerfAppSpinnerFrame     one animation frame while a turn runs                    (F1)
#   PerfAppKeypress         typing with a 0/2,000/10,000-char draft                  (F7)
#   PerfAppSlashMenu        typing with the / menu open                              (F7)
#   PerfAppHooks            every registered update/deadline/frame/event hook alone  (F1, hook budget)

# Real program, vt emulator, key press to first terminal write
SXH_PERF=1 go test -run TestPerfL2KeyEcho -v ./internal/tui/app/

# Real binaries in a pty against a scripted daemon (tests/tui/perf_e2e_test.go)
SXH_PERF=1 SXH_PERF_TURNS=100 go test ./tests/tui/ -run 'TestPerf' -v -timeout 45m
#   TestPerfIdleCPU        idle CPU and bytes over 60 s (SXH_PERF_IDLE=<s>)
#   TestPerfKeyEcho        keystroke echo, idle
#   TestPerfStreamAndType  CPU, bytes/s and keystroke echo while a 25 KB answer streams
#   SXH_PERF_STRACE=<file> runs sxh under strace -tt (read/write) to time a key
# Each run also prints a "machine baseline" (lateness of a 33 ms ticker
# in the test process) so latency numbers can be read against the load.

# Profiles (pprof)
go test -c -o /tmp/app.test ./internal/tui/app/
/tmp/app.test -test.run '^$' -test.bench 'PerfAppStreamDelta/items=2000' -test.benchtime=150x -test.cpuprofile /tmp/stream.prof
go tool pprof -top -cum /tmp/app.test /tmp/stream.prof
```

Suggested budgets for the PRDs (CPU per operation, 5,000-item session
unless noted; today's value in brackets):

| Benchmark | Budget | Today |
|-----------|--------|-------|
| PerfAppStreamDelta/items=2000 | < 3 ms | 15-19 ms |
| PerfAppHooks (each hook) | < 50 µs | push.go 10.5 ms |
| PerfToolOutput/items=5000 | < 3 ms | 109-136 ms |
| PerfTranscriptNewItem/items=5000 | < 5 ms | 82-128 ms |
| PerfTranscriptViewIdle/items=5000/250x70 | < 1 ms | 6.8-10 ms |
| PerfTranscriptViewIdleBigRead/readLines=2000 | < 1 ms | 61-80 ms |
| PerfStreamLongAnswer/list ns/delta-last10% | < 2 ms | 40 ms (wall) |
| PerfSearch/warm/items=5000 | < 5 ms | 447 ms |
| PerfAppKeypress/draft=10000 | < 2 ms | 6.4-6.9 ms |
| PerfAppSlashMenu | < 1 ms | 5-6.4 ms |
| TestPerfStreamAndType CPU share (100 turns) | < 15% of a core | 51-69% |
| TestPerfIdleCPU | < 1% | 0.28-0.53% (keep) |

## 6. Raw numbers (excerpts)

```
# load average 2.3-22 during these runs; cpu-ns/op is the stable column
BenchmarkPerfAppStreamDelta/items=100     cpu-ns/op=1889817   allocs/op=714
BenchmarkPerfAppStreamDelta/items=1000    cpu-ns/op=9748850   allocs/op=2904
BenchmarkPerfAppStreamDelta/items=2000    cpu-ns/op=15305883  allocs/op=5419
BenchmarkPerfAppStreamUpdateOnly          cpu-ns/op=9558750   allocs/op=5006
BenchmarkPerfAppSpinnerFrame/items=100    cpu-ns/op=1741817
BenchmarkPerfAppSpinnerFrame/items=2000   cpu-ns/op=13840383
BenchmarkPerfAppKeypress/draft=0          cpu-ns/op=1568483
BenchmarkPerfAppKeypress/draft=2000       cpu-ns/op=8486167
BenchmarkPerfAppSlashMenu                 cpu-ns/op=4951350   commands=69
BenchmarkPerfAppHooks/update/push.go:37   10470945 ns/op  297818 B/op  4926 allocs/op
BenchmarkPerfTranscriptRebuild/items=5000 cpu-ns/op=95502900  allocs/op=13391
BenchmarkPerfToolOutput/items=5000        cpu-ns/op=135552700 allocs/op=14101
BenchmarkPerfTranscriptViewIdleBigRead/readLines=2000/120x40  cpu-ns/op=80111100
BenchmarkPerfStreamLongAnswer/list/19170B  cpu-ns/op=18441984  ns/delta-last10%=40177155
BenchmarkPerfSearch/cold/items=5000       cpu-ns/op=3551107275
BenchmarkPerfSearch/warm/items=5000       cpu-ns/op=447275375
BenchmarkStreamDeltas5kInto2kItems        22763411 ns/delta  356 KB/delta  5160 allocs/delta

# pty e2e, 100-turn session (500 items), motion full
PERF idle 120x40: 170ms CPU in 60s (0.28%), 30 bytes written
PERF idle 250x70: 320ms CPU in 60s (0.53%), 30 bytes written
PERF idle typing 120x40: echo p50 23.9ms p95 26.2ms
PERF stream 120x40: 29.71s wall, 15.02s CPU (51% of a core), 41150 bytes (1 KB/s)
PERF typing while streaming 120x40: echo p50 100.5ms p95 297.9ms
PERF stream 250x70: 23.8s wall, 16.5s CPU (69% of a core), 40375 bytes (2 KB/s)
PERF typing while streaming 250x70: echo p50 98.0ms p95 171.2ms
```
