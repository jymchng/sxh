# sxh-tui test strategy and test infrastructure (workstream 4)

Status: plan + working prototypes. Nothing in the repo was modified.
Prototype code: `/tmp/claude-1000/-root-golang-projects-sxh/aac94be4-0d1f-4887-9120-5a7aeb77568c/scratchpad/ptyproto/`
(`ptyterm/` = PTY + x/vt harness, `tmuxterm/` = tmux harness, `headless/` = in-process tea.Program -> x/vt,
`cmd/demo` = stand-in bubbletea v2 TUI, `cmd/deadlock`, `cmd/widths` = probes).

---

## 0. TL;DR

* The baseline is green. `go test ./...` passes: 46 packages, 0 failures. It takes about 65 s with a warm build cache. A cold first run took 630 s, almost all of it compiling `modernc.org/sqlite`.
* Use four test layers, plus the existing suites:
  1. **Model unit tests and goldens.** Pure `Update`/`View` tests with synthetic bubbletea v2 messages and a fake backend. Golden snapshots at 120x40, 80x24, 60x20 and 40x12, refreshed with `-update`.
  2. **Headless program tests.** The real `tea.Program` runs in-process. Its output goes into the `charmbracelet/x/vt` emulator and its input comes from emulator key encodings. There is no PTY, coverage counts normally, and `-race` covers the TUI's goroutines. **Proven.**
  3. **Protocol and daemon tests.** These use one reusable in-process harness, `internal/testutil/daemontest`: a temp socket, a temp SQLite database, a scriptable fake provider, an SDK client factory, a fault proxy, and restart.
  4. **PTY end-to-end tests.** The real `sxh-tui` binary runs in a PTY using `creack/pty` and the `x/vt` emulator, against an in-process daemon (or a real `sxhd` for crash scenarios). **Proven on this machine:** stable across 10 runs under `-race` with the load average around 50. tmux is optional, for cross-checks and parity captures. **Also proven.**
* The fake provider needs these additions:
  * Rule-based scripts keyed on the turn input. The step index is computed without shared state, so concurrent sessions and subagents work.
  * Reasoning deltas, separate from text deltas.
  * Per-chunk delays that honour cancellation.
  * Gates that freeze a stream at a chosen chunk.
  * Parallel tool calls.
  * Extended usage fields (cache read and cache write).
  * Stop reasons and typed errors.
  * Assertions on the incoming request.
  * A JSON script file that a subprocess `sxhd` can load (`SXH_FAKE_SCRIPT`).

---

## 1. Baseline

| Command | Result | Wall time |
|---|---|---|
| `go test ./...` (cold cache) | exit 0, all `ok` | **630 s**, mostly compiling `modernc.org/sqlite` and other dependencies; about 45 s of that is test execution |
| `go test -count=1 ./...` (warm cache) | exit 0, all `ok` | **65 s** |

Slowest packages on the warm run: `internal/server` 9.1 s, `internal/providers/openai` 5.6 s, `tests/e2e` 3.0 s, `tests/resilience` 2.0 s, and `internal/workspace` about 2 s. No failures and no flakes were seen in either run.

Packages without tests: `internal/domain/agent`, `internal/events`, `internal/events/outbox`, `internal/events/store`, `internal/protocol/{dto,jsonrpc,methods}`, `internal/version`.

Existing infrastructure:

* `Makefile` targets: `build test coverage check-coverage lint fmt vet race check e2e bench`.
  * `e2e` runs `go test -count=1 -timeout 600s ./tests/e2e/... ./tests/resilience/...`.
  * `coverage` runs every suite with `-coverpkg=./internal/...,./pkg/...`, then `scripts/merge-coverage.py` merges the per-binary profiles by max count.
  * `check-coverage` gates at `COVERAGE_THRESHOLD=90`. `docs/development.md` says v0.1.0 is at 84.7% and CI runs at 80.
* **How the daemon is started in tests: always in-process.** `application.New(ctx, &cfg, NopLogger)`, then `server.New(app,&cfg)`, then `server.NewUnixTransport(srv, sock).Start()`. Each test gets its own `t.TempDir()` holding the database, socket and artifacts. This setup is copied three times: `tests/e2e/startDaemon`, `internal/server/newTestDaemon` (which also uses an httptest HTTP/WS server), and inline in `tests/resilience`.
* The tests reach the fake provider with `app.Providers().Get("fake").(*fake.Fake).SetSteps(...)`.
* Restart is simulated by `app.Close()` followed by `application.New` on the same database (`tests/resilience`).
* Polling helper: `waitFor(t, timeout, what, fn)` polls every 15 ms. There are no fixed sleeps before assertions.
* The repo has no golden or snapshot files and no `testdata/` directories.

Repo issues found that affect TUI testing (pass these to the integration owner):

1. **`internal/server/routes.go` has two leftover `println("AUTHZ-DEBUG ...")` calls in `authorize()`.** They write to the daemon's stderr on every mutating request. If `sxh-tui` ever starts `sxhd` with an inherited stderr, this corrupts the TUI screen. Remove them. PTY tests should also assert that `AUTHZ-DEBUG` never appears on screen.
2. **`pkg/client.EventStream.enqueue` loses events silently on local overflow.** It drops the envelope without advancing the cursor, and the next delivered envelope then moves the cursor past the gap. The "record the gap" comment is not implemented. The TUI must check `seq == prev+1` itself, or the SDK must expose drops (a `Dropped()` counter or a gap callback). Add a test.
3. **The SDK has no reconnect support.** `readLoop` marks the client closed on the first read error. A reconnect loop (SDK or TUI) is new work and needs its own tests.
4. **Usage is dropped.** `internal/runtime/agent/loop.go` does `_ = usage`, so token usage never reaches events or storage. Also, `fake.ToolCallStep.Thinking` is emitted as a normal text delta, so it would render as answer text. The event types `agent.thinking`, `tool.output` and `process.output` exist but nothing emits them.
5. **`Hub` cannot disconnect a single client.** It only has the unexported `closeAll`. Connection-drop tests should use a fault proxy (§2b) rather than server internals.

---

## 2. Test layers

### Layer map

| Layer | Where | Speed | Runs in `go test ./...` | What it proves |
|---|---|---|---|---|
| L1 model unit tests and goldens | `internal/tui/**/_test.go` | ms | yes | state machine, key handling, layout, rendering |
| L2 headless program | `internal/tui/app/program_test.go` | about 0.5 s per test | yes | real `tea.Program` loop, commands and ticks, async daemon events, resize, alt-screen. No PTY |
| L3 protocol and daemon | `tests/protocol/*`, `tests/resilience/*` | about 0.1–1 s per test | yes | every new method and event, replay, reconnect, concurrency, authorization, persistence |
| L4 PTY end-to-end | `tests/tui/*` | about 1–2 s per scenario | yes, skipped with `-short` or when no PTY | real binary, real terminal I/O, terminal restoration, signals |
| L4' tmux cross-check | `tests/tui/*` with `SXH_E2E_TMUX=1` | about 2–4 s per scenario | opt-in | a second emulator's widths and rendering; parity captures beside Claude Code |

### (a) TUI model unit tests (L1) and golden snapshots

