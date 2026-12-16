# PRD-04: Prompt in under half a second; `-p` that exits when done

Owner instruction OWN-070; owner decision D4. Evidence:
[research/startup.md](research/startup.md) (`scripts/perf/runbench.py`,
`scripts/perf/rpcprobe.py`, `BenchmarkDaemonBootFreshDB` /
`BenchmarkDaemonBootExistingDB` in `internal/application/bootbench/boot_bench_test.go`).

## 1. Problem

| Path | Today (warm cache, fake model, 120x40) |
|---|---|
| `sxh`, daemon running, new session | 1.2–3.5 s to the prompt |
| `sxh`, no daemon (autostart) | 2.3–4.5 s |
| `sxh --resume` of a 300-turn session | 1.2–2.1 s, grows with the session |
| `sxh -p hello` | 3.0–4.7 s; the answer is printed at ~1.0 s |
| `/clear` | ~0.7 s |
| `sxh daemon restart` / `status` | 1.0–1.5 s / 0.6–1.4 s |

Ranked causes:

| # | Finding | Measured |
|---|---|---|
| F1 | `-p` waits `bgWaitGrace` (2 s, `cmd/sxh/headless.go`) after every answer, checked every 500 ms, even with no background work | +2.0–2.5 s on every print run (~67 % of a 3 s run). Claude Code 2.1.346 exits 0.02–0.10 s after the answer when no background work was started (live, D4; knowledge 15-headless-and-sdk.md) |
| F2 | The first frame waits behind ~25 start-up RPCs served one at a time | last answer 0.4–1.1 s after `app.Run` |
| F3 | `session.context` builds the whole model request | 110 / 295 / 688 ms (min / median / p90) on an empty session (PRD-03 PERF-DMN-07) |
| F4 | Every launch runs `sxh-daemon updater-settings` as a child process first (required-version policy) | 200–800 ms wall, 137–306 ms CPU, on the TUI, `-p` and every subcommand but update/install/doctor |
| F5 | Daemon boot parses the system CA store before binding the socket | 180 of 310 ms CPU of `application.New` (58 %); 91–388 ms wall per boot |
| F6 | Autostart polls for the socket every 100 ms after a full boot | cold `EnsureDaemon` 0.7–1.6 s |
| F7 | Every attach downloads the full snapshot, several times per launch | `sxh -c -p` makes 7 `session.attach` calls and fetches the history 3×: ~4 MB at 300 turns; `--resume` attach 300–400 ms vs 15 ms new |
| F8 | `settings.get` returns 197 KB (338 documented keys with descriptions; 8 set), 3–4× per start | — |
| F9 | Per-request file-system work | 1,308 `stat`s, 180 opens, 55 `.git` walks, 2 `git` + 2 `bwrap` spawns per attach (PRD-03 PERF-DMN-15) |
| F10 | First run applies 25 migrations, one transaction each | 243 ms CPU vs 51 ms later; 1.0–3.5 s wall to the socket |
| F11 | Go init: chroma lexer registry 62 % of `sxh` init | 31 ms best case (19 ms lexers, up to 305 ms under load); `sxh --version` 70–138 ms CPU |

Structural causes (research/startup.md §4): S1 a long serial chain of
round trips, each re-deriving state; S2 one in-order lane per connection;
S3 an eager, synchronous daemon boot before the socket; S4 per-request
recomputation; S5 full-state snapshots.

## 2. Goals

1. `sxh` shows a usable prompt within 0.5 s with a warm daemon and 1.0 s
   with autostart, independent of session length.
2. `sxh -p` exits as soon as its answer is out when no background work
   was started, as Claude Code does.
3. Start-up dialogs, their order and texts, and the version-policy
   refusal before any UI stay exactly as today.

## 3. Budgets (laptop-class)

| Metric | Today | Target |
|---|---|---|
| `sxh` → prompt, warm daemon | 1.2–3.5 s | ≤ 0.5 s |
| `sxh` → prompt, autostart | 2.3–4.5 s | ≤ 1.0 s |
| `sxh --resume` of a 5,000-item session → prompt | grows with the session | ≤ 0.6 s |
| `sxh -p hello` after the answer is printed | 2.0–2.5 s | ≤ 0.1 s (no background work) |
| RPCs before the first frame | ~25 serial | ≤ 3 |
| History downloads per launch | 3–7 | ≤ 1 (a tail, PRD-05) |
| Daemon socket bound after exec (existing DB) | 0.3–1.0 s | ≤ 100 ms |
| `sxh --version` CPU | 70–138 ms | ≤ 20 ms |
| First-run migrations | 243 ms CPU | ≤ 80 ms |

## 4. Requirements

**Quick wins:**

