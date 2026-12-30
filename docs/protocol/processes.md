# Protocol: background processes, monitors and `tool.background`

Area BE-E1. Background processes and monitors are **owned by the daemon**,
not by a client: they keep running when every client detaches or exits,
every attached client sees the same records, and the records, logs and
end states survive a daemon restart.

Feature strings (`runtime.capabilities.features`):

| Feature | Meaning |
|---|---|
| `processes` | `process.*` methods and events, `Bash` `run_in_background` |
| `process_logs` | `process.logs` paging, `process.output` live events |
| `tool_background` | `tool.background` promotes a running `Bash` call |
| `process_exit_trigger` | an agent-started process that exits starts (or queues) a model turn |
| `monitors` | `monitor.*` methods and events, the `Monitor` / `TaskStop` tools |
| `monitor_filters` | the monitor `pattern` line filter (no turn without a match) |
| `monitor_ws` | the monitor `ws` source: a WebSocket whose text frames are events (BG-19) |
| `monitor_end_summary` | `monitor.started` and `monitor.ended` carry `call_id`, `monitor.ended` also `output_file` and `summary` |
| `idle_reaping` | `processes.idle_reap_after` stops idle background processes (BG-08) |
| `process_prompt_warning` | a background command that waits for interactive input is reported to the agent (`metadata.trigger: "process_stalled"`) |
| `process_deadline` | the background time limit of a session nobody watches (`detail: "background time limit"`, `metadata.trigger: "process_deadline"`) |
| `process_checkin` | `processes.quiet_checkin`: a quiet background command is reported as still running (`metadata.trigger: "process_checkin"`) |
| `background_tasks_disable` | `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS` turns `run_in_background`, `tool.background` and every automatic move off |
| `process_stop_quiet` | `process.stop {notice: false}` holds no notice for the agent |
| `task_notification_xml` | a process exit reaches the agent as Claude Code's `<task-notification>` |
| `task_notification_monitor` | monitor events and ends are `<task-notification>`s (BG-33) |
| `task_notification_agent` | a background subagent reports with a `<task-notification>` (BG-34, [agents](agents.md)) |
| `task_notification_human_turn` | a held notification goes into the user's next turn in Claude Code's in-human-turn frame (BG-35) |
| `tool_aliases` | `settings.get` returns `tool_aliases` ([settings](settings.md)) |
| `shell_adopt` | background shells outlive the daemon (below); advertised only by a daemon that runs its children under the shim |
| `message_moves` | a message can move a running command to the background (`via: "agent_message" \| "agent_report" \| "sleep_for_message"`) |

## Records

`Process`:

```
{
  id: "prc_…", session_id, turn_id?, call_id?,   // turn/call that started it (agent)
  name?, command, cwd,
  started_by: "agent" | "user" | "monitor",
  pid,
  status: "running" | "exited" | "killed" | "lost",
  exit_code?,            // absent while running and for lost; 128+N when ended by signal N
  signal?,               // "TERM", "KILL", … when ended by a signal
  detail?,               // "stop requested", "daemon_shutdown", "daemon restart", "monitor stopped",
                         // "reaped: idle for <d> (processes.idle_reap_after)", "WebSocket closed: 1000 …", …
  notify_on_exit,        // the exit becomes a model turn (process-exit trigger)
  promoted?,             // a foreground Bash call moved to the background
  output_bytes,          // total output bytes so far = the log's next offset
  log_truncated?,        // true once older output was dropped (processes.log_cap_bytes)
  log_path,              // daemon-local path of the log file
  runtime_ms,            // now − started_at while running, ended_at − started_at after
  started_at, ended_at?
}
```

Status meanings: `exited` ended on its own (any exit code); `killed`
ended after a stop request (user, agent, monitor end, daemon shutdown:
see `detail`); `lost` was running when the daemon went away without a
graceful shutdown (crash, `kill -9`) and was found on the next start. The
TUI shows `lost` as *interrupted*.

`Monitor`:

```
{
  id: "mon_…", session_id, turn_id?, process_id,
  command?,              // set for a command-based monitor (it owns its process)
  description, pattern?, // pattern: RE2 filter on stdout lines
  deadline_at?,
  state: "active" | "ended" | "failed" | "stopped" | "expired",
  end_reason?: "stream_ended" | "script_failed" | "stopped" | "expired" | "lost" | "failed" | "daemon_shutdown",
  end_detail?,
  fired_count,           // monitor.event deliveries
  line_count,            // stdout lines that passed the filter
  created_at, ended_at?
}
```

