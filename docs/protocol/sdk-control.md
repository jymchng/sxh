# Protocol: the SDK control protocol of `sxh -p`

`sxh -p --input-format stream-json --output-format stream-json` speaks
Claude Code 2.1.351's SDK control protocol on its standard input and
output, so an Agent SDK host can drive sxh as it drives Claude Code. It is
a protocol of the `sxh` client, not of sxh-daemon: every request is served
with the daemon's existing methods (listed below). The daemon has no new
method or event for it; its additions are the `permission_prompt_tool`
value `"stdio"` (feature `permission_prompt_tool_stdio`,
[launch flags](launch-flags.md)), which leaves the prompts, questions and
plan approvals to `sxh -p`, and the `X-Sxh-Hook-Callback-Failure`
response header of an `http` hook (below, `hook_callback`). The facts, Claude Code's answers
and what sxh leaves out are in
[cc-parity/knowledge/15-headless-and-sdk.md](../cc-parity/knowledge/15-headless-and-sdk.md#sdk-control-protocol-21351-probed-2026-12-18).

## Messages

- Host to sxh: `user` messages (queued in order; one turn each; a message
  sent while a turn runs waits for the next turn, it is not folded into the
  running one) and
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

## Requests and the daemon methods behind them

| Subtype | Daemon methods |
|---|---|
| `initialize` | `commands.list`, `agent.definitions.list`, `output_style.list`, `model.list`, `sandbox.status`; options: `session.configure` (`system_prompt`, `system_prompt_replace`, `append_system_prompt`, `json_schema`, `agents`, `settings` for hooks, `mcp_config` for SDK MCP servers) |
| `interrupt`, `end_session` | `turn.cancel` |
| `interrupt {send_now: true, message_uuid?}` | `turn.cancel` when a named (or any) user message waits behind a running turn: `send_now: "stopped"`, the turn ends as an interrupt and the waiting messages run; `"delivering"` when nothing runs; `"nothing_waiting"` (nothing done) when no such message waits. `still_queued` as for `interrupt` (`interrupt_send_now_v1`) |
| `set_permission_mode`, `set_model`, `set_max_thinking_tokens`, `apply_flag_settings` | `session.configure` (`permission_mode`, `model`, `thinking`, `settings`) |
| `mcp_status`, `mcp_reconnect`, `mcp_toggle`, `mcp_authenticate`, `mcp_set_servers`, `channel_enable` | `mcp.list`, `mcp.restart`, `mcp.set_enabled`, `mcp.authenticate`, `session.configure` (`mcp_config`, `mcp_channels`) |
| `get_usage`, `get_context_usage`, `get_settings` | `session.usage`, `session.context`, `model.list`, `session.get`, `settings.get` |
| `reload_plugins`, `reload_skills` | `extensions.reload`, `plugin.list`, `skills.list` |
| `stop_task`, `get_task_output` | `process.stop` (else `session.terminate` of an agent), `process.get`, `process.logs` |
| `rewind_conversation`, `generate_session_title`, `side_question` | `session.rewind` (with `replaces_restart: true` also `process.list` and `process.stop` of the removed turns' running background commands), `session.generate_name`, `session.side_query` |
| `cancel_async_message`, `rewind_files`, `seed_read_state`, `remote_control` | none (the queue of `sxh -p`; fixed answers) |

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
kept assistant message), from the messages the run wrote.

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
`msg_lifecycle_v1`, `ask_user_question_unanswered_v1`,
`lifecycle_wakeup_source_v1`, `sdk_mcp_tools_list_changed`,
`sdk_mcp_manifests`, `reload_plugins_refuse_if_busy_v1`,
`get_usage_detached_v1`, `rewind_replaces_restart_v1`,
`rewind_replaces_restart_v2` and `lifecycle_idle_v1`; initialize's own
`capabilities` lists `reload_plugins_refuse_if_busy_v1`,
`get_usage_detached_v1`, `rewind_replaces_restart_v1` and
`rewind_replaces_restart_v2`. Not listed: `interrupt_requeue_taken_v1`
(sxh does not fold a message into the running turn, so there is
nothing taken to put back).
