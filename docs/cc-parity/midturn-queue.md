# Messages and commands typed while a turn runs: Claude Code vs sxh

Study of Claude Code 2.1.336 (bundle strings and live runs in tmux,
2026-12-04) and the changes that align sxh with it. The earlier study of
2.1.335 is `research/composer-keys.md` §9; this one supersedes it where
the two differ. Requirement rows: COMP-28, COMP-29, COMP-30, COMP-31,
CMD-51 (`docs/tui/research/requirements.md`).

Evidence sources:

- **B**: Claude Code 2.1.336 bundle strings (names are minified and
  change between releases; quoted to make the evidence findable).
- **L**: live Claude Code 2.1.336 in tmux (Haiku, `--permission-mode
  acceptEdits`, a scratch directory), screens read with `capture-pane`.
  One capture is kept in `captures/midturn-queue/`.
- **S**: sxh tests (unit, L3 daemon over the Unix socket, pty scenarios)
  and the live script `scripts/e2e-midturn-queue.sh` (sxh against the
  gateway).

**2.1.341 update (2026-12-10).** Every built-in slash command was typed
mid-turn in Claude Code 2.1.341 and compared with sxh; the per-command
table is in `knowledge/14-tui.md`, "Slash commands typed mid-turn"
(CMD-79, CMD-80). Changes from the 2.1.336 list in §2: /diff, /vim and
/output-style are queued; unknown names are queued and answered after the
turn; an immediate command's outcome is a notice, never a transcript row.

## 1. Parity table

| # | Behaviour | Claude Code 2.1.336 | sxh before | sxh after |
|---|---|---|---|---|
| Q1a | Plain message typed mid-turn: how it shows | Its own `❯ text` on the prompt band, not dimmed, `⎿ Queued · ctrl+x ctrl+s to send now` under the last queued entry; placeholder `Press up to edit queued messages` (L) | Grey rows, the pointer on the first row only | As Claude Code (`queueRows`) |
| Q1b | When it is delivered | At the next tool-round boundary of the running turn, as a `❯` block in the transcript; the model answers it within the same turn (L; `k5` mid-turn drain takes main-thread prompts, B) | Same (COMP-31) | Same |
| Q1c | How the model gets it | `queued_command` attachment wrapper (B, composer-keys.md §9) | `<system-reminder>` wrapper with the same sentences | Same |
| Q2 | Several queued messages | Each its own `❯` block, a blank line apart (L). Mid-turn: all taken at one boundary. At a turn start: `e7e` dequeues every queued entry of the head's `mode` and runs them as **one** turn (B); live: two queued prompts after Esc → two `❯` blocks, one answer (L) | Mid-turn: all at one boundary. At a turn start: each prompt ran as its own turn | Mid-turn: same. At a turn start: the other queued user prompts join the starting turn (`delivered: "turn_start"`, feature `queue_batch_start`) |
| Q3a | Slash command typed mid-turn | Commands with `immediate: true` run at once (`jBe`); every other command is queued (`❯ /context`) and runs after the turn, alone (`e7e`: a slash-command head is not batched) (B, L: `/context` ran after the turn) | Every command ran at once | Claude Code's immediate commands run at once; others are queued in the TUI (`❯ /name args` in the queue view) and run when the turn has ended, one after the other (§2) |
| Q3b | `!` input typed mid-turn | Queued as `! echo bang`, runs after the turn, alone (mode `bash`); prompts queued after it may be delivered mid-turn first (L) | Ran at once | Queued in the TUI as `! command`, runs after the turn, then a model turn answers it (§6) |
| Q3c | `/goal X` mid-turn | `/goal` is immediate: the goal is set at once (footer `◎ /goal active`); a queued `❯ Goal set: X` shows and is delivered at the next tool round (ahead of a queued `/context`); no `❯ /goal` row; the goal is evaluated at the end of the running turn (`✔ Goal achieved (11s · 1 turn · 307 tokens)`) (L). A model-proposed goal (SetGoalTool) enqueues `Goal set: <cond>` as a prompt the same way (B) | Goal set at once; its first turn waited for the running turn to end and then ran as a turn of its own | Goal set at once; its first prompt is taken by the running turn at its next tool round (shown as `❯ Goal set: X`), and the goal is checked when that turn stops (feature `goal_mid_turn`) |
| Q4a | Ctrl+X Ctrl+S (send now) during a shell tool | The shell moves to the background (`Ran 1 shell command`, footer `1 shell`), the prompt is delivered within the turn, **no notice** (L) | Same move, plus the toast "Moved 1 running tool call to the background without stopping it, …" | Same move, no notice |
| Q4b | Send now while the model streams | The response is cut, the new `❯` prompt follows, **no Interrupted row** (L; the cut is stamped `interruptedBySendNow`, B) | Turn interrupted: `Interrupted · What should sxh do instead?` | No row for a cut response; a cut tool call shows `⎿ Interrupted` alone (`metadata.interrupted_by = "send_now"`, feature `send_now_cut`) |
| Q4c | Interrupt row wording | `Fn({isBySendNow})` → tone dim, `Interrupted`, detail `What should Claude do instead?` unless by send now (B) | Always with the question | The question is left out after a send-now cut |
| Q4d | Send now with a queued command | (2.1.341, live 2026-12-11, superseding the `mae` reading) a queued local command is raised: the turn is pushed to its end (shell moved, no further model call) and the command runs at once; a custom command or skill is delivered into the turn; only `!` input queued interrupts the turn (knowledge/14-tui.md "Send now with slash commands") | (commands never queued) | As Claude Code (turn.send_now `{held}`, command turns with delivery `mid_turn`; feature send_now_held) |
| Q5 | Task notifications and the queue | Queued with mode `task-notification`, never in the queue view, taken at tool boundaries with the user's prompts (`k5`), and batched with each other at a turn start (`e7e`, same mode) (B) | Same (BG-29, feature `notice_mid_turn`) | Same; queued user prompts and notices are batched separately (by mode), as in `e7e` |
| Q6a | Esc with messages queued | Esc stops the turn (`cfo`: stop-turn while a turn runs); the tool row shows `⎿ Interrupted · What should Claude do instead?`; the queued prompts then run, together as one turn (L) | Stopped the turn; the queued prompts ran one turn each | Stops the turn; the queued prompts run as one turn |
| Q6b | Esc twice / Esc when idle with a queue | `cfo` edits the queued prompts (`popQueuedIntoDraft`) only when no turn runs; while one runs the second Esc is the usual double-press | Up takes the queue back (COMP-29); Esc never pops it | Unchanged (see §4, owner decision 5) |

