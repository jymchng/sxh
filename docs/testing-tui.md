# Testing sxh-tui in a real terminal

The end-to-end tests in `tests/tui/` run the real `sxh-tui` binary in a real
terminal against a real `sxhd` subprocess. They type keys, resize the terminal
and assert on the rendered screen.

| Path | What it is |
|---|---|
| `tests/tui/harness/` | The harness: terminal backends, key encodings, daemon helper, binary builder. Has its own tests, which run against a small bubbletea program (`harness/demotui`). |
| `tests/tui/*_test.go` | The scenarios. |
| `tests/tui/contract_test.go` | Everything the scenarios assume about `sxh-tui`: its flags, its environment, the strings it shows. |
| `tests/tui/testdata/scripts/scenarios.json` | The fake-provider script the scenarios run on. |
| `tests/tui/artifacts/` | Screen captures and failure dumps. Git-ignored. |

## Running

```sh
make tui-e2e            # every scenario on the pty backend; needs no tmux
make tui-e2e-tmux       # every scenario in tmux
make test-short         # go test -short ./... : skips all of this
```

Or directly:

```sh
go test -count=1 ./tests/tui/...                       # pty backend
SXH_E2E_TMUX=1 go test -count=1 ./tests/tui/...        # tmux backend
go test -count=1 -run TestToolApproval -v ./tests/tui/ # one scenario
```

The harness builds `sxh-tui` and `sxhd` once per test run. To test binaries you
built yourself, name them:

```sh
SXH_TUI_BIN=$PWD/bin/sxh-tui SXHD_BIN=$PWD/bin/sxhd make tui-e2e
```

### The two backends

| | pty (default) | tmux (`SXH_E2E_TMUX=1`) |
|---|---|---|
| Emulator | `charmbracelet/x/vt`, in the test process, on a `creack/pty` pseudo terminal | a private tmux server per test |
| Needs | a PTY (`/dev/ptmx`) | a PTY and tmux 3.0 or newer |
| Good for | speed, cell-level checks, the raw byte log, coverage | an independent emulator; captures to compare with Claude Code |

Both implement one interface (`harness.Terminal`), so a scenario runs unchanged
on either. Run both: they disagree on some widths (tmux gives `👍🏽` four
columns, vt gives it two), and a layout that only works in one emulator is a
bug.

The tmux backend starts its server with `tmux -S <short private socket>` and
its own configuration file. It never uses `tmux -L`, never reads `~/.tmux.conf`
and never touches your sessions. The server is killed when the test ends.

### Machines without tmux, or without a PTY

`make tui-e2e` is the guarantee: it runs every scenario and needs no tmux.

| Situation | Result |
|---|---|
| default run, tmux not installed | everything runs on the pty backend |
| `SXH_E2E_TMUX=1`, tmux missing or older than 3.0 | tmux scenarios **skip**: `tmux not found in PATH; run make tui-e2e (pty backend) or install tmux >= 3.0` |
| `SXH_E2E_REQUIRE_TMUX=1`, tmux missing or too old | tmux scenarios **fail** (for CI jobs where tmux is installed) |
| no PTY can be opened (some containers) | every terminal-driven test skips |
| `go test -short`, or `SXH_TUI_E2E=0` | every terminal-driven test skips |
| `cmd/sxh-tui` absent and `SXH_TUI_BIN` unset | the scenarios skip; the harness tests still run |

`SXH_E2E_REQUIRE_TMUX=1` selects the tmux backend by itself. tmux is found
with a PATH lookup and checked with `tmux -V`; nothing hangs when it is absent.

The harness tests (`tests/tui/harness`) always exercise the pty backend and
exercise tmux when it is installed, whichever backend the scenarios use.

### Environment variables

