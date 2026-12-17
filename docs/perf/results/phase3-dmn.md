# Phase 3 follow-up, stream P3-DMN: the daemon's part of `session.open` (results)

Owner request (2026-12-17): phase 3 left the warm-daemon time to the
prompt at ~782 ms p50 at low load, and P3-BOOT timed the launch's
second `session.open` at 250–400 ms inside the daemon
(`session.create` 15–193 ms, `session.env.set` 23–195 ms,
`session.code_mode` 3–97 ms, `session.snapshot` 7–80 ms;
[phase3-boot.md](phase3-boot.md)). Find why each step costs what it
costs and cut it, every durable write staying immediate (O-DMN-1).
Branch `worktree-agent-p3-dmn`, base `1eadb1b8` (dev).

## Summary

The daemon's part of a launch is small: **10–12 ms wall and 17–21 ms
CPU (p50)** for the ten steps of the second open, in process, with
53 statements (+2–3 session-row reads), 4 write transactions and 2
events. The 15–400 ms P3-BOOT saw are not work of those steps: on this
shared machine a thread that is ready to run waits **60–170 ms** for a
CPU 1–5 % of the time, at any load average we saw (a 1 ms sleep loop in
a separate Go program: p99 wake-up delay 1.4–73 ms, max 62–170 ms;
our processes run at nice 5 beside nice-0 work). Single statements as
trivial as `SELECT MAX(sequence) FROM events WHERE session_id=?` took
60–200 ms in those windows, on tmpfs as on ext4, and the GC's
stop-the-world once waited 59 ms for a descheduled thread. A launch
crosses several threads (client, socket reader, request goroutine,
session actor, listeners), so most launches meet one such stall
somewhere. That is why the per-step ranges are wide and why the p50 of
a sum of steps is far above the sum of their p50s.

What P3-DMN cut (all writes still immediate, same rows, same order):

