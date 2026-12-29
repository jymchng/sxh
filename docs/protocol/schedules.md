# Protocol: schedules (`/loop`), wake-ups and goals (`/goal`)

Area BE-E1. Schedules and goals are durable session state owned by the
daemon: they fire and evaluate with no client attached and survive a
daemon restart (except a `CronCreate` job made without `durable`, which
is session-only as in Claude Code and ends with the restart).

Feature strings (`runtime.capabilities.features`):

| Feature | Meaning |
|---|---|
| `goal_tools` | the `SetGoal`, `GetGoal` and `PauseGoal` tools (setting `modelProposedGoals`) |
| `schedules` | `schedule.*` methods and events (recurring and one-shot turns) |
| `ScheduleWakeup` | the `ScheduleWakeup` agent tool (self-paced loop) |
| `cron_tools` | the `CronCreate`, `CronList` and `CronDelete` agent tools |
| `wakeup_interrupt` | a due wake-up waits for the idle session; `turn.cancel` and `schedule.wakeups.cancel` cancel the session's pending wake-ups (`end_reason: "cancelled"`, ephemeral `schedule.wakeups_cancelled`) |
| `goals` | `session.goal.*` methods and `goal.*` events |
| `goal_pause` | a goal blocked on the user pauses (`paused*` fields, `goal.paused`, `goal.resumed`) |
| `goal_deferral` | the evaluation waits while background work runs, with goal check-ins (`deferred` field, `goal.deferred`, `goal.checkin`, trigger `goal_checkin`) |
| `goal_reprompt` | a turn that ended early (API error, failed goal check) is re-prompted after 1, 5 and 15 minutes (`goal.retry`, `goal.reprompt`), pauses or clears by cause |
| `goal_impossible` | the evaluator's `impossible` verdict clears the goal (`goal.cleared {reason: "impossible"}`) |
| `goal_unfinished` | a goal only its own limit ended is `goal.achieved {unfinished: true}`; checks that keep finding the goal unmet pause it (`goal.paused {cause: "goal_check_capped"}`) |
| `cron_jitter` | jobs of the cron tools have 8-character ids and run with Claude Code's per-job offset |
| `cron_disable` | `CLAUDE_CODE_DISABLE_CRON` turns a session's scheduled tasks off |
| `schedule_move` | `schedule.move` hands a live schedule to another session with its id, so a `/loop` job keeps its cron jitter across `/clear` |

## Schedules

`Schedule`:

```
{
  id: "sch_…", session_id, prompt,
  kind: "recurring" | "once",
  interval_ms?, cron?,          // recurring: exactly one of them
  next_run_at?,                 // absent once ended (or while a one-shot is firing)
  enabled,
  created_by: "user" | "agent" | "agent_durable",   // "agent" with a cron: a session-only CronCreate job, ended (cancelled) when the daemon restarts; "agent_durable": CronCreate with durable: true
  expires_at?,                  // recurring only; default created_at + 30 days
  max_runs?,                    // 0/absent = unlimited; a one-shot has 1
  run_count, skipped_count?,
  last_run_at?, last_turn_id?,
  end_reason?: "completed" | "expired" | "failed" | "missed" | "cancelled",
  end_detail?,
  created_at, updated_at, ended_at?
}
```