**Architecture requirement for testability (for workstream 3).** The root model must not hold a `*client.Client` directly. It should depend on a small interface that a fake can satisfy in tests:

```go
// internal/tui/backend/backend.go
type Backend interface {
    Submit(ctx context.Context, sessionID, input string) (TurnRef, error)
    Cancel(ctx context.Context, sessionID, turnID string) error
    Decide(ctx context.Context, approvalID string, d Decision) error // approve/deny + scope
    SetMode(ctx context.Context, sessionID string, m PermissionMode) error
    // ... one method per protocol call the TUI makes
    Events() <-chan BackendEvent // envelopes, connection state, gaps
}
```

There are also three injected dependencies: `Clock` (`Now()`, `After()`), `Env` (reduced motion, colour profile, `HOME`), and `IDNormalizer` for goldens.

**Test helper package `internal/tui/tuitest`** (in-repo, about 300 lines). Do not use `charmbracelet/x/exp/teatest/v2`, for three reasons:

* It has no tagged release (pseudo-version only) and is pinned to `bubbletea v2.0.0-rc.1`.
* Its `x/exp/golden` dependency registers a global `-update` flag, which panics with "flag redefined" if we define our own.
* It drives a full Program, which L2 does better.

```go
package tuitest

var Update = flag.Bool("update", false, "rewrite golden files") // defined ONCE here; never import x/exp/golden

// Keys (bubbletea v2 types)
func Key(s string) tea.KeyPressMsg            // "enter","esc","tab","shift+tab","ctrl+c","up","alt+enter","ctrl+r",...
func Type(s string) []tea.Msg                  // one KeyPressMsg{Code: r, Text: string(r)} per rune
func Paste(s string) tea.Msg                   // tea.PasteMsg{Content: s}
func Size(w, h int) tea.Msg                    // tea.WindowSizeMsg{Width: w, Height: h}

// Driver runs Update synchronously and executes returned Cmds.
type Driver struct {
    T     testing.TB
    Model tea.Model
    Clock *FakeClock
    CmdTimeout time.Duration // 50ms default: cmds that block (tea.Tick) are parked, not run
}
func (d *Driver) Send(msgs ...tea.Msg)           // Update + drain cmds (tea.BatchMsg; unexported sequenceMsg via reflect: slice of tea.Cmd)
func (d *Driver) View() tea.View
func (d *Driver) Plain() string                  // ansi.Strip(View().Content) with trailing spaces trimmed per line
func (d *Driver) Golden(name string)             // compares Plain() at current size to testdata/golden/<Test>/<name>_<w>x<h>.golden
func (d *Driver) GoldenStyled(name string)       // compares raw Content (ANSI) — only for a handful of theme screens
func (d *Driver) Tick(n int)                     // deliver n animation ticks (tui.AnimTickMsg) deterministically
```

Notes on bubbletea v2 message types, all from `charm.land/bubbletea/v2` v2.2.0, checked:

* Keys are `tea.KeyPressMsg{Code: tea.KeyEnter}`, `{Code: tea.KeyTab, Mod: tea.ModShift}` (Shift+Tab), `{Code: 'c', Mod: tea.ModCtrl}`, `{Code: 'a', Text: "a"}`, and `{Code: tea.KeyEscape}`. Match with `msg.String()`, for example `"shift+tab"` or `"ctrl+c"`. `tea.KeyReleaseMsg` exists. Handle `tea.KeyMsg`, which is an interface covering both press and release, only where needed.
* Other messages: `tea.PasteMsg{Content}` (plus `PasteStartMsg`/`PasteEndMsg`), `tea.WindowSizeMsg{Width,Height}`, `tea.MouseWheelMsg`, `tea.FocusMsg`/`tea.BlurMsg`, `tea.BackgroundColorMsg` (dark/light theme detection), and `tea.KeyboardEnhancementsMsg` (whether shift+enter is distinguishable).
* `View()` returns a `tea.View` struct. Assert on `.Content`, `.AltScreen`, `.Cursor` (composer caret position), `.MouseMode`, `.WindowTitle` and `.ProgramStatus`.
* `tea.Sequence` produces an unexported `sequenceMsg []Cmd`, so the driver unpacks it with reflection. `tea.BatchMsg` is exported.

**Golden layout:**

```
internal/tui/<pkg>/testdata/golden/<TestName>/<scenario>_120x40.golden
                                                 _80x24 / _60x20 / _40x12
```

The standard size matrix is `tuitest.Sizes = []Size{{120,40},{80,24},{60,20},{40,12}}`. Each golden test loops over it:

```go
func TestGoldenApprovalPrompt(t *testing.T) {
    for _, sz := range tuitest.Sizes {
        t.Run(sz.String(), func(t *testing.T) {
            d := tuitest.New(t, app.New(fakeBackend(t, scenario.PendingShellApproval), tuitest.Deps()))
            d.Send(tuitest.Size(sz.W, sz.H))
            d.Golden("approval_prompt")
        })
    }
}
```

Refresh goldens with `go test ./internal/tui/... -run Golden -update`, or `make tui-golden`.

Keeping goldens deterministic:

* `tuitest.Deps()` pins the colour profile with `colorprofile.ASCII` (plain goldens) or `ANSI256` (styled goldens). It sets `ReducedMotion=true`, a fixed clock at `2026-01-02T03:04:05Z`, and `HOME=t.TempDir()`.
* Normalise IDs and paths before comparing: `ses_\w+` becomes `ses_<id>`, `trn_\w+` becomes `trn_<id>`, temporary workspace paths become `<ws>`, and the version becomes `<ver>`.
* On mismatch, print a unified diff and write `<name>.actual` next to the golden, for CI artifacts.
* The CI check `make tui-golden-check` runs `git diff --exit-code -- '**/testdata/golden'` after `-update`, which catches stale goldens.

Golden screens, from PRD 07 §14.3 plus Claude Code parity:

* welcome/onboarding, empty session, user message, streaming assistant (frozen mid-stream), and completed answer with markdown (headings, lists, code block, table)
* thinking block (collapsed and expanded), tool row (pending, running, success, error), and diff view
* approval prompt (bash, edit, with scope options) and question dialog (multi-choice)
* plan-mode banner and plan approval, mode indicator for each permission mode, and status line (model, context %, tokens, cost)
* slash menu (unfiltered, filtered, no match), history search (Ctrl+R), model picker, session picker or resume list
* todo list, subagent panel, background-process panel, agent hub, messaging inbox, memory view
* error banner, reconnecting banner, read-only observer banner
* very long tool output (truncated with a "+N lines" marker) and an untrusted-ANSI sample, rendered escaped
* Unicode sample: CJK, emoji with skin tone, ZWJ family, flags, combining marks, RTL plus bidi override

**L1 test groups** (beyond goldens), one file per component:

* composer: multiline editing, newline keys, cursor movement by grapheme, kill and yank, paste of large or multi-line content, history up and down, Ctrl+R search
* keymap: every binding fires the right action in each focus context; Shift+Tab mode cycle order; double-Esc behaviour; Ctrl+C semantics (clear input, then interrupt, then exit on the second press within a window measured on the fake clock)
* slash registry: completion and filtering, argument hints, unknown command
* the event reducer, envelope stream to transcript view-model. This is the most important pure function:
  * idempotent re-application (the same sequence delivered twice)
  * gap detection (`seq > prev+1` must produce `NeedReplay{from}`)
  * ephemeral deltas interleaved with durable events
  * deltas arriving for a turn that is already complete
  * replay followed by live without duplicates