| Req | Change | Before → after |
|---|---|---|
| PERF-DMN-18 | Guard: statements, write transactions and events of a launch's `session.open` (`TestSessionOpenSQLGuard`), plus a step-timing study tool | — → 47 statements, 2–4 session-row reads (≤ 6), 4 write tx, 2 events |
| PERF-DMN-19 | One statement per sequence number (`INSERT … ON CONFLICT … DO UPDATE … RETURNING`): every event and conversation item | 2 statements (3 for a new session's first) → 1 |
| PERF-DMN-20 | The active attachments of a session are cached (row-cache list, own generation); the attach answers with the row it wrote | `Server.authorize` read the table on every session request → read once per attachment change; attach: read-back removed |
| PERF-DMN-21 | The stale worktree sweep looks a folder up once per daemon run, and not at all outside a git repository | 2 `git rev-parse` processes per `session.create` → 0 after the first session of a folder |

## How it was measured

- **Counts** (exact): `internal/application/sqlguard/open_test.go`
  `TestSessionOpenSQLGuard`: the whole daemon (`daemontest`, every area,
  session sockets on), a git workspace, a warm-up launch, then the
  launch's second `session.open` exactly as `sxh` sends it in a new
  session (create, attach, `session.env.set`, `session.code_mode` with
  `stop_if`, attach with `load_mods`, `session.snapshot` with 200 tail
  items, `settings.get` values view, presence, tasks, messages; captured
  from a real launch through a proxy). The count runs from the request
  until every listener of the launch's events has run and the outbox
  marker has marked them (read through a side connection the observer
  does not see); the time-driven loops (outbox marker rounds and
  discovery, the scheduler's tick) are left out, as PERF-GUARD-02 does.
- **Per-step time and CPU** (in process): `TestSessionOpenStepTimes`
  (`SXH_PERF=1`, `SXH_PERF_OPEN_RUNS`): each step as a one-step open on
  the same connection, process CPU from `getrusage`, 100 launches, before
  and after binaries alternated (before, after, before, after).
- **End to end** (real binaries): a pty probe (Python `pty.fork`,
  120x40) runs `sxh` in a git workspace against a warm daemon (fake
  provider, fresh `HOME`, session sockets on) until the first frame's
  `? for shortcuts`, 15 runs per round, client CPU from `wait4`, daemon
  CPU from `/proc`; `scripts/perf/rpcproxy` between them gives each
  `session.open`'s latency. Rounds alternated before/after. Processes
  the daemon starts: `strace -f -e execve` on the daemon.
- **Where the time goes**: a temporary instrumented daemon (per-request
  handler time, per-transaction gate/commit time, per-statement time
  over 10 ms; not committed), `GODEBUG=gctrace=1`, `SXH_TRACE`, and a
  1 ms sleep loop for the machine's wake-up delay.

## Results

### Counts of a launch's `session.open` (deterministic)

| | Before | After |
|---|---|---|
| Statements (but session-row reads) | 53 | **47** |
| Session-row reads (row cache misses) | 2–3 | 2–4 (bound 6) |
| Write transactions | 4 | 4 |
| Events | 2 | 2 |
| Processes started (`git`) | 3 (2 sweep + 1 git status of `session.context`) | 1 (the git status: Claude Code's per-session snapshot) |

Where the 47 go (after): create 6 (idempotency read and write, session
row, event, outbox, sequence); `env.set` 4; the two attaches 4
(detach-then-insert each: the attachment rows kept are the same as
before); the attachment list after each attach 2 (authorization, then
cached); snapshot 11 (history 3, cursor, steers, queued turns, turns,
approvals, the hub's messages and runs 3); messages 4; the home store's
listener 12 (transcript state read and write, facts, file history,
the jobs state file's figures); the session socket's registry status 2;
the dispatcher's first read of the new lane 2.

### The turn guard (PERF-GUARD-02) moves too

| | Before | After |
|---|---|---|
| No-tool turn | 126 statements, 11 write tx | **101** statements, 11 write tx |
| Per tool call | 47.0 statements, 6.0 write tx | **40.5** statements, 6.0 write tx |

### Per step, in process (100 launches each, load 5.0–5.4)

| Step | Wall p50 before → after | CPU p50 before → after | Statements before → after |
|---|---|---|---|
| `session.create` | 1.4–1.5 → 1.4–1.6 ms | 1.7–2.1 → 1.9–2.4 ms | 10.1 → 8.0 |
| `session.attach` (first) | 2.0–2.2 → 1.9–2.1 ms | 5.1–5.7 → 4.5–5.2 ms | 17.0 → 16.5 |
| `session.env.set` | 1.4–1.7 → 1.4–1.8 ms | 2.2–2.7 → 2.3–2.5 ms | 8.0 → 6.8 |
| `session.code_mode` | 0.7–0.8 → 0.6–0.7 ms | 1.4–1.5 → 1.0–1.1 ms | 1.0–1.3 → 0.0–0.1 |
| `session.attach` (mods) | 0.8–0.9 → 0.7–0.8 ms | 1.1–1.3 → 0.8–1.0 ms | 3.0 → 2.0 |
| `session.snapshot` | 1.1–1.3 → 1.2–1.4 ms | 2.4–2.7 → 2.3–2.7 ms | 11.0 → 11.1 |
| `settings.get` (values) | 1.2–1.3 → 1.2–1.4 ms | 1.5–1.7 → 1.5–1.7 ms | 1.0 → 1.0 |
| presence, tasks, messages | 1.4–1.6 → 1.4–1.6 ms | 1.8–2.1 → 1.8–2.1 ms | 4.0 → 4.0 |
| **Launch (sum)** | **10.9–12.3 → 10.5–12.0 ms** (p90 62–67 → 48–56) | **18.9–21.6 → 17.2–19.5 ms** | |

(The first attach's statements include the home store listener's work
for `session.created`, which runs beside it; the counts above are per
step window, the guard's are exact.)

### End to end, real binaries (warm daemon, pty, 15 runs per round)

| Round (load) | `sxh` → prompt p50 | client CPU p50 | second `session.open` p50 (all runs) |
|---|---|---|---|
| before (2.1) | 188 ms (143–403) | 452 ms | 16.6 ms (10–71) |
| after (2.0) | 192 ms (128–599) | 462 ms | 14.3 ms (10–97) |
| before (5.7) | 481 ms (240–797) | 581 ms | 73.4 ms (9–210) |
| after (4.2) | 296 ms (183–401) | 528 ms | 51.5 ms (7–84) |

The 1 ms sleep loop run right after each round: p99 wake-up delay 1.4 ms,
65.7 ms, 0.5 ms, 23 ms; delays over 20 ms: 35, 86, 23, 63 of 4,000–8,000.

## Against the targets

- **Daemon part of `session.open` ≤ 100 ms p50 at low load: met, before
  and after** (in process 10.5–12 ms; through the socket of a real
  daemon 14–17 ms p50 at load 2). Above that, the time is the machine's
  scheduling delay, not the daemon's work.
- **Warm prompt ≤ 0.5 s: met at low load** (188–192 ms p50 at load 2;
  296–481 ms at load 4–6). The ~782 ms P3-BOOT measured at load 1.6
  does not reproduce with the same scenario on today's dev (P3-BOOT's
  binaries included work merged since); the client's own CPU (450–580 ms
  p50 across its threads) is now the largest part, and it is not in this
  stream (Go init, chroma's lexer registry: PERF-BOOT-09, left out by
  the owner).
- **CPU and counts**: −11 % statements in a launch, −20 % in a no-tool
  turn, −14 % per tool call; CPU of the launch −8–10 % (17.2–19.5 ms
  from 18.9–21.6 ms); two processes fewer per new session.

## What was looked at and left as it is

- **Write transactions** (4 per launch: create, the two attaches,
  `env.set`): each is one transaction already, holding its event and
  outbox row; merging them would defer a write past its own answer
  (O-DMN-1). The second attach (same client, same role) still detaches
  and inserts: skipping it would change the attachment rows kept.
- **fsync / WAL**: WAL with `synchronous=NORMAL`, no fsync per commit;
  outside the scheduling stalls no launch transaction took 5 ms. The same
  stalls appear with the database on tmpfs.
- **Lock waits**: the write gate's wait was under 5 ms in every
  instrumented transaction but one (72 ms, behind a transaction that was
  itself descheduled).
- **The home store** (13 statements, ~2 ms CPU, on its listener, after
  the answer): its writes are the transcript state row and the jobs
  state file, both needed; it already skips what its marks show done
  (PERF-DMN-14).
- **`session.snapshot`** reads the session's items in
  `history.Snapshot` and again in `history.Tail`, and its turns twice
  (the queued ones, then all): two statements (~0.2 ms) could go, in
  `internal/history`, which is outside this stream (and another agent
  was changing it); listed for its owner.
- **Probes**: the bwrap probe (3 `bwrap` runs and the seccomp helper,
  once per daemon) and the git status snapshot run for reads that are
  answered after the open (`sandbox.status`, `session.context`): they
  never hold the open's answer. Starting the bwrap probe at daemon start
  would change `runtime.capabilities`' `probed` member (visible), for
  no gain on the first frame. The shell snapshot runs at daemon start
  already.
- **Autostart**: the daemon binds its socket 186–273 ms after exec
  (init 94 ms, of which `internal/mods/nouns` 46 ms); with `sxh` the
  autostarted launch took 2.8–3.4 s, of which ~1.7 s passed before the
  daemon's first log line: that is the client's start-and-wait
  (`internal/tui/daemonlink/autostart.go`), outside this stream.

## Tests

- `internal/application/sqlguard/open_test.go`:
  `TestSessionOpenSQLGuard` (PERF-DMN-18; the same counts in 15 plain
  and 8 `-race` runs: 47 statements, 4 write transactions, 2 events,
  2–4 session-row reads), `TestSessionOpenStepTimes` (study, `SXH_PERF=1`).
- `internal/storage/sqlite/dmn_open_test.go`:
  `TestNextSequenceOneStatement` (PERF-DMN-19),
  `TestActiveAttachmentsCached` (PERF-DMN-20: attach, re-attach,
  detach, rolled-back attach, session deletion).
- `internal/application/agents_sweep_test.go`:
  `TestSweepLooksAFolderUpOnce` (PERF-DMN-21).
- Packages run: `internal/storage/sqlite`, `internal/application`,
  `internal/application/sqlguard`; `internal/server -run` attach,
  detach, open, authorization, role and session socket tests;
  `tests/tui -run` launch, resume, continue, Code Mode resume and
  profile scenarios (screens unchanged: no client change).

## How to reproduce

    go test ./internal/application/sqlguard -run TestSessionOpenSQLGuard -v
    SXH_PERF=1 SXH_PERF_OPEN_RUNS=100 go test ./internal/application/sqlguard -run TestSessionOpenStepTimes -v