| Variable | Effect |
|---|---|
| `SXH_E2E_TMUX=1` | use the tmux backend |
| `SXH_E2E_REQUIRE_TMUX=1` | use the tmux backend; missing tmux is an error |
| `SXH_TUI_E2E=0` | skip all terminal-driven tests |
| `SXH_TUI_BIN`, `SXHD_BIN` | prebuilt binaries to test |
| `SXH_TEST_TIMEOUT_SCALE=3` | multiply every wait (loaded machines) |
| `SXH_E2E_ARTIFACTS=<dir>` | artifact directory (default `tests/tui/artifacts`) |
| `SXH_E2E_RACE=1` | build the binaries with `-race` (`make tui-e2e-race`) |
| `SXH_E2E_COVER=1`, `SXH_E2E_COVERDIR=<dir>` | build with `-cover` and collect coverage (`make tui-e2e-cover`) |
| `SXH_E2E_STRICT=1` | fail on known TUI and daemon gaps instead of logging them (below) |
| `SXH_LIVE_OPENAI=1` | run the live-model tests (below) |

### Coverage from the binaries

`make tui-e2e-cover` builds both binaries with `go build -cover`, runs the
scenarios with `GOCOVERDIR` set and writes
`tests/tui/artifacts/coverage/tui-e2e.cover.out`, a profile in the text format
`scripts/merge-coverage.py` merges.

## Live model tests (opt-in)

Tests named `TestLive…` drive the TUI against a real model through an
OpenAI-compatible endpoint. They are skipped unless `SXH_LIVE_OPENAI=1`.

```sh
SXH_LIVE_OPENAI=1 go test -count=1 -run Live -v ./tests/tui/
SXH_LIVE_OPENAI=1 SXH_E2E_TMUX=1 go test -count=1 -run Live -v ./tests/tui/
```

| Variable | Default |
|---|---|
| `SXH_LIVE_BASE_URL` | `http://localhost:4000/v1` (the local gateway) |
| `SXH_LIVE_MODEL` | `gpt-6-luna` |
| `SXH_LIVE_API_KEY` | `dummy` |

A live model's wording varies, so these tests assert structure (an assistant
bullet containing a word the prompt asked for, a permission prompt showing the
command) and use long timeouts. They are a smoke test, not the regression
suite.

## How a scenario is put together

```go
func TestToolApprovalApprove(t *testing.T) {
	atSizes(t, allSizes, func(t *testing.T, sz size) { // 120x40, 80x24, 60x20, 40x12
		f := newFixture(t)       // skip checks, then a private sxhd on the scenario script
		term := f.start(sz)      // sxh-tui in a terminal; waits for the first full frame
		submit(term, "e2e shell")
		term.WaitFor(permissionQuestion)
		term.Checkpoint("permission-prompt") // screen capture
		term.Send(harness.KeyEnter)
		term.WaitFlat("Approved-follow-up-marker.")
		f.waitApprovalState(f.sessionID(), "APPROVED") // daemon state, through the SDK
	})
}
```

Rules the scenarios follow:

- **Wait for conditions, never for time.** `WaitFor` takes a substring, a
  `*regexp.Regexp` or a `func(Screen) bool`. `WaitFlat` ignores white space, so
  text wrapped at 60 or 40 columns still matches. `WaitStable` exists for
  captures only.
- **Freeze streams with gates.** A script step with `"hold": "name"` parks the
  stream; `f.d.WaitHeld("name")` waits until it is parked and
  `f.d.Release("name")` lets it go. That is how the spinner, a resize or an
  interrupt mid-stream is tested without tuning delays.
- **Match meaning, not layout.** Assertions use the strings in
  `contract_test.go` (`❯`, `●`, `⎿`, `esc to interrupt`, `? for shortcuts`,
  `Do you want to proceed?`, `1. Yes`), never row numbers or exact spacing.
- **Check the daemon too.** The TUI shows daemon state; where a scenario claims
  a mode changed or a turn was cancelled it asks the daemon through the SDK.
- **After Esc, wait for its effect** before the next key, or the terminal reads
  the two as Alt+key.
- **No animation.** Every scenario writes `$XDG_CONFIG_HOME/sxh/tui.json`
  with `"motion": "off"` (a static spinner glyph; counters repaint only with
  other changes) into a private `HOME` and `XDG_*`. The TUI gets none of your
  `SXH_*`, `ANTHROPIC*` or `OPENAI*` variables.

### The fake-provider script

