# Protocol: the SDK control protocol of `sxh -p`

`sxh -p --input-format stream-json --output-format stream-json` speaks
Claude Code 2.1.351's SDK control protocol on its standard input and
output, so an Agent SDK host can drive sxh as it drives Claude Code. It is
a protocol of the `sxh` client, not of sxh-daemon: every request is served
with the daemon's existing methods (listed below), and the daemon has no
new method, event or capability for it. The facts, Claude Code's answers
and what sxh leaves out are in
[cc-parity/knowledge/15-headless-and-sdk.md](../cc-parity/knowledge/15-headless-and-sdk.md#sdk-control-protocol-21351-probed-2026-12-18).

## Messages

- Host to sxh: `user` messages (queued in order; one turn each) and
  `{"type": "control_request", "request_id", "request": {"subtype", …}}`.
  Control requests are answered at once, also while a turn runs.
- sxh to host: the stream-json messages of each turn (an `system/init`
  per turn), `control_response` `{"response": {"subtype": "success",
  "request_id", "response"?}}` or `{"subtype": "error", "request_id",
  "error", "error_code"?}`, `command_lifecycle` for user messages with a
  `uuid` (`queued`, `started`, `completed`, `cancelled`), `system/status`
  after a mode change, and its own `control_request`s.
- A `control_request` without `request` ends the run with status 1.

## Requests and the daemon methods behind them

| Subtype | Daemon methods |
|---|---|
| `initialize` | `commands.list`, `agent.definitions.list`, `output_style.list`, `model.list`, `sandbox.status`; options: `session.configure` (`system_prompt`, `system_prompt_replace`, `append_system_prompt`, `json_schema`, `agents`, `settings` for hooks, `mcp_config` for SDK MCP servers) |
| `interrupt`, `end_session` | `turn.cancel` |
| `set_permission_mode`, `set_model`, `set_max_thinking_tokens`, `apply_flag_settings` | `session.configure` (`permission_mode`, `model`, `thinking`, `settings`) |
| `mcp_status`, `mcp_reconnect`, `mcp_toggle`, `mcp_authenticate`, `mcp_set_servers`, `channel_enable` | `mcp.list`, `mcp.restart`, `mcp.set_enabled`, `mcp.authenticate`, `session.configure` (`mcp_config`, `mcp_channels`) |
| `get_usage`, `get_context_usage`, `get_settings` | `session.usage`, `session.context`, `model.list`, `session.get` |
| `reload_plugins`, `reload_skills` | `extensions.reload`, `plugin.list`, `skills.list` |
| `stop_task`, `get_task_output` | `process.stop` (else `session.terminate` of an agent), `process.get`, `process.logs` |
| `rewind_conversation`, `generate_session_title`, `side_question` | `session.rewind`, `session.generate_name`, `session.side_query` |
| `cancel_async_message`, `rewind_files`, `seed_read_state`, `remote_control` | none (the queue of `sxh -p`; fixed answers) |

## Requests sxh sends

- `can_use_tool` with `--permission-prompt-tool stdio`: each pending
  approval of the turn (`permission.get` for its grant options) is sent
  to the host; its answer is `permission.approve` (with `updated_input`,
  and the scope or mode its `updatedPermissions` names when the approval
  offers it) or `permission.deny` (`interrupt: true` also cancels the
  turn). `sxh -p` attaches as approver.
- `hook_callback`: initialize's `hooks` become `http` hooks of the
  session's flag settings whose URL is a local endpoint of `sxh -p`
  (127.0.0.1, a random port and path); the daemon posts the hook input
  there, the host's answer is the hook's output.
- `mcp_message`: the `sdkMcpServers` of initialize (the `--mcp-config`
  entries of type `sdk`) become `http` servers of the session's dynamic
  scope at the same endpoint; each JSON-RPC message the daemon posts goes
  to the host, its `mcp_response` is the answer. They are listed with
  source `sdk`.

## Capabilities

`system/init` lists `interrupt_receipt_v1`, `interrupt_cancel_queued_v1`,
`msg_lifecycle_v1`, `reload_plugins_refuse_if_busy_v1` and
`get_usage_detached_v1`; initialize's own `capabilities` lists
`reload_plugins_refuse_if_busy_v1` and `get_usage_detached_v1`.