* layout: width allocation, wrap, truncation with ellipsis by display width, min-size fallback (40x12 must never panic or overflow), and row-width property tests
* sanitize: strip or escape C0/C1, CSI, OSC (0/2/8/52), DCS, APC, bidi overrides and zero-width characters; keep `\t` and `\n`. Fuzz with `FuzzSanitize`. The invariant: output contains no ESC or C1 bytes, and its width equals the sum of its graphemes.
* approval and question components: options, default focus, scope selection, keyboard-only operation
* status line: token formatting, context %, cost; no fabricated values; "unknown" shown when the daemon gave no usage

Use **`testing/synctest`** (Go 1.27 here, available) for time-based logic that has no I/O: spinner and shimmer cadence, Ctrl+C double-press windows, reconnect backoff schedules, toast expiry. With synctest, `time.Sleep` and `time.After` advance instantly and deterministically.

### (a') Headless program tests (L2): proven in the prototype

Run the real `tea.Program` with `tea.WithInput(pipeReader)`, `tea.WithOutput(vtWriter)`, `tea.WithWindowSize(w,h)` and `tea.WithoutSignals()`. Feed output into `vt.NewEmulator(w,h)`. Copy `emulator.Read()` into the input pipe; that carries terminal-query replies and keys from `emu.SendKey`/`SendText`. Inject typed messages with `p.Send(...)` and resize with `emu.Resize` plus `p.Send(tea.WindowSizeMsg)`. This was proven in `headless/headless_test.go`: 3 runs under `-race` all passed.

Two gotchas found:

* With no PTY there is no line discipline, so `\n` does not return the carriage. The writer must translate LF to CRLF (ONLCR). Without that, screens were garbled.
* The emulator replies through a synchronous `io.Pipe`. **Someone must always read `emu.Read()`.** Otherwise `emu.Write` deadlocks on the first terminal query. This was proven: a DA1 write blocked for 1 s with no reader. bubbletea v2 sends DECRQM 2026/2027, `CSI >4;2m`, `CSI >1u` and `CSI ?u` at start-up.

L2 combines the TUI with a **real in-process daemon** from `daemontest` and the real SDK. This gives full-stack tests that run under `-race`, count toward normal coverage, and need no binary build. Most integration scenarios belong here. L4 then only has to show that the binary and terminal plumbing work.

### (b) Protocol and daemon tests (L3): `internal/testutil/daemontest`

`internal/testutil/daemontest` is one reusable package that replaces the three copies of the start-up code. It lives under `internal/` so it can import `application` and `server`; `tests/...` can import it because it is the same module.

```go
package daemontest

type Option func(*opts)
func WithRules(rules ...config.RuleConfig) Option         // permission rules (tools/effect)
func WithTokens(tokens map[string]string) Option           // enables auth: token -> role
func WithScript(s fake.Script) Option                       // rule-based fake script (§3)
func WithSteps(steps ...fake.Step) Option                   // legacy queue
func WithConfig(fn func(*config.Config)) Option             // anything else (timeouts, workers, models)
func WithDir(dir string) Option                             // reuse a data dir (restart / persistence)
func WithHTTP() Option                                      // also start HTTP+WS (httptest)

type Daemon struct {
    T        testing.TB
    Dir      string // data dir (db, artifacts, workspaces)
    Socket   string // short path (see below)
    Cfg      *config.Config
    App      *application.Services
    Srv      *server.Server
    Fake     *fake.Fake
    HTTPURL, WSURL string
}

func Start(t testing.TB, o ...Option) *Daemon                // registers Cleanup (stop transports, srv.Close, app.Close)
func (d *Daemon) Dial(clientID string, o ...DialOpt) *client.Client   // unix; DialWS/DialHTTP variants; Cleanup closes
func (d *Daemon) Attached(clientID, sessionID, role string) *client.Client
func (d *Daemon) NewSession(c *client.Client, name string) string     // creates <Dir>/ws/<name>, attaches c as controller
func (d *Daemon) Restart()                                   // graceful: Close + New on same Dir/Socket; d.App/Srv/Fake replaced
func (d *Daemon) Stop()                                      // stop without restart (TUI "daemon gone" scenarios)
func (d *Daemon) Proxy() *FaultProxy                         // see below

// Event helpers
func Collect(t testing.TB, s *client.EventStream, until string, timeout time.Duration) []events.Envelope
func WaitEvent(t testing.TB, s *client.EventStream, typ string, timeout time.Duration) events.Envelope
func Eventually(t testing.TB, timeout time.Duration, what string, fn func() bool) // scaled by SXH_TEST_TIMEOUT_SCALE
func AssertContiguous(t testing.TB, envs []events.Envelope)                       // durable seqs strictly +1

// Subprocess daemon (only for crash/spawn scenarios)
func StartProcess(t testing.TB, o ...Option) *Process        // builds/uses SXHD_BIN; --socket/--db flags; SXH_FAKE_SCRIPT env
func (p *Process) Kill()                                     // SIGKILL (true crash), then p.Start() again on same dir
```

**`FaultProxy`** is a Unix-socket proxy between clients and the daemon socket: `Cut()` closes every connection, `CutClient(n)` closes one, `Pause()`/`Resume()` stall bytes in both directions, `Delay(d)` adds latency, and `Refuse(bool)` stops accepting. It works the same for SDK clients, the TUI under L2, and the real `sxh-tui` binary under L4, which simply points at the proxy socket. It needs no server changes. Pausing reads while the daemon keeps writing is how a test drives the documented "durable overflow closes the connection" path deterministically.

**Socket path length.** `sun_path` is capped at 108 bytes, and nested `t.TempDir()` paths with long subtest names can exceed it. I hit exactly this ("File name too long") while probing tmux with sockets under the scratchpad. `daemontest` should put sockets in `os.MkdirTemp("", "sxh")` (short), keep everything else in `t.TempDir()`, and fail early with a clear message if `len(sock) > 100`.

**Contract-table tests for every new method.** File: `tests/protocol/contract_test.go`.

```go
type contractCase struct {
    Method   string
    MinRole  attachment.Role         // observer/controller/approver/admin
    Setup    func(*testing.T, *daemontest.Daemon, *client.Client) map[string]any // returns params
    Events   []string                 // durable events the call must emit
    Errors   []errCase                // invalid params -> code
}
var contract = []contractCase{ /* one per method, incl. all new ones */ }

func TestEveryRegisteredMethodHasAContractCase(t *testing.T) // diff d.Srv.Registry().Names() vs contract
func TestAuthorizationMatrix(t *testing.T)   // for each case × {unattached, observer, controller, approver, admin}:
                                              // allowed iff role >= MinRole; denial code + message; no side effects on denial
func TestContractEvents(t *testing.T)         // each call emits exactly the listed durable events, in order, contiguous seqs
func TestContractErrors(t *testing.T)         // invalid ids, wrong session, wrong state -> stable error codes
```

