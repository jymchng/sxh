# Perf study: start-up and attach (OWN-070)

Area: everything between typing `sxh` and a usable prompt, and the other
cold paths: `cmd/sxh` main, finding or spawning the daemon, daemon boot,
session create/open, the first snapshot and first frame, `--resume` /
`--continue` of a long session, `/clear`, `sxh -p`, `sxh daemon restart`,
init() cost and binary size.

Study of v0.1.95 (commit 361886ff), 2026-12-16. No product code was
changed; measurements used scratch HOMEs, instrumented builds made with
`go build -overlay` (never committed), `strace`, `GODEBUG=inittrace=1`,
pprof CPU profiles and the scripts added under `scripts/perf/`.

**About the numbers.** The machine (8 vCPU, Broadwell) was shared with
three other study agents running builds and tests: the load average
moved between 4 and 42 during the study. Wall-clock numbers are
therefore given as ranges or min/median, and CPU time (user+sys) is
given wherever it matters, because it is far steadier under load. The
relative ranking of the causes did not change between quiet and loaded
moments. Every number can be re-measured with the commands of §6.

## 1. Summary: what makes start-up feel slow, ranked

User-visible budgets today (warm filesystem cache, fake provider, the
120x40 tmux terminal; "prompt" is the first screen with the `❯` row):

| path | today | of which avoidable (this study) |
|---|---|---|
| `sxh` with a running daemon, new session | 1.2–3.5 s to the prompt | ~1.0–2.5 s |
| `sxh` with no daemon (autostart) | 2.3–4.5 s | ~1.5–3 s |
| `sxh --resume` of a 300-turn session | 1.2–2.1 s | grows with the session |
| `sxh -p hello` (fake model, warm daemon) | 3.0–4.7 s, answer printed at ~1.0 s | ~2.5 s |
| `/clear` in a session | ~0.7 s to the cleared screen | ~0.5 s |
| `sxh daemon restart` | 1.0–1.5 s | ~0.5 s |
| `sxh daemon status` | 0.6–1.4 s wall, 310–516 ms CPU | ~0.5 s |
| idle daemon, no client | 20–68 ms CPU per second | cross-area |

Ranked causes (user-visible impact first):

1. **`sxh -p` waits a fixed 2 s after the answer even when nothing runs
   in the background** (`bgWaitGrace`, `cmd/sxh/headless.go:966`). With
   the 500 ms ticker the tail is 2.0–2.5 s on every print run: 67% of
   a 3 s `sxh -p hello`. (F1)
2. **The first frame waits behind ~25 RPCs that the daemon serves one at
   a time on the one connection**, the slowest being `session.context`
   (110 ms min, 295 ms median, 688 ms p90 on an *empty* session;
   300–500 ms on a 300-turn session or with 200 skills). Responses to
   the start-up burst complete 400–1,000 ms after `app.Run`. (F2, F3)
3. **Every `sxh` launch runs a second process, `sxh-daemon
   updater-settings`, synchronously before anything else** (the
   required-version policy check): 200–800 ms wall, 137–306 ms CPU, on
   the TUI, `-p` and every subcommand. (F4)
4. **Daemon boot parses the whole system CA store before it binds its
   socket**: `x509.SystemCertPool()` is 180 of the 310 ms CPU of
   `application.New` (58%), 91–388 ms wall per boot. The client's
   autostart then polls every 100 ms. Cold `EnsureDaemon` = 700–1,600
   ms. (F5, F6)
5. **Each client step re-attaches and re-downloads the full snapshot**:
   `daemonlink.Client.Attach` always fetches `events.latest`,
   `session.get`, `conversation.history`, `turn.list`,
   `permission.list`. `sxh -p` attaches 4–7 times; on a 300-turn
   session one `sxh -c -p` moves ~4 MB of JSON (3× 697 KB history + 3×
   663 KB turns). (F7)
6. **`settings.get` sends the whole documented settings catalogue,
   197 KB, every call** (338 keys with description and note text; 8
   keys set), 3–4 times per TUI start. (F8)
7. **Per-request recomputation in the daemon**: every handler re-reads
   the session row (no prepared-statement cache in modernc sqlite: SQL
   is re-parsed per query), rebuilds the settings view, the tool
   registry and (for `session.context`) the whole model request. One TUI
   attach does 1,308 `stat`s and 180 `open`s in the daemon, walks
   `/.git` … `<ws>/.git` 55 times, and starts 2 `git` and 2 `bwrap`
   processes. (F3, F9)
8. **First-run database creation**: 25 migrations, each in its own
   transaction: 243 ms CPU in-process (benchmark), 1.0–3.5 s wall for
   the first boot. (F10)
9. **Go init**: `sxh` init is 31 ms at best (min over 15 runs; 6.7 MB,
   58k allocations), 62% of it chroma's lexer registry (19 ms; up to
   305 ms under load); sxh-daemon 25 ms. Bare `sxh --version` costs
   70–138 ms CPU. (F11)

