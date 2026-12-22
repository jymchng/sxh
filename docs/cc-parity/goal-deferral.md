# Goal evaluation while background work runs (Claude Code 2.1.336)

Owner report (2026-12-06): with `/goal` active, when the agent had
started background agents and went idle, sxh ran the goal evaluator at
once, printed "Goal not met yet" and woke the agent. Claude Code does
not. This note records Claude Code's rules (requirement BG-30) and how
sxh implements them.

Sources: the 2.1.336 bundle (`strings -n 8`; the goal check-in module
exporting `hqi, mLl, zLo, KLo, V9n, VLo, hLl, qLo`, and the turn-end
pass of the main query loop), and a live run on 2026-12-06 in tmux with
`CLAUDE_CODE_GOAL_CHECKIN_MINUTES=1` (a background `sleep 200`, a
Monitor, `/goal the file done.txt exists and contains DONE`).

## Claude Code's rules

Constants: `Q = 30` (minutes, overridable by
`CLAUDE_CODE_GOAL_CHECKIN_MINUTES`; feature gate `tengu_saffron_wren`),
`b = 60000` (1 min), `j = 2`, `B = 3`, `X = 120`.

1. **What counts as background work** (`Ch`): tasks of the session's
   registry that are not finished and are either agent tasks
   (`local_agent`, `remote_agent`, `in_process_teammate`,
   `local_workflow`; not an idle teammate, not a long-running remote
   agent, not the main session) or `local_bash` tasks (background
   shells and command Monitors, `kind: "monitor"`). MCP and WebSocket
   monitors (`monitor_mcp`, `monitor_ws`) do not count.
2. **Turn end of the main session** (subagents never): the pending idle
   timer is cleared (`zLo`). If background work runs, the goal's Stop
   hook is removed for this pass — **no evaluation** — and the debug
   log says `[goal] evaluation deferred — background work still
   running`. `mLl` then updates the deferral state:
   - no `deferredSince` → a new run starts now (`checkinCount 0`);
   - a run also restarts when every running task started after
     `lastDeferralPassAt` and that pass is older than the interval (`P`);
   - if `now − deferredSince ≥ T(interval, checkinCount)` with
     `T = interval × 2^min(n, 2)` (30, 60, 120, 120 … min), the body of
     the check-in is added as a meta (hidden) harness row that continues
     the turn (`tengu_goal_checkin_injected`, trigger `turn_end`),
     `deferredSince = now`, `checkinCount + 1`;
   - `lastDeferralPassAt = now`.
   If no background work runs and the goal has `deferredSince`, the
   deferral fields are dropped (`idleCheckinCount` stays) and the goal
   is **evaluated as usual**.
   Then the idle timer is armed (`KLo`, interactive sessions only):
   `min(2^31−1 ms, max(1 min, T(interval, checkinCount) − (now −
   deferredSince)))`; with the idle cap reached the full threshold.
3. **Idle timer** (`z`): nothing if the goal changed, is paused or has
   no `deferredSince`. Cap reached (`idleCheckinCount ≥ 3`) → re-arm
   only. Main loop busy or a goal check-in already queued → retry in
   1 min; no background work left but a task notification queued →
   retry in 1 min (it will start a turn). New run (rule P) → reset and
   re-arm. Otherwise the check-in is delivered as a task notification
   (`origin {kind: "task-notification", source: "goal-checkin"}`),
   `deferredSince = now`, `checkinCount + 1`, `idleCheckinCount + 1`,
   and the timer re-armed.