## 2. Commands that run mid-turn

Claude Code 2.1.336 marks these commands `immediate` (they run at once
while a turn runs, in the inline screen). The list was read from the
command definitions in the bundle (`immediate:!0`, or a function of the
arguments and the screen mode):

- Always: access, artifacts, autocompact, brief, btw, bug/feedback,
  color, daemon, effort, exit, fast, focus, goal, hooks, import, mcp,
  model, permissions, plugin, privacy-settings, remote-control, rename,
  skill-doctor, skills, status, stop, tasks, usage, use-case, version,
  wellbeing, workflows.
- Only with arguments: add-dir, config, advisor. Only without
  arguments: background.
- Only in the fullscreen screen (so queued in the inline screen sxh
  mirrors): help, theme, diff, vim, output-style.
- Never (queued): clear, compact, init, memory, plan, resume, rewind,
  context, copy, export, keybindings, agents (now a removed stub, hidden),
  list-agents, statusline, release-notes, branch, fork, cd, subtask, and
  every prompt command (custom commands, skills).

sxh (`internal/tui/app/midturn.go`, `midTurnCommands`) runs at once the
Claude Code immediate commands it has (btw, color, effort, exit,
feedback, focus, goal, hooks, mcp, model, permissions, plugin, rename,
skills, status, tasks, usage; add-dir, remove-dir and config with
arguments), plus sxh commands Claude Code has no counterpart for, which
act on the running turn or only show state: interrupt, steer, unqueue,
approvals, stop-agents, agents (sxh's agents pane, not a wizard), todos,
hub, back, msg, profile. Every other command is queued.

Queued commands and `!` input live in the TUI's local queue (they are
TUI actions, not daemon input); typed prompts stay in the daemon's queue
so the running turn can take them mid-turn. A local entry runs once the
TUI is idle again: after the turn, after the entry before it (its
daemon calls have answered, a pane it opened has closed, its shell
command has returned), and after the daemon's queued turns have
started.

`/clear` keeps the permission mode, as in Claude Code (the live script
found that steps after `/clear` stopped at approval prompts: the new
session had dropped `--dangerously-skip-permissions`).