Quick wins (days, no visible change): F4 (parallelise or answer from the
daemon), F5 (lazy CA pool), F6 (readiness pipe), F7 (attach without
snapshot), F8 (catalogue on demand), F2a (cheap first frame: concurrent
read routes), F1 (no grace when nothing was ever started: needs an
owner check of Claude Code's exit, see F1).

## 2. Findings

Each finding: what, where, evidence, why it costs, fix, gain, risk,
verification.

### F1. `sxh -p` always waits 2 s after the turn

- **What.** After a successful turn `-p` enters the background wait
  (`bgWait`), which ends only when the session has been quiet for
  `bgWaitGrace = 2 s`, checked on a 500 ms ticker. With no background
  work at all the run still waits 2.0–2.5 s before exiting.
- **Where.** `cmd/sxh/headless.go:603-640` (return into the wait loop),
  `:966` (`bgWaitGrace`), `:1110-1117` (`start`, ticker
  `bgWaitGrace/4`), `:1151-1181` (`over`).
- **Evidence.** Instrumented client (RPC log, §6.3), two runs of
  `sxh -p "hello there"` against the fake provider:
  answer events at 0.92 s / 1.02 s; `runtime.health` keep-alives at
  1.7 s and 2.7 s; `session.detach` and exit at 3.02 s / 3.90 s.
  `strace -e write` shows the answer written at 28.30 and `exit_group`
  at 30.30 (2.0 s later). Whole run: 3.0–4.7 s wall
  (`runbench`, load 11).
- **Why.** The grace exists so that a notification turn queued by a
  background task that just finished is not missed. It is applied even
  when the run never started a background task and the session has
  none.
- **Fix.** Skip the grace when, at the end of the turn, the session has
  no background agent/command/monitor, no queued turn and no due wakeup
  *and* none was started during the run (`bgWork` empty and no
  `task.*`/`process.*` event seen). Better: let the daemon say it —
  the turn-finished event (or `turn.get`) can carry
  `background_pending: n`, so the client waits only for real work.
- **Gain.** −2.0 to −2.5 s on every print run (3.0 s → ~0.8 s for a
  trivial prompt); scripted pipelines (`for f in …; sxh -p`) see the
  biggest win.
- **Risk / parity.** Claude Code's print mode "waits at exit for
  background work" (docs/cc-parity/knowledge/15-headless-and-sdk.md:56,
  :84); nothing in the knowledge base says it waits when there is none.
  **Owner check**: confirm with a live capture of `claude -p hi` that
  Claude Code exits right after the result; keep the grace for runs
  that started background work (test `TestHeadlessWaitsForBackground*`
  in `cmd/sxh/headless_wait_test.go` must still pass).
- **Verify.** `scripts/perf/runbench.py -n 10 -- sh -c 'sxh -p hi </dev/null'`
  with the fake provider: median < 1.0 s (today 3.0–4.7 s); a new
  test that a run with no background work exits < 300 ms after the
  result line.

### F2. The first frame waits for a burst of serialised RPCs

- **What.** After `app.Run` the model's `Init` and attach hooks fire
  ~25–30 RPCs at once (`events.subscribe`, `session.presence`,
  `session.todos`, `workflow.list`, `interaction.list`,
  `session.tasks`, `commands.list`, `agent.definitions.list`,
  `page.list`, `settings.get`, `sandbox.status`, `model.list`,
  `session.context`, `events.replay` ×2, `session.tree`,
  `runtime.keys`, `process.list`, `events.subscribe_all`,
  `session.overview`, `mods.list`, `schedule.list`,
  `session.messages`, `monitor.list`, `session.goal.get`,
  `config.rows`, …). The daemon runs "ordinary" routes **in order on
  the connection's reader goroutine**, so every one of them waits for
  the slowest before it (head-of-line blocking).
- **Where.** `internal/server/dispatch.go:21-55` ("Ordinary routes run
  in order on the caller's goroutine"); the hooks: `internal/tui/app`
  `RegisterAttachHook` users (e.g. `automode_default.go:29`) and
  `Model.Init` (`internal/tui/app/app.go:327`).
- **Evidence.** Client RPC log, warm daemon, new session (times are
  client-side round trips, all sent at ~0 ms after `app.Run`):
  `events.subscribe 1.3 ms`, `session.presence 12.7`, … `settings.get
  104`, `commands.list 191`, `page.list 194`, `session.context 393`,
  `model.list 395`, `session.tree 405`, `runtime.keys 405`,
  `schedule.list 406`, `mods.list 408`. Another run: 25 responses
  between 76 ms and 1,100 ms. Daemon-side handler times for the same
  burst (instrumented `Server.Handle`): `session.context 482 ms`,
  `schedule.list 180 ms`, `commands.list 98 ms`, everything else
  < 10 ms — the rest of each client latency is queueing.
  The screen: first full `View()` (1,134 bytes at 120x40) is rendered
  ~80–100 ms after `p.Run`, but rows filled by these answers (footer
  context %, commands menu, status line) settle only when the burst is
  done; tmux shows the prompt 1.2–3.5 s after launch (§1).
- **Why.** One slow read (F3) stalls 20 fast ones; the client cannot
  paint a settled screen before the slowest answer.
- **Fix.** (a) Mark side-effect-free read routes `Concurrent` (or a new
  `ReadParallel` class with a per-connection pool of, say, 8) so reads
  overlap; keep writes and session-mutating routes in order. (b) Split
  the client's start-up calls into "needed for the first frame"
  (session.get/history already in the snapshot) and "fill-in later"
  (context %, overview, pages, mods, goal), and send the second group
  after the first paint. (c) Longer term: one `session.open` call (see
  §4).
- **Gain.** The burst's wall time drops from the sum (~0.5–1.1 s) to
  the max of its members (~0.1–0.3 s once F3 is fixed); the settled
  first screen comes 0.4–0.9 s sooner.
- **Risk.** Ordering guarantees some clients rely on (a read after a
  write on the same connection must see the write): only routes that
  are pure reads may run concurrently; the in-order lane stays for
  everything else. The wire agent owns the transport; coordinate.
- **Verify.** Client RPC log (§6.3): time from `app.Run` to the last
  start-up response < 300 ms on an empty session at load < 4;
  e2e: `tests/tui` scenario that asserts the footer context % is shown
  within 500 ms of the header.

### F3. `session.context` builds the whole model request to show a percentage

- **What.** `session.context` (used at start for the footer's context
  level, `/context`, `/autocompact`) calls `PreviewRequest`, which
  assembles the complete next model request (system prompt, tool
  registry, MCP/skills/agents categorisation, all messages) and
  estimates its tokens.
- **Where.** `internal/history/context.go:179` (`Module.Context`),
  `internal/application/turnkinds.go:194` (`PreviewRequest`),
  `internal/runtime/agent` `(*Loop).Preview/assemble`,
  `internal/tools/builtin/builtin.go:158` (`RegistryForSession`).
- **Evidence.** 60 calls on an empty session: min 110 ms, median 295,
  p90 688 (loaded machine); 3 calls with 200 skills: 300–396 ms;
  300-turn session: 303–572 ms (`rpcprobe`). CPU profile of those 60
  calls (`d-ctx.prof`, 4.45 s samples):
  `PreviewRequest 72%`, `SessionRepo.GetTx 50%` (of which
  `SettingsForSession` 64%, `SessionEnvLookup` 6%, ~20 other callers
  1–3% each), `RegistryForSession 26%`, sqlite statement preparation
  (`_sqlite3Prepare`/parser) 24%, `extensions.viewFor` 33%.
- **Why.** The answer (a token estimate) is recomputed from scratch;
  inside it the session row is fetched again by dozens of helpers, each
  `SessionGet` is a fresh `SELECT` that modernc sqlite re-parses
  (database/sql + modernc has no statement cache).
- **Fix.** (a) Cache the context estimate per session, invalidated by
  the events that change it (turn finished, compaction, config/settings
  change, extensions reloaded); the daemon already emits them. (b)
  Memoise the session row and the settings snapshot per request
  (`context.Context` value) so a request reads them once. (c) Prepare
  hot statements once (`db.PrepareContext` at open, or a small
  `map[string]*sql.Stmt` per connection). (d) Return the footer's
  context level in the attach snapshot so start-up does not call
  `session.context` at all.
- **Gain.** Start-up: −100 to −500 ms on the critical path (with F2).
  (b)+(c) speed up every handler (daemon runtime area).
- **Risk.** The estimate must stay identical (same `PreviewRequest`
  inputs); cache invalidation is the risk — keep a test that
  `session.context` after a settings change / new turn equals a fresh
  computation.
- **Verify.** `rpcprobe --only session.context -n 60` median < 20 ms on
  an empty session, < 50 ms on a 300-turn one; benchmark in
  `internal/history` (`BenchmarkContext`, to add with the fix).

### F4. A second process for the version policy on every launch

- **What.** Before anything else, `sxh` checks Claude Code's
  `requiredMinimumVersion`/`requiredMaximumVersion` managed settings by
  running `sxh-daemon updater-settings` (the client links no settings
  package, ARCH-01) and waiting for it.
- **Where.** `cmd/sxh/root.go:111` (`versionPolicy`), `:121`
  (`refuseVersion`, called for the root command and every subcommand
  but update/install/doctor), `internal/cli/updater.go:35`
  (`ReadUpdaterSettings` → `exec.CommandContext`), `:107`
  (`StartupVersionPolicy`), `cmd/sxh-daemon/updater.go:24`.
- **Evidence.** Phase marks of the instrumented client: "version policy
  start → done" = 290 ms, 303 ms, 207 ms, 582 ms, 782 ms, 1,105 ms
  (load 4–20). `strace -f -e execve` of `sxh -p`: the child runs from
  22.39 to 23.00 (610 ms). `runbench` of the child alone: wall min 587
  / median 805 ms, CPU min 137 / median 306 ms (it pays sxh-daemon's
  whole init plus a settings store load). `sxh daemon status` costs
  0.6–1.4 s, most of it this check.
- **Why.** A 79 MB binary is exec'ed and initialised (237 packages, 9.3
  MB allocated in init) to read two keys of a JSON file, serially,
  before the daemon is even contacted.
