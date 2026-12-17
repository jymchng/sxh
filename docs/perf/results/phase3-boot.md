# Phase 3 results: one request from launch to first frame (stream P3-BOOT)

PRD: [prd-04-startup.md](../prd-04-startup.md) (PERF-BOOT-05, -06, -10,
-12, -13). Branch `worktree-agent-p3-boot`, base `94fe0319` (dev).

## How it was measured

Before = binaries built from `94fe0319`; after = this branch. Shared
8-vCPU VM, fake provider, 120x40, `SXH_NO_SESSION_SOCKETS=1`, a fresh
`HOME`. The load average is given with every wall time: it was high
(other agents' test runs), so wall times are ranges; RPC counts, bytes
and the guard's counts are exact.

- RPC counts and order: `scripts/perf/rpcproxy` between the client and
  the daemon; the guard `internal/tui/app/perf_rpc_guard_test.go`
  (`TestTUIRPCCountGuard`, real daemon, deterministic).
- Time to the prompt: the real `sxh` binary, (a) in a pty (Python
  `pty.fork`, 120x40) until the first frame's footer `? for shortcuts`
  is written, with the client's CPU (`wait4` rusage) and the daemon's
  CPU (`/proc/<pid>/stat`) over the launch; (b) in tmux
  (`tmux -S`, `capture-pane` every 5 ms) for the same text. 10 runs
  each, new session per run, warm daemon; autostart: the daemon is
  stopped before each run.
- Screens: `tmux capture-pane -p -e` of the first screen, before vs
  after (`diff`): identical.

## Results

| Req | Measure | PRD budget | Before | After | Met |
|---|---|---|---|---|---|
| PERF-BOOT-10 | RPCs before the first frame (guard) | ≤ 3 | 28 start-up calls; the first frame waited for the launch's 13, serial | **2** (`session.open` ×2) | yes |
| PERF-BOOT-10 | Non-delta start-up RPCs, guard (`startupRPCBudget`) | ≤ 3 | 28 | **4** (`session.open` 2, `events.subscribe` 1, `config.rows` 1) | no (see below) |
| PERF-BOOT-10 | Real TUI, new session: requests before the first frame (proxy) | ≤ 3 | 13 serial + ~27 after `app.Run` | `runtime.health` + 2 `session.open` | yes |
| PERF-BOOT-10 | `sxh -p hello`: requests (proxy) | — | 17 (+ detach, unsubscribe) | **5**: `runtime.health`, `session.open` ×2, `turn.submit`, `events.subscribe` (+ detach, unsubscribe) | yes |
| PERF-BOOT-10 | Linear mode: attach + tail snapshot | — | 2 | 1 (`session.open`) | yes |
| PERF-BOOT-05 | History downloads per launch | ≤ 1 | 1 (P2-HIST) | 1 (the open's `session.snapshot` step), configuration steps use the attach-only call | yes |
| PERF-BOOT-06 | Settings bytes at start-up | — | `settings.get` 197,085 B, ×3 per launch (591 KB) | values view 12,861 B (−93 %), ×3 inside the opens; one full `settings.get` after the first frame (a `settings.changed` reload, P3-WIRE) | yes |
| PERF-BOOT-12 | Start-up reads | concurrent | one at a time after `app.Run` | 17–19 reads run by the daemon concurrently (read lane, at most 8 at a time), answered as notifications while the client draws | yes |
| PERF-BOOT-13 | `gh pr view` at start | after the first frame | started by the attach hook, before the first frame | started by the first frame hook after it | yes |
| PERF-BOOT-02 | `sxh` → prompt, warm daemon, pty | ≤ 0.5 s | 373–1512 ms, p50 593 (load 23) | 313–800 ms, p50 **441** (load 19) | p50 yes |
| PERF-BOOT-02 | same, client CPU / daemon CPU (p50) | — | 403 ms / 370 ms | 337 ms / 210 ms | — |
| PERF-BOOT-02 | `sxh` → prompt, warm daemon, tmux | ≤ 0.5 s | 1088–5279 ms, p50 1742 (load 36) | 791–1909 ms, p50 1006 (load 33) | no (load; tmux adds its start) |
| PERF-BOOT-04 | `sxh` → prompt, autostart, pty | ≤ 1.0 s | 1280–4100 ms, p50 2914 (load 6) | 1483–3879 ms, p50 2082 (load 7) | no (daemon start, see below) |
| PERF-BOOT-02 | same, pty, low load (10 runs) | ≤ 0.5 s | 695–1300 ms, p50 880 (load 2.3); client CPU p50 283 ms | 680–909 ms, p50 782 (load 1.6); client CPU p50 366 ms | no (daemon steps, see below) |
| PRD §3 | `sxh --resume` 5,000 items → prompt, pty, warm (8 runs) | ≤ 0.6 s | 570–2782 ms, p50 903 (load 3.6) | 248–584 ms, p50 **397** (load 2.8) | yes |
| PRD §3 | `sxh --resume` 1,000 items → prompt, pty, warm (8 runs) | — | 336–508 ms, p50 472 (load 3.3) | 368–884 ms, p50 498 (load 2.7) | same within noise |
| PERF-BOOT-10 | `--resume` 5,000 items: requests until 2 s after start (proxy) | — | 43 requests, 1,106 KB answers | 14 requests (3 before the first frame), 534 KB | yes |

## What was done

### PERF-BOOT-10 `session.open` (feature `session_open`)

The daemon side (`internal/server/routes_open.go`) is a generic
composition, not the fixed shape the PRD sketched: `steps` (ordered,
each through `Server.Handle`, so authorization, the ready gate, scope
checks and answers are exactly the separate routes'), with `$session`
for the session a step created, `optional`, `stop_if` and the values
view of `settings.get`; and `reads` (read-lane routes only) run
concurrently after the steps and answered as `session.open.read`
notifications. Protocol text: `docs/protocol.md`, "Launch in one
request".

Why not the PRD's fixed shape: the launch code makes ~40 calls whose
params depend on flags, environment and settings; a fixed server-side
launch would have to re-implement the client's decisions (and every
message, dialog and error text), which is where a visible change would
slip in. With steps, the client sends the very calls it would have sent.

The client side (`internal/tui/daemonlink/open.go`) keeps each answer
for the first call that asks the same method and params (canonical
JSON; `Loose` members such as an idempotency key ignored), once, for
10 s. The launch code then runs unchanged and takes the answers, so
messages, dialogs, errors and their order are the same by construction.
A call that was not planned and may change state drops the kept answers
(but `shell.status`, kept across the create); a lost connection drops
them all. A step's error is returned to its call as the daemon's own
error. Older daemons answer `method not found`: `ErrOpenUnsupported`,
nothing kept, the old chain runs.

The launch (`cmd/sxh/startup_open.go`, `tui.go`, `headless.go`):

1. First open, right after the connection: `runtime.capabilities` as a
   step; `settings.get` (values), `model.list`, `workspace.trust.get`,
   `shell.status` and, for `-c`/`-r`, `session.list`/`session.get` as
   reads.
2. Second open, before `selectSession`: `session.create` (or, for
   `-c`/`-r`, after the selection), the configuration steps worked out
   with the launch's own functions (`configSteps`: settings flags,
   session flags, launch environment from the `shell.status` read),
   `session.code_mode` with `stop_if {state: opt_in}` (the opt-in is
   asked first, as before), the attach, the tail snapshot,
   `settings.get` (values), the hooks' steps (`session.presence`,
   `session.tasks`, `session.messages`, optional), and the hooks' reads
   (`app.StartupReads`, gated exactly as the hooks are). A step is
   planned only when every call before it is known; otherwise the open
   stops there and the rest goes one by one (old path), with a last
   open for the attach and the hooks (`openAttach`).