## Methods

| Method | Params | Result | Role |
|---|---|---|---|
| `process.start` | `{session_id, command, name?, cwd?, notify_on_exit?}` | `Process` | controller (`session_id`) |
| `process.list` | `{session_id?, status?, limit?}` | `{processes: [Process]}` newest first | read |
| `process.get` | `{process_id}` | `Process` | read |
| `process.logs` | `{process_id, offset?, tail_lines?, max_bytes?}` | `{process_id, chunk, offset, next_offset, end, truncated, eof}` | read |
| `process.stop` | `{process_id, signal?, notice?}` | `Process` | controller (session of `process_id`) |
| `tool.background` | `{session_id, call_id}` | `Process` | controller (`session_id`) |
| `monitor.list` | `{session_id?, state?, limit?}` | `{monitors: [Monitor]}` newest first | read |
| `monitor.get` | `{monitor_id}` | `Monitor` | read |
| `monitor.stop` | `{monitor_id}` | `Monitor` | controller (session of `monitor_id`) |

- `process.start`: `cwd` is relative to the session workspace (default
  the workspace root) and must stay inside it. The child runs in the
  user's shell with the shell snapshot and the session's environment
  ([shell](shell.md); `/bin/sh -c <command>` with the daemon's
  environment in a daemon without the shell module), in its own process
  group. `notify_on_exit` defaults to `false` for user-started
  processes. Limits: 16 running per session, 64 per daemon
  (`processes.max_per_session`, `processes.max_running`); over the limit
  → -32002 conflict.
- `process.list` without `session_id` lists every session. `status`
  filters (`running`, `exited`, `killed`, `lost`); `limit` defaults to 200.
- `process.logs` reads the combined stdout+stderr log in arrival order.
  A process the model started with `Bash` (`run_in_background`,
  or a foreground command moved to the background) writes stdout and
  stderr down one pipe (feature `shell_one_stream`): its log keeps the
  order they were written in, and its `process.output` chunks all have
  `stream: "stdout"`.
  Offsets are **byte offsets of the process's whole output** and stay
  valid after a restart. `offset` (default 0) reads forward;
  `tail_lines` (> 0) returns the last N lines instead. `max_bytes`
  defaults to 64 KiB (max 1 MiB). With a positive
  `processes.log_cap_bytes` the log is a ring of that size: when older output was dropped,
  `offset` in the result is greater than the requested offset and
  `truncated` is true. `end` is the total bytes written so far; `eof` is
  true when the process has ended and the chunk reaches `end`. Page with
  `next_offset`. `chunk` is text: invalid UTF-8 is replaced with U+FFFD
  and a multi-byte character is never split across chunks.
- `process.stop` sends `signal` (default `TERM`; also `INT`, `HUP`,
  `QUIT`, `KILL`, `USR1`, `USR2`, names or numbers) to the **process
  group**, then `SIGKILL` to the group after `processes.stop_grace` (5s)
  if any member is still alive. It waits for the end (bounded) and
  returns the record (`status: "killed"`). Stopping an ended process
  returns it unchanged. A stop by a user of an agent-started process
  holds a notice for the agent (see *Notices*), unless `notice` is
  `false` (feature `process_stop_quiet`: `sxh -p`'s
  `rewind_conversation` with `replaces_restart` stops the background
  commands of the removed calls without telling the agent, as Claude
  Code drops their stop notices).
