# Protocol: schedules (`/loop`), wake-ups and goals (`/goal`)

Area BE-E1. Schedules and goals are durable session state owned by the
daemon: they fire and evaluate with no client attached and survive a
daemon restart.

Feature strings (`runtime.capabilities.features`):

| Feature | Meaning |
|---|---|
| `schedules` | `schedule.*` methods and events (recurring and one-shot turns) |
| `schedule_wakeup` | the `schedule_wakeup` agent tool (self-paced loop) |
| `cron_tools` | the `cron_create`, `cron_list` and `cron_delete` agent tools |
| `goals` | `session.goal.*` methods and `goal.*` events |
| `goal_pause` | a goal blocked on the user pauses (`paused*` fields, `goal.paused`, `goal.resumed`) |

## Schedules

`Schedule`:

```
{
  id: "sch_…", session_id, prompt,
  kind: "recurring" | "once",
  interval_ms?, cron?,          // recurring: exactly one of them
  next_run_at?,                 // absent once ended (or while a one-shot is firing)
  enabled,
  created_by: "user" | "agent",
  expires_at?,                  // recurring only; default created_at + 30 days
  max_runs?,                    // 0/absent = unlimited; a one-shot has 1
  run_count, skipped_count?,
  last_run_at?, last_turn_id?,
  end_reason?: "completed" | "expired" | "failed" | "missed",
  end_detail?,
  created_at, updated_at, ended_at?
}
```

A schedule is **live** while `end_reason` is absent. `completed`:
`max_runs` reached (a one-shot fired). `expired`: `expires_at` passed.
`failed`: the session could not take the input (archived, paused).
`missed`: a one-shot wake-up came due while the daemon was down.

### Methods

| Method | Params | Result | Role |
|---|---|---|---|
| `schedule.create` | `{session_id, prompt, interval_ms? \| cron? \| delay_ms?, expires_at?, max_runs?, run_now?}` | `Schedule` | controller (`session_id`) |
| `schedule.list` | `{session_id?, include_ended?}` | `{schedules: [Schedule]}` oldest first | read |
| `schedule.get` | `{schedule_id}` | `Schedule` | read |
| `schedule.update` | `{schedule_id, enabled?, prompt?}` | `Schedule` | controller (session of `schedule_id`) |
| `schedule.delete` | `{schedule_id}` | `{deleted: true, schedule: Schedule}` | controller (session of `schedule_id`) |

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
`source: "schedule"` and `metadata: {trigger: "schedule" | "schedule_wakeup",
schedule_id}`; an agent wake-up's input is prefixed
`[scheduled wake-up you set earlier] `.

- If the schedule's previous turn is still **queued** at its next due
  time, that run is skipped (`skipped_count`) instead of piling up.
