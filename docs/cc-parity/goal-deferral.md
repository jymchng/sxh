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