- `tool.background` promotes the **running** `Bash` call
  `call_id` of the session to a managed process without restarting it
  (Ctrl+B). The tool call returns to the model at once with
  the output so far and `Command was manually backgrounded by user with
  ID: <id>. Output is being written to: <log path>.` (Claude Code's text); the
  turn continues. The process log starts at the command's first byte of
  output. Errors: -32001 when no shell call `call_id` is running in the
  session (finished, or not a shell call), -32002 when the command is
  finishing. The call id comes from `tool.execution.started`
  `{call_id, tool: "Bash"}`. Durable `process.started` carries
  `promoted: true, via: "tool.background"`.
- `monitor.stop` ends an active monitor (`state: "stopped"`); a
  command-based monitor's process is stopped too. No model turn is spent
  on it; a notice is held for the agent. Stopping an ended monitor
  returns it unchanged.

Errors: -32001 unknown id, -32602 invalid params (bad signal, negative
offset, cwd outside the workspace), -32002 conflict (limit reached,
command already finished), -32004 denied (role).

## Events

| Event | Kind | Payload |
|---|---|---|
| `process.started` | durable | `{process_id, session_id, command, cwd, pid, started_by, notify_on_exit, name?, turn_id?, call_id?, promoted?, via?, output_bytes?}` |
| `process.exited` | durable | `{process_id, session_id, reason: "exited" \| "killed" \| "lost", exit_code?, signal?, detail?, duration_ms?, output_bytes, log_truncated?, name?, sandbox_blocked_sites?}`; `sandbox_blocked_sites` (feature `sandbox_blocked_sites`): how many sites the sandbox blocked for the command, each counted once; one the user is asked about after the turn is not among them |
| `process.output` | ephemeral | `{process_id, stream: "stdout" \| "stderr", offset, chunk}` (≤ 8 KiB per event; `offset` is the log offset of `chunk`) |
| `monitor.started` | durable | `{monitor_id, session_id, process_id, description, command?, pattern?, deadline_at?, turn_id?, call_id?}`; `call_id`: the Monitor call that started it (feature `monitor_end_summary`) |
| `monitor.event` | durable | `{monitor_id, session_id, process_id, lines: [string], truncated: N, fired_count}` (`truncated` = lines beyond the per-event cap, shown as `+N lines`) |
| `process.moved` | durable | `{process_id, session_id, to_session_id}`: on the session a `/clear` replaced, the running process now belongs to `to_session_id` (feature `overview_cleared`); the new session gets `process.started` with `moved_from_session_id` |
| `monitor.moved` | durable | `{monitor_id, session_id, to_session_id}`: as `process.moved`, for an active monitor (the new session gets `monitor.started` with `moved_from_session_id`) |
| `monitor.ended` | durable | `{monitor_id, session_id, process_id, reason, state, fired_count, line_count, detail?, exit_code?, call_id?, output_file?, summary?}`; with the feature `monitor_end_summary`: the call that started it, the file its command's output is in, and the summary the model is told (none for `expired`). The end's notice is queued before this event |

`process.output` is droppable; a client that missed chunks re-reads the
log with `process.logs` from the last offset it has.

## Agent tools

All tools act only on processes and monitors of the calling session.

| Tool | Input | Effects |
|---|---|---|
| `Bash` | `{command, run_in_background?: bool}` | shell |
| `TaskStop` | `{task_id}` (`shell_id`, `process_id` accepted): a process or a monitor | shell |
| `Monitor` | `{description, timeout_ms, command? \| ws?: {url, protocols?}}` (Claude Code's schema; `process_id`, `pattern` and `deadline_seconds` of sxh 0.1.34 are still accepted) | shell |

- `Bash` with `run_in_background: true` starts a managed process
  (started_by `agent`, `notify_on_exit: true`) and returns at once with
  its id; the result `data` carries `{process_id, pid, backgrounded: true}`.
  The text is Claude Code's: `Command running in background with ID: <id>.
  Output is being written to: <log path>. You will be notified when it
  completes. …`
  The process log is one of the session's own files, so `Read` reads
  it without a prompt (TOOL-31).
- `TaskStop` answers, as Claude Code 2.1.354, with
  `{"message":"Successfully stopped task: <id> (<command>)","task_id":"<id>","task_type":"<type>","command":"<command>"}`:
  `local_bash` with a process's or a monitor's command, `local_agent` and
  `local_workflow` with the description, `mcp_task` with the tool. An id
  that names nothing running of the session, an ended process or monitor
  included, gives `No task found with ID: <id>`; an agent or a workflow
  that has ended `Task <id or name> is not running (status: completed)`,
  or `killed` (TOOL-32).
- `Monitor` answers `Monitor started (task <id>, timeout <ms>ms). You will
  be notified on each event. Keep working — do not poll or sleep. …`
  (TOOL-33). Started by a synchronous subagent it is stopped at that
  subagent's final response: the text says so and the result data and
  the `tool_result` item have `ends_with_final_response: true` (feature `monitor_ends_with_caller`,
  [agents §2.4](agents.md#24-waiting-on-its-own-background-work)).
  It is authorized exactly like a foreground `Bash` call.
  The property is offered only when the daemon runs the process manager.
- `process.started` of a promoted call names what moved it in `via`:
  `tool.background` (Ctrl+B), `auto_background` (its timeout),
  `send_now` (a person's send now), `agent_message` (a `SendMessage`
  to a running background subagent), `agent_report` (a subagent's
  message or report behind a command a minute old) or
  `sleep_for_message` (a person's message behind a sleeping command).
  A session's config key `print_single_shot` (`true` for a `-p` run of
  one text prompt) selects the 10-minute background time limit.
- A promoted call (Ctrl+B or `processes.auto_background_after`) returns
  `data: {process_id, backgrounded: true, auto, output_file}` with the
  output so far and Claude Code's text (`Command did not complete within
  its <N>s timeout and was moved to the background (ID: <id>). …` or
  `Command was moved to the background (ID: <id>) after running for <N>s. …`);
  the process's exit then reaches the model as its exit notice. When the
  command ends before the call has returned (it finished as it was
  moved), the call returns the ordinary result (all output, the exit
  code) and no exit notice follows: the model hears of the end once,
  as in Claude Code 2.1.336 (a backgrounded Bash call whose command
  finishes first returns its result and marks the task notified). The
  promotion stays recorded (`process.started` `promoted: true`, then
  `process.exited`).
- `Monitor` either runs `command` as a new managed process owned by the
  monitor (stopped when the monitor ends early) or watches the running
  process `process_id` from now on. A command-based monitor is
  authorized under the **`Bash` rules** for its command (the
  approval request has `tool: "Bash"`, `operation: "monitor"`, `title: "Monitor"`,
  and a summary starting `Monitor: <description>`), so denying the shell
  tool also denies monitor commands.
- `timeout_ms` (1000 to 3600000; `deadline_seconds` of sxh 0.1.34)
  defaults to 5 minutes and is clamped to 30 minutes, 10 minutes in a
  `-p` run of one prompt (Claude Code 2.1.351), and to
  `monitors.max_deadline` (`monitors.default_deadline`).
- `ws` (BG-19, Claude Code's `ws` source) opens a WebSocket from the
  daemon instead of running a command. `url` must be an ASCII `ws://` or
  `wss://` URL without userinfo, whitespace or control characters;
  `protocols` are unique RFC 6455 tokens. The socket is a managed
  process of its own (`command: "websocket <url>"`, `pid: 0`, no
  process group) owned by the monitor, so it has a log, `process.*`
  events, a detail view and a stop like a command. Each text frame is
  written to its stdout and becomes monitor lines (a multi-line frame
  arrives as one batch); a binary frame is logged and delivered as
  `[binary frame, N bytes]`; frames over 1 MiB end the watch. The socket
  closing ends the process with `detail: "WebSocket closed: <code>
  <reason>"`: exit 0 for codes 1000, 1001 and 1005 (the monitor ends
  `stream_ended`), exit 1 otherwise or on an error (`script_failed`;
  `WebSocket error: …`, `WebSocket upgrade rejected: HTTP <status>`).
  Hosts that resolve to a loopback, private, carrier-grade NAT,
  link-local, multicast, unspecified or cloud-metadata address are
  refused, before the monitor is created (`could not start the monitor:
  <host> resolves to <ip>, which is in a private, link-local, or
  cloud-metadata range`) and again on the connected address (no DNS
  rebinding); no proxy is used. `monitors.ws_allow_private: true` lifts
  the check (tests, closed networks). A `ws` monitor is authorized by
  the `Monitor` tool's own permission rules (it runs no command).

## Delivery to the agent

Automatic inputs are model turns submitted through the session queue
(`EnqueueInput`): they start at once when the session is idle and are
queued (`turn.queued`) behind a running turn. Their `Turn.source` and
`metadata` identify them; the input text is Claude Code 2.1.337's
`<task-notification>` (below), which the model receives in Claude Code's
system notification frame.

| Trigger | `source` | `metadata.trigger` | other metadata |
|---|---|---|---|
| monitor line batch | `monitor` | `monitor_event` | `monitor_id`, `process_id` |
| monitor end (stream ended, script failed, expired) | `monitor` | `monitor_ended` | `monitor_id`, `process_id` |
| agent-started process exited | `system` | `process_exit` | `process_id` |

- **Monitor batching**: stdout lines that arrive within a 200 ms window
  (`monitors.batch_window`) form one `monitor.event` and one input; at
  most 3000 lines (`monitors.max_lines`) are taken, the rest are counted
  (`truncated`) and stay in the process log. As Claude Code 2.1.358
  does, a line is cut at 500 bytes (`...(truncated)`) and the input's
  text at 3,000 (a line break, then `...(truncated)`). While a monitor's
  previous input still waits in the queue, new lines accumulate instead
  of queueing another turn.
- **Line filter** (`pattern`): lines that do not match are only logged;
  they never form an event and never start a turn.
- **stdout only**: only stdout lines are delivered. stderr goes to the
  process log (visible with `process.logs`, or `Read` of the log file) but is
  never delivered, because progress noise and warnings on stderr would
  otherwise each cost a model turn; a script that wants a line delivered
  prints it to stdout.
- **Monitor notices** (feature `task_notification_monitor`, BG-33):
  Claude Code 2.1.337's `<task-notification>`. An event is
  `<task-id>mon_…</task-id>`, `<summary>Monitor event: "<description>"</summary>`
  and `<event>` holding the batch's lines (XML-escaped). The end of the
  watched command adds `tool-use-id` (the `Monitor` call), `output-file`
  (the process log) and `status`, with the summary `Monitor "<d>" stream
  ended`, `Monitor "<d>" ended without producing output (exit 0)` (no
  stdout at all) or `Monitor "<d>" script failed (exit N)` (status
  `failed`); lines not delivered yet go in its `<event>`, and a source
  without a command adds what ended it (`[WebSocket closed: 1000]`).
- **End states**: `stream_ended` (exit 0) and `script_failed` (non-zero
  exit or signal) are delivered with any pending lines and start a turn.
  `expired` delivers the pending lines as an event, then one event whose
  text is `[Monitor expired after <t> with N events delivered. Re-arm it
  if you still need the watch.]` (`… with no events delivered. Re-arm it
  if you still need the watch — and widen the filter if silence was
  unexpected.]`, with `Its command wrote to stderr, which isn't delivered
  as events and may mean it failed: see `<log>`. ` before `Re-arm` when
  its command wrote only to stderr). `stopped` (user or agent) starts no
  turn. `failed` means the session could not take the input (archived or
  paused).
- **Process exit trigger**: when a process with `notify_on_exit` (every
  agent-started process, a `!` command moved to the background, a
  `process.start` with `notify_on_exit`) **exits on its own**, the agent
  gets Claude Code 2.1.336's `<task-notification>` (feature
  `task_notification_xml`), the turn input and the stored item holding
  the bare XML:

  ```
  <task-notification>
  <task-id>prc_…</task-id>
  <tool-use-id>call_…</tool-use-id>
  <output-file>/…/procs/prc_….log</output-file>
  <status>completed</status>
  <summary>Background command "<description>" completed (exit code 0)</summary>
  </task-notification>
  ```

  `tool-use-id` is the model call that started (or was moved to) the
  process and is left out for a `!` command and `process.start`.
  `<description>` is the call's `description` ([shell](shell.md)), else
  the command. `status` is `completed` or `failed`; the summary reads
  `… completed (exit code N)`, `… completed (exit code 1: No matches
  found)` (grep, rg, find, diff, test and `git grep`/`git diff` exiting 1,
  Claude Code's exit-code reading) or `… failed with exit code N` (a
  signal counts as 128+N). It is XML-escaped (`&`, `<`, `>`) and cut past
  1000 characters to the first 500 and the last 300 around `… [N
  characters truncated] …`. No output is quoted: the model reads the
  output file, which `Read` (and Claude Code's `Read`, an alias)
  reads although it lies outside the workspace (only the logs of the
  session's own processes and its saved command output). The model
  receives the notice inside Claude Code's system notification frame
  (`<system-reminder>\n[SYSTEM NOTIFICATION - NOT USER INPUT]\n…\n\n<task-notification>…</task-notification>\n</system-reminder>`).
  A process stopped by the agent or a user produces no turn.
- **Task notifications** (feature `notice_mid_turn`, BG-29; Claude Code
  2.1.336 queues a finished background shell, a monitor event and a
  finished background agent as `task-notification` commands of priority
  `next`): a process exit, a monitor event or end, and a subagent's
  completion notice (`source: "subagent"`, `metadata.trigger:
  "task_notification"`) are **taken by a running turn at its next
  tool-round boundary**, exactly like a queued user prompt
  ([turns](turns.md) "Mid-turn delivery"): the queued turn ends
  `CANCELLED` with `error: "delivered_mid_turn"` and
  `metadata.delivered_to`, and the running turn gets a `user_message`
  `{text, delivered: "mid_turn", queued_turn_id, source}`. The model sees
  the notice's own text (it already says it is automatic), **not** the
  "The user sent a new message" wrapper. A turn that ends without another
  tool round leaves them queued; the queue drain then starts the oldest
  and **takes every other queued task notification into the same turn**
  at its start (`turn.queued_delivered` with `iteration: 0`): several
  completions at once are one turn. A completion never cancels or
  interrupts a running turn, and a cancelled turn leaves the queue as it
  was (the notices run next).
- **Exactly once.** Each delivery attempt has its own idempotency key and
  the full turn-start ask timeout (the caller's deadline does not apply);
  an attempt whose session actor did not answer in time is retried with
  the same key, so a submit the actor still ran is not queued twice. An
  input the session cannot take now (daemon stopping, session paused,
  no answer after 3 attempts) is held as a notice (below). A process
  that exits on its own while the daemon is closing is held as a notice
  too. Only a session that is gone, closed or terminal drops it.

## Notices (never a turn)

Some facts must reach the agent but must not cost a model turn. They are
stored durably (table `agent_notices`) and delivered as **additional
context** of the session's **next user-initiated turn** (`source:
"user"`), each exactly once: one `context` conversation item
(`{text, source: "turn_start_hook"}`). A held `<task-notification>` (a
task the user stopped, or an automatic input the session could not take)
is Claude Code's queued notification delivered with the user's message:
each goes in Claude Code 2.1.337's in-human-turn frame (feature
`task_notification_human_turn`, BG-35:
`<system-reminder>\n[SYSTEM NOTIFICATION - NOT USER INPUT]\nThis is an
automated background-task event, NOT a message from the user. It is
delivered in the same turn as a genuine message from the user — that
message IS real user input; respond to it as you normally would.\n…`).
sxh's own notices follow under `[sxh notices held since your last
turn]`, separated by blank lines. Turns of other sources (monitor, schedule,
system) never take them.

- a user stopped an agent-started process (`process.stop`) or any
  monitor (`monitor.stop`): Claude Code's notice of a stopped task,
  `<task-notification>` with `task-id`, `tool-use-id` (the model's call,
  for a process), `output-file`, `<status>killed</status>` and
  `<summary>Task "<description>" was stopped by the user</summary>`;
- idle reaping stopped a process (kind `reaped`, below);
- graceful daemon shutdown stopped agent-started processes and active
  monitors;
- crash recovery found processes and monitors lost;
- automatic inputs (monitor, schedule, process-exit and goal
  continuation turns) that were still queued when the daemon stopped;
- task notifications the session could not take when they arrived
  (paused session, daemon stopping, actor not answering) and process
  exits during shutdown.

## Daemon restart and shutdown

### Background shells outlive the daemon (feature `shell_adopt`, ARCH-19)

`sxh-daemon` runs every child under a small supervisor, the **shim**:
its own binary started as `sxh-daemon __sxh_procshim <log> <status>
<cap> <managed> -- <argv…>` in its own session and process group (the
group `process.stop` and the stop escalation signal, as before). The
shim starts the command, writes the process log itself (the same ring
log, same offsets) and forwards each chunk to the daemon, which turns it
into `process.output`; when the command ends the shim writes
`<data_dir>/procs/<process_id>.status` (`{exit_code, signal?,
output_bytes, ended_at}`). A `<process_id>.shim` marker beside the log
names a process run this way. The daemon is not on the output path, so:

- **Planned restart** (`sxh daemon restart`, `runtime.restart`, SIGHUP,
  autostart upgrade): background processes (`process.start`,
  `Bash` with `run_in_background`, foreground calls moved to
  the background, `session.shell_background`) are handed over: they keep
  running, their records stay `running`, and the successor adopts them.
- **Crash** (kill -9, OOM): they simply keep running; the next daemon
  adopts them the same way.
- **Adoption** (every start): a process recorded `running` whose shim is
  alive (same pid and kernel start time) or left its status file is
  adopted, not lost: its new output is delivered as `process.output`
  again (after a planned restart from the offset the previous daemon had
  delivered, so nothing repeats or goes missing; after a crash from the
  end of the log: `process.logs` serves the rest). Output read back from
  the log after an adoption arrives as `stream: "stdout"` (the log
  combines both streams). The end is recorded as usual
  (`process.exited`), with the completion notice to the agent when the
  process notifies on exit (also for one that ended while no daemon
  ran); `process.stop` (any signal, `KILL` included) works on adopted
  processes. A
  shim killed with its group (SIGKILL) leaves no status: the process is
  recorded `exited` with `signal: "KILL"`.
- **Not adopted**: commands owned by a monitor (monitors do not survive
  a restart; their commands are stopped as below), a foreground
  `Bash` or `!` command still running (it belongs to its call:
  the shim ends it when the daemon goes away, as when the daemon held
  its pipes), and processes of a daemon without the shim (in-process
  daemons; the feature is not advertised then).
- **Closed sessions**: archiving or terminating a session stops its
  processes, adopted ones included, as before.

The rules below apply to a **stop** (SIGTERM, `runtime.shutdown`) and to
what cannot be adopted.

**A daemon restart never starts a model turn**, except the completion
notice of an adopted process that ended (it would have started one had
the daemon been up).

- **Graceful shutdown** (SIGTERM, `runtime.shutdown`), default policy
  `processes.shutdown: "stop"`: every managed process group gets
  `SIGTERM`, then `SIGKILL` after the grace period; each is recorded
  `killed` with `detail: "daemon_shutdown"` (`process.exited`). Active
  monitors end with `reason: "daemon_shutdown"` (`state: "failed"`). No
  exit turn is started; notices are held.
- With `processes.shutdown: "leave"` the process groups keep running
  after the daemon exits; their records stay `running` until the next
  start, which treats them like a crash (below).
- **Crash recovery** (on every start): processes still recorded
  `running` are marked `lost` (`process.exited {reason: "lost", detail:
  "daemon restart"}`); when the recorded process group is still alive
  and verifiably the one the daemon started (same pid **and** kernel
  start time), it is killed (`detail` says so; `processes.keep_orphans:
  true` leaves it alone). Active monitors end with `reason: "lost"`.
  Monitors are **not re-armed** after a restart, command-based or not.
  One notice per session is held.
- Queued automatic turns (sources `monitor`, `schedule`, and `system`
  process-exit / goal continuations) are removed from the queue on
  start (`turn.cancelled`, error `dequeued`) and their text is held as a
  notice instead, except in a session whose running turn is resumed
  ([turns](turns.md#6-turns-across-daemon-restarts)): its queue runs
  after that turn, as without the restart.
- Logs are kept in `<data_dir>/procs/<process_id>.log` (plus a `.base`
  sidecar once the ring dropped data) and stay readable after the
  restart.

## Configuration

```json
{
  "processes": {
    "log_cap_bytes": 0,
    "stop_grace": "5s",
    "shutdown": "stop",
    "keep_orphans": false,
    "max_running": 64,
    "max_per_session": 16,
    "auto_background_after": "0s",
    "exit_tail_lines": 20,
    "idle_reap_after": "0s",
    "quiet_checkin": "0s",
    "move_for_agent_report": false,
    "move_sleeping_for_message": true
  },
  "monitors": {
    "default_deadline": "5m",
    "max_deadline": "30m",
    "batch_window": "200ms",
    "max_lines": 200,
    "max_per_session": 16,
    "ws_allow_private": false
  }
}
```

Zero values select the defaults shown. `processes.shutdown` is `stop`
(default) or `leave`. `processes.auto_background_after` > 0 promotes a
foreground `Bash` call that runs longer than that instead of
waiting further; a value ≥ `tools.shell_timeout` promotes the call at
its timeout instead of killing it. 0 (the default) is Claude Code's rule:
the call is promoted at its own timeout, except a command whose first word
is `sleep`, which is stopped; a negative value (or
`agents.disable_background_tasks`, Claude Code's
`CLAUDE_CODE_DISABLE_BACKGROUND_TASKS`) turns promotion off.
`processes.log_cap_bytes` 0 (the default) is Claude Code's output limit: a
log keeps all output up to 5 GB; a command that writes more is killed, the
log ends with `[output truncated: exceeded 5GB disk cap]` and the output
read by the caller with `Command killed: output file exceeded 5GB`. A
positive value keeps sxh's ring log of that size (older output dropped,
offsets kept). `processes.exit_tail_lines` is accepted and
ignored: the exit notice (Claude Code's `<task-notification>`) quotes no
output.
`processes.move_for_agent_report` (off by default) moves a foreground
command that has run for a minute to the background when a subagent's
message or report waits behind it (`via: "agent_report"`);
`processes.move_sleeping_for_message` (on by default) moves a command
that waits by sleeping at once when a person's message waits behind it
(`via: "sleep_for_message"`).

### Output cap and idle reaping (BG-08)

- **Output cap**: by default (Claude Code's limit) a log keeps all output
  up to 5 GB and a command writing more is killed (see above). With a
  positive `processes.log_cap_bytes` a log keeps at most that much as a
  ring. Older output is dropped, offsets stay
  valid, `process.logs` says `truncated`, the record and
  `process.exited` carry `log_truncated: true` (the exit notice, Claude
  Code's `<task-notification>`, quotes no output and does not say so),
  and the TUI detail says `older output dropped (log
  cap)`. With the ring the process is never stopped for its output.
- **Watchdogs of a background command** (Claude Code 2.1.337), for a
  command whose exit is reported to the agent and that no monitor
  watches:
  - *Interactive prompt*: every 5 seconds the last 1024 bytes of the
    output are looked at once the command wrote nothing for 45 seconds.
    When its last line looks like a question (`(y/n)`, `[y/n]`, `(yes/
    no)`, `Do you …?`, `Would you …?`, `Shall I …?`, `Are you sure …?`,
    `Ready to …?`, `Press any key`/`Press Enter`, `Continue?`,
    `Overwrite?`) the daemon queues, once, a `<task-notification>`
    with the summary `Background command "<description>" appears to be
    waiting for interactive input`, the output tail, and `The command
    is likely blocked on an interactive prompt. Kill this task and
    re-run with piped input (e.g., `echo y | command`) or a
    non-interactive flag if one exists.` (`source: "system"`,
    `metadata.trigger: "process_stalled"`). The command keeps running.
  - *Background time limit*, only in a session nobody watches (`-p`,
    the SDK; subagents of such a session included): the command is
    stopped when it has run for its limit, the `timeout` of a
    `run_in_background` call or else 30 minutes (10 minutes for a
    single-prompt `-p` run; `BASH_DEFAULT_BACKGROUND_TIMEOUT_MS` raises
    the 30), never under the Bash default timeout and at most 2 hours
    (or `BASH_MAX_TIMEOUT_MS` when that is longer). A command moved to
    the background for a message gets the timeout it was started with
    on top. The record ends `killed` with `detail: "background time
    limit"`; the notification's summary is `Background command
    "<description>" was stopped after reaching its background time
    limit` and after `</task-notification>` comes `<note>This is the
    background time limit, not a failure of the command: it applies
    however the command was moved to the background. A command that
    needs longer can pass a `timeout` up to <max> ms with
    `run_in_background`.</note>` (`metadata.trigger:
    "process_deadline"`). In such a session the `Bash` description and
    the `run_in_background` parameter state the limit, and a moved
    command's result says `If it is still running after <d> in the
    background, it will be stopped and you will be notified.`
  - *Quiet check-in*, off by default as Claude Code's flag without its
    server (`processes.quiet_checkin`, at least `10s`): after that long
    without output, while the session is idle and the user sent nothing
    since, the summary is `Background command "<description>" is still
    running after <d>, with no new output for <d>` (`metadata.trigger:
    "process_checkin"`); the interval doubles after each check-in.
- **Background tasks off.** With `agents.disable_background_tasks`
  (`SXH_DISABLE_BACKGROUND_TASKS`) or `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS`
  set to a true value in the session's environment, `Bash` has no
  `run_in_background` parameter (one that is sent is ignored: the
  command runs in the foreground) and blocks no foreground `sleep`;
  `tool.background` (Ctrl+B) fails with a conflict whose message ends
  `Background tasks are disabled in this session.`; no command moves at
  its timeout or for a message; MCP calls do not move either.
- **Idle reaping** is explicit and **off by default** (`idle_reap_after:
  "0s"`): sxh never kills a background process on its own. Set
  `processes.idle_reap_after` to stop a managed process that wrote no
  output (stdout or stderr) for that long. Processes watched by an
  active monitor are left alone (the monitor deadline bounds them). A
  reap stops the process like a user stop (SIGTERM, SIGKILL after
  `stop_grace`); the record ends `killed` with `detail: "reaped: idle
  for <d> (processes.idle_reap_after)"`; the daemon logs `procs: reaping
  idle process` (process, session, name, command) at INFO, and the
  reaper's start at INFO; a notice (kind `reaped`) is held for the
  agent's next user turn (a reap never starts a turn). The TUI shows
  `stopped · idle for <d>` in the tasks list and `Stopped (idle for <d>)`
  on the tool row.

Deleting a session deletes the output files of its processes and monitors.
