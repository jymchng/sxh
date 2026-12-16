# sxh performance overhaul plan (OWN-070)

The owner's end goal: "a plan for an overhaul or refactor to make sxh run
faster". This plan turns PRD-01..06 into phases of parallel workstreams,
each shippable on its own, each measured against the PRD budgets, and
each leaving every screen and every Claude Code parity rule unchanged.

## 1. The refactor in one picture

Today every layer pulls and recomputes:

```
TUI  ── per message: Update + View, O(session) hooks, rebuild blocks, decode results
 │      ~25 serial RPCs at start; refetch context/settings/commands per turn
wire ── one request at a time per connection; ids-only events + follow-up RPCs;
 │      478 B per token, dropped on backlog; full-history attach, decoded 3×
daemon─ per step: re-read session row (×400), re-parse SQL, rebuild prompt/notices,
        stat the workspace (×2,000), one transaction per fact, poll every 10–50 ms
```

After the overhaul, state lives where it is used and flows as changes:

```
TUI  ── typed item records decoded once; per-turn incremental blocks; View per frame;
 │      change hooks only; whole-transcript work in the background; history paged
wire ── parallel reads, ordered writes per session; self-contained events;
 │      merged compact deltas, encoded once; one session.open; tail snapshots;
 │      pushed / etag'd derived state
daemon─ SessionState in memory per live session (write-through), turn/call context
        passed to hooks, append-only history, batched writes at step boundaries,
        prepared statements, cached workspace facts, event-driven, sleeps when idle
```

## 2. Phases

Each phase ends with a release (version bump, `ci` green on main, tag),
a measurement run of the study harnesses on a quiet machine, and a
PROGRESS.md entry with the numbers against the budgets.

### Phase 0 — Guards and quick wins (no interface change)

Goal: the biggest felt lag gone quickly, and the counters in place so
nothing regresses. Expected: typing while streaming back to idle latency
in sessions up to ~2,000 items; tool-call gap and daemon CPU per call
down ≥ 60 %; `-p` 2 s faster; start-up 0.5–1.5 s faster; idle daemon
near zero.

| Stream | Requirements | Owns (files) |
|---|---|---|
| P0-TUI | PERF-TUI-01..05, PERF-WIRE-06 (TUI side), PERF-GUARD-01, -07 (TUI paths) | `internal/tui/app` (push.go, composer menus), `internal/tui/transcript` (decode.go, model.go, group.go, search), `internal/tui/composer` |
| P0-DMN | PERF-DMN-01..07, PERF-WIRE-07, PERF-GUARD-02 | `internal/storage/sqlite`, `internal/application` (sessions, settings, tasklist), `internal/extensions/module` (bundled, settings_policy), `internal/events/dispatcher`, `internal/history`, `internal/workflow`, `internal/trust`, migrations |
| P0-WIRE | PERF-WIRE-01..05, PERF-GUARD-03, -04, -05 | `internal/server` (route specs, dispatch), `pkg/client`, `internal/tui/daemonlink` (stream.go), `internal/application/agents.go` (runTap only) |
| P0-BOOT | PERF-BOOT-01..04, -07..09, PERF-GUARD-06, -10 | `cmd/sxh` (headless.go, launch), `cmd/sxh-daemon`, `internal/netx`, `internal/tui/daemonlink/autostart.go`, chroma registration |

Conflicts handled by ownership: `internal/application/agents.go` is P0-WIRE's
for `runTap` only; P0-DMN does not touch it in this phase. Route specs in
`internal/server` belong to P0-WIRE; P0-DMN's `session.context` change is
inside `internal/history` / `internal/application`.

### Phase 1 — The state model (the refactor proper)

Goal: costs stop growing with session length. Expected: pre-request
≤ 80 ms at 2,000 items; per-event TUI cost flat to 5,000 items; any read
answered while a slow one runs.

