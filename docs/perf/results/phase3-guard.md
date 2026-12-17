# Phase 3, P3-GUARD: the `perf` workflow (PERF-GUARD-11)

> **Owner decision (2026-12-17):** manual only. The nightly schedule was removed at merge; the workflow runs only from Actions → perf → Run workflow. "Nightly" below describes the original design.

Stream P3-GUARD of the overhaul's phase 3 (OWN-075,
docs/perf/overhaul-plan.md). Requirement **PERF-GUARD-11**
(docs/perf/prd-06-perf-guards.md): a `perf` workflow, manual and
nightly, not on every push, that runs the benchmarks, `daemonload`,
`runbench.py` and the pty perf scenarios with `BenchmarkWireCalibrate`
as the machine factor, and stores the results as an artifact with a
comparison against the previous run.

No product code changed: nothing visible, no protocol change, no stored
data, `ci.yml` and `release.yml` untouched.

## 1. What landed

| Piece | File | What it does |
|---|---|---|
| Workflow | `.github/workflows/perf.yml` | `workflow_dispatch` (inputs `profile` full/quick, `only` regexp, `baseline_branch`, `runner`) and `schedule` 02:37 UTC; permissions `contents: read`, `actions: read`; `runs-on` = input, else repository variable `SXH_PERF_RUNNER` (a dedicated runner), else `ubuntu-latest`; 300 min timeout; uploads `perf-results` (90 days) and writes `summary.md` to the job summary |
| Runner | `scripts/perf/perfsuite` (Go, stdlib + the existing `yaml.v3` in its test) | `run`: builds sxh, sxh-daemon and the counting/pprof overlay build, runs every step in its own process group with a timeout, parses the output, writes `results.json` and `logs/`. `report`: compares with the history, writes `summary.md`, `comparison.json`, `history.json`, prints `::warning::` / `::error::` annotations. `list`: the steps and their exact commands |
| Baseline | `scripts/perf/fetch-baseline.sh` | `gh run list --workflow perf.yml --branch <main> --status completed`, then `gh run download -n perf-results` of the newest run that has a `history.json` (up to 20 tried); never fails |
| Tests | `scripts/perf/perfsuite/perfsuite_test.go` | parsers (bench text, `go test -json` probe logs, runbench, rpcprobe, daemonload), unit kinds, the factor scaling, the window median, thresholds/floors/neutral metrics, the summary, the profiles, and `TestPerfWorkflowShape` (only `schedule` + `workflow_dispatch`, read-only permissions, runs `perfsuite run`/`report`, uploads `perf-results`, which `fetch-baseline.sh` downloads) |
| Docs | `docs/perf/README.md` "How to run the benchmarks and probes" | how to dispatch, run locally, what is measured, outputs, trend and thresholds |

## 2. What a run measures

`go run ./scripts/perf/perfsuite list -profile full` prints the exact
commands. 30 steps in the full profile, 23 in the quick one:

- **calibrate** — `BenchmarkWireCalibrate` (`-count 5`, median): the
  machine factor (`machine.factor_ns`). The pty baseline probe's
  scheduling delay (33 ms ticker lateness, p50) is recorded beside it
  (`machine.pty_ticker_late_p50_ms`), and the load average before and
  after every step.
- **12 benchmark steps** (`-run '^$' -benchmem -count 5`, median, min and
  max kept): transcript (`Perf|Hist`, 30x), app (`PerfApp|StreamDeltas|
  Keypress10k`, 60x), wire (`Wire`, 200ms, without the calibration),
  server (`DeltaFrame`, `SessionSocketLag`, `EventLanesLag`), pkg/client,
  sqlite, runtime/agent, history, bootbench (10x), dispatcher, actor
  runtime, mods host. Every unit is kept: `ns/op`, `cpu-ns/op`, `B/op`,
  `allocs/op` and the custom ones (`B/frame`, `ns/delta`,
  `slice-thread-ns`, `bus-p99-µs`, `MB/s`, ...).
- **11 probe steps** (`SXH_PERF=1`, `go test -json`): wire flood (4,000
  chunks) and paced stream, snapshot (1,000/5,000 items), handlers,
  head-of-line, history attach, L2 key echo; the real `sxh` in a pty:
  stream and type (150 turns, and 200 turns = 1,000 items at 120x40),
  key echo, idle CPU (30 s), each with the resume time, CPU and RSS.
  Every number of the probes' `t.Logf` lines becomes a metric named after
  the words around it (`... | PERF typing while streaming 120x40 | echo
  p95 [ms]`); lines of the harness are ignored; a probe that fails,
  skips or prints no number fails its step.
- **tools**: `runbench.py` on `sxh --version` and `sxh -p hello` (warm
  daemon, fake provider, the scratch HOME of research/startup.md §6.1);
  `rpcprobe.py` on the attach path (median time and response bytes per
  method); `daemonload` on the counting build of `build-daemon.sh`:
  5-tool turns with 400 tokens and an idle period, 5,000-token turns,
  and a long session (25 seed turns of 20 tools) with `session.context`
  probes (pre-request, tool-call gap, CPU per turn and per token, SQL
  statements and transactions per turn and while idle, goroutines, RSS);
  the binary sizes of `sxh` and `sxh-daemon`.