## 3. Evidence notes

- **Immediate check** (B): `jBe(cmd, args, presentation)` decides
  whether a command runs at once; otherwise the input is enqueued with
  `mode: "prompt"` and the command text. The mid-turn drain excludes
  slash commands (`mae`).
- **Queue processor** (B, `e7e({queue, executeInput, …})`): a slash
  command (`X9e`) or `mode === "bash"` head runs alone (`Z9e`); otherwise
  `dequeueAllMatching` takes every entry with the head's `mode` (and the
  same `shouldQuery`) and runs them as one input batch
  (`bNt(batch, "turn_end")`).
- **Esc** (B, `cfo` decision table): stop-turn while a turn runs;
  edit-queued-prompts only when idle with a queue.
- **Send now** (B): `interruptForSubmit` sets `_sendNowCutSignal`;
  `_stampSendNowCut` marks the interruption `interruptedBySendNow`; the
  interrupt row renderer is `Fn({isBySendNow:d}) → {tone:"dim",
  text:"Interrupted", detail: d ? undefined : "What should Claude do
  instead?"}`.
- **Live runs** (L), each with a prompt that runs a tool (`sleep`, a
  Write) so a boundary exists:
  1. Two plain prompts queued during `sleep 15`: both delivered at the
     boundary as two `❯` blocks, one answer covering both
     (`captures/midturn-queue/cc-2.1.336-sendnow-and-queue.txt`).
  2. `/context` and `! echo bang` mid-turn: shown as `❯ /context` and
     `! echo bang` in the queue; both ran after the turn; prompts queued
     after `!` were delivered mid-turn ahead of it.
  3. `/goal X` mid-turn: see Q3c.
  4. Esc during a tool with two queued prompts: see Q6a.
  5. Send now during a foreground `sleep 20` and during a long story:
     see Q4a, Q4b (capture).

## 4. Known differences and owner decisions

1. **sxh-only commands that run at once** (§2: interrupt, steer,
   unqueue, approvals, stop-agents, agents, todos, hub, back, msg,
   profile). Claude Code has no counterpart; they act on the running
   turn or only show state. **Owner decision (2026-12-04): they keep
   running at once mid-turn**, pinned by
   `TestSxhOnlyCommandsRunMidTurn`.
2. **Ordering edge.** A command queued *before* a prompt runs after that
   prompt's turn when the running turn has no tool boundary left (the
   prompt, in the daemon queue, starts first). Claude Code keeps typing
   order there. Mid-turn (the common case) both put the prompt first,
   since Claude Code also delivers prompts mid-turn ahead of a queued
   command.
3. **`!` input is queued now** (it ran at once before). Matches Claude
   Code; it changes sxh's behaviour for users used to running a shell
   command beside the agent. Every `!` command is now followed by a
   model turn that answers it (§6, owner decision 2026-12-04: `!` as in
   Claude Code).
