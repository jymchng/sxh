# PRD-01: A TUI whose per-frame and per-event cost does not grow with the session

Owner instruction OWN-070. Evidence: [research/tui.md](research/tui.md)
(benchmarks in `internal/tui/transcript/perf_bench_test.go`,
`internal/tui/app/perf_study_bench_test.go`, e2e in
`tests/tui/perf_e2e_test.go`).

## 1. Problem

Bubble Tea calls `Update` and then `View` for every message: each daemon
event batch (up to ~60/s while a turn runs), key, animation frame and
command result. The 30 FPS cap limits terminal flushes, not `View` calls.
Several per-message paths do work proportional to the session, all on
the goroutine that also echoes keys:

| Finding | Cost (CPU) | Effect |
|---|---|---|
| F1 `pushDesktopNotify` update hook (`app/push.go`) JSON-decodes every tool call and result of the session on every message while a turn runs | 10.5 ms per call at 2,000 items (56 % of a delta's cost) | Streaming into a 100-turn session uses 51–69 % of a core; key echo p50 ~100 ms, p95 170–300 ms (idle 24–36 ms) |
| F2 Any item change, including each live `tool.output` chunk, rebuilds the whole block list; the rebuild decodes every tool result (`memoryActivity`, unmemoised) | rebuild 0.5 / 26 / 96 ms at 100 / 1k / 5k items; one chunk 6–10 / 26–36 / 109–136 ms | A chatty command freezes screen and keyboard |
| F3 The cache key of a group block runs `inspectGroup` (decode of each member's result) 2–3 times per visible row | idle `View` 3.5–7 ms; 61–80 ms when the session has 2,000-line Read results | Every frame costs tens of ms; scrolling and typing stutter |
| F4 Long lists and code fences re-parse the whole open block per delta | 19 KB list: 18 ms per delta average, 40 ms at the end; 17 KB fence: 5.9 ms and growing | Long lists and code stream ever slower |
| F5 Transcript search renders everything on the first query and rescans per key; marked dirty on every stream change | 0.64 s (1k) / 3.55 s (5k) first query; 78 / 447 ms per key | `ctrl+o` then `/` hangs |
| F6 `ctrl+o` toggle and paging | 36–38 ms toggle at 1k; 6–12 ms per page at 5k | Hitch on toggle |
| F7 Composer: the `@` regexp scans the whole draft several times per key; the `/` menu is rebuilt, sorted and measured several times per frame | 7–9 ms per key with a 2,000-char draft; 5–6.4 ms per key with the `/` menu (69 commands), growing with skills and plugins | Typing slows with long drafts and many skills |
| F8 `View` runs after every message, even when nothing visible changed | 0.4–3.2 ms per call | Multiplies F3 and F7 |

Root design causes (research/tui.md §4.1): derived state recomputed on
read from raw JSON items; one undifferentiated `state.Change` signal;
per-message `View` and O(session) hooks with no cost contract; cache keys
computed instead of stored; whole-transcript operations on the UI
goroutine.

## 2. Goals

1. Per-event and per-frame TUI cost is independent of session length for
   everything except operations that are inherently whole-transcript
   (export, first search), and those run off the UI goroutine.
2. Typing stays as responsive during a streamed turn in a 5,000-item
   session as when idle.
3. No visible change: every golden and capture stays byte-identical.

Non-goals: changing what is drawn, animation timings, or the terminal
renderer (it already diffs cells well).

## 3. Budgets (laptop-class; the CI guards use CPU time or counts, PRD-06)

| Metric | Today | Target |
|---|---|---|
| One streamed delta (`Update`+`View`) at 2,000 items | 15–19 ms CPU | ≤ 1.5 ms, flat from 100 to 5,000 items |
| One `tool.output` chunk at 5,000 items | 109–136 ms | ≤ 1 ms |
| One new item at 5,000 items | 82–128 ms | ≤ 2 ms |
| Idle `View`, any session, 250x70 | 3.5–80 ms | ≤ 1 ms (cached frame ≤ 50 µs) |
| Key echo while streaming into a 500-item session (pty) | p50 ~100 ms, p95 170–300 ms | p50 ≤ 35 ms, p95 ≤ 50 ms (one frame tick) |
| Key with a 10,000-char draft | 7–9 ms at 2,000 chars | ≤ 1 ms |
| Key with the `/` menu open, 500 commands | 5–6.4 ms at 69 | ≤ 1 ms |
| Streaming a 20 KB list or code fence | 18–40 ms per delta | ≤ 2 ms per delta, flat |
| First search query at 5,000 items | 3.55 s on the UI goroutine | UI stays responsive (≤ 16 ms per message); result ≤ 300 ms |
| Each update/deadline/frame hook at 5,000 items | up to 10.5 ms | ≤ 50 µs each |
| Idle CPU (unchanged) | 0.28–0.53 % | ≤ 0.6 % |

## 4. Requirements

**Quick wins (phase 0; no structural change):**

- **PERF-TUI-01** `pushDesktopNotify` becomes O(changed items): it keeps
  its own state per call id and looks only at the items a change names
  (a change hook), not at the whole session.
- **PERF-TUI-02** `memoryActivity` and the other result decoders are
  memoised per item revision; decode only the fields needed
  (`data.memory`, tool name, exit code), not the whole result.
- **PERF-TUI-03** Per-`View` memo of block keys and gaps: `key()` and
  `gapBefore` are computed once per block per `View`; `groupAnimating`
  returns false at once for blocks of a finished turn.
- **PERF-TUI-04** Composer: find the active `@` or `/` token with a
  bounded backward scan from the caret; memoise `activeToken` per
  (draft revision, caret); build menu items once per change of their
  sources (commands, skills, files), not per frame.
- **PERF-TUI-05** The transcript search index is not invalidated by
  stream deltas of the live block; a growing query refines the previous
  result set.

**Structural (phases 1–3):**

- **PERF-TUI-10 Decoded item model.** `internal/tui/state` decodes each
  item once per revision into typed records (`ToolCallInfo`,
  `ToolResultInfo` with the excerpt, exit code, truncation, memory kind);
  the transcript and app read the typed fields. The global mutex-guarded
  `decodes` cache in `transcript/decode.go` is removed. Accessor
  functions (`toolCall`, `resultOf`, `inspectTool`) keep their
  signatures during the migration.
- **PERF-TUI-11 Typed change events.** `state.Change` distinguishes
  `Appended(ids)`, `Changed(id, revision)`, `TurnEnded(turn)`,
  `Reset`; consumers stop treating every change as structural.
- **PERF-TUI-12 Incremental block list.** The transcript keeps blocks
  per turn; it regroups only the affected turn (normally the last).
  Blocks of a finished turn are immutable. A full rebuild happens only
  on `Reset` (attach, rewind, compaction, width change for layout
  only).
- **PERF-TUI-13 Stored block revisions and layout cache.** Each block
  stores its revision and a "can animate" flag; `key()` is a struct of
  stored fields (plus frame time for animating blocks only). Slot
  heights and gaps are cached per (revision, width).
- **PERF-TUI-14 Frame-driven `View`.** `Update` marks the model dirty;
  `View` returns the cached frame when clean. Owner decision O-TUI-1
  below decides between an app-side dirty flag (default) and a thin
  Bubble Tea change that calls `View` from the renderer tick.
- **PERF-TUI-15 Hook cost contract.** Update, deadline and frame hooks
  must be O(1) in session size; anything that looks at items is a change
  hook over the changed ids. A test runs every registered hook against a
  5,000-item session and fails above the budget (PRD-06).
- **PERF-TUI-16 Incremental streaming of long blocks.** Lists render per
  closed list item and code fences per closed line; only the open tail
  is re-parsed per delta. Prose keeps today's `streamCache`.
- **PERF-TUI-17 Whole-transcript work off the UI goroutine.** The search
  index (plain text per block) is built in the background and kept up to
  date per change; `ctrl+o` toggle and paging render only the visible
  window plus a margin; results come back as messages.
- **PERF-TUI-18 Pre-decoded wire fields (optional).** When the daemon
  advertises them (PRD-02 PERF-WIRE-12), the TUI uses the tool name,
  call id, exit code and memory kind carried on the event instead of
  decoding the full result; it keeps the decode fallback for older
  daemons.
- **PERF-TUI-19 History tail (PRD-05).** The transcript model represents
  "older items not loaded" and asks for them as described in PRD-05.

## 5. Design notes

- Equivalence first: before switching to the incremental block list, add
  a property test that, after every event of every golden scenario
  (`internal/tui/transcript/scenarios_test.go`, `golden_test.go`) and
  every `tests/tui` script, the incremental block list and its rendering
  equal a full rebuild at three widths (40, 120, 250). It stays as a
  permanent guard.
- The linear (screen-reader) renderer and tests call `Render(w, h)`
  directly; it stays a pure function of the model.
- Change hooks receive the change event, so feature code (push
  notifications, footer pills, agents panel) never scans the session.

## 6. Rollout

1. PERF-TUI-01..05 with their benchmarks as budgets (no golden changes).
2. The equivalence property test.
3. PERF-TUI-10 behind the existing accessors; delete the global cache.
4. PERF-TUI-11 and PERF-TUI-12, guarded by step 2.
5. PERF-TUI-13, then PERF-TUI-14.
6. PERF-TUI-16, PERF-TUI-17; PERF-TUI-18 when PRD-02 lands; PERF-TUI-19
   with PRD-05.

## 7. Must not change

- Every screen and every Claude Code parity rule on grouping, whole-row
  streaming (REND-05), animation timings (spinner 2.0 s loop, blink,
  flash), paint budget ≤ 30/s (ARCH-10), and an idle TUI with zero
  timers.
- `View` purity and the linear renderer's output.
- Behaviour against old daemons (optional wire fields only).

## 8. Owner decisions

- **O-TUI-1 Frame-driven `View`**: app-side dirty flag (no dependency
  change; default) or a small Bubble Tea fork/upstream change that calls
  `View` once per paint (removes the remaining per-message `View` calls
  entirely). Recommendation: dirty flag first; revisit if the budgets are
  not met.
- **O-TUI-2 Field profiling**: add a dev-only `SXH_CPUPROFILE=<file>`
  (and the same for the daemon) so lag reports come with a profile
  (PRD-06 PERF-GUARD-06). No visible change.

## 9. Verification

- The study's benchmarks become budget tests (PRD-06): `PerfAppStreamDelta`,
  `PerfToolOutput`, `PerfTranscriptNewItem`, `PerfTranscriptViewIdle(BigRead)`,
  `PerfAppKeypress`, `PerfAppSlashMenu`, `PerfStreamLongAnswer`,
  `PerfSearch`, `PerfAppHooks`, measured in `cpu-ns/op`.
- `tests/tui` `TestPerfStreamAndType` key-echo percentiles on the pty
  backend, read against its machine-baseline probe.
- All goldens unchanged; the equivalence property test green.