A schedule is **live** while `end_reason` is absent. `completed`:
`max_runs` reached (a one-shot fired). `expired`: `expires_at` passed.
`failed`: the session could not take the input (archived, paused).
`missed`: a one-shot wake-up came due while the daemon was down.
`cancelled`: a pending wake-up the user's interrupt cancelled
(`end_detail: "interrupt"`; see [Wake-ups and the interrupt](#wake-ups-and-the-interrupt)).

### Methods

| Method | Params | Result | Role |
|---|---|---|---|
| `schedule.create` | `{session_id, prompt, interval_ms? \| cron? \| delay_ms?, expires_at?, max_runs?, run_now?}` | `Schedule` | controller (`session_id`) |
| `schedule.list` | `{session_id?, include_ended?}` | `{schedules: [Schedule]}` oldest first | read |
| `schedule.get` | `{schedule_id}` | `Schedule` | read |
| `schedule.update` | `{schedule_id, enabled?, prompt?}` | `Schedule` | controller (session of `schedule_id`) |
| `schedule.delete` | `{schedule_id}` | `{deleted: true, schedule: Schedule}` | controller (session of `schedule_id`) |
| `schedule.wakeups.cancel` | `{session_id}` | `{cancelled: N, schedules: [Schedule], turn_ids?: [id]}` | controller (`session_id`) |
| `schedule.move` | `{schedule_id, session_id}` | `Schedule` | controller of `session_id` and of the schedule's session |

- `schedule.create` takes exactly one of `interval_ms` (≥ 10 000,
  `schedules.min_interval`; ≤ one year), `cron` (five fields `m h dom mon
  dow` with `*`, lists, ranges, steps, month/day names and the macros
  `@hourly @daily @midnight @weekly @monthly @yearly @annually`,
  evaluated in the daemon's local time zone; when both day fields are
  restricted either may match) and `delay_ms` (a one-shot, ≤ 24 h,
  `schedules.max_wakeup`). `expires_at` (RFC 3339) and `run_now` apply
  to recurring schedules only. Limit: 50 live schedules per session
  (-32002).
- **`run_now: true`** (what `/loop` uses) fires the first run **during
  the call**: the result's `last_turn_id` is the turn it started (or
  queued behind the running turn), `run_count` is 1 and `next_run_at` is
  one interval later.
- `schedule.update`: `enabled: false` pauses, `true` resumes; runs
  missed while paused are not made up (the next run is computed from
  now). Updating an ended schedule → -32002.
- **`schedule.move`** (feature `schedule_move`) hands a live schedule to
  the session `session_id` unchanged: same id, author (`created_by`),
  timing, run count, expiry and pause, so a job of the cron tools keeps
  its jitter. The old session gets `schedule.deleted` with `moved_to`,
  the new one `schedule.created` with `moved_from`. The TUI's `/clear`
  moves the loops of the old session this way (Claude Code's loops are
  process state and survive `/clear`); an ended schedule → -32002, the
  limit of the new session → -32002.
- `schedule.list` hides ended schedules unless `include_ended: true`;
  ended schedules are pruned 24 h after they end.

Errors: -32001 unknown id, -32602 invalid params (several or no timing
fields, bad cron, interval too short, `expires_at` in the past), -32002
conflict (limit, ended), -32004 denied (role).

### Firing

A scheduler goroutine checks due schedules every second
(`schedules.tick`). A due schedule is claimed with a compare-and-swap on
its row, so each due time fires at most once, then its prompt is
submitted to the session queue: the turn starts at once when the
session is idle and is queued behind a running turn. Turns carry
`source: "schedule"` and `metadata: {trigger: "schedule" | "ScheduleWakeup",
schedule_id}`; the input is the schedule's prompt as it is, an agent
wake-up's too (before 0.1.118 it was prefixed with
`[scheduled wake-up you set earlier] `).

- A **wake-up** is due at a whole minute: the one after the delay asked
  for, or an earlier one that still finds the prompt cache warm (Claude
  Code 2.1.354).
- A **wake-up** (a one-shot the agent set with `ScheduleWakeup`) that
  comes due while the session has a turn running or queued is **held**:
  it stays pending (live, `next_run_at` in the past) and fires at the
  first tick after the session is idle. Claude Code fires no scheduled
  task while a turn runs. Other schedules are queued behind the running
  turn as described above.
- If the schedule's previous turn is still **queued** at its next due
  time, that run is skipped (`skipped_count`) instead of piling up.