3. `-p`: the create, configuration, Code Mode, the run's limits, the
   model check and the run's attach in one open (`openPrint`).

### PERF-BOOT-05

Verified: P2-HIST's `AttachOnly` is used by every configuration step;
the snapshot is fetched once per launch (the open's
`session.snapshot` step). `ApplyLaunchEnv` still sends its own
`session.attach` (no snapshot), now a step of the open.

### PERF-BOOT-06

`view: "values"` on a `settings.get` step: each entry keeps `key`,
`set`, `value` (when set), `scope`, `by_scope`, `redacted`; everything
the prefs store does not read (types, descriptions, defaults, enums) is
left out. 197,085 → 12,861 bytes. The full view is still used where it
is shown (`/config`).

### PERF-BOOT-12

The reads of an open run on the daemon's read lane concurrently (at
most `MaxReadsPerConn` = 8 at a time), after the steps, so after the
snapshot's cursor; later changes come as events.

### PERF-BOOT-13

The start-up calls of the hooks are in the open (above). `gh pr view`
(a process, 0.2–6 s) no longer starts from the attach hook: the attach
marks it due and the first frame hook starts it
(`internal/tui/app/footerlinks.go`). The `runtime.health` heartbeat is
a ticker on the stream connection (first beat after its interval): not
a start-up call.

