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