`Registry().Names()` already exists, so the completeness test is cheap. It catches a method added without an authorization rule, which is the biggest risk with all the new methods coming. There is also `TestEveryEventTypeIsDocumentedAndDecodable`, which loops over the event-type constants. For each one it checks: a payload DTO round-trip, presence in `docs/protocol.md`, and that the TUI reducer has a case for it (exported list `tui.HandledEventTypes`) or an explicit ignore entry.

**Per-feature protocol tests**, one file each under `tests/protocol/`. Method names are placeholders until workstream 2 fixes them:

| File | Covers (method, events, behaviour) |
|---|---|
| `modes_test.go` | set and get permission mode (default, acceptEdits, plan, bypass); mode is persisted per session; mode-changed event; bypass needs admin or a config flag; the mode affects the permission engine (acceptEdits auto-allows edits but still asks for shell) |
| `plan_mode_test.go` | plan mode blocks mutating tools (the tool is denied with a plan-mode reason and has no side effect); exit-plan or plan-approval request is approved or rejected; the mode transition is event-sourced |
| `grants_test.go` | approval scopes (once, session, always-for-pattern); a session grant auto-approves the next matching call without a prompt; grant listing and revocation; grants survive restart; an "always" grant is stored durably; grants never cross sessions |
| `questions_test.go` | model-initiated question: the requested event, answer by controller, observer is denied, timeout and cancel, answer survives reconnect |
| `models_test.go` | list models (the fake advertises several); switch model for the session; the next request carries the new model (asserted via `Fake.Requests()`); unknown model returns an error |
| `usage_test.go` | per-turn usage event with input, output and cache figures from the fake; session totals; context-window %; **never fabricated**: no usage means the field is absent, not zero |
| `compaction_test.go` | manual and automatic compaction; a summary request is sent to the fake (matched with `match_system`); the history is replaced by the summary; events are emitted; the post-compaction context sent to the fake is correct |
| `rewind_fork_test.go` | rewind to a message (conversation truncated; file checkpoints restored if in scope); fork creates a new session with copied history and does not change the parent; events and ids are correct |
| `background_test.go` | start a background process (shell tool `run_in_background`); `process.output` stream; list, kill, exit status; replay after reconnect; a process outlives its turn; cleanup on session delete or archive |
| `todos_test.go` | todo-write tool, then a todos-updated event and get; ordering and status; the latest state is persisted |
| `subagents_test.go` | spawn a subagent through the task tool; agent started, progress and completed events nested under the parent turn; the subagent's own fake rule matches its prompt; parent cancel cascades; concurrent subagents; failure propagates |
| `messaging_test.go` | agent-to-agent and session-to-session messages: send, inbox, ack, delivery ordering, authorization (cannot post into a session you are not attached to), durable delivery across restart |
| `memory_test.go` | instruction memory (`SXH.md` / `CLAUDE.md`-style) loaded into the system prompt (asserted via `Fake.Requests()[i].System`); memory add, list and remove; scope (user, project); persistence |
| `tool_output_test.go` | streamed `tool.output` ephemeral events; bytes preserved (ANSI included) in the protocol, because sanitising is the TUI's job; truncation markers; artifacts for large output |
| `thinking_test.go` | reasoning deltas become `agent.thinking` events, never `message.delta`; persisted as reasoning items; excluded from the next request according to provider rules |

### (c) Replay, reconnect, concurrency, authorization, persistence (L3)

`tests/protocol/replay_test.go`:

* Subscribe from cursor 0 after a completed turn: the full durable history is in order and contiguous, and there are no ephemeral events.
* Subscribe from a mid-history cursor: only later events arrive.
* Replay-to-live handover: subscribe while a turn is streaming (frozen with a fake gate), release the gate, and check there are no duplicates and no losses.
* Ephemeral `message.delta` frames have `sequence == 0`. They are not replayable; replay rebuilds the final text from `message.created`.
* SDK gap detection (repo issue 2): use a tiny buffer and a slow consumer, assert the gap is reported, then replay fills it. This test should fail first, then the SDK gets fixed.

`tests/protocol/reconnect_test.go`:

* `FaultProxy.Cut()` mid-turn. Reconnect with the same `client_id`, resubscribe from `stream.Cursor()`, and check that the union of events before and after is contiguous and that the turn completes.
* Pause the proxy until the durable buffer overflows. The server closes the connection. The client reconnects, replays, and loses nothing.
* `Refuse(true)` for N attempts: the reconnect loop backs off, with the schedule checked under synctest in L1. Once refusal ends, the client recovers and keeps its attachment and role.
* Reconnect after `Restart()`. A durable approval is still pending and can be decided after reconnect.

`tests/protocol/concurrency_test.go`:

* Two controllers on one session both submit: one turn runs, and the other is queued or rejected according to spec. Both clients see the same event stream.
* Approval decided by another client: A (controller) submits and B (approver) approves. A's stream shows `permission.approved` with B as approver, and A's UI state machine leaves the prompt. The L2 TUI variant does the same with two TUIs.
* Two approvers decide at the same moment: exactly one succeeds and the other gets a duplicate-decision error. Run it 50 times under `-race`.
* N sessions × M clients streaming in parallel with the fake rule engine; the stateless step index is what makes this deterministic.

`tests/protocol/authz_test.go` (beyond the matrix):

* With auth on (`WithTokens`), an unauthenticated connection is an observer; `runtime.auth` upgrades it; a bad token is rejected.
* An observer cannot submit, cancel, approve, deny, answer, set the mode, switch model, rewind, fork, kill a process, or send messages. Each attempt gets `Denied` and causes no side effect, checked by a replay diff before and after.
* Approvals require the approver role even for the turn's own controller, as configured.
* Protected operations (archive, delete, bypass mode, shutdown) are admin-only.
* A client attached to session A cannot act on session B by putting B's id in the params. The approval-id path must resolve the session from the approval record, as it does today.

`tests/resilience/` additions for persistence across restart:

* Restart with a pending approval: the TUI-visible state (mode, grants, todos, background-process records, subagent states, messages, memory) is the same before and after `Restart()`.
* `StartProcess` plus `Kill()` (SIGKILL) during a streaming turn: on restart the turn is `INTERRUPTED`, never re-run; background processes are marked lost, not resurrected; the event sequence stays contiguous.
* Persisted session list and resume: `session.list` ordering after restart, plus the data `--resume` needs.

### (d) PTY end-to-end (L4): proven

**Recommended harness:** `creack/pty` (v1.1.24) with `charmbracelet/x/vt` (v0.1.1), in `internal/testutil/termtest`. tmux 3.6 is a secondary backend behind the same interface.