## Not reached, and why

- **Start-up RPCs 4, not ≤ 3**: `events.subscribe` (the stream; it is
  not a request/answer and must stay on its own connection) and
  `config.rows` (the settings rows a mod reports, sent once
  `commands.list`'s answer is in; it writes, so it cannot be a read). Both are after the first frame. `startupRPCBudget` is
  lowered to 4; the first-frame budget is 2.
- **Autostart ≤ 1.0 s**: the time is the daemon's start (socket bound
  after 284–519 ms under load, then its first requests' lazy work: git
  and bwrap probes) and the client's Go init, where chroma's lexer
  registry takes 98–218 ms under load (`GODEBUG=inittrace=1`).
  PERF-BOOT-09 (lazy lexers) was left out by the owner (2026-12-16).
- **Warm `sxh` → prompt ≤ 0.5 s at low load**: the client now waits for
  one round trip, but the second `session.open`'s steps take 250–400 ms
  inside the daemon. Timed one by one (Python client, load 2):
  `session.create` 15–193 ms, `session.env.set` 23–195 ms,
  `session.code_mode` 3–97 ms, `session.snapshot` 7–80 ms,
  `settings.get` 11–78 ms. These are durable writes and per-request
  work in `internal/application`, which this stream does not own (O-DMN-1
  keeps the writes immediate); the client's share is its Go init
  (chroma, below) and one round trip.
- **tmux wall ≥ 0.5 s**: at load 33 the tmux server's own start and the
  5 ms capture poll are in the figure; the pty measurement of the same
  binaries is the client's real time.

## Tests

- `internal/tui/daemonlink/open_test.go`: `TestOpenAnswersTheLaunchCalls`
  (one request, no call goes to the daemon again, answers equal the
  calls' own, values view equals the full view's values),
  `TestOpenUnplannedWriteDropsAnswers`, `TestOpenStepsStop` (first
  error, `stop_if`, optional, write refused as a read),
  `TestOpenOlderDaemon` (fallback), `TestOpenCanonicalParams`.
- `internal/server/routes_open_test.go`: `TestSessionOpenHelpers`;
  `internal/server/lanes_test.go` declares `session.open`.
- `internal/tui/app/perf_rpc_guard_test.go`: first frame 2, start-up 4,
  no answer left unused.
- `internal/tui/app/startup_hooks_test.go`:
  `TestPRCheckWaitsForTheFirstFrame`, `TestStartupReadsAreReads`.
- Existing: `go test ./cmd/sxh` (all), `tests/tui -run`
  launch/resume/continue/first-run/Code Mode/profile/linear scenarios,
  screens identical before/after.