| Stream | Requirements | Owns |
|---|---|---|
| P1-DMN | PERF-DMN-10..17, PERF-GUARD-09 | `internal/application` (sessions, events, modules' hook seams), `internal/runtime/agent`, `internal/homestore`, `internal/storage/sqlite` (events, conversation), `internal/settings`, `internal/instructions`, `internal/workspace` |
| P1-WIRE | PERF-WIRE-10, -11, -12 | `internal/server` (dispatch, conn, subscribe), `internal/events/dispatcher` (record attach), `docs/protocol*` |
| P1-TUI | PERF-TUI-10, -11, -12, -15, PERF-GUARD-08 | `internal/tui/state`, `internal/tui/transcript` |
| P1-BOOT | PERF-BOOT-11 | `cmd/sxh-daemon/main.go`, `internal/application/daemon.go` (Open/Start split), `internal/server` ready gate (coordinated with P1-WIRE: P1-BOOT adds the gate in a separate file) |

Order inside the phase: P1-DMN steps 5→8 of PRD-03 §5 (batched writes
before `SessionState`); P1-WIRE lanes before inline events; P1-TUI the
equivalence test first. P1-WIRE's inline records need P1-DMN's commit to
return the records: agree the `Commit` return type at the phase start.

### Phase 2 — Streaming and history

Goal: lossless, compact streaming and O(screen) attach. Expected:
publish → TUI ≤ 5 ms p95; 0 % text lost; attach at 5,000 items ≤ 50 ms;
long lists and fences stream flat.

| Stream | Requirements | Owns |
|---|---|---|
| P2-WIRE | PERF-WIRE-13, -14, -16; PERF-HIST-01..03 | `internal/runtime/agent` (publish merge), `internal/server` (queue, compact frames), `pkg/client` (compact decode), `internal/history` (tail, paging) |
| P2-TUI | PERF-TUI-13, -14, -16, -17, -18, -19; PERF-HIST-05, -06, -08 | `internal/tui/transcript`, `internal/tui/state`, `internal/tui/app` (dirty-flag View, background jobs), `internal/tui/daemonlink` (paged attach) |

Owner decision O-TUI-1 (dirty flag vs Bubble Tea change) is needed at
the start of this phase.

### Phase 3 — One-shot start and pushed state

Goal: prompt ≤ 0.5 s warm, ≤ 1.0 s autostart; ≤ 3 non-delta RPCs per
turn. Expected: the start-up chain becomes one request.

| Stream | Requirements | Owns |
|---|---|---|
| P3-BOOT | PERF-BOOT-05, -06, -10, -12, -13; PERF-HIST-04 | `cmd/sxh` (tui.go, session.go, launchflags.go, profile.go, resumeat.go, headless.go, linear.go), `internal/server` (session.open route), `internal/tui/daemonlink` |
| P3-WIRE | PERF-WIRE-15, -17 | `internal/server` (routes_settings, routes_core), `internal/tui/app` change hooks for `context.changed` |
| P3-GUARD | PERF-GUARD-11 (the nightly `perf` workflow) | `.github/workflows/perf.yml`, `scripts/perf` |

## 3. How the work is run

- Per CLAUDE.md: one worktree and branch per stream
  (`worktree-agent-perf-<stream>`), implementation agents on Fable
  (Opus 5.5 when Fable is rate-limited), commit and push often, never
  touch `main`/`dev`; the integration owner merges, versions, waits for
  `ci`, tags. Streams within a phase run in parallel; their file
  ownership is in the tables above and goes into `docs/tui/plan.md` §4.
- Every brief carries: the PRD and its requirement IDs, the budgets, the
  study benchmarks to run, the PRD-06 guard to add or tighten, the
  "must not change" list, and the rule to record Claude Code findings.
- Every requirement lands with its test; `docs/tui/traceability.json`
  gets the `PERF-*` rows; protocol changes are documented and advertised.
- A stream finishes when its budgets are met on the measurement run (or
  the shortfall is explained and accepted by the owner), not when its
  code merges.

## 4. Risks and how they are contained

| Risk | Where | Containment |
|---|---|---|
| A visible change slips in (row order, grouping, animation) | PRD-01 refactor | goldens and `tests/tui` captures byte-identical; the equivalence property test (PERF-GUARD-08) at three widths |
| Data loss or duplicate facts after a crash | batched writes (PERF-DMN-13) | flush before anything leaves the daemon; crash/resume tests mid-step; replay tests |
| Stale in-memory state (settings or skill edits not noticed) | SessionState, caches | generation counters bumped by the existing watchers; parity tests for "takes effect at the next model call"; cache-off switch for debugging |
| Races from concurrent dispatch | PERF-WIRE-10 | per-session ordered lanes for writes; read-only routes audited; race detector in `ci`; lane completeness test |
| Old clients or third-party SDK users break | wire changes | additive fields, opt-in frames, capability flags; old attach path kept; protocol docs |
| Paged history shows less than Claude Code | PRD-05 | whole-history consumers page in first; scroll-to-top comparison test; linear-mode decision (PRD-05 §6) |
| Performance regresses again later | all | PERF-GUARD count tests in `ci`; nightly `perf` workflow trend |
| Measurements misread on a loaded machine | all | CPU time and counts as primary evidence; `BenchmarkWireCalibrate` and the pty baseline probe as machine factors |

## 5. Decisions

Taken (README): D1 history tail with paging plus faster decoding; D2
merged lossless deltas; D3 parallel requests ordered per session; D4
`-p` exits at once without background work (checked against Claude Code
2.1.346).

Still to take, each at the start of the phase that needs it:

- **O-DMN-1 (phase 1):** accept that batching changes *when* rows and
  homestore files are written (never *what*), flushed before anything
  depending on them leaves the daemon and at turn end. Recommended: yes.
- **O-TUI-1 (phase 2):** frame-driven `View` by an app-side dirty flag
  (recommended first) or a Bubble Tea change.
- **O-TUI-2 (phase 0):** dev-only `SXH_CPUPROFILE` / `SXH_TRACE` and an
  opt-in daemon pprof endpoint. Recommended: yes.
- **PRD-05 §6 (phase 2):** linear mode prints the whole history at
  resume (loads it all in that mode only) if Claude Code's
  non-fullscreen renderer does.

## 6. What "done" means

All PRD budgets met on the measurement run, all PERF-GUARD tests in
`ci`, the nightly `perf` workflow tracking the timings, every screen
unchanged, and REQUIREMENTS.md OWN-070 closed with the release that
completes phase 3.
