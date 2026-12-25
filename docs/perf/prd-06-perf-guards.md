# PRD-06: Budgets that CI enforces, and profiling in the field

Owner instruction OWN-070. Owner rule: "a passing CI means sxh is
production ready" (CLAUDE.md), so performance must be part of what CI
checks, or the gains of PRD-01..05 will erode.

## 1. Problem

- None of the regressions the studies found was caught by a test; most
  grew silently with features (36 update hooks with no cost contract, a
  per-skill session read, a 10 ms ticker).
- Timings on shared CI runners are noisy (the study machine's load
  ranged from 1 to 42; a 33 ms ticker ran 41 ms late at p50), so a
  timing test would be flaky, and flaky tests are forbidden here.
- There is no way to profile sxh when a user reports lag.

## 2. Goals

1. Every budget in PRD-01..05 that can be counted is a deterministic CI
   test.
2. Timing budgets exist as benchmarks with a calibration run, tracked
   over time, not as pass/fail CI tests.
3. A lag report can come with a profile.

## 3. Requirements

**Deterministic CI tests (counts, not time):**

- **PERF-GUARD-01 Hook cost test (TUI).** Every registered update,
  deadline, frame and event hook runs against a 5,000-item session; the
  test counts JSON decodes and items visited per call (instrumented
  decoder) and fails when a hook visits more than the changed items.
- **PERF-GUARD-02 SQL counting test (daemon).** An in-process daemon
  with the fake provider runs a 20-tool turn through a counting
  `database/sql` driver; it asserts statements, write transactions and
  session-row reads per tool call and per no-tool turn (PRD-03
  budgets), and statements per second over 10 s of idle (0).
- **PERF-GUARD-03 RPC counting test (wire).** A counting client records
  the TUI's RPCs during start-up and one turn: start-up ≤ 3 before the
  first frame (after PRD-04), non-delta RPCs per turn ≤ 3, no duplicate
  fetch of unchanged data.
- **PERF-GUARD-04 Lossless stream test.** A 4,000-chunk flood reaches
  the TUI with 0 % text lost (PRD-02 PERF-WIRE-13).
- **PERF-GUARD-05 Route lane test.** Every route declares a dispatch
  lane (PRD-02 PERF-WIRE-10).
- **PERF-GUARD-07 Allocation budgets.** `testing.AllocsPerRun` budgets
  for the hottest paths: one delta in the TUI, one event encode, one
  `SessionGet` hit, one key in the composer.
- **PERF-GUARD-08 Equivalence test.** PRD-01's incremental block list
  equals a full rebuild after every event of every golden scenario.
- **PERF-GUARD-09 File-system counting.** A test counts `stat`/`open`
  calls per tool call and per attach through the workspace fact cache's
  file-system seam (PRD-03 PERF-DMN-15).

**Benchmarks and tracking (not pass/fail in CI):**

- **PERF-GUARD-10** The study benchmarks (research/*.md "How to
  reproduce") stay in the tree, run only with `-bench`, and report
  `cpu-ns/op` beside `ns/op`.
- **PERF-GUARD-11** A `perf` workflow (manual and nightly, not on every
  push, so CI time stays as it is) runs the benchmarks, `daemonload`,
  `runbench.py` and the pty perf scenarios on a dedicated runner, with
  `BenchmarkWireCalibrate` as the machine factor, and stores the results
  as an artifact with a comparison against the previous run.

**Field profiling:**

- **PERF-GUARD-06** `SXH_CPUPROFILE=<file>` (and `SXH_TRACE=<file>`) for
  `sxh`, and the same for `sxh-daemon`, plus a pprof endpoint on the
  daemon behind an explicit setting (off by default, local socket only).
  `docs/troubleshooting.md` explains how to attach a profile to a lag
  report.

## 4. Rollout

PERF-GUARD-06 and -10 first (they help every other PRD); each count test
lands with the first change of its PRD and starts at today's measured
value, then tightens as the PRD's steps land, so CI never goes red on
unrelated work.

Agents view (OWN-121): `TestHubOverviewSQLGuard` bounds the statements of
one `session.overview` and requires no history read for sessions at rest;
`internal/tui/app/hub_open_test.go` bounds the overviews asked before the
first frame; `TestHubFrameWorkDoesNotRepeat` requires one row listing per
frame. Results: [results/hub-open.md](results/hub-open.md).

## 5. Must not change

- CI's runtime and its rule of no retries, no skips, no `-short`
  (owner decisions 2026-12-09): count tests are fast and deterministic;
  timings stay out of pass/fail CI.