- **Fix (any one).** (a) Start the check in a goroutine at the top of
  `launch()` and join it just before the first frame / the first
  output (the refusal still comes before any UI). (b) Let the running
  daemon answer: `runtime.capabilities` (already called) gains
  `version_policy: {required_min, required_max}` from its managed
  settings; fall back to the subprocess only when the daemon is too
  old. (c) A tiny dependency-free reader in the client for the managed
  file and its drop-ins (two keys), which keeps ARCH-01 (no daemon
  package, no daemon storage).
- **Gain.** −200 to −800 ms wall and −140 to −300 ms CPU on every `sxh`
  invocation (TUI, `-p`, `sxh daemon status`, `sxh mcp list`, …).
- **Risk.** Claude Code refuses an out-of-policy version at start, before
  the UI: keep that ordering (join before the first paint/print). With
  (b), a managed-settings change between daemon start and launch is
  seen as the daemon sees it (it polls the files every second).
- **Verify.** `runbench -- sxh daemon status` median < 150 ms CPU and
  < 250 ms wall at low load; client phase log shows no gap before
  `ensure daemon start`.

### F5. Daemon boot parses the system CA store before binding

- **What.** `application.New` builds the network transport, which calls
  `x509.SystemCertPool()` and parses every certificate of
  `/etc/ssl/certs` (116 files opened during boot) — before migrations,
  modules and the socket.
- **Where.** `internal/application/daemon.go:87` (`netx.New`),
  `internal/netx/transport.go:33` (`New` → `buildTLS`),
  `internal/netx/tls.go:21` (`rootPool` → `x509.SystemCertPool`);
  the socket is bound at `cmd/sxh-daemon/main.go:258`, after
  `application.New` (`:197`).
- **Evidence.** Phase marks inside `application.New` (5 boots, existing
  DB): `netx.New` done at 91, 93, 272, 274, 388 ms; everything else in
  New took 10–106 ms more. Merged CPU profile of 5 boots:
  `crypto/x509.SystemCertPool 180 ms` of `application.New 310 ms`
  (58%; 33% of all boot CPU). A standalone Go program calling
  `x509.SystemCertPool()` once: 88–486 ms wall, 80 ms CPU.
  `strace` of a boot: 342 lines touching `/etc/ssl/certs`.
- **Why.** The pool is needed only for the first HTTPS request
  (a model call, MCP over HTTP, web fetch), seconds later at best.
- **Fix.** Leave `tls.Config.RootCAs` nil when no extra CA file is set
  (Go then loads the system roots lazily, once, at the first
  verification), or build the custom pool on first use
  (`sync.OnceValue`) / in a goroutine started at daemon start. Keep the
  warnings (an unreadable `NODE_EXTRA_CA_CERTS`) by reading that file
  only (small) at boot.
- **Gain.** −90 to −390 ms on every daemon start (cold start, restart,
  respawn after a crash), −80 ms CPU.
- **Risk.** None visible; the first TLS handshake pays ~80 ms once
  (already overlapped with the network round trip). Proxy/mTLS paths
  unchanged.
- **Verify.** Daemon phase log: `netx.New` < 5 ms; `runbench` of a
  boot-to-socket script (§6.4) median −100 ms.

