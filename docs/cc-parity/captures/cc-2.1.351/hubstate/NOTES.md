# Agents view: how a session is grouped (Claude Code 2.1.351 vs sxh)

Owner report, 2026-12-18: "sxh agents hub do not classify the session as
completed, etc. accurately". Probe of Claude Code 2.1.351 offline (parity
stub as `ANTHROPIC_BASE_URL`, scratch `CLAUDE_CONFIG_DIR`, `apiKeyHelper`
with a dummy key, `tmux -S`), agents view at 150x50, on 2026-12-18. Paths
are scrubbed (`/home/sxh-user1`, `host-xxxxx`).

## Files

| File | What |
| --- | --- |
| `cc-01-all.ansi` | every finished case side by side: classifier `done` with and without a result, `working`, `blocked`, unusable answer, `failed`, trailing question, permission prompt, subagent permission, AskUserQuestion, 529, 400, background Bash, background agent, wake-up |
| `cc-02-stop-armed.ansi`, `cc-03-stopped.ansi` | Ctrl+X on a working row: `stopped · ctrl+x again to remove`, then `∙ … stopped` under Completed |
| `cc-04-killed.ansi` | the worker process killed: `exit -1; respawning`, then the job respawns (`Continue from where you left off…`) |
| `cc-05-queued.ansi` | a reply while the turn runs: Working, the queued prompt as the text |
| `cc-06-esc.ansi` | Esc in a running session: Working, steady dim ✻, the prompt as the text |
| `cc-07-loop-goal-monitor.ansi` | `/loop` (✢, Working), `/goal`, a Monitor running after the turn |
| `cc-08-retry.ansi` | 529 then a reply (retry): Working with the prompt, then Needs input again |
| `jobs/*.json` | the job state files (`state.json`) of the probed jobs |
| `sxh-before-0N-*.txt/.ansi` | sxh at 7d268db4, the same three steps as tests/tui TestHubGroupsByTheJobStateLikeClaudeCode (fake provider, pty, 80x24): a turn that goes on, under Completed with its last answer; after the reply, Completed; a trailing question, under Completed |
| `sxh-after-0N-*.txt/.ansi` | sxh on worktree-agent-hubstate, the same steps: Working `waiting on the deploy`; Completed `Shipped-it-marker.`; Needs input with the question |

## Claude Code's rule

From the 2.1.337 bundle (plain JavaScript; 2.1.351 ships bytecode, the
behaviour was confirmed live):

- Group (`qs(job, terminal, workerStatus)`): worker `busy` (a turn, or
  delegated work: a `local_agent`, a non-idle `in_process_teammate`, a
  workflow; not `local_bash` or `monitor`) → Working; activity failure →
  Completed; stopped → Completed; worker `waiting` (permission prompt,
  dialog, elicitation, worker or sandbox request) → Needs input; activity
  success → Completed; `tempo == "blocked"` → Needs input; else Working.
- Activity (`Vn`): `done` → success, `failed` → failure, `stopped` →
  stopped, unless the tempo is `active`, or the job is a routine, wakes
  itself, has `session_cron` in flight or was started by `/loop` (`wLe`):
  then it stays Working.
- Glyph (`Zr`): no live worker and a terminal state → `∙`; worker busy or
  `shell` (a background shell or monitor runs) → the spinner; `/loop` →
  `✢`; else `✻`. Colour (`yr`): done 114, failed 211, stopped dim, needs
  220, working dim; the spinner takes the steady glyph's colour.
- Row text: done → `output.result` (else `detail`); blocked → `needs`;
  else `detail`; stopped → `stopped`.
- End of turn (`markTurnEnd`): the classifier (`agent_classifier`: the
  session's model, `max_tokens` 3072, no thinking, two cached system
  blocks, the `Current state: …` prompt), after the preclassifier's
  markers; two attempts, then the heuristic (working, idle, the last
  line). Background agents still running force `working`/`active`.
- Turn start (`markTurnActive`): the state stays, tempo `active`, detail
  the prompt, output cleared. Esc (`markTurnAborted`): tempo `idle`, the
  state stays. API error (`markApiFailure`): `blocked` with `<what to do>
  · <error>` as needs, or `failed` for an unknown class (a 400).

## Case table

"sxh before" is the dev branch at 7d268db4; "sxh after" is
worktree-agent-hubstate.