```go
package termtest

type Options struct {
    Bin    string            // default: $SXH_TUI_BIN or built once in TestMain
    Args   []string
    Env    []string          // merged over a hermetic base env (below)
    Dir    string
    Width, Height int
}

type Term interface {
    Type(s string)                 // runes, small inter-key delay (no paste detection)
    Paste(s string)                // bracketed paste via emulator (respects ?2004)
    Key(name string)               // "enter","esc","shift+tab","ctrl+c",... encoded BY THE EMULATOR per current kbd mode
    Screen() string                // plain text, trailing spaces trimmed
    ScreenWithScrollback() string
    WaitFor(pattern string, d time.Duration) string        // regexp/substring; dumps framed screen on timeout or process exit
    WaitForJoined(substr string, d time.Duration) string   // ignores line breaks (wrapped text at 40/60 cols)
    WaitGone(pattern string, d time.Duration)
    WaitStable(quiet, max time.Duration) string            // only for captures, never as a sync primitive
    Resize(w, h int)               // pty.Setsize (SIGWINCH) + emulator resize
    WaitExit(d time.Duration) error
    // post-exit restoration probes
    AltScreen() bool; CursorHidden() bool; TTYCookedEcho() bool  // termios ICANON|ECHO via kept-open slave fd
    Raw() []byte                   // full byte log (assert absence of injected sequences)
    Titles() []string; OSC52() [][]byte; Bells() int             // emulator callbacks/handlers
    Cell(x, y int) (grapheme string, width int)
    Artifact(name string)          // writes screen + raw log to $SXH_TEST_ARTIFACTS on failure
}
func NewPTY(t testing.TB, o Options) Term   // default
func NewTmux(t testing.TB, o Options) Term  // SXH_E2E_TMUX=1; tmux -S <short private socket> -f /dev/null
```

What the prototype proved (`ptyterm/term_test.go`, `unicode_ansi_test.go`, `tmuxterm/tmux_test.go`, `headless/`):

* **PTY + vt:**
  * `bash --norc` prompt and command round-trip, and `top -b -n1` header recovered from scrollback.
  * A bubbletea v2 demo TUI at 120x40, 60x20 and 40x12 went through: alt-screen entered, Shift+Tab mode cycle (via `emu.SendKey`), typed input, Enter with streamed reply, resize mid-session (SIGWINCH picked up, wrapped text re-flowed), and Ctrl+C twice to exit.
  * After exit: `IsAltScreen()==false`, `CursorHidden()==false`, slave termios had **ICANON|ECHO restored**, and the last `?1049l` came after the last `?1049h`.
  * Emoji and CJK cell widths matched `ansi.StringWidth`.
  * Injected OSC title and clear-screen were **detected** through emulator callbacks.
  * `go test -race -count=10`: 0 failures in 49 s with load average about 50.
* **tmux:** the same demo flow passed (`send-keys -l`, `BTab`, `C-c`, `capture-pane -p`, `resize-window`, `display -p '#{alternate_on}'`). Ten runs under `-race` all passed in 21 s.
* **tmux gotchas:**
  1. `tmux -L` fails on this machine with "directory /tmp/tmux-1000 has unsafe permissions". Always use `-S <private short path>` and `-f /dev/null`.
  2. **tmux resets `cursor_flag` to 0 when a pane dies**, even under `remain-on-exit`. To check cursor restoration, wrap the TUI as `sh -c 'sxh-tui ...; echo EXIT=$?; exec sleep 3600'` and query `#{cursor_flag}` and `#{alternate_on}` after `EXIT=` appears.
  3. Set `escape-time 0`, or Esc and Alt keys get merged or delayed.

**Why vt is the primary backend:**

* No external binary is needed, so it works in minimal CI containers.
* Cell-level access gives graphemes, widths and colours.
* Callbacks for title, bell and alt-screen, plus custom OSC/DCS handlers (for example, catching OSC 52 clipboard writes).
* A full raw byte log.
* Termios inspection.
* Key encoding that follows the app's negotiated keyboard mode: bubbletea pushes kitty flags and modifyOtherKeys, and the emulator answers.

Keep tmux because it is an independent emulator. **Widths differ:** tmux gives 👍🏽 four columns, while vt and lipgloss give it two. ZWJ family, flags and ⚠️ agreed at two columns. tmux is also the capture tool for side-by-side parity screenshots with Claude Code.

**Daemon for L4.** By default, the daemon runs **in-process** in the test (`daemontest.Start`) and only `sxh-tui` runs in the PTY, with `SXH_SOCKET_PATH` pointing at the daemon or its FaultProxy. That keeps fake scripting and gates in-process and avoids building `sxhd`. Use `daemontest.StartProcess` (a real `sxhd`) only for: the TUI auto-spawning the daemon, SIGKILL crash, and "daemon binary missing".

**Hermetic environment for the TUI process:**

* Terminal: `TERM=xterm-256color`, `LANG=C.UTF-8`, `COLORTERM` unset, `NO_COLOR` unset (colour on, profile pinned by `TERM`).
* Isolation: `HOME`, `XDG_CONFIG_HOME`, `XDG_STATE_HOME` and `XDG_CACHE_HOME` set to `t.TempDir()`, so history and config never touch the developer's files. `SXH_CONFIG` points at a temp file.
* Daemon: `SXH_SOCKET_PATH=<proxy sock>`.
* Determinism: `SXH_TUI_REDUCED_MOTION=1` and `SXH_TUI_CLOCK=fixed:2026-01-02T03:04:05Z`.
* The `CLAUDE*`, `ANTHROPIC*`, `OPENAI*` and `SXH_AUTH_TOKEN` variables from the parent are removed, as the tmux-harness `t.sh` did.

**Scenarios** live in `tests/tui/`. Each runs at **120x40 (normal)** and at **60x20 and 40x12 (small)** unless noted:

| # | Scenario | Key assertions |
|---|---|---|
| 1 | launch and welcome | welcome or logo, cwd and model in status, composer focused; small sizes use the compact layout; nothing overflows the width (check `Cell` on the last column of every row) |
| 2 | submit prompt and streamed answer | fake rule `hello` with three chunks; hold a gate after chunk 1 and see a partial answer plus spinner and "esc to interrupt"; release; the final text renders as markdown; the status line updates tokens from the fake usage |
| 3a | tool call with approval: approve | rule triggers `execute_shell echo hi` with an `ask` rule; the approval dialog shows the command and scope options; Enter approves; the tool row shows success and output; the turn completes |
| 3b | tool call with approval: deny | deny with a note; the tool row shows denied; the fake's follow-up rule (`match_tool_result: denied`) produces "ok, I won't"; the file system is unchanged |
| 3c | approval by another client | an SDK approver approves while the TUI dialog is open; the dialog closes by itself; the TUI shows "approved by approver-2" |
| 4 | Shift+Tab mode cycle | default, then accept edits, then plan, then default (bypass only if enabled); the indicator text changes; **the daemon's session mode is verified through the SDK** |
| 5 | plan mode flow | in plan mode, a prompt makes the fake propose a write; the write is blocked; the plan is presented; approving the plan switches mode and execution proceeds |
| 6 | interrupt with Esc | gate holds mid-stream; Esc; the "interrupted" marker appears; turn `CANCELLED` via SDK; composer usable; the fake saw ctx cancellation |
| 7 | resume after TUI exit | run a turn, exit with Ctrl+C Ctrl+C, relaunch with `--resume` or `--continue`; the transcript is rebuilt from replay (no duplicate messages); the next prompt continues the same session |
| 8 | daemon restart and reconnect banner | `d.Restart()` (in-process) or `proxy.Cut()`; the "reconnecting…" banner appears; after restart the banner clears; a pending approval is still shown; submitting works |
| 9 | resize mid-stream | gate mid-stream; resize 120x40 to 60x20 to 40x12 to 120x40; no panic; the transcript re-wraps; after release the final text is complete and correct (`WaitForJoined`); the status line is still on the last row |
| 10 | slash command menu | type `/`; the menu lists commands; `/mo` filters to `/model`; arrows and Enter open the model picker; Esc closes it; the input is restored |
| 11 | Ctrl+C twice and terminal restoration | first press shows a hint, second exits with code 0; alt-screen off, cursor visible, termios cooked plus echo, bracketed paste off (`?2004l` after `?2004h`), kitty keyboard flags popped (`CSI <1u` after `CSI >1u`), modifyOtherKeys reset (`CSI >4m` after `CSI >4;2m`), mouse mode off. All five pairs were checked in the prototype's raw byte log (`ptyterm/restore_test.go`) |
| 11b | exit by SIGTERM, SIGHUP, and panic in debug build | the same restoration checks (signal paths often skip cleanup) |
| 12 | Unicode and emoji width | the fake answers with CJK, emoji, ZWJ, flags, combining and bidi text inside a table or code block and a bordered tool row; box borders line up (`Cell` checks against `ansi.StringWidth`); no row exceeds the width; under tmux use the tolerant check (no corruption of the next row) |
| 13 | untrusted ANSI neutralised | the fake's text and the shell tool's output contain `ESC]0;pwned BEL`, `ESC[2J`, `ESC]52;c;<b64> BEL`, `ESC[?1049l`, a C1 CSI (U+009B), `ESC]8;;http://evil BEL` and `U+202E`. Assert: `Titles()` never contains `pwned`; no OSC 52 seen by the emulator handler; earlier transcript lines still on screen (no clear); still in alt-screen; the sequences show visibly escaped (for example `␛]0;pwned`) |
| 14 | observer (read-only) TUI | TUI attached as observer: composer disabled with a banner; approve keys do nothing; the daemon denial is never surfaced as success |
| 15 | subagents, background, todos | panels render live updates from scripted subagent and background-process events at small sizes without overflow |
| 16 | `AUTHZ-DEBUG` and stray stderr | no daemon or library logging ever reaches the screen (`!strings.Contains(Raw(), "AUTHZ-DEBUG")`); TUI logs go to a file |

Every scenario gets a `t.Cleanup` that writes the screen and the last 64 KiB of the raw log to `$SXH_TEST_ARTIFACTS/<test>/` when the test fails.

**Coverage from L4.** Build the binary with `go build -cover -coverpkg=./internal/...,./pkg/...` and set `GOCOVERDIR` for the child process. Afterwards, `go tool covdata textfmt -i=$GOCOVERDIR -o tui-e2e.cover.out` produces a profile in the same `mode:` text format that `scripts/merge-coverage.py` already merges.

---

## 3. Fake provider scripting

### Gaps in today's `internal/providers/fake`

| Gap | Why the TUI tests need it |
|---|---|
| A single global FIFO step queue (`SetSteps`) | Concurrent sessions, subagents and compaction calls consume each other's steps. Two TUIs, or a parent and subagent, become nondeterministic |
| All events produced at once in `Next()`; no delays; ctx ignored | Cannot freeze mid-stream (spinner, resize-mid-stream and Esc-interrupt scenarios); cannot test cancellation reaching the provider |
| `Thinking` emitted as a normal text delta | Cannot test the thinking-block UI; it leaks into the answer text |
| One tool call per step | Parallel tool calls and a multi-tool row UI |
| `Usage` has only input and output | Context %, cache tokens and cost in the status line |
| No stop reason | Max-tokens truncation banner; `tool_use` versus `end_turn` |
| Errors are only a raw `error` | Rate-limit, overloaded, auth and context-length UX (retry banner) needs typed, retryable errors at a given chunk |
| One model | Model picker and switching tests |
| No way to script from outside the process | A subprocess `sxhd` (crash tests, TUI auto-spawn) always says "script exhausted" |
| No request assertions | Memory, compaction, mode and model tests need to check what the daemon sent |

### Proposed design (backward compatible)

The provider interface needs these additions, which the daemon workstream also needs for real adapters:

* `EventReasoningDelta` (a new `EventKind`, shown in the TUI as thinking)
* `EventToolCallDelta` (optional, for streaming tool input)
* `Usage{InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens}`
* `Message.StopReason`

Script format (Go types, decoded from JSON; no new dependencies):

```go
package fake

type Script struct {
    Models   []string `json:"models,omitempty"`   // advertised; default ["sxh-fake-1"]
    Rules    []Rule   `json:"rules"`
    Fallback *Rule    `json:"fallback,omitempty"` // default: error "fake: no rule for <input>"
}

type Rule struct {
    Name        string `json:"name"`
    Match       string `json:"match,omitempty"`        // regexp on the TURN INPUT = last user text message
    MatchSystem string `json:"match_system,omitempty"` // regexp on Request.System (subagents, compaction, memory)
    MatchModel  string `json:"match_model,omitempty"`
    Steps       []ScriptStep `json:"steps"`
    Then        string `json:"then,omitempty"`         // "error" (default) | "repeat_last" when steps run out
}

type ScriptStep struct {
    // Selection guard within a rule (optional): only use this step if the
    // previous tool result matches (e.g. "denied", "is_error", a regexp).
    MatchToolResult string `json:"match_tool_result,omitempty"`

    Reasoning   []string   `json:"reasoning,omitempty"`   // EventReasoningDelta chunks (streamed first)
    Text        []string   `json:"text,omitempty"`        // EventDelta chunks; supports {{input}} {{model}} {{n}}
    ToolCalls   []ToolCall `json:"tool_calls,omitempty"`  // emitted in the final message (parallel calls allowed)
    Usage       *UsageSpec `json:"usage,omitempty"`       // {input, output, cache_read, cache_write}
    StopReason  string     `json:"stop_reason,omitempty"` // end_turn | tool_use | max_tokens (auto-derived if empty)

    FirstTokenDelayMS int `json:"first_token_delay_ms,omitempty"`
    ChunkDelayMS      int `json:"chunk_delay_ms,omitempty"` // ctx-aware sleeps (cancellation reaches the stream)

    Hold   string `json:"hold,omitempty"`    // gate name: block (ctx-aware) until released
    HoldAt int    `json:"hold_at,omitempty"` // chunk index (over reasoning+text) before which to block

    Error *ErrorSpec `json:"error,omitempty"` // {kind: rate_limit|overloaded|auth|context_length|network|other,
                                              //  retryable bool, message, after_chunks int, on_attempt int}
    Expect *Expect   `json:"expect,omitempty"`// {system_contains, system_not_contains, tools_include,
                                              //  model, messages_min, last_user_contains}; mismatch -> ErrorStep
                                              //  "fake: expectation failed: ..." (test fails loudly, visible in TUI)
}

type ToolCall struct {
    ID   string          `json:"id"`
    Name string          `json:"name"`
    Args json.RawMessage `json:"args"`
}
```

**Stateless, concurrency-safe step selection** (the key design point):

* `turnInput` is the text of the last `user` message that contains a `TextBlock` (not a tool result).
* `stepIndex` is the number of `assistant` messages after that user message. It is computed from `Request.Messages` alone.

