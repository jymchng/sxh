# Protocol: the SDK control protocol of `sxh -p`

`sxh -p --input-format stream-json --output-format stream-json` speaks
Claude Code 2.1.351's SDK control protocol on its standard input and
output, so an Agent SDK host can drive sxh as it drives Claude Code. It is
a protocol of the `sxh` client, not of sxh-daemon: every request is served
with the daemon's methods (listed below). The daemon's additions for it
are the `permission_prompt_tool`
value `"stdio"` (feature `permission_prompt_tool_stdio`,
[launch flags](launch-flags.md)), which leaves the prompts, questions and
plan approvals to `sxh -p`, the `X-Sxh-Hook-Callback-Failure`
response header of an `http` hook (below, `hook_callback`), and, for the
messages sent while a turn works (below, "Messages sent while a turn
works"), `turn.cancel {put_back}` with `turn.queued_put_back` (feature
`cancel_put_back`), the ephemeral `model.requesting` (feature
`model_requesting`) and `joined` in `turn.started`
([turns](turns.md#93-put-back-on-interrupt-feature-cancel_put_back)). The facts, Claude Code's answers
and what sxh leaves out are in
[cc-parity/knowledge/15-headless-and-sdk.md](../cc-parity/knowledge/15-headless-and-sdk.md#sdk-control-protocol-21351-probed-2026-12-18).

## Messages

- Host to sxh: `user` messages (queued in order; a message sent while a
  turn works goes to the daemon's queue, where the running turn takes it
  in after its next tool result or it starts the next turn: "Messages
  sent while a turn works" below) and
  `{"type": "control_request", "request_id", "request": {"subtype", …}}`.
  Control requests are answered at once, also while a turn runs.
- sxh to host: the stream-json messages of each turn (an `system/init`
  per turn), `control_response` `{"response": {"subtype": "success",
  "request_id", "response"?}}` or `{"subtype": "error", "request_id",
  "error", "error_code"?}`, `command_lifecycle` for user messages with a
  `uuid` (`queued`, `started`, `completed`, `cancelled`), `system/status`
  after a mode change, and its own `control_request`s.
- `command_lifecycle` `cancelled` carries `idle: true` when, as it is
  written, no turn is under way and no user message waits
  (`lifecycle_idle_v1`).
- A turn that fails (an API error as its result, `is_error: true`) ends
  its message as `cancelled` (with `idle` as above), and the run goes on
  with the next message; the run's exit status is the last turn's
  (Claude Code 2.1.353).
- A `user` message with empty content (`""`, `[]`, or text blocks
  without text) runs a turn whose prompt is `(no content)` (Claude Code
  2.1.352). A message of other blocks only (images) runs none.
- A stream-json run writes `{"type": "system", "subtype":
  "model_fallback", "uuid", "trigger", "original_model",
  "fallback_model", "content", "session_id", "written_at"}` before the
  first message of the model a turn switched to (the daemon's
  `model.fallback`, [models](models.md)): `trigger` is `model_not_found`
  (the model is not available, or access is denied), `last_resort` (an
  error no retry mends) or `overloaded`; `content` is the notice with
  the models' names ("Switched to Opus 5 because Opus 5.5 is not
  available").
- Scheduled fires: while the run is idle, a turn the daemon starts by
  itself for one of the session's schedules (turn metadata `source`
  `schedule`: a CronCreate job, a ScheduleWakeup) is followed as the run's
  next turn (`session.get` polled every 300 ms, `turn.get`): a
  `command_lifecycle` `started` with a fresh `command_uuid` and
  `wakeup_source` (`loop_wakeup` for a ScheduleWakeup, `schedule_wakeup`
  for any other fire; no `queued`), the turn's messages and result
  (without `user_message_uuid`), then `completed`
  (`lifecycle_wakeup_source_v1`).
- A `control_request` without `request` ends the run with status 1.

## Messages sent while a turn works

As Claude Code 2.1.351 (captures cc-2.1.351/sdkctl `sdk2-rq2`,
`sdk3-rq3`, `sdk3-foldint`, `sdk3-join`; parity scenarios `sdk/requeue`,
`sdk/foldint`, `sdk/join`):

- A plain `user` message that arrives while a turn works is submitted to
  the daemon's queue at once (`turn.submit {queue: true}`), in order. A
  slash command, an empty message and everything behind them stay with
  `sxh -p` and run at their turn. `cancel_async_message`, `interrupt
  {cancel_queued}`, `end_session` and the end of the run take such a
  message out of the daemon's queue again (`turn.cancel` of the queued
  turn).
- **Taken mid-turn.** After the running turn's next tool result the
  daemon delivers the queued prompts into it (`turn.queued_delivered
  {delivered: "mid_turn"}`; the model reads "The user sent a new message
  while you were working: …"). `sxh -p` writes `command_lifecycle`
  `started` for the message, names its uuid in the turn's later lines
  (`system/status` `requesting`'s `user_message_uuids`, the result's
  `user_message_uuids`; the result's `user_message_uuid` stays the
  message that started the turn), and ends its lifecycle before the
  turn's result: `completed`, or `cancelled` when the turn was
  interrupted. The message that started the turn ends after the result.
- **Starting the next turn together.** The queued prompts still waiting
  when the turn ends start one turn (`turn.started {joined}`,
  `turn.queued_delivered {delivered: "turn_start"}`): `started` for each,
  then the turn's `system/init` with every uuid in `user_message_uuids`.
  In a print session the model gets them as one text, a line each. The
  result's `user_message_uuid` is the last of them, and each is
  `completed` (or `cancelled`) after the result, in order.
- **`system/status` `requesting`** (with `--include-partial-messages`) is
  written before every model request of the turn (`model.requesting`),
  with `user_message_uuids`.
- **Put back on interrupt** (`interrupt_requeue_taken_v1`). A `user`
  message with a `uuid` and `requeue_if_interrupted_within_ms` (a whole
  number from 1; above 10000 it counts as 10000) that the turn took
  mid-turn goes back to the queue when a plain `interrupt` (no
  `cancel_queued`) arrives before the model's answer to it began and no
  later than that many milliseconds after the `requesting` status of the
  request that carries it (any time before that status). Only the last
  message the turn took can go back, and at most once. `sxh -p` sends
  `turn.cancel {put_back: <its queued turn>}`; when the daemon put it
  back (`turn.queued_put_back`), the output is `command_lifecycle`
  `queued` for it again, the interrupt's answer `{"still_queued": [uuid,
  …], "put_back": [uuid]}`, the interrupted turn's result without that
  uuid, the starter's `cancelled` (not idle), and then the message's own
  turn: `started`, `system/init`, the result with its uuid, `completed`.
  When the daemon did not (the model had begun to answer), the answer
  has no `put_back` and the message is `cancelled` with the turn.
  `cancel_async_message` can still withdraw a message put back.

## Requests and the daemon methods behind them

| Subtype | Daemon methods |
|---|---|
| `initialize` | `commands.list`, `agent.definitions.list`, `output_style.list`, `model.list`, `sandbox.status`; options: `session.configure` (`system_prompt`, `system_prompt_replace`, `append_system_prompt`, `json_schema`, `agents`, `settings` for hooks, `mcp_config` for SDK MCP servers) |
| `interrupt`, `end_session` | `turn.cancel` (of the running turn, and of the queued turns that carry the messages `cancel_queued` or `end_session` drop); `turn.cancel {put_back}` for a message to put back |
| `interrupt {send_now: true, message_uuid?}` | `turn.cancel` when a named (or any) user message waits behind a running turn: `send_now: "stopped"`, the turn ends as an interrupt and the waiting messages run; `"delivering"` when nothing runs; `"nothing_waiting"` (nothing done) when no such message waits. `still_queued` as for `interrupt` (`interrupt_send_now_v1`) |
| `set_permission_mode`, `set_model`, `set_max_thinking_tokens`, `apply_flag_settings` | `session.configure` (`permission_mode`, `model`, `thinking`, `settings`) |
| `set_proactivity_level` (`{level, offer_bypass?}`; answer `{level, permissionMode}`) | `session.configure` (`proactivity_level`, `permission_mode`): the level and the mode it asks for, auto mode first and the level's other mode when the daemon refuses it; needs `--proactivity` at launch or `proactivity: true` on `initialize`, and is refused in a bare session, with `CLAUDE_CODE_DISABLE_ATTACHMENTS` or `CLAUDE_CODE_DISABLE_PROACTIVITY` |
| `mcp_status`, `mcp_reconnect`, `mcp_toggle`, `mcp_authenticate`, `mcp_set_servers`, `channel_enable` | `mcp.list`, `mcp.restart`, `mcp.set_enabled`, `mcp.authenticate`, `session.configure` (`mcp_config`, `mcp_channels`) |
| `get_usage`, `get_context_usage`, `get_settings` | `session.usage`, `session.context`, `model.list`, `session.get`, `settings.get` |
| `reload_plugins`, `reload_skills` | `extensions.reload`, `plugin.list`, `skills.list` |
| `stop_task`, `get_task_output` | `process.stop` (else `session.terminate` of an agent), `process.get`, `process.logs` |
| `rewind_conversation`, `generate_session_title`, `side_question` | `session.rewind` (with `replaces_restart: true` also `process.list` and `process.stop` of the removed turns' running background commands), `session.generate_name`, `session.side_query` |
| `cancel_async_message` | the queue of `sxh -p`; `turn.cancel` of the queued turn when the daemon's queue carries the message |
| `rewind_files`, `seed_read_state`, `remote_control` | none (fixed answers) |

## Requests sxh sends

- `can_use_tool` with `--permission-prompt-tool stdio`: each pending
  approval of the turn (`permission.get` for its grant options) is sent
  to the host; its answer is `permission.approve` (with `updated_input`,
  and the scope or mode its `updatedPermissions` names when the approval
  offers it) or `permission.deny` (`interrupt: true` also cancels the
  turn). `sxh -p` attaches as approver. The session's `permission_prompt_tool`
  is `"stdio"`, so the daemon offers AskUserQuestion, EnterPlanMode and
  ExitPlanMode and leaves their interactions pending: each is sent as a
  `can_use_tool` with the tool's input (`{questions}` with `multiSelect`,
  or `{plan, planFilePath}`) and `requires_user_interaction: true`. Allow
  with `updatedInput.answers` (`{question: label}`, labels of a
  multi-select question joined by `", "`, other text is the free answer)
  is `interaction.answer`; allow approves a plan; deny declines the
  questions (`interaction.cancel`) or rejects the plan with its `message`
  as feedback.
- `hook_callback`: initialize's `hooks` become `http` hooks of the
  session's flag settings whose URL is a local endpoint of `sxh -p`
  (127.0.0.1, a random port and path); the daemon posts the hook input
  there, the host's answer is the hook's output. A matcher's `onFailure`
  goes with it. When the host answers with an error, or with an answer
  that is not a hook's output (a `permissionDecision` other than
  `allow`, `deny`, `ask` or `defer`, a `decision` other than `approve`
  or `block`, a `continue` that is not a boolean), `sxh -p` writes
  `system/informational` (`level` `warning`, `tag`
  `hook_callback_failed`) and the host's error on stderr; with
  `onFailure: "block"` (ignored on Stop, SubagentStop, TaskCompleted and
  TeammateIdle) the endpoint answers 502 with the header
  `X-Sxh-Hook-Callback-Failure: Hook callback <id> failed: …`, which the
  daemon's `http` hook reads as a failed callback (`[callback]: failed;
  blocking because onFailure is "block"`); otherwise the answer is read
  as empty. A PreToolUse `ask` with `permissionDisplay {title,
  description, displayName}` words the `can_use_tool` request of that
  call: `title`, `description`, `display_name`, `decision_reason_code`
  `host_worded`, `suppress_always_allow_rule` and `default_to_no`, no
  suggestions.
- `can_use_tool` also carries `blocked_path` for a simple Bash write
  command (`touch`, `mkdir`, `rm`, `rmdir`, `tee`: the first operand;
  `cp`, `mv`: the last) and `server_policy_ask_only: true` for a tool of
  the host's SDK server whose ask is not escalated (no ask rule, protected
  path or other reason beyond the default question: the
  `permission.requested` payload has no `escalated`), outside plan mode.
- AskUserQuestion: `updatedInput.annotations[question]` (`unanswered`
  `skipped`, `replied_in_chat` or `dismissed`, `notes`, `preview`) goes to
  `interaction.answer`'s `annotations`; a question marked unanswered needs
  no answer (`ask_user_question_unanswered_v1`).
- `mcp_message`: the `sdkMcpServers` of initialize (the `--mcp-config`
  entries of type `sdk`) become `http` servers of the session's dynamic
  scope at the same endpoint; each JSON-RPC message the daemon posts goes
  to the host, its `mcp_response` is the answer (the client offers the
  server no capability, as Claude Code). They are listed with source
  `sdk`; `mcp_status` lists them (transport `sdk`, scope `dynamic`) once
  the first turn started, as Claude Code connects them then. The
  endpoint also serves the server's GET event stream: an `mcp_message`
  the host sends (a notification such as
  `notifications/tools/list_changed`) goes down it to the daemon's MCP
  client, which lists the tools again (`sdk_mcp_tools_list_changed`).
  `sdkMcpServerManifests` of initialize are checked: the answer's
  `sdk_mcp_manifests_parked` gives `parked` for each named server's
  usable manifest and `protocol_version_mismatch` when its
  `initializeResult` names a protocol other than `2025-11-25`; the
  servers are still connected with the full handshake, as Claude Code
  does (`sdk_mcp_manifests`).

## Results

In SDK mode a result also carries `first_request_input_tokens` (the
turn's first response's input tokens, cache reads included),
`first_request_cache_read_input_tokens` and `request_sent_wall_ms` (Unix
ms of that request). An interrupted turn's result counts one more turn and
has no `api_error_status` or timings when nothing arrived, as Claude
Code's. The `initialize` answer also carries `pending_permission_requests`
and `pending_user_dialog_requests` (empty: sxh asks each pending prompt
again with `can_use_tool`), `work_in_flight` (running processes, the
session's cron jobs and wake-ups, busy), `feedback_mode` `disabled`, the
`remote_control_*` flags `false` and `user_output_styles_dir`, the hook
promises (`hooks_applied` when initialize gave hooks,
`hook_on_failure_supported`, `hooks_when_unanswered_kept: 0`,
`other_hook_ask_outranks_host`, and `host_worded_asks` and
`host_worded_ask_rules` with hooks or `--permission-prompt-tool stdio`),
commands' `hostLineRunsOwn` (`compact`, `auto-mode-setup`,
`autocompact`) and the models' `supportsFastMode`, `supportsAutoMode`
and `supportsThinkingOff`.

`rewind_conversation` answers `targetMessageUuid`,
`removedUserMessageUuids`, `firstRemovedUuids` (the first removed
turn's user message and the uuids of its messages), `lastKeptUuids`
(the same for the last kept turn) and `precedingAssistantUuid` (the last
kept assistant message), from the messages the run wrote. A request it
does not carry out answers success with `{"rewound": false,
"prefillText": null, "precedingAssistantUuid": null, "error",
"reason"}`, checked in this order:

| `reason` | `error` | when |
|---|---|---|
| `turn_running` | `turn running` | a turn runs, or a message is starting one |
| `target_not_found` | `target not found` | no user message of the run has `target_message_uuid` |
| `would_cut_more` | `more than an unanswered message would be cut` | `if_unanswered: true`, and the target is not the last user message or an assistant message answered it |
| `stale_target` | `stale target` | the target is not the last user message |
| `open_elsewhere` | `open elsewhere` | `refuse_if_open_elsewhere: true`, and another client is attached to the session (`session.overview` `attached_clients` above one) |
| `failed` | the daemon's error | `session.rewind` failed |

`if_unanswered` and `refuse_if_open_elsewhere` count only as the boolean
`true`. With `if_unanswered`, `removedUserMessageUuids` lists the cut
message and the line of its stop (`rewind_if_unanswered_v1`,
`rewind_refuse_if_open_elsewhere_v1`).

`mcp_set_servers` answers `{added, removed, errors}` once the added
servers connected or failed (at most 5 s). With `connect_in_background:
true` (the boolean) it answers at once and adds `pending`: the servers
the request started, and any other it names that is still connecting;
the key is there, also when empty, only on such a request. `mcp_status`
tells how each ends (`mcp_set_servers_starts_in_v1`).
As Claude Code 2.1.353 does, `added` and `removed` keep the request's
order (not sorted): `type: "sdk"` servers the host serves itself come
first and are listed by `mcp_status` with `transport`, `scope` and
`source` `sdk`; they are never in `pending`.

A permission request the host answers with `behavior: "deny"` under
`--permission-prompt-tool stdio` reaches the model as the host's
`message`, bare (Claude Code 2.1.353).

`mcp_status` lists a server the host set with its `config` as given,
`transport`, and `scope` and `source` `dynamic`. With
`--include-partial-messages` every `result` has `begun_message_ids`,
empty when the turn was stopped before a response began.

`initialize`'s `commands` entry of a bundled workflow has `source:
"workflow"` beside its `descriptionEnding`.

`get_context_usage` answers the `/context` categories with their `id`,
Claude Code's theme `color` and `kind` (`used`, `deferred` with
`isDeferred`, `buffer`, `free`), `gridRows` (10×10, 20×10 from a million
tokens: `{color, isFilled, categoryName, tokens, percentage,
squareFullness}`), `totalTokens` (used categories), `percentage`,
`model`, `mcpTools`, `agents`, `skills`, `autoCompactThreshold` and
`isAutoCompactEnabled`. `get_settings` answers `sources`
(`userSettings`, `projectSettings`, `localSettings`, `flagSettings`,
`policySettings`: the files `settings.get` reports loaded), `effective`
(merged; lists joined) and `applied` with Claude Code's keys.

## Capabilities

`system/init` lists, in Claude Code's order, `interrupt_receipt_v1`,
`interrupt_cancel_queued_v1`, `interrupt_send_now_v1`,
`interrupt_requeue_taken_v1`, `msg_lifecycle_v1`, `ask_user_question_unanswered_v1`,
`lifecycle_wakeup_source_v1`, `sdk_mcp_tools_list_changed`,
`sdk_mcp_manifests`, `reload_plugins_refuse_if_busy_v1`,
`get_usage_detached_v1`, `mcp_set_servers_starts_in_v1`,
`rewind_replaces_restart_v1`, `rewind_replaces_restart_v2`,
`rewind_refuse_if_open_elsewhere_v1`, `lifecycle_idle_v1` and
`rewind_if_unanswered_v1`; initialize's own
`capabilities` lists `reload_plugins_refuse_if_busy_v1`,
`get_usage_detached_v1`, `mcp_set_servers_starts_in_v1`,
`rewind_replaces_restart_v1`, `rewind_replaces_restart_v2`,
`rewind_refuse_if_open_elsewhere_v1` and `rewind_if_unanswered_v1`
(the three of Claude Code 2.1.353 among them).