| Case | Claude Code 2.1.351 | sxh before | sxh after |
| --- | --- | --- | --- |
| Turn finished, classifier `done` with a result | Completed `✻` green, the result (`pong`) | Completed `✻` green, the last answer | as Claude Code |
| `done` without a result | Completed, the detail (`said hello back`) | Completed, the last answer | Completed, the detail; the last answer when the classifier gave neither |
| Classifier `working` (goes on) | Working `✻` dim, the detail (`waiting on the deploy`) | Completed, the last answer | as Claude Code |
| Classifier answer unusable | Working `✻` dim, the last line (`OK.`) | Completed, the last answer | as Claude Code |
| Classifier `blocked` / trailing question | Needs input `✻` yellow, the needs | Completed, the last answer | as Claude Code |
| Classifier `failed` | Completed `✻` red, the detail | Completed `✻` green | as Claude Code |
| Classification being asked for | Working (state still `working`, tempo `active`), the prompt | Completed | as Claude Code |
| Background Bash or Monitor running after a `done` turn | Completed, spinner in green, the result | Completed `✻` green | as Claude Code |
| Its notification starts a turn | Working spinner | Working spinner | same |
| Background subagent running after the turn | Working spinner (forced `working`) | Completed | Working, spinner |
| Teammate in a turn | Working (busy) | Completed | Working, spinner |
| Pending ScheduleWakeup / cron after a `done` turn | Working `✻` dim, the result | Completed | as Claude Code |
| `/loop` session finished | Working `✢` dim, age frozen | Completed `✢` green | as Claude Code |
| `/goal` | follows the classifier (no goal rule) | Completed | follows the classifier |
| Permission prompt | Needs input, `approve Bash: touch perm.txt` | Needs input, `waiting for approval: Bash`, chip `approval ×1` | Needs input, `approve Bash: touch perm.txt`, chip kept (owner decision §9.7 point 9) |
| Permission prompt in a subagent | parent Needs input, `approve Bash: touch sub.txt` | parent Needs input, the parent's own activity, chip `approval ×1 from a subagent` | parent Needs input, `approve Bash: touch sub.txt` |
| AskUserQuestion | Needs input, `answer: Which colour do you want? (Red · Blue)` | Needs input, `waiting for an answer` | as Claude Code |
| ExitPlanMode | Needs input, `approve plan` | `waiting for an answer` | as Claude Code |
| Stalled turn (no output) | Working until the 5-minute stream idle timeout, then Needs input `API unavailable — retry · Request timed out…` | Needs input with a `stalled` chip | Working; the timeout's API error is Needs input |
| API 529 (server error) | Needs input `✻` yellow, `API unavailable — retry · API Error: 529 Overloaded. …` | Completed `∙` red, `failed: …` | as Claude Code |
| API 400 (unknown class) | Completed `✻` red, `API Error: 400 something odd` | Completed `∙` red, `failed: …` | Completed `✻` red, the error |
| Retry (reply after an error) | Working with the prompt, then the new verdict | Working, then failed | as Claude Code |
| Esc on a running turn | Working `✻` dim, the prompt; a job that was `done` stays Completed | Completed `∙` dim, `stopped` | as Claude Code |
| Ctrl+X on a working row | `stopped · ctrl+x again to remove`, then Completed `∙` dim `stopped` | same | same (`turn.cancel {stop}`) |
| Worker or daemon killed | `exit -1; respawning`, then the job respawns and goes on | Completed `∙` dim, `interrupted` | unchanged here; matched by hubfollow (`../hubfollow/NOTES.md`) |
| Queued reply while running | Working, the queued prompt | Working, the running turn's activity | as Claude Code |
| `--bg` session before its first turn | Working (spinner, starting) | Working | same |
| `--bg` session after its first turn | as any finished turn | Completed | follows the classifier |
| Fresh session, never prompted | Needs input, `send a prompt to start` | same | same |
| Shell job (`!`) | Working / Completed `∙` | same | same |
| Completed → Working when a notification starts a turn | yes | yes | yes |
| Reply to a finished session | moves to Working at once | same | same |

## What sxh changed

- `session.overview` (feature `overview_working`): status `working`,
  `job_state`, `busy`, `background_shells`; Claude Code's needs texts;
  the newest queued prompt; a subagent's needs on its parent; the API
  error kept under `needs_input`. `turn.cancel {stop}` tells a stop from
  an interrupt (Ctrl+X also stops a session at work without a turn).
  `session.job_state` (durable, on the global feed) is recorded when the
  job state of an ended turn changes, so a hub re-reads the overview when
  the classifier answers. `docs/protocol/agents.md` §3.5.
- `jobs/<short>/state.json`: needs in Claude Code's words (`approve Bash:
  …`, `answer: …`), the API error's needs `<what to do> · <error>`, Esc
  keeps a finished state (tempo idle, detail the prompt, no output), a
  stop writes `stopped`; the classifier asks the session's model with
  `max_tokens` 3072 and no effort, two cached system blocks.
- The hub: a reply to a session at work without a turn starts a new
  turn (it is not steered); `working` under Working (steady `✻`, `✢` for `/loop`, spinner
  when busy), the spinner in green for a finished session whose
  background shell runs, a failed live session `✻` red, no stalled
  group or chip, Ctrl+X sends `stop`.

## Decisions

- Only a background session (`sxh --bg`, a hub dispatch isolated in a
  worktree: session config `background`) asks the classifier, as only
  Claude Code's background jobs have one. Other sessions (the one the hub
  came from, a dispatch into the shared workspace, an sxh option) take
  the preclassifier's markers (a trailing question still needs input)
  and are otherwise `done` with their last answer as the text.
- A turn sxh-daemon lost (a restart) read `interrupted`; Claude Code
  respawns the worker and goes on. Superseded by hubfollow
  (`../hubfollow/NOTES.md`): sxh now respawns as Claude Code does, and
  every dispatch and the session the hub came from are background
  sessions, so they ask the classifier.
- `agents.job_state_detail: false` turns the classifier off: a finished
  turn then reads `done`, not the heuristic's `working`.