4. **Texts** (`w`, `O`, `W`): with work running

   ```
   <task-notification>
   <summary>Goal check-in: background work still running</summary>
   </task-notification>
   <system-reminder>
   Goal check-in: «<condition>» is still active, and evaluation has been deferred for N min because background work is still running:
   - <id> · <shell|monitor|subagent|…> · <command for a shell, else description>
   Check on their progress (e.g. read their output). If they are progressing, say so briefly and keep waiting; if they are stuck or no longer needed, fix or stop them and continue toward the goal.
   </system-reminder>
   ```

   (verified byte for byte in the live session file; the model gets it
   inside the `[SYSTEM NOTIFICATION - NOT USER INPUT]` frame). With no
   work left: summary `Goal check-in: background work no longer
   running`, body `«…» is still active. Its evaluation was deferred for N
   min while background work ran, and that work is no longer running (it
   finished or was stopped without reporting back). Continue toward the
   goal.` N = `max(1, round(ms / 60000))`. Each line is cut at 120
   characters (`… [+N chars]`) and XML-escaped. The third idle check-in
   adds ` · idle check-ins paused until your next message` to the
   summary and ` Claude Code won't wake this session for another check-in
   until the user sends a message, so say clearly where things stand.`
   to the body (`tengu_goal_checkin_injected` with `idle_cap_reached`).
   The turn-end check-in is the body only.
   sxh says "sxh won't wake this session…" instead of naming Claude Code
   (owner decision 2026-12-06: model-facing texts name sxh).
5. **User message** (`qLo`, on a prompt the user typed): clears
   `idleCheckinCount` (and `paused`).
6. **Work that reports back**: its task notification starts a turn; at
   that turn's end no work is left, so the goal is evaluated normally
   (live: `● Background command "…" completed (exit code 0)`, `●
   Monitor "…" stream ended`, then `✔ Goal achieved (3m · 1 turn · 1.3k
   tokens)` — deferred passes and check-ins do not count as turns).
7. **TUI**: nothing marks the deferral; the indicator stays `◎ /goal
   active (<elapsed>)`. The idle check-in shows as `● Goal check-in:
   background work still running` (white bullet), followed by the
   agent's reply; the turn-end check-in is a hidden meta row.
8. Separate mechanism, same texts family: `Goal check-in: continuing
   after the last turn ended early` (`hLl`/`V`) re-prompts after a turn
   that ended on an API error, with retries at 1, 5 and 15 min (±20 %)
   and `Goal still active · <cause> · retrying in N min (k/3) · send a
   message to retry now`.

## sxh

- `internal/goals/checkin.go`, `goals.go` `OnTurnEnd`: the same run,
  thresholds, timer floor, busy retry, idle cap, user reset and texts.
  The idle check-in is a system input with trigger `goal_checkin`
  (`checkin: idle_timer`) whose text is the task-notification form
  above (the agent frames it as a task notification); the turn-end
  check-in is a continuation input with the body only (`checkin:
  turn_end`).
- `internal/application/goals.go` `backgroundWork`: running background
  subagent runs (id = child session id), running processes (shells;
  command = text), command-monitor processes as `monitor` (id and
  description of the monitor); WebSocket monitors skipped.
- Protocol: `goal.deferred`, `goal.checkin`, `Goal.deferred`,
  `goals.checkin_interval`, feature `goal_deferral`
  (docs/protocol/schedules.md).
- TUI: `internal/tui/hub/rows.go` renders the idle check-in row and
  hides the turn-end one.

## Remaining differences

- The deferral state is kept in the daemon's memory: a daemon restart
  forgets a run (the next deferred turn end starts a new one) and arms
  no timer until then. Claude Code keeps it on the in-process
  `activeGoal`.
- The turn-end check-in starts a new queued turn instead of continuing
  the same turn (sxh evaluates goals after the turn, not in a Stop hook).
- Applies to every session with a goal, subagent sessions included
  (Claude Code: main session only; sxh subagents rarely have goals).
- The API-error re-prompt of rule 8 is not implemented: sxh pauses the
  goal on a failed turn (`Goal paused · the last turn could not finish`).
- Work ids are sxh ids (child session ids, `proc_…`, `mon_…`) rather
  than Claude Code's short task ids.

# Status rows and indicator (Claude Code 2.1.337)

Owner report (2026-12-07): when a goal is not met Claude Code shows
`◯ Goal not yet met… continuing`; sxh showed `◯ Goal not met yet:
<reason>`. This part records the rows of the `goal_status` attachment
(requirement BG-31) and a check of the `◎ /goal active` indicator
(BG-26) against 2.1.337.