- Runs missed while the daemon was down are **not** made up and **not**
  fired at startup (a restart never starts a model turn): a recurring
  schedule continues at its next future due time (`skipped_count` + 1);
  a one-shot that came due ends with `missed` and the agent gets a held
  notice with its next user-initiated turn (see
  [processes.md](processes.md#notices-never-a-turn)).
- Archiving a session deletes its schedules.

### Wake-ups and the interrupt

As Claude Code 2.1.337 (`docs/cc-parity/goal-deferral.md`, "Wake-ups,
check-ins and the interrupt"), the user's interrupt cancels the pending
wake-ups of the session, so the agent does not come back by itself after
the user stopped it:

- **`turn.cancel`** (and `agent.cancel`, and the cancel that cascades
  from an interrupted parent to its foreground children) ends every
  pending wake-up of the turn's session before the turn stops, and once
  more after the stop was requested (for a wake-up the turn was setting
  meanwhile). A wake-up turn that had fired and still waits in the queue
  is dequeued (`turn.cancelled`, error `dequeued`).
  Cancelling a turn that only waits in the queue interrupts nothing and
  keeps the wake-ups.
- **`schedule.wakeups.cancel {session_id}`** does the same for a session
  with no running turn (Esc or Ctrl+C in the terminal client). The
  result lists the wake-ups that ended; `cancelled: 0` when none was
  pending.
- Each cancelled wake-up emits `schedule.ended {reason: "cancelled",
  detail: "interrupt"}`. When anything was cancelled the session's
  subscribers get one ephemeral **`schedule.wakeups_cancelled`**
  `{session_id, cancelled, schedule_ids?, turn_ids?, reason: "interrupt"}`
  (the client's notice `Pending wakeup cancelled`).
- Kept: recurring schedules (`/loop <interval>`, `CronCreate`),
  one-shots created with `schedule.create`, and goal check-ins. Turns
  the daemon cancels for its own reasons (`turn.send_now`, a parent
  that stops waiting for a child) cancel no wake-up.

### Events (durable, except `schedule.wakeups_cancelled`)

| Event | Payload |
|---|---|
| `schedule.created` | `{schedule_id, session_id, schedule: Schedule}` |
| `schedule.updated` | `{schedule_id, session_id, changed: {enabled?, prompt?, skipped_count?}, next_run_at?, reason?}` (`skipped_count` with `reason`: a run that came due while the daemon was down was skipped) |
| `schedule.deleted` | `{schedule_id, session_id}` |
| `schedule.fired` | `{schedule_id, session_id, turn_id, run_count, next_run_at?}` |
| `schedule.ended` | `{schedule_id, session_id, reason, run_count, detail?}` |
| `schedule.wakeups_cancelled` (ephemeral) | `{session_id, cancelled, schedule_ids?, turn_ids?, reason: "interrupt"}` |

Jobs that come due together (one tick of the scheduler, or the runs
that wait behind a turn) start as one turn, as in Claude Code 2.1.358:
the turn of the first job takes the others, each a `user_message` item
`{text, delivered: "turn_start", source: "schedule", kind: "scheduled",
schedule_id, queued_turn_id}` after its own prompt, and their turns end
CANCELLED with the error `delivered_mid_turn` (`turn.queued_delivered`).
Every job still has its `schedule.fired` with its own `turn_id`. A
wake-up (`ScheduleWakeup`) never joins.

### Agent tool `ScheduleWakeup`

`{delaySeconds: number, reason: string, prompt: string}` or `{stop:
true}` (Claude Code's schema; `delay_seconds` of sxh 0.1.34 is still
accepted; effects: agent) creates a one-shot schedule (`created_by:
"agent"`) for the calling session: after the delay, clamped to 60 … 3600
seconds, `prompt` comes back to the agent as a turn. This is the
self-paced loop: the agent decides when it runs next. A new wake-up
replaces the session's pending one; `stop: true` cancels it. The
result names the schedule id and the due time. Refusals (`IsError`):

- a delay under 1200 seconds while the calling session has running
  **background subagents** (`data.reason: "background_agents_running"`,
  `data.running: N`): each child's completion notification starts the
  next turn by itself, so a wake-up to check on them only adds turns;
- a call from a subagent or a teammate (`data.reason:
  "not_main_conversation"`, Claude Code 2.1.347): only the main
  conversation schedules a wake-up;
- a session whose scheduled tasks are off (`data.reason:
  "scheduled_tasks_off"`, see `CLAUDE_CODE_DISABLE_CRON` below).

A pending wake-up is cancelled by the user's interrupt and held while a
turn runs (above).

The result data carries Claude Code's output fields next to sxh's own:
`scheduledFor` (when it fires, Unix milliseconds), `clampedDelaySeconds`
(the delay in use) and `wasClamped` (the requested delay was outside
60 … 3600 seconds); a `stop: true` call answers `scheduledFor: 0,
clampedDelaySeconds: 0, wasClamped: false, stopped: true,
cancelledWakeups: N`. sxh's keys stay: `schedule_id`, `next_run_at`,
`clamped_delay_seconds`, `was_clamped`, `stopped`, `cancelled_wakeups`.

### Agent tools `CronCreate`, `CronList`, `CronDelete` (BG-22)

Claude Code's CronCreate, CronList and CronDelete over the same
schedules, for the calling session only (a subagent's calls act on its
main conversation's jobs; a teammate has its own). These are the only recurring-schedule agent
tools; the description tells the model never to use them to wait for
subagents it started. Feature string: `cron_tools`.

- `CronCreate {cron: string, prompt: string, recurring?: bool = true,
  durable?: bool = false}` (effects: agent). Without `durable` the job
  is session-only, as in Claude Code: it ends (`cancelled`) when the
  daemon restarts (`created_by: "agent"`; `"agent_durable"` with it). `cron` is a 5-field expression in the daemon's local
  time zone. A recurring job fires on every match until deleted or
  expired (`schedules.default_expiry`, 30 days); `recurring: false`
  fires once at the next match (`max_runs: 1`) and then ends. Result:
  `Scheduled recurring job <id> (<when>). Next run: <time>.
  Session-only (not kept across a restart, dies when sxh-daemon exits).
  Auto-expires after 30 days. Use CronDelete to cancel sooner.`
  (`Persisted by sxh-daemon (survives restarts)` for a durable job) or `Scheduled one-shot task <id> (...) ... It will fire
  once then auto-delete.`; data `{id, cron, human_schedule, recurring,
  durable, next_run_at?, expires_at?}`. Errors use Claude Code's
  words: `Invalid cron expression '<c>'. Expected 5 fields: M H DoM Mon
  DoW.`, `Cron expression '<c>' does not match any calendar date in the
  next year.`, `Too many scheduled jobs (max N). Cancel one first.`
- `CronList {}` (effects: read) lists the session's live schedules
  (cron jobs, `/loop` intervals and wake-ups): `<id> — <when>
  (recurring|one-shot), next run <time>: <prompt>` per line (with
  `[session-only]` or `[paused]` after the kind), or `No
  scheduled jobs.`; data `{jobs: [{id, human_schedule, recurring, prompt,
  enabled, durable, next_run_at?}]}`.
- `CronDelete {id}` (effects: agent) deletes one of the session's
  schedules: `Cancelled job <id>.`, or `No scheduled job with id '<id>'`.

A job of the cron tools has Claude Code's id: 8 hexadecimal characters
(other schedules keep `sch_…`). Its run times carry Claude Code
2.1.337's per-job offset, a fixed fraction taken from the id (its first
8 hexadecimal characters over 2^32), feature string `cron_jitter`:

- a recurring job runs up to half of its period late, at most 30
  minutes (hourly with fraction 0.5: 15 minutes past the match);
- a job that runs every 5 minutes (`*/5 * * * *`) runs 15 seconds
  before the period ends, counted from its last run (4 minutes 45
  seconds apart), which keeps a 5-minute prompt cache warm;
- a one-shot job whose match is on minute :00 or :30 runs up to 90
  seconds early (never before its creation); other one-shots are exact.

`next_run_at` (and Claude Code's `nextFireAt`, Unix milliseconds, in the
tools' data, with `humanSchedule` and, for a recurring job, `maxAgeMs`)
is the shifted time; the tools' texts give it to the nearest minute.
`/loop` makes its job with `CronCreate`, so a loop is shifted too.
Schedules a client makes with `schedule.create` run at their exact
times.

A recurring job of the cron tools that reached its age limit
(`schedules.default_expiry`) runs one last time at its next due time
and ends then (`schedule.ended {reason: "expired", detail: "last
run"}`); after the prompt the session gets Claude Code's note
`Recurring job <id> (cron <cron>) has had its last run, just now, and is
deleted: a recurring job ends <age> after it is created. Tell the user
that it has ended, and that they can ask you to create it again. Do not
create it again unless they ask.` Other schedules end at their expiry
without a run.

With `CLAUDE_CODE_DISABLE_CRON` (alias `SXH_DISABLE_CRON`) set to a true
value in the session's environment (the `env` of its settings, then the
daemon's), scheduled tasks are off for that session (feature string
`cron_disable`): `CronCreate` is not offered; `CronList` and
`CronDelete` are offered only while the session has a schedule;
`CronList` starts with `Scheduled tasks are turned off in this session,
so these jobs will not run here. CronDelete can remove them.` and names
no next run; no schedule or wake-up of the session fires (they stay,
and fire again once the variable is gone).

`<when>` is Claude Code's wording (`Every minute`, `Every 5 minutes`,
`Every hour at :15`, `Every day at 9:00 AM`, `Weekdays at 9:00 AM`,
`Every Monday at 9:00 AM`; other expressions as written). The TUI shows
the calls as `CronCreate(<cron>: <prompt>)` with `⎿ Scheduled <id>
(<when>, next run <time>)`, `CronList` and `CronDelete(<id>)` with
`⎿ Cancelled <id>`.

## Goals

`Goal` (at most one per session):

```
{
  session_id, condition,
  max_iterations,        // continuation cap; 0 = no limit (default goals.max_iterations, itself 0)
  iterations,            // continuation turns sent so far
  evaluations,           // evaluator calls so far
  set_by?, last_reason?, pending_turn_id?,
  set_at, updated_at,
  paused?, paused_at?, paused_reason?   // while blocked on the user (goal_pause)
  deferred?: {           // while the evaluation is deferred (goal_deferral)
    since,               // start of the current deferral period (run start or last check-in)
    checkins,            // check-ins of the current run
    idle_checkins,       // idle check-ins since the user's last message (at most 3)
    next_checkin_at?     // when the idle timer fires next
  }
}
```

### Methods

| Method | Params | Result | Role |
|---|---|---|---|
| `session.goal.set` | `{session_id, condition, max_iterations?}` | `Goal` (+ `turn_id`) | controller (`session_id`) |
| `session.goal.get` | `{session_id}` | `{goal: Goal \| null}` | read |
| `session.goal.clear` | `{session_id}` | `{cleared: bool}` | controller (`session_id`) |

- `session.goal.set` stores the goal (replacing an existing one) and
  **starts a turn at once** (`turn_id` in the result; queued if the
  session is busy), `source: "system"`, `metadata.trigger:
  "goal_start"`, `metadata.goal_condition: <condition>`. Its input is
  Claude Code 2.1.351's, three text blocks in one user message
  (`metadata.input_blocks`): the command
  `<command-name>/goal</command-name>\n            <command-message>goal</command-message>\n            <command-args><condition></command-args>\n`,
  its output `<local-command-stdout>Goal set: <condition></local-command-stdout>\n`,
  and the note `A session-scoped Stop hook is now active with condition:
  "<condition>". Briefly acknowledge the goal, then immediately start (or
  continue) working toward it — …`. Sessions written before 2026-12-17
  hold the older input `Work toward this goal and stop when it is met:
  <condition> …`. Conditions are 1 … 8,000 characters (UTF-16 units, as
  Claude Code 2.1.354 counts them).

### Evaluation loop

After every **completed** turn of a session with a goal (whatever
started the turn) that ends with no background work running (see
below), the daemon asks the evaluator model whether the
condition holds, judging only from the conversation (tool results
count, the agent's claims do not). The check is Claude Code 2.1.354's
prompt-hook request: the session's conversation (cut to half the
evaluator's context window), then the question with the number of turns
worked, the condition and the Stop event's JSON, answered by a JSON
schema: `{"parts": [{"part", "evidence", "met"}], "failing", "ok",
"reason", "impossible"?, "unfinished"?}` (a leading yes/no is accepted as
a fallback; anything else is an evaluator error, never "met").

- **met** → `goal.evaluated {met: true}`, `goal.achieved`, the goal is
  cleared. Both carry `unfinished: true` when only the condition's own
  limit or way out ended it ("or stop after 20 turns") and work is left
  (feature `goal_unfinished`); a client then renders Claude Code's `⚠ Goal
  ended by its own stop rule (<elapsed> · N turns · <tokens> tokens)` with
  the reason under it.
- **not met** → `goal.evaluated {met: false}` and a continuation turn
  whose input is Claude Code's hook feedback, `<system-reminder>\nThe text
  below is the output of a hook that …\nStop hook
  feedback:\n[<condition>]: <reason>\n</system-reminder>` (`source:
  "system"`, `metadata.trigger: "goal_continue"`, `goal_condition`,
  `goal_reason`), counted in `iterations` before it is sent. Sessions
  written before 2026-12-22 hold `Continue toward the goal: <condition>.
  Evaluator: <reason> …`.
- **checks capped**: after more than `CLAUDE_CODE_STOP_HOOK_BLOCK_CAP`
  (default 8; 0 or less: no cap) checks in a row that find the goal unmet,
  with no tool call in the turns between, nothing is sent:
  `hook.stop_overridden {turn_id, blocks, message, goal: true}` and
  `goal.paused {cause: "goal_check_capped", reason, notice: "Goal paused ·
  goal checks kept finding it unmet this turn · send a message to
  continue"}`. A turn that made a tool call starts the count anew. In a
  session nobody watches (`-p`) the run ends and the goal is not paused.
  That last check counts (`iteration` of its `goal.evaluated` and
  `iterations` of `goal.paused` include it), and its feedback is kept
  as a context item of the turn (`message.created {type: "context",
  source: "goal_feedback"}`): the model reads it with the next message.
- **cleared by the user**: after `session.goal.clear` cleared a goal, two
  context items (`message.created {type: "context", source:
  "goal_cleared"}`) keep Claude Code's record of `/goal clear` for the
  model: the command and `<local-command-stdout>Goal cleared:
  <condition></local-command-stdout>`. While a turn runs they wait for
  its end. A client draws the clear from `goal.cleared`, not from them.
- **paused**: while a goal is paused (a client renders Claude Code's `◎
  /goal paused`), turns not started by the user (monitors, notices,
  schedules) are not evaluated, except after PauseGoal. The next turn
  **the user** starts resumes it: `goal.resumed`, then that turn is
  evaluated as usual. `/goal clear` still clears it. `goal.evaluated
  {blocked: true}` with `goal.paused {cause: "blocked"}` appears only in
  events from daemons before 2026-12-22.
- **cap**: when `max_iterations` is not 0 and `iterations` reached it, the
  goal is cleared with `reason: "max_iterations"` instead of continuing.
  With `0` (the default) there is no cap. Any value up to the largest
  unsigned 64-bit integer is accepted.
- A **cancelled** turn (the user interrupted) never clears the goal, as
  in Claude Code: it is not evaluated, no continuation is sent, and the
  goal stays active; the next turn that ends is evaluated as usual. A
  pending re-prompt or check-in is dropped (Claude Code 2.1.354). No
  event is written.
- A turn that **ended early** (it failed, or its answer was cut at the
  output token limit) is handled by its cause, as Claude Code 2.1.337:
  - **Retry** (the API was unavailable or the connection dropped, an
    unexpected response, the output token limit, an image that could
    not be sent, a tool call that could not be read, a goal check that
    could not complete): `goal.retry {cause, cause_text, attempt,
    max_attempts: 3, delay_ms, minutes, retry_at, notice}` with the
    notice `Goal still active · <cause_text> · retrying in N min (k/3)
    · send a message to retry now`. After 1, 5 and 15 minutes (each up
    to 20% longer) the daemon queues the re-prompt: a
    `<task-notification>` with the summary `Goal check-in: continuing
    after the last turn ended early` (`source: "system"`,
    `metadata.trigger: "goal_checkin"`, `metadata.checkin: "reprompt"`)
    and writes `goal.reprompt {turn_id, cause_text}`. A session that
    runs a turn at that time is looked at again after a minute. After
    the third retry the goal pauses: `goal.paused {cause:
    "retries_exhausted", notice: "Goal paused after 3 automatic retries
    · <cause_text> · send a message to continue"}`. A turn that is
    evaluated, a turn of the user or an interrupt resets the count. In
    a session nobody watches (`-p`, the SDK) nothing is retried: the
    goal pauses with `cause: "turn_error"`.
  - **Pause**: `goal.paused {cause, reason, notice}` with `cause`
    `rate_limited` (`Goal paused · the request was rate limited · send
    a message to retry`), `request_rejected` (`Goal paused · the API
    rejected the last request · send a message to continue, or run
    /goal clear`), `hook_stopped` (`Goal paused · a hook ended the turn
    · send a message to continue`), `goal_check_timeout` (`Goal paused
    · the goal check timed out · send a message to continue`) or
    `turn_error` (`Goal paused · the last turn could not finish · send
    a message to continue`). The user's next turn resumes it
    (`goal.resumed`).
  - **Clear**: an error no retry can pass clears the goal: `goal.cleared
    {reason: "error", cause, error_code, detail, notice}` with `cause`
    `auth`, `billing`, `context_limit`, `model_unavailable`,
    `verification_required` or `disk_full`, and the notice `Goal cleared
    after an unrecoverable error (<detail>): "<condition, 80
    characters>". Run /goal again to continue.`
- The evaluator may answer `"impossible": true` (with `"ok": false`)
  when the condition can never be met: `goal.evaluated {impossible:
  true}` and `goal.cleared {reason: "impossible", detail: <its reason>,
  turn_id, turns, duration_ms}`; a client renders Claude Code's `✘ Goal
  couldn't be achieved (<elapsed> · N turns · <tokens> tokens)` with the
  reason.
- An **evaluator error** (provider failure, unparsable answer) is
  recorded in `goal.evaluated {error}` and sends nothing; the goal stays
  and is evaluated again after the next turn.
- At most one continuation waits at a time, and a daemon restart never
  sends one (a queued continuation is dequeued at startup; the goal
  stays active and waits for the user's next turn).

### Goals the model proposes (setting `modelProposedGoals`)

With `goals.model_tools` on (off by default, as Claude Code 2.1.346
offers them only behind a server flag), the main thread of an interactive
session (`session.create {interactive: true}`) gets three tools, Claude Code 2.1.337's, under its names:

- `SetGoal {condition, ask_user?}` (legacy alias ProposeGoal) sets the
  goal (`set_by` `model:<turn id>`, no start turn: the turn already running
  works toward it). The condition is at most 500 characters once invisible
  characters are removed; a condition that asks to clear the goal is
  refused, and so is a proposal in plan mode. With `ask_user: false`, the
  setting `auto` and no goal active, the goal is set directly; otherwise the
  user is asked with a question interaction (header `Goal`, options "Yes, set
  this goal" and "No"), and the goal is set only when they approve. A
  declined proposal leaves any current goal in force. Unlike Claude Code,
  whose dialog does not block the turn, the call waits for the answer.
- `GetGoal` reports the goal, whether it is paused, and the
  evaluator's last reason.
- `PauseGoal {reason}` pauses the goal until the user's next
  message (`goal.paused {cause: "model"}`): the evaluator still runs when a
  turn ends and still ends a goal it finds met, but sends no continuation.
  A goal set during the running turn and not yet checked cannot be paused.

The settings key `modelProposedGoals` is read from trusted sources only
(user, `--settings`, managed): `auto` (default), `alwaysAsk` (every
proposal asks the user) or `disabled` (the tools are not offered). A value
only a project or local file sets is not read but makes proposals ask.
`/goal` works under every value.

### Background work defers the evaluation (`goal_deferral`)

As in Claude Code 2.1.336, a completed turn that ends while the session
still has **background work** running is not evaluated: the work
reports back, and the agent cannot be judged before it does. Background
work is the session's running background subagents (a subagent waiting
on its own background work still runs), its running processes
(`Bash` with `run_in_background`, calls moved to the
background, processes a client started) and the processes of its
command monitors; WebSocket monitors do not count.

- The first deferred turn end starts a **deferral run**:
  `goal.deferred {work}`, no evaluator call, no continuation; the goal
  shows `deferred`. Every later turn end with work still running is
  deferred the same way.
- The first completed turn end with **no background work left** ends
  the run and is evaluated as usual (normally the turn the work's
  completion notice started).
- **Check-ins**: once the current period has lasted the threshold —
  `goals.checkin_interval` (default 30 min), doubled after each
  check-in at most twice (30, 60, 120, 120 … min) — a check-in is sent
  and a new period starts:
  - at a turn end with work still running, as a continuation input
    (`source: "system"`, `metadata.trigger: "goal_checkin"`,
    `metadata.checkin: "turn_end"`) whose text is the body below;
  - from an **idle timer** (armed for the rest of the threshold, at
    least 1 min; it waits a minute more while a turn of the session runs
    or is queued), as a task notification (`metadata.checkin:
    "idle_timer"`):

    ```
    <task-notification>
    <summary>Goal check-in: background work still running</summary>
    </task-notification>
    <system-reminder>
    Goal check-in: «<condition>» is still active, and evaluation has been deferred for N min because background work is still running:
    - <id> · subagent · <description>
    - <id> · shell · <command>
    - <id> · monitor · <description>
    Check on their progress (e.g. read their output). If they are progressing, say so briefly and keep waiting; if they are stuck or no longer needed, fix or stop them and continue toward the goal.
    </system-reminder>
    ```

    or, when the work ended without reporting back, summary `Goal
    check-in: background work no longer running` and body `Goal
    check-in: «<condition>» is still active. Its evaluation was deferred
    for N min while background work ran, and that work is no longer
    running (it finished or was stopped without reporting back).
    Continue toward the goal.` Lines are cut at 120 characters
    (`… [+N chars]`); the condition and lines are XML-escaped.
  - At most **three idle check-ins** in a row: the third adds ` · idle
    check-ins paused until your next message` to the summary and ` Claude
    Code won't wake this session for another check-in until the user
    sends a message, so say clearly where things stand.` to the body;
    after it the timer sends nothing until a turn the user started ends.
  - Each check-in writes `goal.checkin`. Check-ins are not continuation
    turns: `iterations` and `max_iterations` do not count them.
- `goals.checkin_interval` below 0 turns check-ins off; the evaluation is
  still deferred. The deferral state lives in the daemon's memory: after
  a restart the next deferred turn end starts a new run.

Evaluator model: `goals.model` / `goals.provider`; without them a prompt
hook's default, as in Claude Code 2.1.354: the small, fast model on the
Anthropic API or where the environment names one, else (behind an
`ANTHROPIC_BASE_URL`) the session's model. A model that fails is followed
by the session's model and then by the models the session falls back to.
Its token usage is reported in
`goal.evaluated.usage` (it is not a turn, so there is no
`usage.recorded` for it).

The deferral state (the run's start, its check-ins and the idle
check-ins since the user's last message) is stored with the goal. A
daemon that starts again takes it up: `goal.get` reports `deferred` as
before the restart, and the idle check-in is armed for what is left of
its threshold, at least a minute ahead.

### Events (all durable)

| Event | Payload |
|---|---|
| `goal.set` | `{session_id, condition, max_iterations, replaced?}` |
| `goal.evaluated` | `{session_id, turn_id, condition, met, impossible?, unfinished?, reason, iteration, max_iterations, error?, provider?, model?, usage?: {input_tokens, output_tokens, cache_read_tokens, cache_write_tokens}}` |
| `goal.achieved` | `{session_id, turn_id, condition, reason, iterations, turns, evaluations, duration_ms, unfinished?}` |
| `goal.paused` | `{session_id, turn_id, condition, cause: "model" \| "goal_check_capped" \| "turn_error" \| "rate_limited" \| "request_rejected" \| "hook_stopped" \| "goal_check_timeout" \| "retries_exhausted", reason, notice?, iterations, evaluations}` (`notice` is the line a client shows) |
| `goal.retry` | `{session_id, turn_id?, condition, cause, cause_text, attempt, max_attempts, delay_ms, minutes, retry_at, notice}` (a re-prompt is armed) |
| `goal.reprompt` | `{session_id, condition, turn_id, cause_text}` (the re-prompt's turn was queued) |
| `goal.resumed` | `{session_id, turn_id, condition}` (the user's turn that resumed it) |
| `goal.deferred` | `{session_id, turn_id, condition, deferred_since?, work: [{id, kind: "subagent" \| "shell" \| "monitor", text}]}` (a turn end not evaluated: background work runs) |
| `goal.checkin` | `{session_id, condition, trigger: "turn_end" \| "idle_timer", turn_id?, deferred_ms, checkins, idle_checkins, idle_cap_reached?, work}` |
| `goal.cleared` | `{session_id, condition, reason: "user" \| "max_iterations" \| "undeliverable" \| "session_archived" \| "error" \| "impossible", iterations, evaluations, detail?, cause?, error_code?, notice?, turn_id?, turns?, duration_ms?}` (`turn_failed` and `turn_cancelled` appear only in events from older daemons) |

`turns` in `goal.achieved` counts the start turn plus the
continuations. For the `✔ Goal achieved (<elapsed> · N turns · <tokens>
tokens)` line a client sums the **output** tokens of `usage.recorded` of
the session's turns since `goal.set` and of `goal.evaluated.usage`
(Claude Code 2.1.354).

## Configuration

```json
{
  "schedules": {
    "tick": "1s",
    "min_interval": "10s",
    "default_expiry": "720h",
    "max_per_session": 50,
    "max_wakeup": "24h"
  },
  "goals": {
    "provider": "",
    "model": "",
    "max_iterations": 0,
    "eval_timeout": "60s",
    "checkin_interval": "30m",
    "model_tools": false
  }
}
```

Zero values select the defaults shown.