`tests/tui/testdata/scripts/scenarios.json` is in the format of
`internal/providers/fake` (see `docs/providers.md`): rules matched by regular
expression against the prompt, each with a list of steps. Every scenario prompt
starts with `e2e `; anything else gets the echo fallback `(fake) <prompt>`.
The daemon loads the script through `SXH_FAKE_SCRIPT` and gates through
`SXH_FAKE_GATE_DIR`.

`tests/tui/fixtures_test.go` proves the script through the SDK, without a
terminal. If those tests pass and a scenario fails, the defect is in the TUI,
not in the fixture.

### Keys

`harness.Key` values carry the encoding for each keyboard mode. The pty backend
sends the kitty form while the program has kitty keyboard flags pushed, the
xterm `modifyOtherKeys` form while that is on, and the legacy form otherwise;
the tmux backend hands tmux the key name. Shift+Enter also exists in each fixed
encoding (`KeyShiftEnterCSIu`, `KeyShiftEnterKitty`, `KeyShiftEnterXterm`), so
one test can prove the composer accepts all of them. Mouse wheel and clicks are
SGR-encoded (`MouseWheelUp(x, y)`, `MouseClick(x, y)`).

## What the scenarios cover

| # | Scenario | Test | Sizes |
|---|---|---|---|
| 1 | launch and welcome; launch with a prompt | `TestLaunchWelcome`, `TestLaunchWithPrompt` | all four; 120x40 |
| 2 | submit, streamed answer, Markdown | `TestSubmitStreamedAnswer`, `TestAnswerRendersMarkdown` | all four; 120x40, 60x20 |
| 3a | tool call, approval prompt, approve | `TestToolApprovalApprove` | all four |
| 3b | deny (interrupts the turn), deny with a note (turn continues) | `TestToolApprovalDeny`, `TestToolApprovalDenyWithNote` | 120x40, 60x20, 40x12 |
| 3c | an SDK approver decides while the prompt is open | `TestApprovalDecidedBySDKClient` | 120x40 |
| 4 | Shift+Tab mode cycle | `TestShiftTabModeCycle` | all four (TODO skip, below) |
| 5 | plan mode | `TestPlanModeFlow` | TODO skip |
| 6 | Esc interrupt | `TestEscInterrupt` | 120x40, 60x20, 40x12 |
| 7 | resume after exit (`--resume <id>`, `-c`) | `TestResumeAfterExit`, `TestContinueAfterExit` | 120x40, 60x20 / 40x12 |
| 8 | daemon crash or stop, reconnect; pending approval across a crash | `TestDaemonRestartReconnect`, `TestPendingApprovalSurvivesDaemonRestart` | 120x40, 60x20, 40x12; 120x40 |
| 9 | resize mid-stream, below the minimum and back | `TestResizeMidStream` | 120x40 → 60x20 → 40x12 → 80x24 → 120x40 |
| 10 | slash menu | `TestSlashCommandMenu` | 120x40, 60x20 |
| 11 | Ctrl+C twice, terminal restored; SIGTERM, SIGHUP | `TestCtrlCTwiceExitsAndRestoresTerminal`, `TestSignalExitRestoresTerminal` | all four; 80x24 |
| 12 | Unicode and emoji widths | `TestUnicodeAndEmojiWidth` | 120x40, 60x20 |
| 13 | untrusted ANSI/OSC neutralised | `TestUntrustedANSINeutralised` | 120x40, 60x20 |
| 14 | two TUIs on one session, approval decided in the other | `TestTwoClientsApprovalDecidedByOther` | 120x40 + 80x24 |
| 14b | observer cannot submit or approve | `TestObserverCannotSubmit` | TODO skip, below |
| — | composer: Shift+Enter encodings, paste, paste collapse | `TestComposerMultilineAndPaste` | 80x24 |
| — | live model (opt-in) | `TestLiveSmoke`, `TestLiveToolApproval` | 120x40 |

### Known gaps

A scenario that runs into a known TUI or daemon defect logs `KNOWN GAP <id>`
and goes on with its other checks, so the suite stays green and still reports
the defect on every run (`go test -v ./tests/tui/ | grep 'KNOWN GAP'`).
`SXH_E2E_STRICT=1` turns every known gap into a failure: the check to run when
fixing one. The table lives in `tests/tui/gaps_test.go`; delete an entry when
its defect is fixed.

