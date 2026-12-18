# Claude Code 2.1.351: the SDK control protocol of `-p` (2026-12-18)

Live probes of Claude Code 2.1.351, offline: scratch HOME and
CLAUDE_CONFIG_DIR, dummy ANTHROPIC_API_KEY, the parity stub
(tests/parity/cmd/parity-stub) as ANTHROPIC_BASE_URL, HTTPS_PROXY on a dead
local port. Each run is

    claude -p --input-format stream-json --output-format stream-json --verbose [args]

driven by `drive.py` (writes the `stepsN.json` lines on stdin, answers the
CLI's own control requests, prints every line with its time; `>>` = sent to
the CLI, `<<` = written by it, `!!` = stderr). Scrubbed: the home folder is
`/home/sxh-user1` (same length), the pid is 100000.

| File | What |
|---|---|
| probe1 | initialize, set_permission_mode, set_model, mcp_status, get_context_usage, get_settings, an unknown subtype, interrupt while idle, set_max_thinking_tokens, get_usage |
| probe2 | `--permission-prompt-tool stdio`: a Bash call answered by `can_use_tool` (allow, updatedInput); a `PreToolUse` callback hook registered in initialize (`hook_callback`) |
| probe3 | two user messages with uuids (the second queued), `interrupt` during the first: `still_queued`, the `command_lifecycle` messages, the interrupted result |
| probe4 | initialize twice, invalid and refused permission modes, set_model edge cases, mcp_reconnect/mcp_toggle of an unknown server, rewind_files, reload_plugins, stop_task, cancel_async_message, apply_flag_settings + get_settings, seed_read_state, mcp_set_servers, get_task_output, rewind_conversation, generate_session_title, end_session (ends the process: the rest went unanswered) |
| probe5 | the rest: mcp_message to an unknown server, reload_skills, elicitation (unsupported), mcp_authenticate, side_question (with control_request_progress), channel_enable, mcp_call, remote_control, rewind_conversation, interrupt cancel_queued, auto and dontAsk modes, missing fields, mcp_set_servers + mcp_status + mcp_toggle, a control_request without `request` (stderr `Error: Missing request on control_request`, exit) |
| probe6 | an SDK MCP server (`{"type":"sdk"}` in --mcp-config, `sdkMcpServers` in initialize) that does not answer: initialize waits ~30 s; a `can_use_tool` request that is never answered (`Tool permission request failed: AbortError: Stream closed` once stdin closes) |
| probe7 | the same SDK MCP server answering `mcp_message` (initialize, notifications/initialized, tools/list, tools/call), and its tool's `can_use_tool` (`mcp_server {name, source: "sdk"}`) |

The spec drawn from these probes and the bundle's schema texts is in
docs/cc-parity/knowledge/15-headless-and-sdk.md ("SDK control protocol").

## Parity scenario `sdk` (tests/parity/scenarios/sdk.json)

The harness drives both programs with the same stdin steps (`sdk` mode,
tests/parity/sdk.go); Claude Code's normalized shapes are the goldens
tests/parity/testdata/golden/sdk_*.json. Findings of its runs:

- A non-JSON stdin line: `Error parsing streaming input line
  (type=unknown, 1 chars): SyntaxError`, exit 1 (the driver now sends
  compact JSON lines).
- `mcp_status` before the first turn lists no SDK server; after it the
  entry is `{name, status, serverInfo, transport: "sdk", scope:
  "dynamic", source: "sdk", tools: [{name, annotations: {}}]}`.
- The MCP initialize sent to an SDK server has `capabilities: {}`.
- `set_permission_mode` plan then default, before any turn: the first
  turn still gets `## Exited Plan Mode`.
- AskUserQuestion with stdio: `can_use_tool` with
  `requires_user_interaction: true` and no `permission_suggestions`.
- An MCP tool's `can_use_tool` carries `server_policy_ask_only: true`
  (an SDK server's tool; sxh does not send it).
- The interrupted turn's result: `num_turns` 2, no `api_error_status`,
  no timings, `total_cost_usd` 0.
- The initialize answer has top-level `pending_permission_requests` and
  `pending_user_dialog_requests` (`[]`).