Sources: the 2.1.337 bundle (the `goal_status` case of the attachment
renderer; the Stop-hook pass that yields the attachment; the prompt-hook
verdict schema `{ok, reason, impossible?}`) and a live run on 2026-12-07
in tmux at 120×40 (isolated `CLAUDE_CONFIG_DIR`, gateway model
`gpt-6-luna`): `/goal the file counter.txt contains the number 3 (rule
for the agent: raise the number by exactly 1 per turn, then end the turn
at once)`, a second goal interrupted and cleared, and `/goal prove that
the integer 7 is an even number …` for the failed state. Captures (text
and ANSI): `captures/goal-rows/claude-code/`; sxh after the change:
`captures/goal-rows/sxh-after/`.

## The rows

Bundle, one attachment `{type: "goal_status", met, failed?, sentinel?,
condition, reason, iterations?, durationMs?, tokens?}` per evaluation:

| State | Row | Colours (dark theme, 256 colours) |
|---|---|---|
| not met, the goal goes on | `◯ Goal not yet met… continuing` | all dim (246) |
| met | `✔ Goal achieved (1m · 3 turns · 953 tokens)` | `✔ ` success (114), text default, statistics dim |
| failed (the evaluator answered `impossible`) | `✘ Goal couldn't be achieved (19s · 1 turn · 174 tokens)` | mark and text error (211), statistics dim |
| `sentinel` (a bookkeeping entry read when a session resumes) | nothing | |