The first call in a turn gets step 0. After the tool results come back, the next call gets step 1, and so on. There is no shared cursor, so parallel sessions, two TUIs, subagents (matched with `match_system` or their task prompt) and compaction requests (`match_system: "summari[sz]e"`) all select their own steps deterministically. The global queue (`SetSteps`) stays for existing tests: **if the queue is non-empty, it wins**; otherwise rules apply.

**Gates** let a test freeze a stream at a chosen point:

* In-process: `f.Release("g1")`, `f.ReleaseAll()`, and `f.WaitHeld(ctx, "g1")`. `WaitHeld` blocks until a stream is parked on the gate, which is how a test knows "mid-stream" without sleeping.
* Subprocess: a gate is released when the file `$SXH_FAKE_GATE_DIR/<name>` exists, checked by polling every 10 ms. The fake creates `<name>.held` while parked, so a test can wait for that file.

Holding is always ctx-aware, so Esc and cancel unblock it.

**Loading.** Three ways to load a script:

* `fake.New(model).SetScript(s)` in-process
* the config key `providers.registry.<name>.script_path`
* the env variable `SXH_FAKE_SCRIPT=/path/script.json` (only honoured for `type: fake`)

The file is re-read when its mtime changes, so a test can swap scripts for a running subprocess daemon. Hooks: `f.Requests()` (exists), `f.RequestsFor(ruleName)`, and `f.Cancelled()` (count of streams that saw ctx cancellation).

Example (`tests/tui/testdata/scripts/approval.json`):

```json
{
  "models": ["sxh-fake-1", "sxh-fake-large"],
  "rules": [
    {"name": "hello", "match": "^hello",
     "steps": [{"reasoning": ["Greeting the user."], "text": ["Hel", "lo ", "there!"],
                "hold": "mid", "hold_at": 2, "chunk_delay_ms": 5,
                "usage": {"input": 1200, "output": 9, "cache_read": 1000}}]},
    {"name": "shell", "match": "run echo",
     "steps": [
       {"text": ["I'll run it."], "tool_calls": [{"id": "c1", "name": "execute_shell", "args": {"command": "echo hi"}}]},
       {"match_tool_result": "denied", "text": ["OK, I won't run it."]},
       {"text": ["It printed hi."]}
     ]},
    {"name": "ansi", "match": "evil",
     "steps": [{"text": ["before \u001b]0;pwned\u0007 \u001b[2J after ‮evil"]}]},
    {"name": "summary", "match_system": "(?i)summari[sz]e",
     "steps": [{"text": ["<summary>compacted</summary>"], "usage": {"input": 50000, "output": 120}}]}
  ],
  "fallback": {"steps": [{"text": ["(fake) {{input}}"]}]}
}
```

Steps that share an index and carry a `match_tool_result` guard are alternatives for that position; unguarded steps are sequential. In the `shell` rule, the follow-up step is "denied" or "It printed hi." depending on the tool result.

Unit tests for the fake itself (`internal/providers/fake/script_test.go`):

* rule matching and fallback
* stateless index under 50 concurrent goroutines with `-race`
* a gate blocks, then releases, and a ctx cancel unblocks it
* delays honour ctx
* error at chunk N, retryable on attempt 1 only
* expectation failure
* JSON round-trip of every field
* file reload on mtime change
* the legacy `SetSteps` queue keeps priority

---

## 4. Make targets, CI, guards, timeouts, flake avoidance

### New and changed Makefile targets

```make
build:            # + $(GO) build -ldflags "$(LDFLAGS)" -o $(BINARY_DIR)/sxh-tui ./cmd/sxh-tui
test-short:       $(GO) test -short ./...                         # dev loop: skips L4
tui-unit:         $(GO) test -count=1 ./internal/tui/...
tui-golden:       $(GO) test ./internal/tui/... -run Golden -update
tui-golden-check: $(GO) test ./internal/tui/... -run Golden -update && git diff --exit-code -- '*/testdata/golden/*'
protocol:         $(GO) test -count=1 -timeout 300s ./tests/protocol/...
tui-e2e:          $(GO) build -o $(BINARY_DIR)/sxh-tui ./cmd/sxh-tui && \
                  SXH_TUI_BIN=$(abspath $(BINARY_DIR)/sxh-tui) SXHD_BIN=$(abspath $(BINARY_DIR)/sxhd) \
                  $(GO) test -count=1 -timeout 600s -parallel 4 ./tests/tui/...
tui-e2e-tmux:     SXH_E2E_TMUX=1 $(MAKE) tui-e2e
tui-e2e-race:     $(GO) build -race -o $(BINARY_DIR)/sxh-tui.race ./cmd/sxh-tui && SXH_TUI_BIN=... $(GO) test -race ./tests/tui/...
tui-e2e-cover:    # build with -cover, GOCOVERDIR=coverage/tui, then covdata textfmt -> merged by merge-coverage.py
e2e:              # extend: ./tests/e2e/... ./tests/resilience/... ./tests/protocol/... ./tests/tui/...
fuzz-sanitize:    $(GO) test ./internal/tui/sanitize -run '^$$' -fuzz FuzzSanitize -fuzztime 60s
```

### CI order

1. `gofmt -l` (empty), `go vet ./...`, `make build`
2. `make test-short`
3. `make race` (includes L1, L2 and L3)
4. `make tui-golden-check`
5. `make tui-e2e`
6. `make tui-e2e-tmux` (only if tmux is installed; nightly)
7. `make coverage check-coverage`

Upload `$SXH_TEST_ARTIFACTS` when a step fails.

### Guards: environment checks, not build tags

Build tags would hide compile errors from `go vet ./...`. Instead:

* L4 `TestMain` skips everything when `testing.Short()` is set, when `SXH_TUI_E2E=0`, when `runtime.GOOS` is not linux or darwin, or when `pty.Open()` fails (containers without `/dev/ptmx`).
* The binary comes from `$SXH_TUI_BIN`. If that is unset, `TestMain` builds it once into a temp dir with `go build`; this is cached, so it is fast after the first time.
* tmux tests skip unless `SXH_E2E_TMUX=1` and `exec.LookPath("tmux")` succeeds.
* Live-provider smoke tests, if any, stay skipped unless `SXH_LIVE_*` is set, as lessons-learned recommends.

### Timeouts

* Default wait is 5 s per condition, multiplied by `SXH_TEST_TIMEOUT_SCALE` (CI under load uses 3). Lessons-learned notes load averages of 40–70 caused timing flakes, and this machine sat at about 51 load during the prototype runs.
* Package timeouts: `-timeout 300s` for protocol and `600s` for `tests/tui`.
* Each L4 scenario has a hard `context.WithTimeout(60s)`, which kills the TUI and dumps artifacts.
* **No test asserts latency or frame budgets.** Performance checks go in `Benchmark*` functions, not pass/fail tests.

### Flake avoidance rules