Each metric has a kind: `cpu`, `time` (per op), `wall`, `bytes`,
`allocs`, `count`. CPU time, counts, bytes and allocations are the
primary evidence on a shared runner; wall times are kept with the load.

## 3. Trend and regressions: decisions

- **Where the history lives: the artifact chain** (chosen over a
  `perf-history` branch and over comparing two single runs). Each run
  downloads the previous run's `history.json` from its `perf-results`
  artifact and uploads it with itself appended (120 runs kept, ~160 KB).
  Why: the workflow stays read-only (`contents: read`, `actions: read`:
  no push from CI, no branch protection to work around, no commits
  racing the integration owner's pushes to `main`), it needs nothing but
  `gh`, which runners have, and a run whose report failed is simply
  skipped (the script tries the 20 newest completed runs). The cost: the
  chain breaks if no run succeeds for 90 days (artifact retention); the
  next run then starts a new history and says "No baseline".
- **Baseline: the median of the last 5 runs of the same profile**, not
  only the previous run, so one noisy night does not flag (or hide) a
  change. Manual runs on another branch compare with `main`'s history
  (`baseline_branch`) and never enter it.
- **Machine factor:** each time-like value (cpu, time, wall) is divided
  by its run's `BenchmarkWireCalibrate` before comparing; the baseline is
  shown in this run's units, and the summary says how fast this runner is
  relative to the baseline runs.
- **Thresholds** (flags of `report`): benchmarks 25 % (time, CPU) and
  10 % (bytes, allocations, counts); probes and tools 50 % and 25 %; a
  change must also exceed a small absolute floor (1 ms, 200 ns, 50 µs,
  64 B, 2 counts, 0.5 %), so 1 → 2 allocations is not "+100 %". Benchmark
  throughput (`MB/s`) is higher-is-better. Workload descriptors (`n`,
  items, turns, chunks, text received, commands) are reported as
  "changed", never as regressions.
- **Warn, not fail** (PRD-06 §2 goal 2, §5: timings stay out of
  pass/fail): regressions are `::warning::` annotations (8 at most, then
  a count) and a table in the job summary. A **broken step fails the
  job** (`::error::`, exit 1 after the artifact is written): that is not
  a timing but a suite that no longer measures, which must be fixed.
- **Not on push, never touching ci or release:** `TestPerfWorkflowShape`
  keeps the triggers to `schedule` + `workflow_dispatch` and the
  permissions read-only; the nightly cost is outside `ci`'s time.

## 4. Sample output (local quick profile, this machine)

Two local runs of the quick profile (`-benchtime 1x`, `-count 1`, 10
turns, 3 s idle, `GOFLAGS=-p=2`): the benchmarks (`-only '^bench-'`,
23m46s, 910 metrics, load 8 → 37 → 12, much of the time compiling test
binaries under load) and the probes and tools (8m10s, 298 metrics, load
10 → 3). Every step passed. Kinds: benchmarks 245 time, 181 cpu, 233
bytes, 228 allocs, 23 count; probes and tools 135 wall, 17 cpu, 53
bytes, 92 count.

```
== calibrate (bench)            ok in 20.0s (cpu 17.0s, load 15.9->17.4), 1 metrics
== probe-wire-flood (probe)     ok in 16.4s (cpu 17.6s, load 17.4->18.4), 65 metrics
== probe-wire-handlers (probe)  ok in 13.5s, 54 metrics
== probe-wire-hol (probe)       ok in 14.9s, 16 metrics
== probe-app-keyecho (probe)    ok in 35.6s, 6 metrics
== probe-tui-stream (probe)     ok in 101.8s (cpu 93.8s, load 13.0->4.5), 44 metrics
== probe-tui-idle (probe)       ok in 54.8s, 20 metrics
== sxh-version (runbench)       ok in 1.2s, 6 metrics
== sxh-p-hello (runbench)       ok in 2.8s, 6 metrics
== rpcprobe-attach (rpcprobe)   ok in 0.3s, 36 metrics
== daemonload-tools (daemonload) ok in 5.7s, 42 metrics
results: out2/results.json (298 metrics, factor 19000.0 ns)
```

The summary head of the second run, reported against the first run's
history (the factor moved from 29,995 ns under load 32 to 19,000 ns under
load 16: the scaling the comparison applies):

```
# sxh perf: 3c98fcf27464 (worktree-agent-p3-guard), profile quick
Machine: Intel Core Processor (Broadwell, no TSX, IBRS), 8 CPUs, linux/amd64, go1.27.4; load average 9.6 at the start, 2.7 at the end.
Machine factor: internal/tui/daemonlink.BenchmarkWireCalibrate ns/op = 19000 ns (baseline runs: 29995 ns; this runner is 1.58× their speed).
Scheduling delay (pty baseline probe, 33 ms ticker late by, p50): 0.446 ms.
```

Selected metrics (quick profile, small workloads: not the PRD budget
runs):

| metric | kind | value |
|---|---|---|
| `bench:internal/server.BenchmarkDeltaFrame/compact B/frame` | bytes | 92 B |
| `bench:internal/storage/sqlite.BenchmarkSessionGet allocs/op` | allocs | 90 |
| `bench:internal/tui/app.BenchmarkPerfAppKeypress/draft=2000 cpu-ns/op` | cpu | 768,000 |
| `probe:internal/tui/daemonlink.TestWirePerfStream \| latency publish->TUI EventsMsg \| p95 [ms]` | wall | 0.709 ms |
| `probe:internal/tui/daemonlink.TestWirePerfHeadOfLine \| runtime.health behind it on the same connection \| p95 [ms]` | wall | 0.376 ms |
| `probe:tests/tui.TestPerfStreamAndType/120x40 \| PERF typing while streaming 120x40 \| echo p95 [ms]` | wall | 105 ms |
| `probe:tests/tui.TestPerfStreamAndType/120x40 \| PERF stream 120x40 \| CPU [ms]` | cpu | 8,800 ms |
| `tool:daemonload-tools \| turns \| cpu_ms median` | cpu | 460 ms |
| `tool:daemonload-tools \| turns \| tool_gap_p50_ms median` | wall | 103 ms |
| `tool:rpcprobe-attach.session.context med [ms]` | wall | 8.9 ms |
| `tool:rpcprobe-attach.settings.get response [B]` | bytes | 197,100 B |
| `tool:sxh-version.sxh-version cpu med [ms]` | cpu | 190.5 ms |
| `tool:sxh-p-hello.sxh-p-hello cpu med [ms]` | cpu | 299.1 ms |

Regression detection itself is covered by the unit tests (a doubled
`ns/op` at a slower factor, halved allocations, a halved `MB/s`, a 1 → 3
allocation change under the floor, a workload count).

## 5. Before → after (PERF-GUARD-11)

| Requirement | Before | After | Budget (PRD-06) | Met |
|---|---|---|---|---|
| PERF-GUARD-11 workflow, manual and nightly, not on push | none: benchmarks and probes run by hand, numbers copied into results docs | `perf.yml` (dispatch + 02:37 UTC), 30 steps (full), ~1,200 metrics per run | manual and nightly, not on push | yes |
| runs the benchmarks, `daemonload`, `runbench.py`, pty scenarios | — | 12 bench steps (all study benchmarks of PERF-GUARD-10), 3 daemonload, 2 runbench, rpcprobe, 11 `SXH_PERF=1` probes | all four | yes |
| `BenchmarkWireCalibrate` as machine factor | — | median of `-count 5`; every time-like metric scaled by it; pty baseline probe and load averages recorded | yes | yes |
| artifact with a comparison against the previous run | — | `perf-results` (results, summary, comparison, history, logs; 90 days); median of the last 5 runs; warnings in the job summary | yes | yes |
| dedicated runner | — | `SXH_PERF_RUNNER` variable or `runner` input; `ubuntu-latest` otherwise | "on a dedicated runner" | configurable (no dedicated runner exists yet: owner's choice) |

## 6. Validation

- `go test ./scripts/perf/perfsuite` (12 tests, < 1 s), `gofmt -l .`,
  `go vet ./...`, `go build ./...`.
- The workflow parsed as YAML and checked by `TestPerfWorkflowShape`.
  `actionlint` is not installed here and fetching it was not allowed,
  so it was not run; the expressions used (`inputs.x || vars.Y ||
  'literal'` in `runs-on` and `env`) are the documented forms, and
  `inputs` is empty on `schedule`.
- `fetch-baseline.sh` run read-only against the repository: no `perf`
  run exists yet, so it prints "no earlier perf-results artifact on main:
  this run starts the history" and exits 0; the same `gh run list`
  query on `live.yml` returns run ids.
- The workflow was not dispatched (it must be on `main` for the schedule
  and the dispatch button); the integration owner dispatches it after
  the merge. First run: `profile: quick` (~15-30 min) to check the
  runner, then `full`.

## 7. Found, for other streams (not changed here)

- `daemonload-tools` (quick, 3 turns then 2 s idle): **30 SQL statements
  in the 2 s after the last turn** (17 prepares, 1 transaction).
  PRD-03's idle budget is 0 statements per second; with only 2 s right
  after a turn this may be trailing turn work rather than a timer. The
  full profile idles 20 s; worth a look by the daemon stream if the
  nightly shows the same.
- `settings.get` still answers **197 KB** per call (startup study F8),
  P3-WIRE's area (PERF-WIRE-15/-17 push derived state).
- The full profile's wall time on a 4-vCPU GitHub runner is not known
  until the first run (estimate 1.5–3 h, the job allows 5 h).