- Runs missed while the daemon was down are **not** made up and **not**
  fired at startup (a restart never starts a model turn): a recurring
  schedule continues at its next future due time (`skipped_count` + 1);
  a one-shot that came due ends with `missed` and the agent gets a held
  notice with its next user-initiated turn (see
  [processes.md](processes.md#notices-never-a-turn)).
- Archiving a session deletes its schedules.

### Events (all durable)

| Event | Payload |
|---|---|
| `schedule.created` | `{schedule_id, session_id, schedule: Schedule}` |
| `schedule.updated` | `{schedule_id, session_id, changed: {enabled?, prompt?}, next_run_at?}` |
| `schedule.deleted` | `{schedule_id, session_id}` |
| `schedule.fired` | `{schedule_id, session_id, turn_id, run_count, next_run_at?}` |
| `schedule.ended` | `{schedule_id, session_id, reason, run_count, detail?}` |

### Agent tool `schedule_wakeup`

`{delay_seconds: int (1 … 86400), prompt: string}` (effects: agent)
creates a one-shot schedule (`created_by: "agent"`) for the calling
session: after the delay `prompt` comes back to the agent as a turn.
This is the self-paced loop: the agent decides when it runs next. The
result names the schedule id and the due time. While the calling session
has running **background subagents** the call is refused (`IsError`,
`data.reason: "background_agents_running"`, `data.running: N`): each
child's completion notification starts the next turn by itself, so a
wake-up to check on them only adds turns.

### Agent tools `cron_create`, `cron_list`, `cron_delete` (BG-22)

Claude Code's CronCreate, CronList and CronDelete over the same
schedules, for the calling session only (a subagent's calls act on the
subagent's own session). These are the only recurring-schedule agent
tools; the description tells the model never to use them to wait for
subagents it started. Feature string: `cron_tools`.

- `cron_create {cron: string, prompt: string, recurring?: bool = true}`
  (effects: agent). `cron` is a 5-field expression in the daemon's local
  time zone. A recurring job fires on every match until deleted or
  expired (`schedules.default_expiry`, 30 days); `recurring: false`
  fires once at the next match (`max_runs: 1`) and then ends. Result:
  `Scheduled recurring job <id> (<when>). Next run: <time>. Kept by
  sxh-daemon (...). Auto-expires after 30 days. Use cron_delete to
  cancel sooner.` or `Scheduled one-shot task <id> (...) ... It will fire
  once then auto-delete.`; data `{id, cron, human_schedule, recurring,
  durable: true, next_run_at?, expires_at?}`. Errors use Claude Code's
  words: `Invalid cron expression '<c>'. Expected 5 fields: M H DoM Mon
  DoW.`, `Cron expression '<c>' does not match any calendar date in the
  next year.`, `Too many scheduled jobs (max N). Cancel one first.`
- `cron_list {}` (effects: read) lists the session's live schedules
  (cron jobs, `/loop` intervals and wake-ups): `<id> — <when>
  (recurring|one-shot), next run <time>: <prompt>` per line, or `No
  scheduled jobs.`; data `{jobs: [{id, human_schedule, recurring, prompt,
  enabled, next_run_at?}]}`.
- `cron_delete {id}` (effects: agent) deletes one of the session's
  schedules: `Cancelled job <id>.`, or `No scheduled job with id '<id>'`.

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
  session is busy) with the input `Work toward this goal and stop when
  it is met: <condition> …`, `source: "system"`, `metadata.trigger:
  "goal_start"`. Conditions are 1 … 4000 bytes.

### Evaluation loop

After every **completed** turn of a session with a goal (whatever
started the turn), the daemon asks the evaluator model whether the
condition holds, judging only from the recent transcript (tool results
count, the agent's claims do not). The evaluator is one tool-less model
call with a strict system prompt that must answer
`{"met": true|false, "reason": "…"}` (a leading yes/no is accepted as a
fallback; anything else is an evaluator error, never "met").

- **met** → `goal.evaluated {met: true}`, `goal.achieved`, the goal is
  cleared.
- **not met** → `goal.evaluated {met: false}` and a continuation turn
  `Continue toward the goal: <condition>. Evaluator: <reason>`
  (`source: "system"`, `metadata.trigger: "goal_continue"`), counted in
  `iterations` before it is sent.
- **blocked** → the evaluator may add `"blocked": true` (with `"met":
  false`) when the agent cannot progress without the user (it asked a
  question it needs answered, or needs a decision, credentials or access
  only the user can give): `goal.evaluated {met: false, blocked: true}`
  and `goal.paused {cause: "blocked", reason}`; no continuation is sent and the goal shows
  `paused` (a client renders Claude Code's `◎ /goal paused`). While
  paused, turns not started by the user (monitors, notices, schedules)
  are not evaluated. The next turn **the user** starts resumes it:
  `goal.resumed`, then that turn is evaluated as usual. `/goal clear`
  still clears it.
- **cap**: when `max_iterations` is not 0 and `iterations` reached it, the
  goal is cleared with `reason: "max_iterations"` instead of continuing.
  With `0` (the default) there is no cap. Any value up to the largest
  unsigned 64-bit integer is accepted.
- A **cancelled** turn (the user interrupted) never clears the goal, as
  in Claude Code: it is not evaluated, no continuation is sent, and the
  goal stays active; the next turn that ends is evaluated as usual. No
  event is written.
- A **failed** turn pauses the goal instead of clearing it:
  `goal.paused {cause: "turn_error", reason: <the turn's error>}`, no
  continuation; a client renders Claude Code's `Goal paused · the last
  turn could not finish · send a message to continue` (`… the request
  was rate limited · send a message to retry` when the error is a rate
  limit). The user's next turn resumes it (`goal.resumed`).
- An **evaluator error** (provider failure, unparsable answer) is
  recorded in `goal.evaluated {error}` and sends nothing; the goal stays
  and is evaluated again after the next turn.
- At most one continuation waits at a time, and a daemon restart never
  sends one (a queued continuation is dequeued at startup; the goal
  stays active and waits for the user's next turn).

Evaluator model: `goals.model` / `goals.provider` (default: the
session's provider and model). Its token usage is reported in
`goal.evaluated.usage` (it is not a turn, so there is no
`usage.recorded` for it).

### Events (all durable)

| Event | Payload |
|---|---|
| `goal.set` | `{session_id, condition, max_iterations, replaced?}` |
| `goal.evaluated` | `{session_id, turn_id, condition, met, blocked?, reason, iteration, max_iterations, error?, provider?, model?, usage?: {input_tokens, output_tokens, cache_read_tokens, cache_write_tokens}}` |
| `goal.achieved` | `{session_id, turn_id, condition, reason, iterations, turns, evaluations, duration_ms}` |
| `goal.paused` | `{session_id, turn_id, condition, cause: "blocked" \| "turn_error", reason, iterations, evaluations}` |
| `goal.resumed` | `{session_id, turn_id, condition}` (the user's turn that resumed it) |
| `goal.cleared` | `{session_id, condition, reason: "user" \| "max_iterations" \| "undeliverable" \| "session_archived", iterations, evaluations, detail?}` (`turn_failed` and `turn_cancelled` appear only in events from older daemons) |

`turns` in `goal.achieved` counts the start turn plus the
continuations. For the `✔ Goal achieved (<elapsed> · N turns · <tokens>
tokens)` line a client sums `usage.recorded` of the session's turns
since `goal.set` and adds `goal.evaluated.usage`.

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
    "eval_timeout": "60s"
  }
}
```

Zero values select the defaults shown.