1. **Sync on conditions, never on time.** Use `WaitFor` or `Eventually` polling at 10–15 ms. `WaitStable` is used only to take screenshots, never to sequence a test.
2. **Freeze streams with gates.** Use `Hold` plus `WaitHeld` for mid-stream states (spinner, resize, interrupt, reconnect during streaming) instead of tuning chunk delays.
3. **No animation.** Run with `SXH_TUI_REDUCED_MOTION=1`: a static spinner glyph, no shimmer or fade, and no tick commands scheduled. The TUI should also honour `NO_MOTION`/`REDUCE_MOTION` if workstream 3 picks a public name. L1 advances animations only with explicit `AnimTickMsg`.
4. **Fixed clock.** L1 uses `tuitest.FakeClock`. L2 and L4 use `SXH_TUI_CLOCK=fixed:<RFC3339>` (elapsed timers show `0s`) or `step:<dur>` (every `Now()` call advances by that amount). synctest covers backoff and double-press windows.
5. **Stable rendering.** Pin the colour profile, and normalise IDs, paths and version strings in goldens. Wait for the first full frame (the welcome text) before sending keys, because Ctrl+C before raw mode is set becomes a real SIGINT.
6. **Esc handling.** After `Key("esc")`, wait for the expected screen change before sending another key, so Esc and the next key are not merged into Alt+key.
7. **Keys come from the emulator** (`emu.SendKey`), so their encoding matches the keyboard mode the TUI negotiated (kitty, modifyOtherKeys or legacy).
8. **Always drain the emulator's reply pipe** (deadlock, shown above), and keep one mutex around emulator writes and reads. `SafeEmulator.String()` is not locked, so use our own wrapper.
9. **Hermetic environment.** Temp `HOME`/`XDG_*`, short private sockets (108-byte limit), and private tmux servers via `-S`. Never touch developer tmux sessions, per PRD 07 §14.4.
10. **Failure messages and artifacts.** Every timeout prints the framed screen. Artifacts are written on failure, and the process is reaped in `Cleanup`: SIGTERM, then SIGKILL after 2 s.
11. **Timing flakes.** Report known timing-sensitive tests, rerun them alone, and never weaken assertions to make them pass (lessons-learned §3).

---

## 5. Checklist: brief's test areas mapped to planned test files

| Brief area | Layer | Planned files |
|---|---|---|
| TUI state and key handling | L1, L2 | `internal/tui/app/model_test.go`, `internal/tui/keymap/keymap_test.go`, `internal/tui/composer/composer_test.go`, `internal/tui/slash/registry_test.go`, `internal/tui/modes/modes_test.go`, `internal/tui/app/program_test.go` |
| Terminal layout and resize | L1 goldens, L2, L4 | `internal/tui/layout/layout_test.go` (property: no row wider than W), `internal/tui/app/golden_test.go` (4 sizes), `internal/tui/app/program_test.go` (resize), `tests/tui/resize_test.go` (#9), `tests/tui/launch_test.go` (#1) |
| Streaming and event replay | L1 reducer, L3, L2/L4 | `internal/tui/transcript/reducer_test.go`, `tests/protocol/replay_test.go`, `tests/protocol/thinking_test.go`, `tests/protocol/tool_output_test.go`, `tests/tui/stream_test.go` (#2), `tests/tui/resume_test.go` (#7) |
| Reconnection | L1 synctest backoff, L3, L4 | `internal/tui/backend/reconnect_test.go`, `tests/protocol/reconnect_test.go`, `pkg/client/reconnect_test.go` (new SDK behaviour, gap reporting), `tests/tui/reconnect_test.go` (#8) |
| Concurrent clients | L3, L2 | `tests/protocol/concurrency_test.go`, `internal/tui/app/multiclient_test.go` (two TUIs plus SDK approver), `tests/tui/approval_test.go` (#3c) |
| Authorization | L3, L4 | `tests/protocol/contract_test.go` (completeness and role matrix), `tests/protocol/authz_test.go`, `tests/tui/observer_test.go` (#14) |
| Approvals | L1, L3, L4 | `internal/tui/approval/prompt_test.go`, `tests/protocol/grants_test.go`, `tests/protocol/questions_test.go`, existing `tests/e2e` approval test, `tests/tui/approval_test.go` (#3a/3b/3c) |
| Persistence | L3 | `tests/resilience/tui_state_restart_test.go` (modes, grants, todos, processes, agents, messages, memory), `tests/resilience/crash_kill_test.go` (SIGKILL via `StartProcess`), `tests/tui/resume_test.go` |
| Agent lifecycle | L3, L2 | `tests/protocol/subagents_test.go`, `tests/protocol/background_test.go`, `tests/protocol/todos_test.go`, `internal/tui/agents/panel_test.go`, `tests/tui/agents_test.go` (#15) |
| Messaging | L3, L1 | `tests/protocol/messaging_test.go`, `internal/tui/inbox/inbox_test.go` |
| All new backend behaviour | L3 plus unit | per-feature files in §2b (`modes`, `plan_mode`, `grants`, `questions`, `models`, `usage`, `compaction`, `rewind_fork`, `background`, `todos`, `subagents`, `messaging`, `memory`, `tool_output`, `thinking`) plus unit tests next to the new code in `internal/permissions`, `internal/runtime/agent`, `internal/storage/sqlite` (migrations), and `internal/providers/fake/script_test.go` |
| Terminal-driven end-to-end, normal and small sizes | L4 (+ L4') | `tests/tui/*_test.go` scenarios #1–#16, each at 120x40, 60x20 and 40x12; `tests/tui/restore_test.go` (#11, #11b); `tests/tui/unicode_test.go` (#12); `tests/tui/untrusted_ansi_test.go` (#13); tmux cross-run with `SXH_E2E_TMUX=1` |
| Untrusted output safety (brief: "untrusted model/tool output") | L1 fuzz, L4 | `internal/tui/sanitize/sanitize_test.go` and `FuzzSanitize`, `tests/tui/untrusted_ansi_test.go` |
| Reduced motion and accessibility | L1, L4 | `internal/tui/theme/motion_test.go` (no ticks scheduled when reduced), a golden of the high-contrast or `NO_COLOR` theme, keyboard-only navigation of every dialog in `keymap_test.go` |
| Safe terminal restoration | L4 | `tests/tui/restore_test.go`: alt-screen, cursor, termios, bracketed paste, kitty flags and mouse mode, after Ctrl+C×2, SIGTERM, SIGHUP and a panic |
| Regression of existing sxh | existing | `make test race e2e`; `tests/e2e`, `tests/resilience` and `internal/server` moved onto `daemontest` (same assertions) |

Shared infrastructure owned by this workstream:

* `internal/testutil/daemontest/{daemon.go,proxy.go,process.go,events.go}` with its own tests
* `internal/testutil/termtest/{pty.go,tmux.go,keys.go,env.go,artifacts.go}`, ported from the scratchpad prototype
* `internal/tui/tuitest/{driver.go,golden.go,keys.go,clock.go,normalize.go}`
* `internal/providers/fake/script.go` and `script_test.go`
* Makefile targets and the `docs/development.md` testing section

New modules (test and TUI only): `github.com/creack/pty v1.1.24` and `github.com/charmbracelet/x/vt v0.1.1`. The ultraviolet, x/ansi, displaywidth, uniseg and golang.org/x/sys modules already arrive with bubbletea v2. Note that bubbletea v2.2.0 and vt v0.1.1 resolve `golang.org/x/sys` to v0.47.0 while the repo pins v0.49.0, which is fine because MVS keeps v0.49.0.