| Id | Defect | Owner |
|---|---|---|
| `launch-prompt-ignored` | `sxh-tui "<prompt>"` ignores the prompt: `cmd/sxh-tui` uses positional arguments only for `-p` and `-r`, although its usage line says `[prompt]` and requirement LAUNCH-01 (P0) says the prompt is submitted. When it is fixed, the early-prompt defect below must be fixed too, or the launch prompt stays queued. | TUI (`cmd/sxh-tui`, `internal/tui/app`) |
| `model-at-launch` | The model is not shown before the first turn. `session.get` has no `config.model` for a session on the daemon's default model and `runtime.capabilities` does not name it, so the header and the footer's model segment stay empty until a usage event arrives. | daemon (report the effective model), TUI (show it) |
| `no-summary-after-tool-result` | A turn whose last item is a tool result gets no summary row: `transcript.Model.rebuild` appends the summary block after the turn's last item only when that item has its own block, and a tool result is folded into its tool-call block. So "No" on a permission prompt (deny and cancel) leaves no `⎿  Interrupted · What should the agent do instead?` row. Fix: compute the turn's last item over own-block items. | TUI (`internal/tui/transcript/model.go`) |
| `shortcuts-while-busy` | The footer shows the idle-only `? for shortcuts` while a turn runs: `app.statusCtx` sets `Busy=false` whenever the spinner row is shown, and the shortcuts segment reads the same flag (design §2.1 row 6). | TUI (`internal/tui/app/view.go`) |
| `toast-dropped-narrow` | `statusline.Footer` drops the toast rather than the `? for shortcuts` hint when both do not fit: `Press Ctrl-C again to exit` is invisible at 40 columns, `permission modes needs sxhd support` at 60. Design §2.1: toasts take precedence. | TUI (`internal/tui/statusline/statusline.go`) |

### Known defects avoided by the harness

- **A prompt sent before the first event subscription is never sent.**
  `app.applyConn` drains the local queue only on a reconnect
  (`ConnReconnecting` to `ConnConnected`), not on the first connection
  (`ConnConnecting` to `ConnConnected`). A prompt submitted in the few
  milliseconds between the first frame and `events.subscribe` returning is
  parked in the local queue and shown as `⎿ Queued` for ever. Fix: drain on
  any transition to `ConnConnected` (`internal/tui/app/update.go`). The
  screen does not show the connection state, so before typing the scenarios
  change something the TUI can only learn from its live event stream and
  wait for the screen to follow (`fixture.ready`): `session.configure`
  `permission_mode` to `default` (the footer shows `manual mode on`) and
  back to empty (the segment goes away). Counting the daemon's subscribers
  was not enough: the TUI handles its connection message some time after
  the daemon registers the subscription, and under load a prompt still
  slipped in between. Renaming the session does not work either, because
  `session.updated` carries only the status (a daemon gap: other clients
  never see a rename).

### Not built yet: TODO skips

Scenarios for features that do not exist yet skip with `TODO(<package>)`
instead of passing (`go test -v ./tests/tui/ | grep TODO`):

- `TestShiftTabModeCycle` and `TestPlanModeFlow` skip until the daemon
  advertises the `permission_modes` feature with `acceptEdits` and `plan`
  (and, for plan mode, an `exit_plan_mode` tool). Before skipping they check
  that Shift+Tab says `needs sxhd support` and shows no mode.
- `TestObserverCannotSubmit` skips until `sxh-tui` has a `--role` flag; it
  always attaches as approver today. The scenario turns itself on when
  `sxh-tui -h` lists `-role`.
- `pending_test.go` holds one `TestTODO…` per feature of TUI-2 to TUI-6
  (history search, queued prompts, scoped approvals, question pane, resume
  picker, model picker, subagents and background tasks, detail view, mouse
  selection, themes and linear mode).

### What the scenarios need from sxh-tui

`tests/tui/contract_test.go` is the whole contract:

- **Flags:** `--socket <path>`, `--no-autostart`, `--resume <id>`, `-c`, and
  later `--role observer`.
