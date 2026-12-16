# Phase 0, stream P0-BOOT: results

> **Integration note (2026-12-16):** PERF-BOOT-09 is not merged: it needs a vendored copy of chroma's lexers (about 47,000 lines), and the owner chose to leave it out (ANSWERS.md, 2026-12-16). The commit stays on `worktree-agent-p0-boot` (2e69f343). The BOOT-09 rows below were measured with it.

OWN-071, docs/perf/overhaul-plan.md §2; requirements PERF-BOOT-01..04,
-07..09 (PRD-04) and PERF-GUARD-06, -10 (PRD-06). Measured 2026-12-16 on
the shared 8-vCPU study machine, before = commit `d4f225d1` (built from
a clean `git archive`), after = branch `worktree-agent-p0-boot`. Scratch
HOME as in research/startup.md §6.1 (fake provider), never `~/.sxh`.

The load average moved between 5 and 47 while measuring (other agents'
builds and tests). CPU time, counts and process lists are the primary
evidence; wall times are ranges with the load next to them, and before
and after were taken back to back.

## 1. Before → after, one row per requirement

| Req | Metric | Budget (PRD-04 §3) | Before | After | Met |
|---|---|---|---|---|---|
| PERF-BOOT-01 | `sxh -p hello` tail: exit − last stdout byte (min / median / max, 8-15 runs) | ≤ 0.1 s, no background work | 2.006 / 2.078 / 2.382 s (load 37); 2.013 / 2.102 / 2.391 s (load 9) | 0.004 / 0.044 / 0.178 s (load 15); 0.002 / 0.112 / 0.601 s (load 12). Under strace, write(1) → exit_group 3-16 ms at load 12; the slow tails are scheduling delays (no timer is waited on, §3) | median yes; tail under load no (machine) |
| PERF-BOOT-01 | the grace wait with background work | unchanged | waits | waits (test: run ends ≥ `bgWaitGrace` after the result when a background command ran) | yes |
| PERF-BOOT-02 | `sxh-daemon updater-settings` processes on the critical path of `sxh -p` and the TUI (warm daemon; strace -f execve) | 0 | 1 | 0 | yes |
| PERF-BOOT-02 | client CPU of `sxh -p hello` incl. children (runbench, n=10, warm daemon) | — | min 504 / median 693 ms (load 47) | min 158 / median 347 ms (load 44) (with -01 and -07) | — |
| PERF-BOOT-03 | daemon socket bound after exec, existing DB (8 runs, sorted) | ≤ 100 ms | 398 400 415 424 581 588 687 998 ms (load 9) | 198 201 205 206 210 214 262 393 ms (load 5) | no (−50 %; the rest is exec, init, DB open, modules: PERF-BOOT-11) |
| PERF-BOOT-04 | autostart readiness | no 100 ms poll | polls `runtime.health` every 100 ms | waits on the readiness pipe (test: fallback poll set to 1 h, the start completes) | yes |
| PERF-BOOT-04 | `sxh` → prompt, autostart (tmux 120x40, 5 runs) | ≤ 1.0 s | 1598-2616 ms (load 10) | 1204-3670 ms (load 14) | no (too noisy to resolve; PERF-BOOT-10/11) |
| PERF-BOOT-02 | `sxh` → prompt, warm daemon (tmux 120x40, 5 runs) | ≤ 0.5 s | 1092-1692 ms (load 7) | 1000-1890 ms (load 8) | no (PERF-BOOT-10, P3) |
| PERF-BOOT-07 | RPCs of the init message in `-p` text output | 0 | 9 (`tools.list`, `mcp.list`, `commands.list`, …) | 0 (test counts `tools.list`) | yes |
| PERF-BOOT-07 | start-up counter (`~/.sxh.json`) in `-p` | off the critical path | synchronous | written in a goroutine, joined before exit | yes |
| PERF-BOOT-08 | `BenchmarkDaemonBootFreshDB` CPU per op (rusage, 10 ops, median of 3) | ≤ 80 ms | 266 ms (load 38) | 290 ms (load 26) | **no**, see §2 |
| PERF-BOOT-08 | a failed first run | rolls back | the migrations before the failing one stay applied | nothing applied, `schema_migrations` not created (test) | yes |
| PERF-BOOT-09 | `GODEBUG=inittrace=1 sxh --version`, sum of per-package minima over 10 runs | < 12 ms | 32.7 ms (chroma lexers 20 ms) (load 9) | 14.1 ms (chroma lexers 0; top: `internal/tui/app` 2.3 ms) (load 5) | almost (−57 %) |
| PERF-BOOT-09 | `sxh --version` CPU (runbench, n=15) | ≤ 20 ms | min 59 / median 264 ms (load 8) | min 43 / median 103 ms (load 6) | no (Go runtime start and the remaining inits) |
| PERF-BOOT-09 | highlighting output | goldens unchanged | — | `internal/tui/transcript` goldens pass unchanged; `TestLazyRegistryMatchesChroma` | yes |
| PERF-GUARD-06 | `SXH_CPUPROFILE`, `SXH_TRACE` (sxh, sxh-daemon), `SXH_PPROF_SOCKET` (daemon, off by default) | — | none | live: `sxh -p` wrote a CPU profile and a trace; the daemon wrote its profile at `sxh daemon stop`; the 0600 socket served a goroutine dump | yes |
| PERF-GUARD-10 | study benchmarks runnable with `-bench` only | all | — | all six packages run (§4); the TUI ones report `cpu-ns/op` | yes |

