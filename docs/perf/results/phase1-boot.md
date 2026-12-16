# Phase 1, stream P1-BOOT: results

OWN-072, docs/perf/overhaul-plan.md phase 1; requirement PERF-BOOT-11
(PRD-04 §4, two-phase daemon boot). Measured 2026-12-16 on the shared
8-vCPU machine. Before = `505d07e9` (dev at the phase start), after =
branch `worktree-agent-p1-boot`. Scratch HOME as in research/startup.md
§6.1 (fake provider, 60 sessions with one turn each, created with
`sxh -p`), never `~/.sxh`. The load average was 5 to 44 while measuring
(other agents' builds and tests): allocations, CPU and the daemon's own
clock are the primary evidence; wall times are ranges with the load.

## 1. Before → after

| Req | Metric | Budget | Before | After | Met |
|---|---|---|---|---|---|
| PERF-BOOT-11 | work before the socket is bound, in process (`BenchmarkDaemonBootExistingDB` vs the new `BenchmarkDaemonBindExistingDB`, 20 ops × 3, empty HOME) | Bind only | Open + recovery + modules' Recover + resume + drain: 4,630 allocs, 1.74 MB per boot (40-65 ms/op incl. Close, load 8) | 3,770 allocs, 1.10 MB (18-45 ms/op, load 8); the Ready phase (`BenchmarkDaemonReadyExistingDB`): 750 allocs, 0.37-0.51 MB, 12-26 ms/op | yes |
| PERF-BOOT-11 | Ready phase moved off the bind path, real daemon, 60-session DB (daemon log: "listening" → "started", 18 runs) | — | 0 (all of it before "listening") | 4-188 ms after "listening" (bimodal: 4-15 ms, or 90-190 ms on a loaded scheduler; load 6-21) | yes |
| PERF-BOOT-11 | socket accepts, from exec (bootprobe, 8 runs × 2 rounds, interleaved) | earlier by the Ready phase | median 846 / 336 ms (min 610 / 197) | median 394 / 212 ms (min 200 / 135) (load 20-21) | yes (noise-bound) |
| PERF-BOOT-11 | first `runtime.health` answer from exec | — | median 851 / 338 ms, status `ok` | median 446 / 248 ms, status `starting` | yes (noise-bound) |
| PERF-BOOT-11 | first answer to a gated method (`session.list`) | unchanged | median 965 / 339 ms | median 447 / 292 ms | — |
| PERF-BOOT-11 | `sxh` → prompt, warm daemon (tmux 120x40, 5 runs interleaved) | unchanged or better | 1404-4110 ms (load 44); 787-3087 ms (load 27-37) | 1023-6913 ms (load 44); 721-2907 ms (load 20-31) | within noise |
| PERF-BOOT-11 | `sxh` → prompt, autostart (5 runs interleaved) | unchanged or better | 4391-6506 ms (load 36); 1914-5203 ms (load 24-34) | 4600-7299 ms (load 36); 2013-7107 ms (load 24-34) | within noise (see §2) |
| PERF-BOOT-11 | a failure in Ready (recovery: `idempotency_keys` dropped), daemon side | as today | `sxh-daemon: daemon: recovery: idempotency cleanup: …`, exit 1, no socket/pid file | identical (test `TestReadyFailureReportedAsStartFailure`) | yes |
| PERF-BOOT-11 | SIGTERM during Ready (a module's Recover holds it; follow-up P1-CIFIX after main ci run 49855389438) | a stop, as today | was: `sxh-daemon: daemon: modules: recover …: context canceled`, exit 1 | `shutting down` (reason signal) … `sxh daemon stopped`, exit 0, held requests `daemon is shutting down`, no socket/pid file (tests `TestStopDuringReadyIsAStop`, `TestStartStoppedDuringReady`, `TestReadyGateStoppedDuringStart`) | yes |
| PERF-BOOT-11 | the same failure, client side (`sxh -p hi`, autostart, 6 runs) | as today | "sxh: sxh-daemon exited during start-up / See …/daemon.log" | identical in 6/6 (before the client change: 4 different messages, §3) | yes |
| PERF-BOOT-11 | network transport, MCP pool, sandbox probe lazy | lazy | already lazy: `netx.New` 0.06-0.26 ms (CA pool lazy since PERF-BOOT-03); MCP servers start on `pool.Ensure` (first use); bwrap probe in `backendFor` (`sync.Once`, first sandboxed command or `sandbox.status`) | unchanged | yes |

## 2. What the PRD missed

- **The TUI's first frame needs the Ready phase anyway.** Traced with
  `scripts/perf/rpcproxy` (warm daemon): before the first frame the TUI
  calls `runtime.health`, `runtime.capabilities`, `settings.get`
  (served during Bind), then `model.list`, `workspace.trust.get`,
  `session.create`, `shell.status`, `session.attach`, `session.env.set`,
  `session.code_mode`, `events.latest`, `session.get`,
  `conversation.history`, `turn.list`, `permission.list`,
  `events.subscribe`, `session.todos`, `interaction.list`,
  `workflow.list`, `agent.definitions.list`, `commands.list`,
  `events.replay`, `mods.list`, `session.tasks`, `monitor.list`,
  `process.list`, `session.overview`, `events.subscribe_all`,
  `schedule.list`, `session.goal.get`, `page.list`, `session.context`,
  `sandbox.status`, `session.tree`, `runtime.keys`, `session.presence`,
  `session.messages` (gated). The first gated one is `model.list`;
  `session.create` needs the recovered state in any case. So the first
  frame waits for Ready: two-phase boot gains the client only the
  overlap of dial/health/capabilities/settings.get with the recovery,
  which is small next to the Ready phase. The launch-to-prompt lever is
  PERF-BOOT-10 (`session.open`), as phase 0 found.
- **`runtime.capabilities` depends on the modules' `Init`.** Its
  `permission_modes`, `effort_levels` and `sandbox` are what modules
  register in `Init`. To answer it during Bind with the same content
  (test: capabilities identical before and after Ready), module `Init`
  stays in the Bind phase (1.5-5 ms); module `Recover` runs in Ready.
- **A failure after Bind needs the client.** With the readiness byte at
  Bind, a client that autostarted the daemon took the start as done,
  and a recovery failure then showed as one of four errors depending on
  timing ("runtime.capabilities: connection lost", "write: broken
  pipe", "connection refused", "create session: unavailable"). The
  pipe now carries two bytes: `b` at Bind, `1` after Ready (an older
  client reads one byte, as before); `internal/tui/daemonlink/
  autostart.go` waits for the second after a spawn, so a failure is
  "sxh-daemon exited during start-up" as today. This makes an
  autostart wait for Ready, which costs nothing (first frame needs it,
  above).
- **The pid file meant "recovered".** `TestShellsSurvivePlannedRestart`
  waits for the successor's pid file, then reads the adoption log of
  the procs module's `Recover`; `sxh daemon restart` waits for it too.
  The pid file is now written after Ready (as before relative to
  recovery); `sxh daemon stop` during Ready falls back to
  `runtime.shutdown`, which waits for Ready.
- **Session sockets** are bound in Bind (a client attaching is offered
  its socket, as before); their registry files are rewritten with the
  recovered state just before the held requests are served.
- The daemon log line order changes: "sxh daemon listening" now comes
  before the recovery lines; "sxh daemon started" still marks the end
  of the start.

## 3. How it was done

- `internal/application/daemon.go`: `NewWithOptions` = `Open` (Bind:
  validation, network settings, folders, database, migrations, core
  services, system actor, dispatcher, modules' `Init`) + `Start` (Ready:
  `Recover`, modules' `Recover`, `resumeTurns`, `drainAllQueues`, in
  today's order). `Starting()` drives `runtime.health`'s `starting`
  (`degraded` wins). `Close` waits for a `Start` under way.
  `internal/application/sessions.go`: one field (`boot`) in `Services`.
- `internal/server/readygate.go` (new): `HoldUntilReady`, `Ready`,
  `ReadyFailed`; `awaitReady`, called once at the top of `Handle`
  (`routes.go`, after the method lookup, before scope checks and
  authorization), holds every request but `runtime.health`,
  `runtime.capabilities`, `runtime.auth` and `settings.get` without
  `session_id`; bounded by `ReadyWait` (2 min, autostart's cap); the
  wait does not count against the request's timeout (deadline moved by
  the wait). Feature `two_phase_boot`. `server.go`: one field (`ready`).
- `cmd/sxh-daemon/main.go`: Bind (lock, `Open`, server held, restart
  handler, session sockets, HTTP, control socket, readiness byte `b`),
  then `Start`; on success the pid file, `srv.Ready()`, readiness byte
  `1`, "sxh daemon started", handover `ready`; on failure the held
  requests get the failure, sockets close gracefully, socket and pid
  files are removed and the daemon exits with today's message.
- `internal/tui/daemonlink/autostart.go`: the two-byte pipe (above).

## 4. Reproduce

```sh
export GOFLAGS=-buildvcs=false
go test ./internal/application/bootbench -run '^$' -bench 'BenchmarkDaemon(Boot|Bind|Ready)ExistingDB' -benchtime 20x -count 3 -benchmem
# scratch HOME as research/startup.md §6.1 ($S/h), daemon binaries in $B
env -i HOME=$S/h PATH=$B:/usr/bin:/bin python3 -I bootprobe.py -n 8 --socket $S/s.sock -- $B/sxh-daemon
```

`bootprobe.py` (not committed; 60 lines): spawns the daemon, connects
to the socket in a 1 ms loop (bound), sends `runtime.health` (health,
status) then `session.list` (ready), SIGTERMs and repeats. The Ready
duration is the time between the daemon log's "sxh daemon listening"
and "sxh daemon started". Launch to prompt: tmux 120x40, time from
`new-session` to "? for shortcuts" on the screen.