4. **Interrupt colour.** sxh drew `Interrupted` in the error colour;
   Claude Code's `Fn` tone is `dim`. Aligned since BG-32 (2026-12-07):
   the row is dim as a whole (`goal-deferral.md`, "Wake-ups, check-ins
   and the interrupt", W8).
5. **Esc on an idle session with queued commands.** Claude Code's `cfo`
   pops queued prompts into the draft only when idle; in sxh a queue is
   never left over when idle except local commands waiting for a pane,
   so nothing was added.
6. **Ctrl+X Enter** (Claude Code `chat:queueSubmit`, bound to
   `ctrl+x enter` in 2.1.336, B) is bound in sxh too
   (`composer:queueSubmit`): the draft is submitted with `queue: true`,
   so mid-turn it behaves like Enter (never interrupts; a prompt is taken
   at the next tool round, a command that is not immediate waits for the
   turn's end). Claude Code's handler passes an extra flag to its submit
   function whose effect was not traced further.
7. **Flaky test outside this change**: `internal/server`
   `TestShellCwdPersistsInsideRootsAndSurvivesRestart` fails about half
   the time on `main` too: the exit notice of its background command is
   taken by the next scripted turn at its tool round (BG-29), so the fake
   provider's rule, matched on the last user text, no longer matches.

## 5. Tests

- `!` (§6): daemon `internal/server/shell_respond_l3_test.go`
  (`TestShellRespondStartsAnsweringTurn`, `TestShellCancelRecordsNothing`,
  `TestShellRespondWhileTurnActiveRunsAfterIt`) and
  `TestSessionShellItemHistoryAndAuthorization`; TUI
  `internal/tui/app/shell_respond_test.go`
  (`TestShellRespondTurnHasNoPromptRow`, `TestShellEscCancelsAndRestores`,
  `TestQueuedShellCommandsWaitForTheirAnswers`, `TestShellBlockRendering`),
  golden `shell`; pty `tests/tui/shell_respond_test.go`
  (`TestShellCommandIsAnswered`, `TestShellEscStopsCommand`); sxh-only
  commands: `TestSxhOnlyCommandsRunMidTurn`.

- Daemon (L3, `internal/history/l3_midturn_queue_test.go`):
  `TestL3QueuedPromptsStartTogether`, `TestL3TurnEndPromptDoesNotJoin`,
  `TestL3GoalSetMidTurnFoldsIntoRunningTurn`, `TestL3SendNowCutMarksTurn`.
- TUI (`internal/tui/app/midturn_queue_test.go`):
  `TestMidTurnCommandIsQueuedUntilTurnEnd`,
  `TestMidTurnImmediateCommandRunsAtOnce`, `TestMidTurnShellInputIsQueued`,
  `TestMidTurnQueuedCommandsRunInOrder`, `TestSendNowLeavesQueuedCommands`,
  `TestQueueViewDrawsEachPrompt`, `TestGoalSetMidTurnRows`,
  `TestSendNowCutRows`, `TestQueueSubmitMidTurn`, `TestQueuedCommandWaitsForAsyncCommand`;
  `TestClearKeepsPermissionMode` (`tui4_resume_test.go`); goldens `queued`, `queued-notice`.
- Features: `internal/server` `TestMidTurnQueueFeaturesAdvertised`.
- pty scenarios (`tests/tui/midturn_test.go`):
  `TestQueuedCommandAndShellRunAfterTurn`,
  `TestEscRunsWaitingPromptsAsOneTurn`.
- Live: `scripts/e2e-midturn-queue.sh` (sxh in tmux against the gateway).

## 6. `!` commands (owner decision 2026-12-04: as in Claude Code)

Evidence: the bundle's `processBashCommand` (B) and live runs of Claude
Code 2.1.336 with Haiku in tmux (L; the model was asked to quote the
messages it got verbatim). Capture: `captures/midturn-queue/cc-2.1.336-bang.txt`.

| # | Detail | Claude Code 2.1.336 | sxh now |
|---|---|---|---|
| B1 | Follow-up turn | `respondToBashCommands` (default on): after the command the model is queried (`shouldQuery`) unless the command was interrupted, moved to the background or aborted (B); live: `! echo IDLE-c` / `⎿ IDLE-c` / `● That one printed IDLE-c.` | `session.shell {respond: true}` (feature `shell_respond`) starts a turn with `source: "shell"`, no `user_message`, no prompt hooks; the TUI sends `respond` when advertised |
| B2 | Follow-up display | No `❯` row: the `! cmd` block, then the answer | Same (the turn has no user item) |
| B3 | What the model sees | Two user messages: `<bash-input>cmd</bash-input>` and `<bash-stdout>…</bash-stdout><bash-stderr>…</bash-stderr>`; stdout and stderr merged; success: output (trimmed) in stdout, `(Bash completed with no output)` when empty; failure: stdout empty, output (untrimmed) in stderr; no exit code (L) | Same: two text blocks of one user message (the API joins adjacent user messages); the command runs as `{ cmd\n} 2>&1`; `<bash-note>` only after a timeout or a cut |
| B4 | Input row | `! ` in `bashBorder` and the command in the text colour on `bashMessageBackgroundColor` (rgb(65,60,65) dark, ANSI black in 16 colours) (B, L) | Same band (`bashMessageBg` theme token: 236 dark, 255 light, ANSI black / bright white) |
| B5 | Output rows | `⎿` and the output; a failed command's output in the error colour; quiet success `(Bash completed with no output)`; quiet failure `(No output)`; no exit code (L) | Same |
| B6 | While running | `⎿  Running… (1s)`, footer `esc to interrupt` (L) | Same |
| B7 | Esc during the command | The command stops, its rows disappear, the command is back in the composer in `!` mode, no answer (L; B: interrupted → `shouldQuery: false`) | `session.shell_cancel` (by idempotency key); nothing is recorded, no turn; the command returns to the composer |
| B8 | `!` while a turn runs | Queued (`⎿ Queued · ctrl+x ctrl+s to send now`), runs after the turn, then answered (L) | Same |
| B9 | Several queued `!` | Each runs alone, then its answer, then the next: `! echo Q1` / `⎿ Q1` / answer / `! echo Q2` / `⎿ Q2` / answer (L, capture) | Same: a queued entry waits for the previous command's answering turn to end |
| B10 | Input typed while the command runs | Waits (the command is the running query) | A prompt typed before the answering turn starts waits in the local queue; once that turn runs it is an ordinary running turn |

Differences left after §7: none known for the cases studied; the
report texts name sxh's tools (see §7).

## 7. `!` moved to the background, large output, timeouts (feature `shell_background`)

Evidence: the bundle's `processBashCommand`, the tool-result persistence
it calls (`zBe`/`Ie`/`LG`/`uDe`, B) and live runs of Claude Code 2.1.336
(Haiku, tmux) on 2026-12-05, reading the session transcript
(`~/.claude/projects/<dir>/<session>.jsonl`, including the
`api-request-blob` rows that hold the exact model input) (L).

| # | Detail | Claude Code 2.1.336 | sxh now |
|---|---|---|---|
| G1 | Ctrl+B on a running `!` | Hint `(ctrl+b ctrl+b (twice) to run in background)` under `Running… (2s)` from 2 s (L); Ctrl+B moves it: `⎿ Command was manually backgrounded by user with ID: bj5voa26k. Output is being written to: …/tasks/bj5voa26k.output.`, footer `1 shell · ↓ to manage`, no toast (L) | `session.shell_background` (by idempotency key); same rows and report with sxh's process id and log path; the process appears in the tasks footer |
| G2 | What the model is told, and when | Nothing at once: `shouldQuery` is false when `backgroundTaskId` is set (B); the history gets `<local-command-caveat>The command below was run directly in Claude Code, …</local-command-caveat>`, `<bash-input>…`, `<bash-stdout>Command was manually backgrounded …</bash-stdout><bash-stderr></bash-stderr>` (L, api-request-blob) | Same three blocks (`no_reply` item); no answering turn |
| G3 | On completion | `● Background command "sleep 25; echo BGDONE" completed (exit code 0)`; a `<task-notification>` starts a turn and the model answers (L). The XML (bundle `qi`, `MKo`, `mat`; live: the api-request-blob of the notice turn and this agent's own notices): `<task-notification>\n<task-id>…</task-id>\n[<tool-use-id>…</tool-use-id>\n]<output-file>…</output-file>\n<status>completed\|failed</status>\n<summary>Background command "<description or command>" completed (exit code N[: note]) \| failed with exit code N</summary>\n</task-notification>`; empty fields left out (a `!` command has no tool use); the summary XML-escaped (`&amp;`, `&lt;`, `&gt;`, quotes kept) and cut past 1000 characters to 500 + `\n\n... [N characters truncated] ...\n\n` + 300; no output quoted. The model gets it inside `<system-reminder>\n[SYSTEM NOTIFICATION - NOT USER INPUT]\nThis is an automated background-task event, NOT a message from the user.\n…\n\n<task-notification>…</task-notification>\n</system-reminder>` | Same XML for every process exit notice (a `!` command moved to the background, `run_in_background` and moved `execute_shell` calls with their call id as `tool-use-id`, `process.start` with `notify_on_exit`), same frame, same exit-code notes (grep/rg/find/diff/test, `git grep`/`git diff`); the output file is sxh's process log, which `read_file`/`Read` may read. The TUI draws the summary as the `●` row (BG-29) |
| G4 | Timeout | Default 120 s; at the timeout the command is **moved to the background**, not killed: stdout = output so far + `Command did not complete within its 120s timeout and was moved to the background (ID: …). Output is being written to: … You will be notified when it completes. It is running now: do not start a second copy while it runs. If it is no longer needed, stop it with TaskStop. To check interim output, use Read on that file path.`; no answer; notice on completion (L, `! echo START; sleep 150; echo T-END`) | Same text, word for word (`background: "timeout"`, `tools.shell_timeout`, default 2 min); `TaskStop` and `Read` are aliases of `process_stop` and `read_file` (input `task_id`/`shell_id` → `process_id`, `file_path`/`offset`/`limit` → `path`/`offset`/`limit`), not listed to the model, recorded and gated as the sxh tool; with no output so far the bundle's sentence `No output had been read from it …` is added (B) |
| G5 | Timeout note | None (G4) | sxh's `<bash-note>` on a timeout or a cut is removed |
| G6 | Large successful output | Above `bashOutputMaxChars` (default 30000, UTF-16 units, B `vri`) the output is saved to `~/.claude/projects/<dir>/<session>/tool-results/<id>.txt` (whole output, 108894 bytes for `seq 1 20000`) and the model gets `<bash-stdout><persisted-output>\nOutput too large (106.3KB). Full output saved to: <path>\n\nPreview (first 2KB):\n1\n…\n527\n...\n</persisted-output></bash-stdout><bash-stderr></bash-stderr>` (L); preview = first 2000 characters cut at the last newline if past half (B `O4e`) | Same text; the file is `<shell dir>/output/<session>/<shell_id>.txt` (sxh's saved-output directory) |
| G7 | Brackets in the preview | `<a>1</a> x>y` → `<\a\>1<\/a\> x\>y`, then `The backslash after each opening angle bracket … saved file.` before `</persisted-output>` (L) | Same (ASCII and the lookalikes of Claude Code's `UV` table) |
| G8 | Large failed output | Not saved: `<bash-stdout></bash-stdout><bash-stderr>` + the first 30000 characters, cut mid-line, no note (L, `! seq 1 20000; false`) | Same |
| G9 | Display of a saved output | `⎿` with an empty first row (the text after `<persisted-output>` starts with a newline), `Output too large (45.8KB). Full output saved to: <path>`, a blank row, `Preview (first 2KB):`, the preview, `...` (L). Only the latest `!` output (`latestBashOutputUUID`) is shown whole; older ones go through `lka`: trailing white space trimmed, rows of `columns − 10` cells (a longer line cut hard, not at a word), the first 3 rows (all 4 when there are exactly 4), then dim `… +N lines`; a text over `3 × 4 × (columns − 10)` characters counts N as max(1, rows left, max(lines, length / width) − 3). Live at 120 columns: `⎿` / `Output too large (106.3KB). Full output saved to: /home/…/cdbdda82-b058-4c5a` / `-a188-…/br7lvz2g3.txt` / `… +529 lines`; ctrl+o (transcript) shows all whole (L, B) | Same rows and rule for every `!` output (internal/tui/app/shell.go `collapseOutput`, `latestUserShell`); ctrl+o (Detailed) expands |

Remaining differences (2026-12-05, after the G3/G4/G9 alignment):

- The task id and output file are sxh's (`prc_…`, the process log under
  the daemon's `procs` directory), not Claude Code's 9-character id and
  `/tmp/claude-<uid>/…/tasks/<id>.output`.
- `TaskStop` and `Read` are aliases, not tools of their own: the model
  is not offered them by name (it sees `process_stop` and `read_file`),
  a call by either name is recorded and shown as the sxh tool, `Read`
  returns plain text (no `cat -n` line numbers) and drops `pages`.
- Claude Code's other task notifications are not mirrored: the stall
  check-in (`… is still running after …, with no new output for …`), the
  interactive-prompt warning (`… appears to be waiting for interactive
  input`), the `<note>` of a deadline stop, and monitor events (sxh keeps
  its own monitor texts).
- A process killed by a signal it did not get from sxh reads `failed
  with exit code 128+N`; Claude Code's `killed` status (`was stopped`)
  needs a stop request, which starts no turn in either.
- The collapsed output does not pretty-print JSON lines first (Claude
  Code's `s$` reformats a one-line JSON object before cutting rows).

Sizes use Claude Code's formatter (`1023 bytes`, `106.3KB`, `1MB`);
saves are capped at 1 GiB (`Output exceeded the 1GB persist limit; …`).

Tests: internal/server `TestShellBackgroundByUser`,
`TestShellTimeoutMovesToBackground`, `TestShellLargeOutputPersisted`
(the persisted text is compared with the G6 capture); internal/application
`shell_output_test.go`; internal/tui/app `shell_background_test.go`
(`TestShellBlockCollapsesOlderOutput`); internal/procs
`notification_test.go`; internal/runtime/agent `tasknotice_test.go`;
internal/tools/builtin `aliases_test.go`; live
`scripts/e2e-midturn-queue.sh` (steps bang-bg, bang-large).