### F6. Autostart: socket only after a full boot, polled every 100 ms

- **What.** The TUI spawns the daemon and polls `runtime.health` every
  100 ms (`time.After(100 * time.Millisecond)`) until the socket
  answers; the daemon binds the socket only after `application.New`
  (storage, recovery, modules, resumed turns, drained queues) has
  finished.
- **Where.** `internal/tui/daemonlink/autostart.go:143-187`;
  `cmd/sxh-daemon/main.go:197-268`.
- **Evidence.** Cold TUI starts (3 runs): `ensure daemon start → dialed`
  = 1,001 ms, 1,590 ms, 718 ms, while the daemon's own clock put
  "listening" at 572, 717, 402 ms after its `main` (the rest: exec +
  init of a 79 MB binary under load, and the poll quantum). Cold
  start to prompt: 2.3–4.5 s.
- **Fix.** (a) Readiness pipe: pass an fd (`ExtraFiles`) to the child;
  the daemon writes one byte when it listens; the client blocks on it
  (no polling, no 0–100 ms quantum) and still watches `exited`. (b)
  Bind the socket early and answer `runtime.health` with
  `status: "starting"` while recovery runs; queue other requests until
  ready (the handover code already has an "armed/ready" protocol).
  (c) F5.
- **Gain.** −50 ms average from (a); with (b)+(c) the client can dial
  ~100–400 ms earlier and overlap its own work (prefs, terminal probe)
  with the daemon's boot.
- **Risk.** A daemon that dies after "ready" must still be reported:
  keep the `exited` channel. Requests arriving before recovery is done
  must not see half-recovered state: queue them, do not serve them.
- **Verify.** Cold-start phase log: `ensure daemon start → dialed` ≤
  daemon "listening" + 20 ms.

### F7. Every attach downloads the whole snapshot, several times per launch

- **What.** `daemonlink.Client.Attach` always returns a fresh
  `state.Snapshot`: `session.attach`, `runtime.auth`, `session.attach`
  again, then `events.latest`, `session.get`, `conversation.history`
  (all items), `turn.list` (all turns), `permission.list`. Launch steps
  attach only to be authorised for a write and drop the snapshot.
- **Where.** `internal/tui/daemonlink/client.go:493` (`Attach` →
  `snapshot`, `:506-509`); callers that discard it:
  `cmd/sxh/session.go:366,378,424,460,517` (`applySessionFlags`,
  `applyAddDirs`, `runSetupHooks`), `cmd/sxh/launchflags.go:969`,
  `cmd/sxh/resumeat.go:66`, `cmd/sxh/profile.go:220,258`, then the real
  ones `cmd/sxh/tui.go:648`, `cmd/sxh/headless.go:527`.
- **Evidence.** RPC counts of one `sxh -c -p "hi again"` in a 300-turn
  session: `session.attach ×7`, `conversation.history ×3`,
  `turn.list ×3`, `events.latest ×3`, `session.get ×3`,
  `permission.list ×3`, `runtime.auth ×3`, 63 RPCs in all. Sizes on
  that session (`rpcprobe`): `conversation.history` 696,515 B
  (99–215 ms), `turn.list` 662,560 B (23–177 ms), `events.replay`
  286,474 B. Same launch on a new session: 58 RPCs. TUI `--resume` of
  the 300-turn session: `attach start → attached` 300–405 ms (vs 15 ms
  for a new session); time to prompt 1.2–2.1 s.
- **Why.** O(history) data is fetched, decoded and thrown away up to
  three times before the one snapshot that is used; the used one is
  itself the full history (the TUI shows the last screenful first).
- **Fix.** (a) `AttachOnly(ctx, sid, role)` (no snapshot) for the
  configuration steps, or batch them: send the launch's
  `session.configure`/`env.set`/`code_mode`/flags in one call after one
  attach. (b) Snapshot paging: `conversation.history {limit, before}`
  and `turn.list {limit}` with the client asking for the tail it can
  show (a few screens) and paging older items on scroll-back; the
  snapshot cursor stays exact. (c) Long term: `session.open` (§4).
- **Gain.** `sxh -c -p` on a 300-turn session: −2.7 MB and −0.3 to
  −0.6 s; resume of a long session becomes O(screen) instead of
  O(history) (at 3,000 turns the current path would move ~14 MB per
  snapshot, linear extrapolation of 4.5 KB per turn).
- **Risk.** Claude Code's resume shows the whole conversation in the
  scroll-back (and `ctrl+o` transcript): the paging must load older
  items before they are scrolled to, and `/export`, search and the
  transcript view must fetch the rest. Owner-visible only if paging
  lags.
- **Verify.** RPC log of `sxh -c -p` shows one snapshot; `rpcprobe` of
  `conversation.history` with `limit` < 20 ms on 300 turns; e2e resume
  scenario of a 1,000-turn fixture session reaches the prompt < 800 ms.

### F8. `settings.get` ships a 197 KB catalogue on every call

- **What.** `settings.get` returns `settings[]`: all 338 documented keys
  with `description` (74.7 KB) and `note` (75.4 KB) text, type, enum,
  status, whether set, value and per-scope values; only 8 keys are set
  in the test HOME.
- **Where.** `internal/server/routes_settings.go:61`,
  `internal/protocol/dto/settings.go:125` (`FromSettings`); client
  calls: `cmd/sxh/tui.go:421` and `:670` (`prefStore.Load`), the TUI's
  `/config` rows, `cmd/sxh` print path.
- **Evidence.** Payload 197,216–197,278 B (`rpcprobe`); server handler
  3–6 ms, raw round trip 6 ms typical, client-side `settings.get` in
  the TUI start 83–286 ms (decode of 200 KB into typed structs, plus
  queueing); called 3–4 times per TUI start, once per `-p`.
- **Fix.** `settings.get {fields: "values"}` (keys that are set, with
  their scopes) for the preference store; the catalogue (descriptions,
  notes, enums) on demand for `/config`, cacheable by daemon version
  (`catalogue_version`).