## 2. What the PRD missed

- **PERF-BOOT-08: one transaction does not save CPU.** The CPU profile of
  `BenchmarkDaemonBootFreshDB` after the change still spends 44 % in
  sqlite's `InitOne` (a full re-parse of the schema): every one of the
  33 `ALTER TABLE` statements of the 25 migrations reloads the whole
  schema (`OP_ParseSchema` with no filter), inside a transaction or not.
  The one-transaction runner is in (atomic first run, same schema:
  `TestMigrateOneRunSameSchema`), but the 80 ms budget needs the study's
  second fix: for an empty database, load one consolidated schema
  (generated from the migrations, `sqlite_master` compared by a test) and
  record every version at once. That is a generated file and a test in
  `internal/storage/sqlite`, owned by P0-DMN: proposed for that stream.
- **`-p` tail under load.** With the grace gone, what is left after the
  answer is `session.detach`, `events.unsubscribe` and closing two
  sockets (3-16 ms traced). Runs with a 0.1-0.6 s tail show a thread
  with no system call for ~80-500 ms between two closes: CPU
  starvation at load 12-15, not a wait in sxh.
- **`sxh --version` CPU**: after the lexers, the floor is the Go runtime
  and ~170 package inits (14 ms best case). Reaching 20 ms CPU median on
  a loaded machine is not realistic; the min is 43 ms with process
  start.
- **The bootbench benchmarks report no `cpu-ns/op`** (the helper exists
  only in the TUI packages); the CPU per op above was taken with
  rusage around the test binary (`/tmp` script in §4).

## 3. How each requirement was done

- **PERF-BOOT-01** (`cmd/sxh/headless.go`): the run notes whether any
  event of the run started background work (`process.started`,
  `monitor.started`, `workflow.started`, `mcp.task_started`,
  `schedule.created`, `subagent.backgrounded`, or a background
  `subagent.started`). Without it, and with nothing of the session busy
  at the result (no background item, running process, queued or running
  turn, due wakeup), the run ends at once; otherwise the wait is today's
  (grace after the last task, the 5 s notice, the ceiling).
- **PERF-BOOT-02** (`cmd/sxh/versiongate.go`, `root.go`, `tui.go`,
  `launchflags.go`): for `sxh [prompt]` the check is a gate. The
  daemon's `settings.get`, which the launch reads anyway, answers it
  (the managed scope of `requiredMinimumVersion` and
  `requiredMaximumVersion`, the values `sxh-daemon updater-settings`
  reads); no protocol change. The child runs only without that answer
  (no daemon yet, an older daemon, settings not readable). Every message
  of the launch before the answer goes through the gate (the refusal
  first, nothing after it), the autostart's "Starting sxh-daemon…" waits
  for it and a refusal starts no daemon. Subcommands keep their
  synchronous check. As the study noted, a policy file changed since the
  daemon read it (it polls every second), or a
  `CLAUDE_CODE_MANAGED_SETTINGS_PATH` that differs between the shell and
  the running daemon, is seen as the daemon sees it.