- **Settings:** `tui.json` `motion: "off"`.
- **Strings:** `❯`, `●`, `⎿`, `? for shortcuts`, `esc to interrupt`, `manual mode on`,
  `Do you want to proceed?`, `1. Yes`, `N. No`, `Not run · rejected`,
  `Interrupted`, `Press Ctrl-C again to exit`, `sxhd connection lost` /
  `reconnecting`, `Approved by <client>`, `needs sxhd support`,
  `Terminal too small`, the exit line `sxh-tui --resume <id>`, and the slash
  menu's `/name   description` rows with `↓ N more`.
- **Exit codes:** 0 after Ctrl+C twice, 5 for `-c` without a session, 129
  after SIGHUP.

### What the scenarios need from sxhd

- The fake provider's JSON scripts (`SXH_FAKE_SCRIPT`) and file gates
  (`SXH_FAKE_GATE_DIR`), which Phase 0 provides.
- `runtime.capabilities` `features` and `permission_modes`, and
  `runtime.status` `tools`: the mode and plan scenarios turn themselves on
  when `permission_modes` lists `acceptEdits` and `plan` and an
  `exit_plan_mode` tool exists.
- Still missing: the effective model of a session on the default model
  (`model-at-launch`), and the name in `session.updated` events, so that a
  rename by one client reaches the others.

## Debugging a failing scenario

1. **Read the failure message.** Every failed wait prints the framed screen at
   that moment and the condition it was waiting for.
2. **Open the artifacts.** The log names the directory:
   `tests/tui/artifacts/<backend>/<test name>/`.

   | File | Content |
   |---|---|
   | `NN-<checkpoint>.txt` | the screen at each `Checkpoint`, as plain text (`tmux capture-pane -p`) |
   | `NN-<checkpoint>.ansi` | the same with colours (`capture-pane -e -p`); view with `cat` or `less -R` |
   | `FAILED.txt`, `FAILED.ansi` | the screen when the test failed |
   | `FAILED.output` | the last 64 KiB the TUI wrote, escape sequences included |

   The daemon's log of a failed test is in
   `tests/tui/artifacts/daemon/<test name>/sxhd.log`.
3. **Run it alone, verbosely**, on the backend that failed:

   ```sh
   SXH_E2E_TMUX=1 go test -count=1 -v -run 'TestEscInterrupt/60x20' ./tests/tui/
   ```
4. **Rule out load.** If it passes alone, rerun the suite with
   `SXH_TEST_TIMEOUT_SCALE=3`. Do not weaken an assertion to make a timing
   failure go away; report the test as timing-sensitive.
5. **Decide whose defect it is.** Run `go test -run ScenarioScript ./tests/tui/`
   (the script through the SDK) and `go test ./tests/tui/harness/` (the harness
   on its demo program). If both pass, the TUI is at fault.
6. **Look at it yourself.** Start the pieces by hand:

   ```sh
   SXH_FAKE_SCRIPT=$PWD/tests/tui/testdata/scripts/scenarios.json \
   SXH_DATA_DIR=/tmp/e2e-data SXH_HTTP_ENABLED=false \
     bin/sxhd -socket /tmp/e2e.sock -db /tmp/e2e-data/sxh.db &
   tmux -S /tmp/e2e-tmux.sock new-session -x 60 -y 20 \
     "bin/sxh-tui --socket /tmp/e2e.sock --no-autostart"
   ```

   and type the scenario's prompt (`e2e shell`, `e2e stream`, …).

### Comparing with Claude Code

Run the suite with `make tui-e2e-tmux`; the checkpoints under
`tests/tui/artifacts/tmux/` are `capture-pane` output, the same format as the
Claude Code captures in `docs/cc-parity/captures/`. Compare them side by side:

```sh
diff -y -W 250 docs/cc-parity/captures/tui/03-welcome-120x40.txt \
  "tests/tui/artifacts/tmux/TestLaunchWelcome__120x40/01-welcome.txt" | less
```

## Adding a scenario

1. Add a rule to `scenarios.json` (prompt starting with `e2e `) and a case for
   it in `fixtures_test.go`.
2. Write the test with `newFixture`, `f.start`, `submit`, `WaitFor` and
   `Checkpoint`. Put new TUI strings in `contract_test.go`.
3. Run it on both backends and at every size it claims to cover.