- **Gain.** −0.6 MB of JSON per TUI start, −20 to −250 ms on the
  critical path (two calls are before the first frame).
- **Risk.** None visible; `/config` must still show the same rows (it
  asks for the catalogue).
- **Verify.** `rpcprobe --only settings.get` payload < 10 KB for the
  values view; RPC log shows the catalogue fetched only when `/config`
  opens.

### F9. The daemon redoes file-system work on every request

- **What.** Per TUI attach (new session, warm daemon), traced with
  `strace -f -e trace=execve,openat,newfstatat,…`: 1,308 `stat`s, 180
  `open`s, 6 `getdents`, 4 processes. `/.git`, `/tmp/.git`, … up to
  `<workspace>/.git` are each stat'ed 53–55 times (git root discovery
  not cached); `~/.claude/settings.json` and
  `/etc/claude-code/managed-settings.json` 69 times each;
  `~/.sxh/settings.json` opened 13 times; `~/.sxh.json` 13 times and
  `<data>/.sxh.json` 31 times; the managed drop-in folder
  `/etc/sxh/managed-settings.d` read 12 times
  (`settings.ManagedDropIns` on every `SnapshotFor`,
  `internal/settings/store.go:342`). Processes: `git rev-parse
  --is-inside-work-tree`, `git rev-parse --git-common-dir`, `bwrap
  --version` and a `bwrap` sandbox probe — all during the start of one
  session.
- **Why.** Each handler resolves workspace facts (git root, settings
  file set, trust, global state) from disk instead of a per-session
  cache invalidated by the existing watchers (settings poll, skill
  watcher).
- **Fix.** Per-workspace cache of git root/common dir (invalidated when
  `.git` appears/disappears — the skill watcher already polls these
  folders), of the drop-in list (refreshed by the settings poll that
  runs every second anyway), and of the global state file (mtime
  check). Sandbox capability probe: once per daemon (it is a property
  of the machine), not per session.
- **Gain.** Fewer syscalls per request; on slow or networked home
  directories (NFS, WSL `/mnt/c`) this is the difference between ms and
  hundreds of ms per handler. −2 process spawns (~10–40 ms each) per
  session start.
- **Risk.** Staleness: a repo `git init`ed while a session runs must be
  noticed (the watcher must invalidate). Parity: none visible.
- **Verify.** Re-run the strace count (§6.5): < 200 stats and 0 `git`
  spawns for a second session in the same workspace.

### F10. First run: 25 migrations, one transaction each

- **What.** A fresh data folder applies `internal/storage/sqlite/
  migrations/*.sql` (25 files, 39 tables, 50 indexes), each in its own
  transaction, re-parsing the growing schema each time.
- **Where.** `internal/storage/sqlite/migrate.go:66-130`.
- **Evidence.** `BenchmarkDaemonBootFreshDB` 243 ms/op vs
  `BenchmarkDaemonBootExistingDB` 51 ms/op (CPU profile: `migrateWith`
  61% of the fresh boot, sqlite `InitOne` schema reparse 34%); first
  daemon boots measured 986 ms, 1,416 ms, 3,495 ms to the socket.
- **Fix.** Apply all pending migrations in one transaction; for an empty
  database, load one consolidated `schema.sql` (generated from the
  migrations, checked by a test) and record every version at once.
- **Gain.** −150 to −200 ms CPU on first run (and in every test that
  starts a fresh daemon: the e2e suite starts hundreds).
- **Risk.** None visible; a test must prove the consolidated schema
  equals the migrated one (`sqlite_master` comparison).
- **Verify.** `BenchmarkDaemonBootFreshDB` < 100 ms/op.

### F11. Go init and binary size

- **What / evidence.** `GODEBUG=inittrace=1`, min per package over 15
  runs: `sxh` 30.7 ms total (178 packages, 6.7 MB, 58,441 allocations):
  `chroma/v2/lexers` 19 ms (2.9 MB, 32,644 allocations),
  `internal/tui/app` 2.2 ms, `internal/tui/transcript` 1.7 ms,
  goldmark 1.0 ms. `sxh-daemon` 25.0 ms (237 packages, 9.3 MB, 61,094
  allocations): `internal/jobstate` 3.0 ms (1.2 MB), `tools/builtin`
  2.1 ms (1.4 MB), `extensions/module` 1.9 ms. Under load the same
  inits take up to 305 ms (chroma) and 179 ms (`internal/codereview`).
  468 package-level `regexp.MustCompile` in the repo (small: they are
  inside the totals above). Bare `sxh --version`: wall min 270 ms,
  CPU 70–214 ms, 3,400 minor faults; `sxh-daemon -version` CPU
  134–216 ms. Binaries: `sxh` 47 MB, `sxh-daemon` 79 MB (biggest
  daemon-only parts: esbuild 2.5 MB, modernc sqlite 2.2 MB, wazero
  1.1 MB; the 32 MB `fips140/drbg.memory` is BSS, not file).
- **Fix.** Lazy syntax highlighting registry: import only
  `chroma/v2` + the lexers sxh actually needs on the first highlight,
  or keep `lexers` behind a `sync.Once` in a package the start-up path
  does not import (today `internal/tui/transcript/code.go` and `hl.go`
  import it). Move `jobstate`/`tools/builtin` tables to `sync.OnceValue`.
- **Gain.** −19 ms CPU (best case) to −300 ms (loaded) per `sxh`
  start, and per updater-settings child until F4 removes it.
- **Risk.** First highlight pays the cost (off the render path already:
  REND-04 highlights asynchronously).
- **Verify.** `GODEBUG=inittrace=1 sxh --version` total < 12 ms (min of
  15 runs).

### Smaller observations

- **Launch RPC chain before `app.Run`** (warm daemon, new session),
  strictly sequential: `runtime.health`, `runtime.capabilities`,
  `settings.get` (197 KB), `model.list`, `workspace.trust.get`,
  `session.create`, `shell.status`, `session.attach`,
  `session.env.set`, `session.code_mode`, then the attach snapshot
  (7 RPCs) and `settings.get` again: ~19 round trips, 300–700 ms.
  Ideal: one round trip (§4).