- **PERF-BOOT-01 `-p` exit (D4).** When no background work (agent,
  command, monitor, workflow, `/loop` wakeup) was started in the run,
  `-p` exits as soon as the final output is written. When background
  work was started, today's wait applies unchanged (Claude Code waits at
  exit for background work, with "Waiting for background work to finish"
  after 5 s). The `bgWaitGrace` after the last background task stays,
  since its purpose is that task's notification turn.
- **PERF-BOOT-02 Version policy off the critical path.** The
  required-version check runs concurrently with the rest of start-up and
  is joined before the first frame (or before any output in `-p`), so
  the refusal still comes before any UI; or a running daemon answers it
  from `runtime.capabilities`. The child process is not run when the
  daemon can answer.
- **PERF-BOOT-03 Lazy CA pool.** `x509.SystemCertPool()` is loaded on the
  first HTTPS request, not at boot.
- **PERF-BOOT-04 Readiness signal for autostart.** The spawned daemon
  reports readiness through an inherited pipe (or the socket's
  appearance via inotify); no 100 ms polling.
- **PERF-BOOT-05 Attach without the snapshot for configuration steps.**
  Client steps that only configure a session use an attach-only call;
  the snapshot is fetched once.
- **PERF-BOOT-06 `settings.get` values only** for start-up (PRD-02
  PERF-WIRE-15).
- **PERF-BOOT-07 `-p` extras.** The init message is built only for
  json/stream-json output; the start-up counter is recorded in the
  background.
- **PERF-BOOT-08 Migrations in one transaction** on first run.
- **PERF-BOOT-09 Lazy syntax lexers.** chroma lexers are registered on
  first use, not at init.

**Structural:**

- **PERF-BOOT-10 `session.open`.** One request from launch to first
  frame: `session.open {workspace, select: new|continue|resume|fork,
  launch: {settings flags, session flags, env, add_dirs, code_mode,
  resume_at, role, load_mods}, want: {snapshot: {tail_items}, prefs,
  footer, commands}}` → `{session, attachment, snapshot (tail), prefs,
  capabilities, footer, commands, needs: [trust | bypass_warning |
  code_mode_opt_in | theme]}`. Interactive questions stay in the client
  and are answered by a second `session.open` with the answer, so the
  dialogs and their order do not change. The server composes the same
  application services the separate routes call. `-p` switches first,
  then the TUI; the old chain remains the fallback for older daemons.
  Feature `session_open`.
- **PERF-BOOT-11 Two-phase daemon boot.** *Bind*: lock, open DB, migrate,
  bind the socket, answer `runtime.health {status: starting}` and
  `runtime.capabilities`. *Ready*: recovery, module `Init`/`Recover`,
  resumed turns, queue drain in the background; requests that need them
  wait on a ready gate inside the server. Network transport, MCP pool and
  sandbox probe are lazy.
- **PERF-BOOT-12 Concurrent reads at start** come from PRD-02
  PERF-WIRE-10; **cached per-session views** from PRD-03 PERF-DMN-10;
  **tail snapshots** from PRD-05.
- **PERF-BOOT-13 TUI start-up hooks.** Only what the first frame needs is
  fetched before it; the rest (e.g. `gh pr view` ~6 s after start, the
  `runtime.health` poll every second) is deferred and measured against a
  budget.

## 5. Rollout

1. PERF-BOOT-01 (D4 checked), -02, -03, -04, -07, -08, -09: independent
   quick wins.
2. PERF-BOOT-05, -06 with PRD-02's quick wins.
3. PERF-BOOT-11, guarded by the restart and handover tests
   (`cmd/sxh-daemon/restart_wrapper_test.go`,
   `cmd/sxh/daemon_restart_test.go`).
4. PERF-BOOT-10 after PRD-02 PERF-WIRE-10 and PRD-05 land: server route
   first (no behaviour change), then `-p`, then the TUI.

## 6. Must not change

- Order and wording of start-up dialogs (trust, bypass warning, Code
  Mode opt-in, theme chooser), the header, the first-run notice.
- The version-policy refusal before any UI.
- `-p` semantics: the 3 s stdin wait and its warning, waiting for real
  background work and running its notification turns, exit codes,
  json/stream-json output.
- MCP connection waits (interactive up to `MCP_CONNECT_TIMEOUT_MS`;
  print mode waits for all servers).
- What a resumed session shows (PRD-05).

## 7. Owner decisions

- D4 decided and checked: no grace wait when no background work was
  started.

## 8. Verification

- `scripts/perf/runbench.py` budgets for each path; `rpcprobe.py` RPC
  counts and sizes at start (count budget in CI, PRD-06).
- `BenchmarkDaemonBoot*` CPU budgets; `GODEBUG=inittrace=1` init budget.
- A headless test: `sxh -p` against the fake provider exits ≤ 100 ms
  after its output with no background work, and still waits (and prints
  the notice after 5 s) when a background command runs.