- **PERF-BOOT-03** (`internal/netx/tls.go`, `transport.go`): the root
  pool pointer is in the `tls.Config` from the start and is filled once,
  in place, before the first request (`RoundTrip`), the first HTTPS
  proxy dial and any `HTTPTransport()` caller. The extra CA file is
  still read at start-up (its warnings are as early as ever); the system
  store warning is logged when the store is read.
- **PERF-BOOT-04** (`internal/tui/daemonlink/autostart.go`,
  `cmd/sxh-daemon/ready.go`): the client passes a pipe as fd 3 and
  `SXH_DAEMON_READY_FD=3`; the daemon removes the variable, marks the fd
  close-on-exec, and writes one byte once the control socket listens.
  The client waits on the byte (a 500 ms safety poll); a pipe closed
  without it (old daemon, a launcher that closes fds, a crash) falls back
  to the 100 ms poll and the `exited` check, as before.
- **PERF-BOOT-07** (`cmd/sxh/headless_cc.go`, `tui.go`): the init message
  is built only when messages are written (stream-json, json `--verbose`);
  `recordStartup` runs in a goroutine for `-p`, joined before exit.
- **PERF-BOOT-08** (`internal/storage/sqlite/migrate.go`, `migrateWith`
  only): one transaction for the whole run.
- **PERF-BOOT-09** (`internal/tui/transcript/chromalex`): chroma v2.27.0's
  `lexers` package (MIT) with the registry built on first use; the
  original order is kept (embedded lexers, then the Go-coded ones, then
  the analysers of dns/mysql/zed). Composite literals were keyed for
  `go vet`. `TestLazyRegistryMatchesChroma` compares it with chroma's own
  registry (order, lookups, tokens). Upgrading chroma means refreshing
  this copy (the test fails if they drift).
- **PERF-GUARD-06** (`internal/devprof`, both `main`s,
  `docs/troubleshooting.md` "Attach a profile to a lag report").

## 4. Reproduce

```sh
export GOFLAGS=-buildvcs=false
# scratch HOME and builds: research/startup.md §6.1 ($SCRATCH, $RUN)
scripts/perf/runbench.py -n 15 -- $RUN $SCRATCH/bin/sxh --version
for i in $(seq 10); do $RUN GODEBUG=inittrace=1 $SCRATCH/bin/sxh --version 2>>$SCRATCH/it.txt >/dev/null; done
awk '/^init/{p=$2;c=$5;if(!(p in m)||c<m[p])m[p]=c} END{for(p in m)s+=m[p]; print s" ms"}' $SCRATCH/it.txt
# -p tail and child processes (warm daemon)
strace -f -tt -qq -e trace=execve,write,exit_group -o $SCRATCH/p.st $RUN $SCRATCH/bin/sxh -p hello </dev/null
# daemon boot CPU per op (rusage around the test binary, N+1 ops minus 1 op)
go test -c -o $SCRATCH/bootbench ./internal/application/bootbench
```

Study benchmarks (PERF-GUARD-10), all checked runnable on this branch
with `-benchtime 1x`; they run only with `-bench`:

```sh
go test ./internal/application/bootbench -run '^$' -bench BenchmarkDaemonBoot -benchtime 10x -benchmem
go test ./internal/storage/sqlite -run '^$' -bench . -benchmem
go test ./internal/runtime/agent -run '^$' -bench HistoryToMessages -benchmem
go test ./internal/tui/transcript -run '^$' -bench Perf -benchmem -benchtime=30x        # cpu-ns/op
go test ./internal/tui/app -run '^$' -bench 'PerfApp|StreamDeltas|Keypress10k' -benchmem -benchtime=60x  # cpu-ns/op
go test ./internal/tui/daemonlink -run '^$' -bench Wire -benchmem -benchtime=200ms
```
