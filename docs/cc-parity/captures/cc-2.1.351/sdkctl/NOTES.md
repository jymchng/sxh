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

## sdk2 probes (2026-12-18)

Claude Code 2.1.351 offline (scratch HOME and CLAUDE_CONFIG_DIR, dummy key,
the parity stub as ANTHROPIC_BASE_URL, HTTPS_PROXY on a dead port), driven
by drive.py with `--permission-prompt-tool stdio` (ctx and man also
`--mcp-config` with an SDK server `calc`). `sdk2-<name>.steps.json` is the
stdin script, `sdk2-<name>.txt` the output (the home folder scrubbed to
`/home/<username>/<probe-d>`, the user name to `<user-n>`).

| Probe | What it shows |
|---|---|
| q2a | AskUserQuestion answered with `annotations[q].unanswered: "skipped"` for one of two questions: the result names it "The user skipped question 2; a skip is not a yes." |
| q2b | the same with `replied_in_chat`: "[From the app, not the user: a chat message closed these questions …]" with the choices made so far |
| rw0 | rewind_conversation without `replaces_restart`: the removed turn's background command keeps running; the answer's `targetMessageUuid`, `removedUserMessageUuids`, `firstRemovedUuids`, `lastKeptUuids`, `precedingAssistantUuid` |
| hf0 | a hook_callback answered with an error: `system/informational` `hook_callback_failed` "… Its answer was treated as empty.", the error on stderr, the call runs |
| hf1 | an invalid answer (`permissionDecision: "bogus"`) with `onFailure: "block"`: the warning says the failure counts as a block and the call is blocked |
| gs | get_settings after apply_flag_settings: sources in the order user, project, local, flag, policy; effective merged; the applied keys |
| ctx | get_context_usage with an SDK MCP server: ids, colors, gridRows, autocompactSource, messageBreakdown, apiUsage |
| man | initialize with `sdkMcpServerManifests`: `sdk_mcp_manifests_parked` and the full MCP handshake still run |
| rq2 | a user message sent while a tool runs is folded into the turn after the tool result; with `requeue_if_interrupted_within_ms` an interrupt puts it back (`put_back`) and it runs as its own turn (built in sxh by sdk3, 2026-12-20; this script never reached the put-back, see sdk3-rq3 below) |

The parity variants of tests/parity/scenarios/sdk.json (control, mcp,
interrupt, question, sendnow, requeue, idle, unanswered, cron,
listchanged, manifests, rewind, hookfail, hookask, context) repeat these
against both programs; their goldens are tests/parity/testdata/golden/sdk_*.json.

## sdk3 probes (2026-12-20)

Claude Code 2.1.351 offline as above (scratch HOME and CLAUDE_CONFIG_DIR,
dummy key, the parity stub as ANTHROPIC_BASE_URL with `sdk3-stub.json`,
HTTPS_PROXY on a dead port), driven by drive.py with `-p --input-format
stream-json --output-format stream-json --verbose
--permission-prompt-tool stdio --include-partial-messages`.
`sdk3-<name>.steps.json` is the stdin script (`sleep` in seconds),
`sdk3-<name>.txt` the output: `>>` a line sent, `<<` a line read, `!!`
stderr, with the seconds since the start. The home folder is scrubbed to
`/home/<user-nm>`, the host name to `<hostname>`.

| Probe | What it shows |
|---|---|
| fold | a user message sent while a tool runs is taken into the turn after the tool result: `command_lifecycle` `started` for it, `system/status` `requesting` with both uuids before the next request, its `completed` BEFORE the turn's result, the starter's `completed` after; the result's `user_message_uuid` is the starter's, `user_message_uuids` both. Only the first assistant line of the turn carries `user_message_uuid`. `status requesting` is written before every model request of a turn (with `--include-partial-messages` only) |
| rq3 | the same with `requeue_if_interrupted_within_ms: 10000` on the second message and an `interrupt` 0.5 s after the `requesting` status that names it: `command_lifecycle` `queued` for it again, the answer `{"still_queued":[uuid],"put_back":[uuid]}`, "[Request interrupted by user]", the result `error_during_execution` (`user_message_uuids` the starter only, `num_turns` 3, `terminal_reason` `aborted_streaming`, `begun_message_ids` the first response, no `first_request_*`, errors `[ede_diagnostic] … stop_reason=tool_use`), the starter `cancelled` (no `idle`), then the message's own turn: `started`, init, `requesting` with its uuid alone, a request whose last user message is `[tool_result, "[Request interrupted by user]\n", the prompt]` (the "while you were working" text is gone), result `success`, `completed`, exit 0. sdk2's rq2 never showed `put_back`: without `--include-partial-messages` there is no `requesting` status, so its script's wait timed out and the interrupt came after the answer |
| foldint | the same without the requeue field: the answer is `{"still_queued":[]}`, the taken message is `cancelled` BEFORE the result, the result names both uuids, then the starter is `cancelled` with `idle: true`; exit 1 |
| join | two messages sent while a turn without tools works: both `queued`; when the turn ends they start ONE turn: `started`, `started`, an init whose `user_message_uuids` names both, `requesting` both, one request whose user text is `"probe b two\nprobe c three"` (one text block), a result whose `user_message_uuid` is the last and `user_message_uuids` both, then `completed` for each after the result |
| allow-local, allow-project | print mode in a folder whose trust was never decided, a Bash call the default mode asks for. With `permissions.allow` `Bash(touch made-by-probe.txt)` in `.claude/settings.local.json` the call runs without a `can_use_tool` request (the local file's allow entries load). With the same entry in `.claude/settings.json` stderr says "Ignoring 1 permissions.allow entry from .claude/settings.json: this workspace has not been trusted. …" and the host is asked, with `permission_suggestions` `[addRules {rules [{toolName: "Bash", ruleContent: "touch made-by-probe.txt"}], behavior: "allow", destination: "localSettings"}, addDirectories [the workspace] session, setMode acceptEdits session]` and `blocked_path`; no `setMode auto` although auto mode is available |

Parity variants sdk/requeue (now with partial messages), sdk/foldint and
sdk/join repeat rq3, foldint and join against both programs; sdk/control
checks the suggestions.