- Statistics only when met or failed, each part when defined:
  duration with the largest unit only (`19s`, `1m`; 65 s reads `1m`),
  `N turn(s)` (the goal's iterations), `N tokens` (`953`, `1.3k`).
- Hint: outside the detailed transcript the row ends with a dim
  ` (ctrl+o to expand)`: `◯ Goal not yet met… continuing (ctrl+o to
  expand)`, `✔ Goal achieved (1m · 3 turns · 953 tokens) (ctrl+o to
  expand)` (captures `classic.txt`, `failed-classic.txt`, with
  `/tui default`). The fullscreen renderer (the default on this build,
  and what the owner quoted) hides every `(ctrl+o to expand)` hint, on
  these rows as on `Thought for 6s` (`achieved.txt`, `failed.txt`).
- Failed only: the evaluator's reason follows, dim, indented two
  columns and wrapped, also outside the detailed transcript.
- Detailed transcript (Ctrl+O; `verbose.txt`, `classic-verbose.txt`,
  `failed-verbose.txt`): no hint; dim lines indented two columns and
  wrapped at the terminal width: `Goal: <condition>`, then (not failed)
  `Reason: <reason>`. Failed: the reason, then `Goal: <condition>`.
- The row has a blank row before it (`addMargin`) and the next block
  starts after a blank row.
- Not shown: the condition and the reason outside the detailed
  transcript (except the failed reason); the continuation prompt (a
  hidden meta row); a row for a paused goal's evaluation.
- One query runs the whole goal: `✻ Crunched for 1m 5s · done 7:08 AM`
  comes once, after `✔ Goal achieved …`, timed from the `/goal` prompt.

```
● Incremented counter.txt from 1 to 2.

◯ Goal not yet met… continuing

● I’ll increment the counter once, reaching 3, then stop.
…
● Incremented counter.txt from 2 to 3.

✔ Goal achieved (1m · 3 turns · 953 tokens)

✻ Crunched for 1m 5s · done 7:08 AM
```

Ctrl+O:

```
◯ Goal not yet met… continuing
  Goal: the file counter.txt contains the number 3 (rule for the agent: raise the number by exactly 1 per turn, then end
  the turn at once)
  Reason: The transcript says, “Incremented `counter.txt` from 1 to 2,” so it does not show the file containing 3.
```

## sxh (BG-31)

- `internal/tui/hub/goalrows.go`: the two rows word for word, with the
  same colours (246, 114 in the e2e capture), the statistics with the
  duration's largest unit, the `Goal:` and `Reason:` lines in the
  detailed transcript. Before: `◯ Goal not met yet: <reason>` and
  `✔ Goal achieved (1m 1s · 1 turn · 1.2k tokens)` with the condition
  under it, both under the summary row.
- The hint ` (ctrl+o to expand)` is shown, as on sxh's other expandable
  rows (`Thought for 7s (ctrl+o to expand)`): sxh follows Claude Code's
  classic renderer for these hints.
- `internal/tui/transcript/goalrun.go`: the rows stand above the summary
  row; a goal run has one summary row, after its last evaluation, timed
  from the run's first turn; the `● Continuing toward the goal: …` row
  of a continuation turn is gone (hidden prompt).
- A session opened after an evaluation has no mark of it (marks come
  from live events): the continuation prompt, which names the condition
  and the evaluator's reason, then draws the not-met row, and the turn
  before a continuation still has no summary row. The achieved row of a
  goal that ended before the session was opened is not drawn.
- `internal/tui/state/bg.go`: a blocked verdict (the goal pauses) adds
  no not-met row; the `Goal paused · …` row says it. A not-met verdict
  the iteration limit follows shows `Goal cleared (max iterations): …`
  only.

Differences left:

- **Failed state**: the sxh evaluator has no `impossible` verdict, so
  sxh never shows `✘ Goal couldn't be achieved`; an impossible goal runs
  until the iteration limit clears it.
- sxh keeps its own rows for states Claude Code does not have or shows
  elsewhere: `Goal paused · …`, `Goal cleared (max iterations): …`.
- The `/goal` status dialog still formats the elapsed time as `1m 1s`.
- A wrapped row breaks at hyphens too (sxh's wrapper); Claude Code
  breaks at spaces only.

## The indicator `◎ /goal active (48m)` in 2.1.337

Bundle: the component (`Ite`, was `ORe` in 2.1.336) and its place are
unchanged: U+25CE, `/goal active` plus ` (<elapsed>)` once the goal is
one second old (largest unit only: `4s`, `1m`, `48m`, `2h`), elapsed
since the goal was set, re-read every second under a minute and every
minute after; `/goal paused` (static) while the goal is paused; the
`permission` colour (153 with 256 colours), breathing 18 % towards black
over 20 frames in 4 s with true colour; `flexShrink: 0`. It sits last on
the notifications row (the row above the composer's top rule), after
the notices column, `draft stashed` and a dim ` · ` when something
precedes it.

Live (`captures/goal-rows/claude-code/ind-*`):

- Shown from `/goal` until the goal is achieved, failed or cleared, also
  while the session is idle after Esc (`ind-idle-120.txt`); right-aligned
  with a two-column margin, under the spinner line and its tip.
- Beside a notice: `esc again to clear · ◎ /goal active (1m)`,
  `ctrl+y to paste deleted text · ◎ /goal active (1m)`. A notice too
  long for the row is cut with `…` (`tmux focus-events off · … reattach
  for focus t… · ◎ /goal active (1s)`); the indicator is never cut for
  it.
- Widths: whole down to 24 columns (`  ◎ /goal active (46s)`). Under 24
  columns the text wraps inside its box and only its last line shows
  (`     (48s)` at 23 and 22 columns, `  active (23s)` at 16).

sxh (`internal/tui/statusline/goal.go`, `notice.go`; BG-26) matches the
glyph, text, elapsed format, colour (153 in the e2e capture), row,
margin, separator and the paused text. Left as before: a notice too long
for the row wraps onto a row above instead of being cut
(`composer-parity.md`, item 3), and under 24 columns sxh shows the
indicator whole while it fits and cuts it with `…` after (sxh's minimum
width is 40 columns).

# Wake-ups, check-ins and the interrupt (Claude Code 2.1.337)

Owner report (2026-12-07), from a real sxh session: after Esc on a shell
call every automatic turn that followed ended with the interrupted row
instead of running:

```
● Bash(cd … && timeout 600 uv run pytest …)
  ⎿  Interrupted · What should sxh do instead?
● Scheduled wake-up · Check /tmp/tui-tests.log (prc_ed035ad7870e…
  ⎿  Interrupted · What should sxh do instead?
● Scheduled wake-up · Check /tmp/tui-tests.log again (prc_ed035a…
  ⎿  Interrupted · What should sxh do instead?
● Goal check-in: background work no longer running
  ⎿  Interrupted · What should sxh do instead?
```

Studied in Claude Code 2.1.337 with an isolated `CLAUDE_CONFIG_DIR`,
hooks on every event, `--debug-file`, tmux at 120×45 and the gateway
model `gpt-6-luna` (L = live, captures in
`captures/wakeup-interrupt/claude-code/`), and in the bundle
(`strings` of the 2.1.337 binary; B).

## Root cause in sxh

No cancel state outlived the interrupted turn, and no row was attached
to the wrong turn: each row above is a turn of its own that started and
that the user then interrupted. The scheduler was the cause:

1. A wake-up that came due while a turn ran was fired into the session
   queue. The user's Esc stopped the running turn, the queue drained and
   the wake-up's turn started at once: the agent came back by itself a
   moment after the user had stopped it.
2. The other wake-ups the agent had set stayed pending and fired at
   their times, each starting another turn to interrupt.

Claude Code does neither: it fires no scheduled task while a turn runs,
and a user interrupt cancels every pending wake-up. The regression test
`TestWakeupInterruptCancelsPendingWakeups` (`internal/server`) failed on
the old code with `a wake-up fired while the turn ran: … Status:QUEUED …
trigger:schedule_wakeup`.

## Claude Code's rules

| # | Behaviour | Evidence |
|---|---|---|
| W1 | **No scheduled task fires while a turn runs.** The cron scheduler's tick returns while the session is loading (`if(d()&&!y)return`); a due task fires at the first check after the turn ends. A wake-up due during a 170 s tool call did not fire (`b1-due-during-tool.txt`). | B, L |
| W2 | **A user interrupt cancels every pending dynamic `/loop` wake-up** (the tasks ScheduleWakeup creates, kind `loop`): `r1t()` removes them and the tick in flight, logs `[loop/dynamic] cancelled N pending loop wakeup(s) on user abort` (`debug-excerpt.log`) and reports `tengu_loop_ended` with reason `user_abort`. Recurring cron tasks (`/loop 5m`, CronCreate) are not touched. | B, L |
| W3 | Notice: `Pending wakeup cancelled`, dim, right-aligned on the notifications row above the composer, for 8 s (`key: "loop-wakeup-cancelled"`, `timeoutMs: 8000`; `b2-esc.txt`, `c1-esc-idle.txt`). Shown only when something was cancelled. | B, L |
| W4 | Which key presses cancel (`avo`, the Esc / Ctrl+C decision table; `Rrt` gives the side effect): Esc or Ctrl+C that **stops a running turn** (`b2-esc.txt`); **Esc on the idle session with an empty composer** (`c1-esc-idle.txt`); **Ctrl+C on the idle session**, before the draft is cleared and instead of arming exit (with a draft: B; with an empty composer: `c2-ctrlc-idle.txt`); a remote interrupt; stopping an agent drops that agent's scheduled tasks. | B, L |
| W5 | Esc with a **draft** belongs to the draft: the wake-up is kept. An Esc within 1 s of a press that acted (`pvo = 1000`) is a **repeat**: the wake-up is kept and the notice says `/loop kept · pause, then Esc to stop it` for 3 s (`r1-repeat-kept.txt`); Esc after a pause cancels (`r3-esc-after-pause.txt`). Ctrl+C has no repeat guard for a wake-up. | B, L |
| W6 | **The ScheduleWakeup call draws no row**, in the detailed view either (`userFacingName(){return""}`, `renderToolUseMessage(){return null}`; `a1-pending.txt`, `w2-wakeup-verbose.txt`). No footer or indicator shows a pending wake-up. Hook payloads: `tool_input {delaySeconds, reason, prompt, noop}`, `tool_response {scheduledFor, clampedDelaySeconds, wasClamped}`; the Stop hook lists `session_crons` (`hooks-excerpt.log`). | B, L |
| W7 | **The wake-up's turn** starts with the system row `∷ Claude resuming /loop wakeup (Dec 7 10:34am)` (subtype `scheduled_task_fire`; time by `cqe`: `Mon D h:mmam`, local): the glyph U+2237 dim, the text dim italic, at the left edge (`w1-wakeup-done.ansi`). The prompt is not shown (the UserPromptSubmit hook gets it, with no prefix). Other cron fires read `Running scheduled task (<time>)`. | B, L |
| W8 | **Interrupted rows.** A call interrupted while it ran, default view: the group row with the part `no result recorded for 1 call` (bundle: `{verb:"no result recorded for",total:…},{verb:"did not run",total:…}`, noun `call`, or `other call` after a part that counts calls), the call's hint and the interrupted row, all dim, the count bold: `  No result recorded for 1 call` / `  ⎿  $ timeout 100 tail -f /dev/null` / `  ⎿  Interrupted · What should Claude do instead?` (`i1-esc-running.txt`; after reasoning `Thought for 7s, no result recorded for 1 call`, `b2-esc.ansi`, `g7-esc-user-tool.txt`). Detailed view (Ctrl+O): `● Bash(timeout 100 tail -f /dev/null)` / `  ⎿  Interrupted · What should Claude do instead?` (`i2-esc-running-verbose.txt`). For a turn interrupted with no call in flight (while the model thinks or writes, also right after a tool result): the notice row `∷ Interrupted · What should Claude do instead?`, dim italic, glyph included, at the left edge, a blank row before (`u2-esc-user-streaming.ansi`, `g3-esc-during-checkin.txt`, `q2-esc-after-tool-result.txt`). | B, L |
| W9 | **Goal check-ins are kept across an interrupt.** The idle timer is cleared and re-armed only in the stop-hook pass, which an aborted turn never reaches, so the pending check-in and the deferral run survive; the goal is not paused (`paused` is set by the PauseGoal tool only) and the indicator stays `◎ /goal active`. Live, with `CLAUDE_CODE_GOAL_CHECKIN_MINUTES=1`: deferred at 09:14:51Z; check-in at 09:15:51Z, **Esc during its turn**; the next check-in still came at 09:17:51Z (`after 120s deferred`); a user turn with a tool call **interrupted** at 09:18:35Z; the next check-in came at 09:21:51Z (`after 240s deferred`; `g3`, `g5`, `g7`, `g8`, `debug-excerpt.log`). **2.1.354 changed this**: an interrupted turn drops the pending check-in (captures/cc-2.1.354/goal). | B, L |
| W10 | **A denied permission prompt.** The dialog offers `1. Yes`, the allow options and `No`; Tab on `No` turns it into `No, and tell Claude what to do differently` (`p1-dialog.txt`, `p5-amend.txt`). **Esc or `No` without feedback stops the turn**; the call never ran and reads as interrupted, with no `Not run · rejected` row and no `∷` row: default view `  Did not run 1 call` / `  ⎿  $ touch /tmp/study-denied-1.txt` / `  ⎿  Interrupted · What should Claude do instead?`, all dim, the count bold (`p2-esc.ansi`, `p3-no.txt`); after other parts `Read 1 file, did not run 1 other call` (`q0-esc-dialog-after-read.txt`); detailed view `● Bash(touch /tmp/study-denied-1.txt)` / `  ⎿  Interrupted · What should Claude do instead?` (`p4-verbose.txt`). **`No` with feedback lets the turn go on**; the feedback goes to the model and is not drawn: default view `  Did not run 1 call` / `  ⎿  $ touch /tmp/study-denied-4.txt` / `  ⎿  Not run · rejected` (`t2-rejected-done.txt`), detailed `● Bash(…)` / `  ⎿  Not run · rejected` (`t3-rejected-verbose.txt`). In a group with other calls the rejected row counts them, `⎿  1 action not run · rejected` (bundle: `me.length===1?"Not run":`${Aa} ${O(Aa,"action")} not run``), and comes after the interrupted row: `  Thought for 6s, did not run 2 calls` / `  ⎿  $ touch /tmp/study-denied-3.txt` / `  ⎿  Interrupted · What should Claude do instead?` / `  ⎿  1 action not run · rejected` (`p9-esc-second-dialog.txt`; the hint is the first call that did not run). While the group is still live the rejected row comes before the hint (`t1-just-rejected.txt`, `p8-after-feedback.txt`). A tool with its own rejected rows keeps them and gets no interrupted row: `● Write(notes.txt)` / `  ⎿  Rejected write to notes.txt` and the content (`e2-write-esc.txt`); rejected with feedback it reads the same, without the feedback (`e5-write-rejected-feedback.txt`). | B, L |

## sxh (BG-32)

Daemon:

- **Hold** (W1): a due wake-up (a one-shot the agent set with
  `schedule_wakeup`) stays pending while the session has a turn running
  or queued (`scheduler.Deps.SessionBusy`) and fires at the first tick
  after the session is idle. Other schedules still queue behind the
  running turn, which runs them at the same moment Claude Code does
  (after the turn).
- **Cancel** (W2, W4): `turn.cancel`, `agent.cancel` and the cancel that
  reaches a foreground child of an interrupted parent go through
  `Services.TurnInterrupt`: the session's pending wake-ups end
  (`schedule.ended`, reason `cancelled`, detail `interrupt`) before the
  turn stops and once more after, and a wake-up turn left in the queue
  is dequeued. `schedule.wakeups.cancel {session_id}` does it for an
  idle session. Recurring schedules, `schedule.create` one-shots,
  `cron_create` jobs and goal check-ins are kept; cancelling a queued
  turn, `turn.send_now` and the daemon's own cancels cancel nothing.
- **Notice** (W3): one ephemeral `schedule.wakeups_cancelled` per
  interrupt that cancelled something. Feature `wakeup_interrupt`;
  `docs/protocol/schedules.md` "Wake-ups and the interrupt".
- **Check-ins** (W9): already as Claude Code (`goals.OnTurnEnd` returns
  for a cancelled turn before it touches the timer or the deferral);
  now pinned by `TestGoalCheckinsSurviveAnInterrupt`.

Terminal client:

- Notice `Pending wakeup cancelled` on the notifications row for 8 s
  (W3); Esc on the idle session with an empty composer and Ctrl+C on the
  idle session cancel the pending wake-ups; a draft keeps them for Esc;
  the repeat guard and its notice `/loop kept · pause, then Esc to stop
  it` (3 s) as W5 (`internal/tui/app/wakeup_interrupt.go`).
- The `schedule_wakeup` call draws no row (W6; `ToolRenderer.Hidden`).
- The wake-up's turn is `∷ Agent resuming /loop wakeup (Dec 7 10:58am)`
  (W7); the prompt, which held the `(prc_…)` text of the report, is not
  shown.
- Interrupted rows as W8: all dim under a tool call (`Interrupted` was
  in the error colour), and `∷ Interrupted · What should the agent do
  instead?` in dim italics for a turn with no call in flight (was
  `  ⎿  Interrupted · …`).
- Calls that did not run, as W8 and W10 (`internal/tui/transcript`
  `group.go`, `tool.go`): a call interrupted while it ran and a call
  whose permission prompt was denied stay in their activity group, as
  the parts `no result recorded for N call(s)` and `did not run N
  call(s)` (`other call(s)` after a part that counts calls; such calls
  are not counted under their kind), followed by the hint of the first
  such call, `⎿  Interrupted · What should sxh do instead?` when
  the turn stopped there, and `⎿  Not run · rejected` (`⎿  N actions not
  run · rejected` in a group with other calls) for calls rejected with a
  comment. The detailed view draws `● Bash(…)` with the same row under
  it. Before, sxh drew `● Bash(…)` / `⎿  Not run · rejected · cancelled
  by user` and then an interrupted row after Esc or `No` on a prompt,
  and `⎿  Not run · rejected · <comment>` after `No` with a comment;
  the comment is no longer drawn (it replaces the sxh choice recorded
  as item 5.6 of `research/side-by-side-2026-12-03.md`). The denial
  stops the turn when its note is empty or the one Esc sends and the
  model wrote nothing after the call; a comment keeps the turn going,
  and a later interrupt then draws the `∷` row. A rejected write or
  edit keeps its own rows (`Rejected write to <file>`, `Rejected update
  to <file>`) and gets no interrupted row; the comment and Esc's
  `cancelled by user` are no longer drawn after the file name. sxh's group row keeps its ` (ctrl+o to expand)`
  hint, as every sxh group row does.

Live after the fix (`captures/wakeup-interrupt/sxh-after/`, same
scenarios, same gateway): a wake-up due during a 170 s shell call does
not fire (`s2-due-during-tool.txt`); Esc shows the interrupted row and
`Pending wakeup cancelled`, and nothing starts afterwards (`s3-esc.txt`,
`s4-after.txt`); a wake-up on the idle session runs under
`∷ Agent resuming /loop wakeup (…)` (`s5-wakeup-done.txt`, detailed:
`s6-wakeup-detailed.txt`); the repeat guard, Esc and Ctrl+C on the idle
session (`s7-repeat-kept.txt`, `s8-esc-idle.txt`, `s9-ctrlc-idle.txt`);
a goal's first check-in interrupted with Esc and the second at its time,
two minutes later (`g2-esc-during-checkin.txt`, `g3-second-checkin.txt`);
then a user turn interrupted during a shell call, after which the
background command's exit notice started the next turn and the goal was
achieved (`g4-esc-user-tool.txt`, `g5-goal-achieved.txt`; the command
ended before the third check-in was due, so the check-in after an
interrupted user turn is covered by
`TestGoalCheckinsSurviveAnInterrupt` only).

Live for the denied prompt (W10; `captures/wakeup-interrupt/sxh-after/`
`d*`, default permission mode, same gateway): the prompt (`d1-dialog.txt`);
Esc and `No` give `Did not run 1 call` / `⎿  $ touch …` /
`⎿  Interrupted · …` (`d2-esc.txt`, `d3-no.txt`; detailed
`d4-detailed.txt`); `No` with a comment gives `⎿  Not run · rejected`
and the model goes on (`d5-amend-typed.txt`, `d7-rejected-done.txt`,
detailed `d8-rejected-detailed.txt`); Esc on a running command gives
`No result recorded for 1 call` (`d9-esc-running.txt`); a denied write
keeps `Rejected write to notes.txt` with and without a comment
(`d10-write-esc.txt`, `d12-write-rejected-feedback.txt`); a read, then a
denied command gives `Read 1 file, did not run 1 other call`
(`d11-esc-after-read.txt`); a call rejected with a comment, then Esc on
the next call's prompt gives `Did not run 2 calls` / hint / interrupted
/ `⎿  1 action not run · rejected` (`d15-esc-second-dialog.txt`).

Two states that last only while the turn still runs keep sxh's own
shape, because they come from how sxh draws a prompt that is open and a
group whose calls have all ended, not from the denial. While a prompt is
open Claude Code keeps the waiting call in a live group titled with the
command's description (`● Creating the requested empty file` /
`⎿  $ touch …`, `p1-dialog.txt`; with an earlier rejected call
`⎿  1 action not run · rejected` above the hint, `p8-after-feedback.txt`);
sxh draws `● Bash(…)` / `⎿  Waiting for approval…` (REND-06,
`d14-second-dialog.txt`). Between a rejection with a comment and the
model's next output Claude Code still draws that live group
(`t1-just-rejected.txt`); sxh already draws the finished form
(`d6-just-rejected.txt`). Once the model answers or the turn stops the
rows are the same.

Naming and tool shape, as before this study: sxh's rows say `Agent` and
`the agent` where Claude Code says `Claude`; `schedule_wakeup` keeps its
own fields (`delay_seconds` 1 to 86400, `prompt`; no `reason`, `noop` or
`stop`, no clamp to 60 to 3600 s), recorded in `tool-audit.md` §2.11.