- **`/clear`** (300-turn session): 690 ms to the cleared screen:
  `session.create` 101 ms then the full attach and the F2 burst again
  (25 RPCs, last answer 600 ms later).
- **`sxh daemon restart`**: 1.0–1.5 s (F4 + the successor's boot F5);
  sockets stay open, so attached clients only see the boot.
- **`-p` print path computes Claude Code's `init` message even for text
  output** (`cmd/sxh/headless_cc.go:411`: `tools.list`, `mcp.list`,
  `commands.list`, `agent.definitions.list`, `plugin.list`,
  `output_style.list`, `workspace.roots`, `memory.list`,
  `sandbox.status`: 9 RPCs, 100–120 ms). Compute it only for
  `json`/`stream-json`.
- **`recordStartup`** rewrites `~/.sxh.json` atomically on every launch
  (`cmd/sxh/config.go:267`); this file grows with projects (Claude
  Code's equivalent is 200+ KB on a used machine). Move it off the
  critical path (goroutine, or after the first frame).
- **The TUI polls `runtime.health` every ~1 s** and, ~6 s after start,
  runs `gh pr view --json …` (`internal/tui/app/footerlinks.go:402`):
  not on the start-up path, but a network call per launch in a repo.
- **Idle daemon CPU** (no client): 20–24 ms CPU/s right after boot,
  54–68 ms CPU/s after a session of use; 46% of the fresh idle profile
  is the outbox dispatcher's `discover` → `OutboxStore.PendingSessions`
  polling; the settings poll and the skill watcher run every second.
  Cross-area (daemon runtime).
- **Turn time grows with session length** (fake provider, sequential
  turns): turns 0–50 took 0.62 s each, turns 250–300 1.27 s each.
  Cross-area (daemon runtime: request assembly is O(history), same
  `PreviewRequest` path as F3).
- **MCP servers**: start in the background on attach; interactive turns
  wait up to `MCP_CONNECT_TIMEOUT_MS`, print mode waits for every
  server (`internal/extensions/module/mcp_modern.go:110-130`) — Claude
  Code parity, not changed. The prompt does not wait for MCP.
- **No LSP** is started at boot.
- **Skills/commands/agents at scale** (200 skills, 50 commands, 30
  agents in `~/.sxh`): first `commands.list` 187 ms (then 12–14 ms,
  cached), `session.context` +100 ms, daemon boot unchanged (skills
  are scanned lazily per workspace).

## 3. Quick wins vs larger projects

Quick wins (each ≤ 2 days, behind existing tests, no visible change):

| # | change | gain |
|---|---|---|
| Q1 | F4: run the version-policy child in a goroutine, join before first paint (or answer from `runtime.capabilities`) | −200…−800 ms every launch |
| Q2 | F5: lazy system CA pool | −90…−390 ms every daemon start |
| Q3 | F7a: `AttachOnly` for configuration steps | −2…3 snapshots per launch |
| Q4 | F8: `settings.get {fields: values}` | −0.6 MB, −20…−250 ms |
| Q5 | F6a: readiness pipe for autostart | −50 ms avg, no polling |
| Q6 | `-p`: init message only for json/stream-json; `recordStartup` async | −100 ms on -p |
| Q7 | F1: no 2 s grace when no background work was ever started (owner check) | −2.0…−2.5 s every `-p` |
| Q8 | F10: one transaction for pending migrations | −150 ms first run, faster e2e |

Larger projects:

| # | project | gain |
|---|---|---|
| L1 | F2: concurrent read routes on a connection | first frame −0.4…−0.9 s |
| L2 | F3: cached context estimate + per-request memo + prepared statements | every handler faster; start-up −0.1…−0.5 s |
| L3 | F7b: snapshot paging (history tail first) | resume O(screen) |
| L4 | `session.open`: one round trip from launch to first frame (§4) | −0.3…−0.7 s, simpler client |
| L5 | F9: per-workspace fact cache (git root, settings files, sandbox probe) | fewer syscalls/spawns |
| L6 | F11: lazy chroma lexers | −19…−300 ms per launch |

## 4. Structural causes and refactor options

The measurements above trace back to five design choices. Each is
reasonable on its own; together they make start-up slow by
construction.

### S1. Start-up is a long chain of serial round trips, each re-deriving state

The client builds the session in ~20 steps, each its own RPC and often
its own attach (`launch()` in `cmd/sxh/tui.go:345-760`: capabilities →
prefs → model probe → trust → create → flags → env → code mode →
resume-at → attach+snapshot → prefs again → `app.Run` → 25 more). The
daemon answers each from scratch (session row, settings snapshot, tool
registry, files on disk). Latency is the *sum* of the chain, and every
link pays the recomputation.

**Redesign.** A single `session.open` request (keeping the existing
methods for other clients):

```
session.open {
  workspace, select: {new | continue | resume: id | fork: id},
  launch: {settings_flags, session_flags, env, add_dirs, code_mode,
           resume_at, role, load_mods},
  want: {snapshot: {tail_items: N}, prefs: "values", footer: true,
         commands: true}
} → {session, attachment, snapshot(tail), prefs, capabilities,
     footer: {context_level, model, mode, ...}, commands, trust_needed?}
```

Interactive questions (trust, bypass warning, code-mode opt-in, theme
chooser) stay in the client and are answered by a second
`session.open` with the answer, so the dialogs and their order do not
change. **Touches:** `cmd/sxh` (`tui.go`, `session.go`,
`launchflags.go`, `profile.go`, `resumeat.go`, `headless.go`,
`linear.go`, ~2,000 lines touched, mostly deleted), `internal/tui/
daemonlink` (+1 method), `internal/server` (+1 route composing existing
application calls, ~400 lines), `docs/protocol.md` + `runtime.
capabilities` feature `session_open`. **Incremental path:** (1) add
`session.open` server-side, implemented by calling the same application
services the separate routes call (no behaviour change, the existing
route tests apply); (2) switch `-p` first (no dialogs), then the TUI;
(3) keep the old chain as a fallback when the feature is missing
(older daemon), as the client already does with gates.

### S2. One in-order lane per connection

`internal/server/dispatch.go` serialises every ordinary request of a
connection. The TUI multiplexes everything over one connection, so a
slow read anywhere (F3) delays the whole UI, at start and later.

**Redesign.** Three lanes per connection: *ordered writes* (today's
lane), *parallel reads* (pure reads, bounded pool, may complete out of
order — JSON-RPC ids already allow it), *concurrent long calls*
(today's `Concurrent`). Route specs declare the lane; a test lists
every route and fails when a new one has no lane. **Touches:**
`internal/server/dispatch.go`, `routes*.go` specs (one field per route,
~300 routes), no client change. Owned with the wire study.

### S3. Eager, synchronous daemon boot before the socket

`application.New` does everything — network transport with CA pool,
migrations, recovery, every module's `Init` and `Recover`, resumed
turns, queue drain — before `main` binds the socket. Nothing can
overlap with it, and the client can only poll.

**Redesign.** Two phases: *bind* (lock, open DB, migrate, bind the
socket, answer `runtime.health {status: starting}`) and *ready*
(recovery and modules in the background; requests that need them wait
on a `ready` channel inside the server, health and capabilities do
not). Lazy subsystems: the CA pool (F5), the network transport, module
parts that are only needed by a turn (MCP pool, sandbox probe, shell
snapshot already async). Client: readiness pipe for autostart (F6).
**Touches:** `cmd/sxh-daemon/main.go`, `internal/application/daemon.go`
(`NewWithOptions` split into `Open` + `Start`), `internal/server`
(a ready gate), `internal/netx` (lazy pool), `internal/tui/daemonlink/
autostart.go`. ~600 lines. **Incremental:** lazy CA pool first (no
structure change), then the readiness pipe, then the bind/ready split
guarded by the existing restart/handover tests
(`cmd/sxh-daemon/restart_wrapper_test.go`,
`cmd/sxh/daemon_restart_test.go`).

### S4. Per-request recomputation instead of cached session views

`SettingsForSession`, `SessionGet`, `RegistryForSession`,
`PreviewRequest`, git root discovery, managed drop-ins: each handler
rebuilds them; one `session.context` calls `SessionGet` dozens of times
and re-parses each SQL statement.

**Redesign.** A per-session *view* object held by the session actor
(or a small cache keyed by session id) with: the session row, the
settings snapshot, the workspace facts (git root, trust), the tool
registry, the extension view, the context estimate. It is invalidated
by the events that already exist (`settings.changed`,
`extensions.reloaded`, turn finished, session configured). Handlers
read the view; a request-scoped memo covers the rest. Plus prepared
statements for the hot queries. **Touches:** `internal/application`
(settings.go, profiles.go, turnkinds.go, the module seams that call
`SessionGet`), `internal/history/context.go`,
`internal/storage/sqlite` (statement cache), ~1,500 lines. Owned with
the daemon-runtime study, which sees the same costs per turn.
**Incremental:** request memo first (pure refactor), then prepared
statements, then the cached context estimate with an equality test
against the fresh computation.

### S5. Full-state snapshots instead of a tail plus paging

The snapshot is the whole conversation and every turn, fetched on each
attach; the TUI then renders from it. Resume, `/resume` switching,
`/clear` and every reconnect are O(history).

**Redesign.** Snapshot = session info + the last N items (enough for
two screens) + cursor; older items are paged on demand
(`conversation.history {before, limit}` already has the cursor model).
The transcript model learns "older items not loaded" and asks when the
viewport nears the top or when search/export/transcript mode needs
them. **Touches:** `internal/tui/daemonlink/client.go` (snapshot),
`internal/tui/state`, `internal/tui/transcript` (placeholder row),
server history routes (limits). Owned with the TUI rendering study.
**Must not change:** what Claude Code shows on resume (the whole
conversation in the scroll-back, the same rows), `ctrl+o` transcript,
`/export` output.

### What must not change (parity)

- Order and wording of the start-up dialogs (trust, bypass warning,
  code-mode opt-in, theme chooser), the header, the first-run notice.
- The version-policy refusal before any UI (Claude Code checks at
  start).
- `-p` semantics: stdin wait (3 s, "Warning: no stdin data received in
  3s…"), waiting for *real* background work and running its
  notification turns, exit codes, json/stream-json output.
- MCP connection waits (interactive up to `MCP_CONNECT_TIMEOUT_MS`,
  print mode all servers).
- What a resumed session shows.

## 5. Dependencies on the other areas

- **Wire (daemon↔TUI):** F2/S2 (per-connection lanes), F7 (snapshot
  shape, `AttachOnly`), F8 (`settings.get` payload), S1
  (`session.open`). The wire study should own the transport change;
  this study supplies the start-up burst as its benchmark.
- **Daemon runtime/storage:** F3/S4 (per-request recomputation, no
  statement cache, `PreviewRequest` cost — the same path makes every
  turn slower as a session grows: 0.62 → 1.27 s per fake turn from
  turn 50 to 300), idle polling (20–68 ms CPU/s), F10 migrations.
- **TUI rendering:** S5 (render from a tail), the attach-hook burst
  (which hooks the first frame really needs), the per-second
  `runtime.health` poll, `gh pr view` at start.

## 6. How to reproduce

All commands run from the repository root. `$SCRATCH` is any private
scratch folder (keep it short: the socket path must fit in 104 bytes).
Never point HOME at your real home.

### 6.1 Build and a scratch HOME

```sh
export GOFLAGS=-buildvcs=false SCRATCH=/tmp/sxperf
mkdir -p $SCRATCH/bin $SCRATCH/h/.sxh $SCRATCH/h/ws && chmod 700 $SCRATCH
go build -o $SCRATCH/bin/sxh ./cmd/sxh
go build -o $SCRATCH/bin/sxh-daemon ./cmd/sxh-daemon
cat > $SCRATCH/h/.sxh/settings.json <<EOF
{"daemon": {"dataDir": "$SCRATCH/h/.sxh/data", "socket": {"path": "$SCRATCH/s.sock"},
            "http": {"enabled": false}, "workspace": {"requireTrust": false},
            "agents": {"autoName": false}},
 "model": "fk/fake-1", "providers": {"fk": {"type": "fake", "model": "fake-1"}},
 "permissions": {"defaultMode": "default"}, "skipAutoPermissionPrompt": true,
 "promptSuggestionEnabled": false, "awaySummaryEnabled": false}
EOF
echo '{"hasCompletedOnboarding": true, "hasSeenAutoDefaultNudge": true, "theme": "dark"}' > $SCRATCH/h/.sxh.json
RUN="env -i HOME=$SCRATCH/h PATH=$SCRATCH/bin:/usr/bin:/bin TERM=xterm-256color"
```

### 6.2 Process start, init, version policy, headless

```sh
scripts/perf/runbench.py -n 20 -- $RUN $SCRATCH/bin/sxh --version
scripts/perf/runbench.py -n 20 -- $RUN $SCRATCH/bin/sxh-daemon updater-settings
for i in $(seq 15); do $RUN GODEBUG=inittrace=1 $SCRATCH/bin/sxh --version 2>>$SCRATCH/it.txt >/dev/null; done
awk '/^init/{p=$2;c=$5;if(!(p in m)||c<m[p])m[p]=c} END{for(p in m){s+=m[p];print m[p],p}print s,"TOTAL"}' $SCRATCH/it.txt | sort -rn | head
$RUN $SCRATCH/bin/sxh-daemon & sleep 2          # warm daemon
cd $SCRATCH/h/ws && scripts/perf/runbench.py -n 10 -- $RUN sh -c "$SCRATCH/bin/sxh -p hello </dev/null"
strace -f -tt -e trace=execve,connect,write,exit_group -o $SCRATCH/p.st $RUN $SCRATCH/bin/sxh -p hi </dev/null
```

Budgets to set: `sxh --version` CPU < 30 ms; `sxh -p hello` (fake) <
1.0 s median; no `execve` of `sxh-daemon` on the critical path of `sxh
-p` (strace).

### 6.3 Phase and RPC timelines (instrumented build, not committed)

An overlay adds a timestamped log line to `pkg/client.(*Client).Do`
(method, duration), phase marks in `cmd/sxh` (`launch`, `ensure daemon
start`, `dialed`, `attached`, `app.Run`, first `View`) and, for the
daemon, per-method handler time in `internal/server.(*Server).Handle`
and phase marks in `application.NewWithOptions`. Build with
`go build -overlay overlay.json`; the overlay files are a few lines
each (`PerfLog(format, args)` appending to `$SXH_PERF_LOG`). A PRD
should turn this into a permanent `SXH_TRACE_STARTUP=<file>` switch
(Claude Code has `CLAUDE_CODE_PROFILE_STARTUP`), so CI can read the
phase budget directly.

### 6.4 Daemon boot

```sh
go test ./internal/application/bootbench -run '^$' -bench BenchmarkDaemonBoot -benchtime 10x -benchmem -cpuprofile $SCRATCH/boot.prof
go tool pprof -top -cum $SCRATCH/boot.prof | head -40
# wall time to the socket (existing DB), repeat 10x:
rm -f $SCRATCH/s.sock; t0=$(date +%s%N); $RUN $SCRATCH/bin/sxh-daemon & \
  while [ ! -S $SCRATCH/s.sock ]; do sleep 0.002; done; echo $(( ($(date +%s%N)-t0)/1000000 )) ms; kill %1
```

Results at the time of the study: FreshDB 243 ms/op, ExistingDB 51
ms/op (the in-process benchmark does not include the CA pool after its
first iteration: `x509.SystemCertPool` is cached by the runtime, so
time it per process as above). Budgets: ExistingDB < 30 ms/op, FreshDB
< 100 ms/op, socket < 150 ms after exec at low load.

### 6.5 Attach path and long sessions

```sh
scripts/perf/rpcprobe.py --socket $SCRATCH/s.sock --workspace $SCRATCH/h/ws
scripts/perf/rpcprobe.py --socket $SCRATCH/s.sock --session <ses_id> --only session.context -n 60
# daemon syscalls per attach (start the daemon under strace, then open the TUI once):
strace -f -o $SCRATCH/d.st -e trace=execve,openat,newfstatat,statx,getdents64 $RUN $SCRATCH/bin/sxh-daemon &
grep -oE '(newfstatat|statx)\([^"]*"[^"]*"' $SCRATCH/d.st | sed 's/.*"\(.*\)"/\1/' | sort | uniq -c | sort -rn | head
```

A long session was built with the fake provider by submitting 300
markdown prompts (~1.2 KB each, a heading, a list, a Go code block and
a paragraph) one after the other with `turn.submit` and polling
`turn.get` (the fake echoes the prompt, so the answers are the same
markdown). Budgets: `session.context` median < 20 ms (empty) / < 50 ms
(300 turns); attach snapshot of a 300-turn session < 100 KB with
paging.

### 6.6 Time to the first frame (tmux)

```sh
T="tmux -S $SCRATCH/tm"; t0=$(date +%s%N)
$T -f /dev/null new-session -d -x 120 -y 40 "cd $SCRATCH/h/ws && $RUN $SCRATCH/bin/sxh"
until $T capture-pane -p | grep -q '^❯'; do sleep 0.01; done
echo prompt after $(( ($(date +%s%N)-t0)/1000000 )) ms; $T kill-server
```

Calibrate tmux itself with a command that echoes a marker (100–400 ms
on the study machine under load). The pty harness in `tests/tui`
(`harness.StartDaemon`, `Term.WaitFor`) can assert the same budget in CI; a PRD
should add a `-run TestStartupBudget` scenario measuring header and
prompt times with the fake provider, at 120x40 and 250x70, with a
generous ceiling (e.g. 1.5 s) scaled by `SXH_TEST_TIMEOUT_SCALE`.

### 6.7 Files added by this study

- `scripts/perf/runbench.py`: hyperfine-like wall and CPU timing.
- `scripts/perf/rpcprobe.py`: attach-path RPC round trips and sizes.
- `internal/application/bootbench/boot_bench_test.go`:
  `BenchmarkDaemonBootFreshDB`, `BenchmarkDaemonBootExistingDB` (run
  only with `-bench`).
