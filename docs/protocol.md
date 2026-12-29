# Protocol specification (sxh JSON-RPC 2.0)

All transports (Unix socket, HTTP, WebSocket) share the same methods,
DTOs and error codes. The protocol never exposes internal domain
structures; every payload is a versioned DTO. **(PRD normative)**

- Protocol version: `1.0` (see `runtime.capabilities`)
- Wire encoding: UTF-8 JSON
- Unix socket: newline-delimited JSON-RPC frames, both directions
- HTTP: `POST /rpc` (single request/response; live push is a WebSocket
  feature — HTTP clients poll `events.replay`)
- WebSocket: `GET /ws` text frames; server pushes notifications with
  method `event`

## Transport security

The Unix socket is the local transport and is always on. It is created
with mode `0600` (state directories `0700`, database files `0600`): file
modes are its trust boundary. **HTTP and
WebSocket are off by default** (`http.enabled`). When enabled, every
request and every WebSocket upgrade must pass, before the protocol is
reached:

1. a `Host` check (loopback, the listen address or `http.allowed_hosts`;
   `403`);
2. an `Origin` check (any `Origin` not in `http.allowed_origins` is
   refused; `403`);
3. a bearer token, `Authorization: Bearer <token>` (`401`): a token of
   `auth.tokens`, or, when none are configured, the token the daemon
   generates in `<data_dir>/http.token` (mode `0600`, reused across
   restarts);
4. `Content-Type: application/json` on `POST /rpc` (`415`).

`http.insecure_no_auth: true` disables check 3 on a loopback listener
only. A non-loopback listener does not start without `auth.tokens`.
Capability string: `http_auth_token`. Full description, the token file,
browser clients and the limits: [transport security](protocol/transport.md).

## Framing

Request: `{"jsonrpc":"2.0","id":<string|number|null>,"method":"...","params":{...}}`.
Requests without `id` are notifications (no response). Responses carry
exactly one of `result` / `error`.

Responses, durable `event` notifications and `events.gap` /
`events.closed` share one ordered per-connection queue and are never
dropped. If the client stops reading and the queue stays full for the
stall timeout (60 s), the server **closes the connection** (the client
sees EOF / a WebSocket close) instead of dropping frames; reconnect and
resubscribe from your cursor. Ephemeral notifications may be dropped
under pressure: each connection queues up to 1,024 of them. Text
deltas (`message.delta`, `agent.thinking`) are never dropped: they merge
instead (below, feature `merged_deltas`).

**Merged deltas** (feature `merged_deltas`). When a client reads more
slowly than a model streams, the daemon merges adjacent deltas of one
stream (same `type`, `turn_id`, `iteration`, `item_id`, `kind` and
`attempt`) into one, at every queue between the agent loop and the
socket: the merged delta is the first one with the texts concatenated
in order. Its `index` is the first merged index, so the `index` of the
next delta may skip (by the number of deltas merged); never assume
consecutive indices. Every byte of streamed text arrives, in order. The
SDK (`pkg/client`) merges the same way when its consumer falls behind.
The stall rule above for responses and durable frames is unchanged.

**Compact delta frames** (feature `compact_delta`, opt-in per
connection). A client that sends `session.attach` or `events.subscribe`
with `accept: ["compact_delta"]` receives the deltas of a stream after
its first as

```json
{"jsonrpc":"2.0","method":"d","params":[subscription_id, item_id, kind, index, "text"]}
```

(about 110 bytes in place of about 400). The first delta of each stream
(an `item_id` and `kind`), and every delta whose `turn_id`, `iteration`
or `attempt` differs from the previous full frame of that stream, comes
as a full `event` frame: take the event's `type`, `session_id`,
`turn_id`, `iteration` and `attempt` from it. `kind` `text` is
`message.delta`, `thinking` is `agent.thinking`. Compact frames carry no
event id or time. Clients that do not ask never receive them; daemons
without the feature ignore `accept`. Each event is encoded once for every
connection that delivers it (the subscription id is spliced in).

**Pushed context level** (feature `context_changed_event`, opt-in per
subscription, PERF-WIRE-15). A subscription opened with
`events.subscribe {accept: ["context.changed"]}` receives the ephemeral
event `context.changed` 150 ms after a model call reported its usage
(`usage.recorded`) or a compaction was stored (`session.compacted`);
events within those 150 ms make one push, as Claude Code refreshes its
context figures after each model call. Its payload is the level part
of `session.context`, each member with the value `session.context`
answers when the event is sent:
`{session_id, provider, model, context_window, effective_window,
threshold, auto_compact, enforced, compact_disabled?, level,
percent_left, warn_at, blocking_limit, context_tokens,
last_input_tokens?}`. A client applies it in place of reading
`session.context` after those events, and drops the answer of a
`session.context` read sent before the latest push (it is older). Only
subscriptions that ask receive it, and the daemon works the level out
only while one does; daemons without the feature ignore `accept` (read
`session.context` as before). Being ephemeral, it is not replayed: read
`session.context` when a session is loaded or a stream reconnects.

Answers may arrive in a different order from the requests; match them
by `id` (JSON-RPC 2.0). On a Unix socket or WebSocket connection,
requests run in parallel and are ordered per session (feature
`concurrent_requests`, informational):

- Mutating methods of one session (named by `params.session_id`, or the
  session of a session socket) run one at a time, in arrival order, and
  their answers leave in that order. Different sessions' requests run
  in parallel: a slow request of one session never delays another's.
- A mutating request without `session_id` (including one that names its
  target by another id, such as `approval_id` or `turn_id`) runs after
  every mutating request sent before it, and every request sent after
  it waits for it.
- Read-only methods (the `*.get`, `*.list` and `*.status` reads,
  `session.context`, `session.snapshot`, `events.replay`,
  `runtime.health`, ...) and long calls (model calls, shell commands)
  start once the mutating requests sent before them on their session
  (and the session-less ones) have their answers, so a read sent after
  a write of its session sees the write; then they run beside the
  others, and their answers may come after the answers of requests sent
  later.
- A read without `session_id` is not ordered after other sessions'
  writes.

Older daemons without `concurrent_requests` run the mutating methods of
a connection one at a time.

## Errors

| Code | Meaning |
|---|---|
| -32700 | parse error |
| -32600 | invalid request (bad `jsonrpc`, missing method) |
| -32601 | method not found |
| -32602 | invalid params (includes rejected `session.configure` values) |
| -32603 | internal error |
| -32000 | unauthorized (transport role too low, not attached to the session) |
| -32001 | not found |
| -32002 | conflict (invalid transition, busy session, role dominance, `turn.submit` when no model provider is configured: docs/protocol/models.md) |
| -32003 | timeout |
| -32004 | denied (attachment role insufficient) |
| -32005 | unavailable (shutting down) |
| -32006 … -32049 | reserved for areas (`application.NewCodedError`): message is a stable snake_case reason, `data` is structured. Known: -32006 `untrusted_workspace` `{path}`, -32030 `plugin_blocked_by_policy` `{plugin, policy, reason}` |

## Authorization

Every method is declared with a `RouteSpec` (see
[architecture.md](architecture.md#protocol-routes--internalserver)):
a minimum **transport** role (the connection's role: anonymous, token or
`runtime.auth`), then for session mutations an **attachment** on the
session resolved from the params with at least the listed role.

| Method(s) | Transport | Attachment on the session |
|---|---|---|
| `runtime.auth/health/status/capabilities` | — | — |
| `runtime.shutdown`, `runtime.restart`, `runtime.keys` | admin | — |
| `runtime.heapdump` | controller | — |
| `session.create` | controller | — |
| `session.list/get`, `turn.get/list`, `turn.queue.list`, `conversation.*`, `events.*`, `permission.list/get`, `worker.list/get`, `tools.*` | — | — (reads) |
| `session.attach/detach` | — | — (role dominance applies) |
| `session.update`, `session.configure`, `session.fast_mode`, `turn.submit`, `input.image.upload` | — | controller (`session_id`) |
| `turn.cancel`, `turn.queue.remove` | — | controller (session of `turn_id`) |
| `worker.cancel` | — | controller (session of `execution_id`) |
| `permission.approve/deny` | — | approver (session of `approval_id`) |
| `permission.rules.add/remove`, `permission.blocked.retry` | — | approver (`session_id`) |
| `permission.rules.list`, `permission.blocked.list`, `permission.auto_mode.rules`, `permission.auto_mode.critique`, `interaction.list/get`, `plan.get`, `workspace.trust.get` | — | — (reads) |
| `permission.auto_mode.reset` | admin | — |
| `permission.auto_mode.setup.status` ([permissions](protocol/permissions.md)) | — | — (read) |
| `permission.auto_mode.setup.propose/write/cancel` | — | approver (`session_id`) |
| `interaction.answer/cancel` | — | controller for a question or an elicitation, approver for a plan (session of `interaction_id`) |
| `plan.update` | — | controller (`session_id`) |
| `workspace.trust.set`, `workspace.imports.set` | admin | — |
| `workspace.imports.get` | — | — (read) |
| `session.archive/delete`, `session.terminate` | — | admin (`session_id`) |
| `workspace.files/git_status/git_diff/roots`, `session.todos`, `instructions.list/init_prompt`, `output_style.list`, `memory.list/get` ([workspace](protocol/workspace.md), [memory](protocol/memory.md)) | — | — (reads) |
| `session.create_worktree` | controller | — |
| `session.add_dir/remove_dir`, `session.shell`, `session.shell_cancel`, `session.shell_input`, `session.shell_background`, `session.record_local_command`, `session.generate_name`, `memory.put/delete/remember` | — | controller (`session_id`) |
| `session.shell_output` ([workspace](protocol/workspace.md#the-terminal-of-a-shell-job-sessionshell_output-sessionshell_input)) | — | — (read) |
| `shell.status` ([shell](protocol/shell.md)) | — | — (read) |
| `shell.snapshot.refresh` | controller | — |
| `sandbox.status` ([sandbox](protocol/sandbox.md)) | — | — (read) |
| `sandbox.network.allow`, `sandbox.path.allow`, `sandbox.update` ([sandbox](protocol/sandbox.md)) | — | approver (`session_id`) |
| `session.cwd.set` | — | controller (`session_id`) |
| `session.env.set`, `session.move` ([shell](protocol/shell.md)) | — | approver (`session_id`) |
| `session.keys.set` ([keys](protocol/keys.md#sessionkeysset-session_id-keys)) | — | approver (`session_id`); keys only from a client outside every session, over the Unix socket |
| `session.child_env` ([shell](protocol/shell.md#sessionchild_env)) | — | — (read) |
| `session.create` with `env` (the launch environment) | approver | — |
| `commands.list`, `skills.list`, `hooks.list`, `mcp.list/resources`, `plugin.list` ([extensions](protocol/extensions.md)) | — | — (reads) |
| `commands.render`, `skills.run`, `extensions.reload`, `mcp.restart/read_resource` | — | controller (`session_id`) |
| `mcp.approve/set_enabled/authenticate/complete_auth/clear_auth/reset_project_choices` ([mcp](protocol/mcp.md)) | — | approver (`session_id`) |
| `mcp.tasks`, `plugin.marketplace.list` | — | — (reads) |
| `mcp.task_stop`, `commands.builtin_prompt`, `hooks.notify/session_start/run_setup` ([launch flags](protocol/launch-flags.md)), `config.check/rows` | — | controller (`session_id`) |
| `plugin.install/uninstall/update`, `plugin.marketplace.add/remove/update` | admin | — |
| `extensions.preview` | controller | — |
| `plugin.enable/disable/validate`, `plugin.options.get/set` | admin | — |
| `session.context/checkpoints/changes/export/snapshot`, `tool.output_tail`, `artifact.get` ([turns](protocol/turns.md), [history](protocol/history.md)) | — | — (reads) |
| `turn.steer` | — | controller (session of `turn_id`) |
| `turn.send_now` ([turns](protocol/turns.md#send-now-turnsend_now)) | — | controller (`session_id`) |
| `session.compact/rewind/unrewind/side_query/side_query.cancel` | — | controller (`session_id`) |
| `session.fork` | controller | controller (`session_id`, the source) |
| `model.list`, `session.usage`, `runtime.usage` ([models](protocol/models.md)) | — | — (reads) |
| `storage.status` ([storage](protocol/storage.md)) | — | — (read) |
| `storage.cleanup` | admin | — |
| `process.list/get/logs`, `monitor.list/get`, `schedule.list/get`, `session.goal.get` ([processes](protocol/processes.md), [schedules](protocol/schedules.md)) | — | — (reads) |
| `process.start`, `tool.background`, `schedule.create`, `session.goal.set/clear` | — | controller (`session_id`) |
| `process.stop` | — | controller (session of `process_id`) |
| `monitor.stop` | — | controller (session of `monitor_id`) |
| `schedule.update/delete` | — | controller (session of `schedule_id`) |
| `schedule.wakeups.cancel` | — | controller (`session_id`) |
| `schedule.move` | — | controller (`session_id`, the target, and the session of `schedule_id`) |
| `workflow.list/get/named` ([workflows](protocol/workflows.md)) | — | — (reads) |
| `workflow.stop/save/pause/resume`, `workflow.agent.skip/retry` | — | controller (session of `task_id`) |
| `session.code_mode`, `session.code_mode.stop` ([Code Mode](protocol/code-mode.md)) | — | controller (`session_id`) |
| `session.code_mode.scripts` | — | — (read) |
| `session.tree/overview/messages/peers/tasks`, `agent.definitions.list`, `agent.worktree`, `team.get` ([agents](protocol/agents.md), [messaging](protocol/messaging.md), [workspace](protocol/workspace.md#task-list)) | — | — (reads) |
| `events.subscribe_all/unsubscribe_all` | — | — (reads; streaming connection required) |
| `agent.cancel`, `agent.background`, `agent.foreground` | — | controller (`session_id`, a subagent session) |
| `agent.cancel_all`, `agent.fork`, `agent.autofix_pr` | — | controller (`session_id`) |
| `agent.remote_start`, `agent.remote_finish` ([agents §2.5](protocol/agents.md#25-remote-agents-isolation-remote)) | controller | — |
| `settings.get` ([settings](protocol/settings.md)) | — | — (read; `env` values only for approvers, names for everyone) |
| `settings.update` | — | approver (`session_id`) |
| `profiles.list`, `profiles.get` ([profiles](protocol/profiles.md)) | — | — (reads; `env` values only for approvers, names for everyone) |
| `profiles.save`, `profiles.delete` | — | approver (`session_id`) |
| `session.create` with `profile` or `settings` (the flag scope) | approver | — |
| `session.configure` with `profile` or `settings` | — | approver (`session_id`) |
| `session.presence` ([cloud tools](protocol/cloudtools.md)) | — | — (no attachment needed) |
| `page.list/get/comment.list/comment.add` ([cloud tools](protocol/cloudtools.md)) | controller | — |
| `page.delete` | admin | — |
| `design.project.list` | — | — (read) |
| `session.cancel_message` | — | controller (the recipient, session of `message_id`) |
| `client.prefs.get/set` ([client preferences](#client-preferences)) | — | — (the connection's own principal) |
| `session.open` ([launch in one request](#launch-in-one-request-feature-session_open)) | — | — (each call in it is checked as its own) |
| `mods.list` ([mods](protocol/mods.md)) | — | — (read) |
| `mods.reload/render/reply/ui_event/prompt_event/hot_reload_answer` | — | controller (`session_id`) |
| `mods.test` | controller | — |
| `session.send_message` | — | controller on `from_session_id` when given (and, when the recipient is not addressable from it, also on `to_session_id`), else on `to_session_id` |

**Subagent descendants** (`hub_child_decisions`): an attachment on a session
also counts on its `kind = subagent` descendants at any depth (forks and
primaries end the chain), and the strongest of the client's direct and
ancestor attachments applies. So `permission.approve/deny` and
`interaction.answer/cancel` accept a descendant's approval or interaction from
an approver or controller of an ancestor, with the role listed above; the
durable decision event then carries `decided_from_session_id` (the ancestor).
See [agents.md §3.3](protocol/agents.md#33-authorization-on-child-sessions-attachment-inheritance).

Without `auth.tokens` (default, local trust) every Unix-socket
connection is admin at the transport level; attachments are still
required for mutations. HTTP and WebSocket connections are never
anonymous: they carry a configured token (with its role) or the
generated token (admin); see [transport security](protocol/transport.md).

## Methods

Area pages give the full parameters, results, events and errors of each
area: [workspace](protocol/workspace.md), [memory](protocol/memory.md),
[extensions](protocol/extensions.md), [permissions](protocol/permissions.md),
[interactions](protocol/interactions.md), [models and usage](protocol/models.md), [provider keys](protocol/keys.md),
[turns](protocol/turns.md), [history](protocol/history.md),
[the local shell](protocol/shell.md), [the command sandbox](protocol/sandbox.md), [processes and monitors](protocol/processes.md), [schedules and goals](protocol/schedules.md), [dynamic workflows](protocol/workflows.md), [Code Mode](protocol/code-mode.md),
[agents and hub](protocol/agents.md), [messaging](protocol/messaging.md),
[the home store](protocol/storage.md) (the `~/.sxh` files, retention).
`sxh -p`'s own stdin/stdout protocol for SDK hosts (Claude Code's
`control_request` messages, built on these methods) is in
[sdk-control](protocol/sdk-control.md).

### runtime
- `runtime.auth {token}` → `{role}` — upgrade the connection role (auth-enabled daemons)
- `runtime.health {}` → `{status, version, uptime_ms, database, build_id?, executable?}` — `build_id` (version `+` the executable's size and modification time) and `executable` name the binary a daemon runs, so that clients restart one whose binary was replaced ([transport](protocol/transport.md#automatic-restarts))
- `runtime.status {}` → sessions by status, active turns, workers, outbox backlog, bus subscribers, providers, tools, policy
- `runtime.capabilities {}` → `{protocol_version, version, methods[], transports[], roles[], permission_modes[], effort_levels[], features[], sandbox, runtime}` — `features` is the core list (`durable_events`, `ephemeral_events`, `replay`, `replay_to_live`, `multi_client`, `approvals`, `tools`, `checkpoints`, `artifacts`, `turn_queue`, `session_configure`, `session_lineage`, `events_gap`, `usage_events`, `tool_output_stream`) plus area-registered strings (`server.RegisterFeatures`; among them `thinking_toggle`, `ultracode_toggle`, `workflow_keyword_ignore`, `session_auto_compact_ratio`, `task_notification_agent`, `tool_aliases`, `non_interactive_trust` and `permission_prompt_tool_stdio` ([launch flags](protocol/launch-flags.md)), described in their areas); `transports` is `["unix"]`, plus `"http"` and `"ws"` only when `http.enabled` is set; `sandbox` is `{enabled, available, probed, platform, backend, tested, missing[], errors[]}` ([sandbox](protocol/sandbox.md)); with feature `runtime_dir`, `runtime` is `{dir, source, socket, refused[{dir, source, reason}]}`: where the socket lives and which runtime directories were refused ([transport](protocol/transport.md#runtime-directory)); with feature `session_sockets` (advertised only when the daemon serves them) `session.attach` also returns `{socket_path, socket_token}` and `session.get` returns `socket_path`: the session's own socket ([transport](protocol/transport.md#session-sockets)); with feature `restart_env` `runtime.keys` reports the provider keys and `runtime.restart {env}` carries a caller's credential variables ([keys](protocol/keys.md)); with feature `session_keys` `session.keys.set` gives a session the key variables of the shell that started it and `shell.status` names them (`key_env`) ([keys](protocol/keys.md#sessionkeysset-session_id-keys)); with feature `daemon_restart` the daemon restarts in place (`runtime.restart`, SIGHUP) keeping its sockets ([transport](protocol/transport.md#session-sockets-across-restarts)); with feature `daemon_auto_restart` it also restarts itself once no turn runs when a daemon-level setting, a first provider key or its binary changes, and sends `runtime.restarting` first ([transport](protocol/transport.md#automatic-restarts)); with feature `turn_resume` a turn cut off by a planned restart or a crash is resumed by the next daemon (`turn.suspended`, `turn.resumed`, [turns](protocol/turns.md#6-turns-across-daemon-restarts)); with feature `shell_adopt` background shells survive a restart or crash and the next daemon adopts them ([processes](protocol/processes.md#background-shells-outlive-the-daemon-feature-shell_adopt-arch-19)); with feature `process_wrapper` the daemon starts its own processes (its successor on restart, the `/autofix-pr` watcher) under the corporate launcher of the `processWrapper` setting or `CLAUDE_CODE_PROCESS_WRAPPER`, and refuses to start them when the launcher cannot be used ([daemon settings](daemon-settings.md#processwrapper-corporate-launcher)); no method or field changes with it; features of the gap wave of 2026-12-13: `agent_result_totals`, `agent_turn_limit`, `agent_roster` and `agent_stall_watchdog` ([agents](protocol/agents.md#2-tool-agent)); `tool_call_skipped` and `media_strip_retry` ([turns](protocol/turns.md)); `workflow_resume_ended` (`workflow.resume` also takes a failed or a stopped run, [workflows](protocol/workflows.md)); `job_state_classifier` and `project_dir_name` ([storage](protocol/storage.md)); `monitor_ends_with_caller` ([agents §2.4](protocol/agents.md#24-waiting-on-its-own-background-work)); `subagent_output_file` (`subagent.started` names the child's transcript file in `output_file`, [agents](protocol/agents.md)); features of gap wave 2 package D: `session_start_error` ([agents §3.5](protocol/agents.md#35-sessionoverview)) and `ide_selection` (the editor selection events and `turn.submit ide_selection`, [ide](protocol/ide.md)); `unknown_command` (`turn.submit unknown_command`, Claude Code 2.1.351's note before a prompt that starts with an unknown slash command, [turn](#turn)).
- `runtime.shutdown {}` → `{shutting_down}` — the daemon stops as on SIGTERM
- `runtime.keys {salt?, hashes?, session_id?}` → `{store, default, providers[], variables[]}` — feature `restart_env`: where each provider's key comes from (`headers`, `env`, `helper`, `stored`, `none`) and which credential variables the daemon's environment holds, never a value; a client compares its own values by salted hash (`match`); with `session_id` the providers' sources are the session's (its settings `env` and its launching shell's keys, `shell: true`) ([keys](protocol/keys.md))
- `session.keys.set {session_id, keys}` → `{session_id, keys[], ignored[]}` — feature `session_keys` (OWN-100): the provider key and base-URL variables of the shell that started or resumed the session, kept in memory (handed to the next daemon at a planned restart) for that session's model and discovery requests only (names in `shell.status` `key_env`; values never stored or answered) ([keys](protocol/keys.md#sessionkeysset-session_id-keys))
- `runtime.restart {drain_ms?, env?}` → `{restarting, pid, drain_ms, carried_env?, ignored_env?}` — with feature `restart_env`, `env` sets credential variables (only the names `runtime.keys` lists; the rest of the environment is kept) in the new daemon's environment ([keys](protocol/keys.md)); feature `daemon_restart`: the daemon restarts in place as on SIGHUP (`sxh daemon restart`): it lets running turns finish for up to `drain_ms` (default 30000) (a turn still running then is suspended and resumed by the successor, feature `turn_resume`), starts its successor with the control socket and every session socket as inherited descriptors, and exits once the successor is armed; socket paths, files and session tokens stay, and no connection attempt is refused. `-32005` when the daemon cannot restart in place (an embedded server) or a restart is already under way. A successor that fails to start aborts the restart and the daemon keeps serving ([transport](protocol/transport.md#session-sockets-across-restarts))
- `runtime.heapdump {name?}` → `{heap_path, diag_path, diagnostics, report}` — feature `heap_dump` (the `/heapdump` command, CMD-43): the daemon writes a pprof heap profile of itself, `<name>-sxh-daemon.heap.pprof` (`sxh-daemon.heap.pprof` without a name), and `…-diagnostics.json` next to it, both mode 0600, in the daemon user's `~/Desktop` (on Linux with no Desktop folder, the home directory). `name` is a label only: path separators in it are replaced, and the folder is never the caller's choice. `diagnostics` holds the memory figures (`rss`, `peak_rss`, `heap_inuse`, `stack_inuse`, `goroutines`, `open_file_descriptors`, `potential_leaks[]`, …) and `report` the same as text lines. `-32005` with `Couldn't create heap dump: <why>` when the files cannot be written. Not served on a session socket.

### session
- `session.create {name, workspace_path, idempotency_key?, env?, profile?, settings?, untrusted?, interactive?, name_source?, cleared_from?, no_persistence?}` → `Session`
  `no_persistence: true` (feature `session_no_persistence`) is for a
  session its client deletes when it leaves: no transcript or other file
  is kept for it, `session.list` leaves it out, and deleting it removes
  the logs of its background processes.
  (area create checks may reject with a coded error). `cleared_from`
  (feature `session_create_cleared_from`) is the session `/clear`
  replaces: the new session keeps its loaded mods, which hear
  `session.end` with reason `clear` first
  ([protocol/mods.md](protocol/mods.md)). With feature `overview_cleared`
  it also keeps what Claude Code 2.1.341 keeps across `/clear` as process
  state: every configuration key of the old session but `api_key_fp` and
  `shell.cwd` (the request's own keys win), and the old session's running
  background processes and monitors, which move to the new session
  (`process.moved` / `monitor.moved` on the old one, `process.started` /
  `monitor.started` with `moved_from_session_id` on the new one; their
  output, exit and notification then belong to the new session). The old
  session gets the metadata `cleared_to` and `cleared_at`, the new one
  `cleared_from`; `session.overview` reports them as `cleared` and
  `cleared_from` ([protocol/agents.md](protocol/agents.md)). `name_source: "user"`
  (feature `session_create_name_source`) records the name as the user's
  own (metadata `name_source: "user"`, as a rename does): `sxh --name`
  sends it, so the prompt box's rule shows the name as Claude Code's does;
  any other value is `invalid params`. `interactive: true`
  (feature `auto_mode`) marks a session a person's terminal created: with
  no configured default mode it starts in the `auto` permission mode
  ([protocol/permissions.md](protocol/permissions.md#auto-mode)). `profile` and
  `settings` are the session's flag scope
  ([protocol/profiles.md](protocol/profiles.md)). `untrusted: "allow"`
  (feature `session_create_untrusted`, admin connections) is for a client
  that cannot ask its user: a workspace nobody decided about is accepted
  instead of refused with `-32006`, and stays untrusted
  ([protocol/permissions.md](protocol/permissions.md#enforcement)).
- `session.list {status?, kind?, parent_session_id?, workspace_path?, limit?, facts?}` → `{sessions: [Session]}`
  With `facts: true` (feature `session_list_facts`) each session also carries
  `has_prompt` (it has a user message), `first_prompt` (that message's text, cut to
  400 characters; absent without one), `size_bytes` (the size of its transcript
  file under the home store; absent when there is none) and `git_branch` (the
  branch the last rows of that file name; absent outside a git repository). The `/resume` picker shows
  and filters on them as Claude Code's does: a session without a prompt and a print
  run's session (`config.entrypoint` `sdk-cli`) are not listed, a session nobody
  named reads as its first prompt, and a row reads `<age> · [bg ·] <branch> · <size>`
  (`bg`: metadata `background` is set).
- `session.get {session_id}` → `Session`
- `session.update {session_id, name?, metadata?, merge_metadata?, pause?, unique?}` → `Session` — with feature `session_merge_metadata`, `merge_metadata` sets single client metadata keys and keeps every other key (only `tmux_session`, the tmux session a `sxh -w --tmux` client opened the worktree session in: `ExitWorktree` kills it on `remove`, names it on `keep`, and clears the key; and, with feature `overview_removed`, `hub_removed_at`, whose non-empty value the daemon replaces with its own time: [agents](protocol/agents.md#35-sessionoverview) `removed`; any other key is `invalid params`). with feature `session_name_unique`, `unique: true` and a `name` (no `metadata`) gives the session `<name>-<adjective>-<noun>` instead when another live session (not archived or deleted, with a connected client) holds the name, compared as Claude Code 2.1.337 does (case and whitespace folded); the result's `name` tells which name the session took. resuming a session without an active turn makes it `IDLE`; with feature `session_name_source` a `name` set here records metadata `name_source: "user"` (unless the call's `metadata` names `name_source`), and a metadata update that leaves `name_source` out keeps it: clients tell a name the user chose from the one given at creation, and prefill a rename only with the former (`session.overview` entries carry `name_source`, [agents](protocol/agents.md#35-sessionoverview))
  With feature `hub_holder` (HUB-27) the metadata key `hub_holder` marks
  the session a root agent hub sits on; it is kept the same way (only an
  update whose `metadata` names it changes it, an empty value clears it)
  and `session.overview` flags the session
  ([protocol/agents.md](protocol/agents.md) §3.5).
- `session.configure {session_id, <key>: <value>, …}` → `Session` —
  sets session configuration; applies from the next model call of a
  running turn. Core keys: `permission_mode`, `provider`, `model`,
  `effort` (`low|medium|high|xhigh|max` + registered levels),
  `system_prompt`; areas add keys by registering a validator. String
  values are stored as is, `""` clears a key (daemon default), `null`
  means "not given", other JSON values are stored as compact JSON text.
  An unknown key fails with -32602 listing the accepted keys; any
  rejected value rejects the whole call. Emits `session.config_changed`.
  With feature `model_switch_confirm`: `confirm_model_switch: true` (not
  a key) says the user confirmed a model switch a `PreModelSwitch` hook
  asked about (refused with -32004 data `{reason: "confirm_required",
  hook_event, model, message}`); the hooks do not run again.
  With feature `system_prompt_flags` (Claude Code's `--system-prompt` and
  `--append-system-prompt`, CONF-53): `system_prompt_replace` (`"true"`
  or `"false"`) makes `system_prompt` replace the daemon's base
  instructions instead of preceding them (the context sections still
  follow), and `append_system_prompt` is added at the very end of the
  system prompt. With feature `session_tools` (Claude Code's `--tools`
  and `--disallowedTools`, CONF-54): `tools` is a comma-separated
  allow-list of built-in tools (sxh's names or Claude Code's, `Bash`,
  `Edit`), `default` (or `""`) every tool and `none` no built-in tool; MCP
  tools (`mcp__…`) are not built-in and stay. `disallowed_tools` removes
  the tools it names. Both are at most 8 KiB, on one line.
  The keys of Claude Code's other launch options (`betas`,
  `json_schema`, `agents`, `plugin_dirs`, `mcp_channels`, `brief`, …),
  their features and the method `hooks.run_setup` are in
  [protocol/launch-flags.md](protocol/launch-flags.md).
- `session.archive {session_id, reason?}` → `Session` — `reason` (feature
  `session_archive_reason`, EXT-01) is Claude Code's SessionEnd reason:
  `clear`, `resume`, `logout`, `prompt_input_exit` or `other` (default);
  another value is `-32602`. It rides on `session.archived {…, reason}` and
  is the `SessionEnd` hook's reason and matcher subject.
- `session.delete {session_id}` → `{deleted, deleted_ids}` — archived
  sessions only (`-32002` conflict otherwise). With feature
  `session_delete_tree` (HUB-12) the session is deleted with its whole
  subagent tree (sessions of kind `subagent` reached through
  `parent_session_id`, at any depth; forks are independent and kept), as
  Claude Code's `claude rm` removes a job with the subagents running in
  it. Still-open descendants are stopped first (as `agent.cancel`, then
  `session.terminate`), the call waits up to 5 s for their turns to end and
  refuses with a conflict, deleting nothing, if one is still running (Claude
  Code refuses the same way when it cannot confirm the kill). It also
  refuses when the calling client is attached to one of the descendants:
  a client never deletes the session it is attached to. Then every session
  of the tree and its rows are deleted in one transaction. `deleted_ids`
  lists the deleted sessions, the session first, then its descendants
  (breadth first). A daemon without the feature answers `{deleted}` and
  deletes that session only.
- `session.terminate {session_id}` → `{session_id, terminated, status,
  cancelled_turns, children}` (feature `session_terminate`, HUB-12) — stops
  the session for good, as opposed to `turn.cancel` (one turn) and
  `session.archive` (hides it). In one serialized step its queued turns are
  cancelled (`turn.cancelled`, error `terminated`), its running turn is asked
  to stop (`turn.cancelled` follows when the execution ends) and the session
  moves to `COMPLETED` with no current turn (`session.completed`, then
  `session.terminated {session_id, status, by_client_id, cancelled_turns}`).
  Then each subagent child is stopped (as `agent.cancel`: a human stop) and
  terminated in turn; `children` lists every descendant terminated. Modules
  react to `session.terminated`: the session's processes and monitors stop,
  its schedules are deleted, its goal is cleared (`session_terminated`) and
  its undelivered inbound messages fail (`target_not_accepting`). A
  `COMPLETED` session refuses `turn.submit` and messages (-32002) and stays
  listed (hub status `idle`, `session_status: COMPLETED`) until archived;
  history, conversation and events are kept. Calling it on a `COMPLETED` or
  `FAILED` session answers `terminated: false`; on an archived one, -32002.
- `session.attach {session_id, client_id?, role, load_mods?, accept?}` → `Attachment` — binds the
  connection identity on first use; role dominance applies under auth.
  `accept: ["compact_delta"]` (feature `compact_delta`): the connection
  takes compact delta frames ([Framing](#framing)).
  `load_mods` (feature `session_attach_load_mods`): the client runs the
  session, so its mods load now, in the background, as Claude Code's load
  when it starts (an observer's is ignored)
- `session.detach {session_id, client_id?, reason?, session_end?}` → `{detached, session_end_errors?}`.
  With `session_end: true` and a `reason` (feature
  `session_detach_end_hooks`) the session's SessionEnd hooks run with
  that reason when no client stays attached, as when Claude Code's
  process ends; `session_end_errors` has one line for each hook that
  failed (`SessionEnd hook [<command>] failed: <stderr>`), which a `-p`
  client prints on stderr. Archiving the session later does not run
  them again unless a turn ran in between.
  `reason` (feature `session_detach_reason`), `prompt_input_exit` or
  `other`, says the client leaves the session for good (an interactive
  exit, the end of a headless run): when no client stays attached, the
  session's mods hear `session.end` with it and unload; the next client
  that attaches loads them again
- A client whose last unix-socket or WebSocket connection closes without
  `session.detach` (a crash, a killed terminal) and that does not connect
  again within 2 s is detached from every session it was attached to, as
  if it had sent `session.detach` without a reason (feature
  `detach_on_disconnect`): its idle sessions' stdio MCP processes stop
  (ENV-08). A client that reconnects re-attaches (`pkg/client`'s
  reconnecting stream and the terminal UI do). HTTP requests never count,
  and a daemon shutting down keeps the attachments.

- **Reduced modes** (feature `reduced_mode`): the session config key
  `reduced_mode` is `bare` (Claude Code's `--bare`) or `safe`
  (`--safe-mode`); any other value is refused. In a `bare` session the
  user and project skills, commands and agents are not offered to the
  model and `commands.list` marks them `unlisted: true` (they still run
  by name), hooks and plugins do not load and only the MCP servers of
  the session's own configuration connect. In a `safe` session nothing
  of the user's or the project's loads (skills, commands, agents, hooks,
  plugins, MCP servers, the `agents` session key). Bundled skills stay
  in both. See [cli.md](cli.md#reduced-modes).
- `settings.get` diagnostics carry `status_only: true` for a note about
  a value that was dropped or adjusted (Claude Code's `statusOnly`), next
  to `expected`, `invalid_value` and `suggestion`. The labels of the
  sources in messages are Claude Code's: `cli flag` for the session's
  own settings and `project, gitignored` for the local file.

`Session = {id, name, workspace_path, status, kind, parent_session_id?, parent_turn_id?, parent_call_id?, forked_from_turn_id?, current_turn_id?, config, metadata, version, created_at, updated_at}`
with `kind ∈ primary | fork | subagent`.

### turn
- `turn.submit {session_id, input, idempotency_key?, queue?, effort?, delivery?, command?, max_turns?}` → `Turn` —
  with feature `turn_max_turns`, `max_turns` ends the turn in place of the model
  request after that many responses ([turns](protocol/turns.md));
  with feature `ide_selection`, `ide_selection {file_path, text?, line_start?, line_count?, ide_name?}`
  is the connected editor's selection sent with the prompt ([ide](protocol/ide.md));
  with feature `unknown_command`, `unknown_command {name, available[]}` says the
  prompt starts with the slash command `/name`, which the client has no command
  for, and lists the commands the client offers the session (names without the
  "/", hidden ones left out, `[]` when slash commands are off). The daemon then
  opens the prompt's user message with Claude Code 2.1.351's note ("The user's
  message starts with the slash command /name, but no command with that name is
  available in this session, so it did not run. Slash commands available in this
  session: /a, /b, and N more. …" or "No slash commands are available in this
  session."): it names the skills of the session's skill listing that are in
  `available`, in the listing's order, and counts the others. The item keeps the
  note in `lead_reminders`. `sxh -p` sends it for an unknown command and under
  `--disable-slash-commands`. A name with spaces or angle brackets, or more than
  4096 commands, is -32602;
  without `queue` a busy session answers -32002; with `queue: true` the
  turn is stored `QUEUED` and starts when the session is free (FIFO).
  `input` may be an array of text blocks (feature `input_blocks`,
  [turns.md §8](protocol/turns.md#8-input-blocks)); a string still works.
  With feature `image_input` the array also takes `{type: "image"}`
  blocks (pasted images), inline or sent before with
  `input.image.upload {session_id, data, image_id?, last?}` →
  `{image_id, complete, …}`
  ([turns.md §8.1](protocol/turns.md#81-image-blocks)).
  `command: {name, args?, prompt, allowed_tools?}` makes it a **command
  turn** (feature `command_invocation`; `allowed_tools`, feature
  `command_allowed_tools`, allows the rules' calls while the turn runs): `input` is the line the user typed (`/name args`)
  and stays the user message, `prompt` is the command's expanded prompt,
  which only the model gets
  ([extensions](protocol/extensions.md#running-a-command-command-turns)).
  A queued user prompt may instead be taken by the running turn at its
  next tool-round boundary (feature `queue_mid_turn`; `delivery:
  "turn_end"` opts out; [turns](protocol/turns.md#mid-turn-delivery)).
  Submission never blocks on worker capacity.
  The answer comes once the turn has started (or queued). A start can take long
  (the UserPromptSubmit hooks, two minutes at most; in a print run the MCP servers
  still connecting, 30 s each by default), so the daemon bounds this request by
  140 s where other ordered requests have 30 s; clients should wait a little longer
  (`sxh` waits 150 s) instead of their usual call timeout.
- `turn.cancel {session_id, turn_id, restore_prompt?, stop?, put_back?}` → `Turn` — `PENDING`, `QUEUED` and `INTERRUPTED` turns are cancelled immediately.
  `stop: true` (feature `overview_working`): the user stopped the session from an agents view (Ctrl+X, `sxh stop`); `session.overview`
  reports it `stopped` until it runs another turn, where a plain cancel (Esc) leaves it as it was ([agents](protocol/agents.md)).
  `restore_prompt: true` (feature `cancel_drops_prompt`): the client puts the prompt back into its input, and a user's
  turn that produced nothing leaves the conversation ([turns](protocol/turns.md#9-cancel-before-output)).
  `put_back: <queued turn id>` (feature `cancel_put_back`): a prompt the turn took mid-turn goes back to the queue when
  the model has not answered it; `turn.queued` and `turn.queued_put_back` then precede `turn.cancelled` ([turns](protocol/turns.md#93-put-back-on-interrupt-feature-cancel_put_back)).
  It is the user's interrupt: the session's pending wake-ups are cancelled with the turn
  (feature `wakeup_interrupt`; [schedules](protocol/schedules.md#wake-ups-and-the-interrupt))
- `turn.get {session_id, turn_id}` → `Turn`
- `turn.list {session_id, limit?}` → `{turns: [Turn]}`
- `turn.queue.list {session_id}` → `{turns: [Turn]}` — queued turns, oldest first
- `turn.queue.remove {turn_id}` → `Turn` — dequeues (`CANCELLED`, error `dequeued`)

`Turn = {id, session_id, input, status, source, result?, error?, execution_id?, started_at?, completed_at?, created_at, updated_at, metadata}`
Statuses: `QUEUED PENDING RUNNING WAITING_FOR_APPROVAL COMPLETED FAILED CANCELLED INTERRUPTED`.
`source ∈ user | monitor | message | schedule | system | subagent | shell`. The turn's
`user_message` item is written when the turn **starts**, so rejected or
dequeued input never enters the conversation. A `shell` turn answers a
user `!` command (`session.shell {respond}`, feature `shell_respond`):
it writes no `user_message`, the model sees the command's `user_shell`
item instead. A turn blocked by a
turn-start hook ends `CANCELLED` with `error: "blocked: <reason>"`.

### conversation
- `conversation.list {session_id, after_seq?, limit?, include_rewound?}` → `{items: [Item]}`
- `conversation.list {session_id, before_seq, limit?, include_rewound?}` →
  `{items: [Item], turns: [Turn], approvals: [Approval], has_more, first_seq}`
  (feature `conversation_list_before`, PERF-HIST-02): the `limit` items
  (0: all) before `before_seq`, oldest first, with the turns they need
  and those turns' approvals; `has_more` says older items exist before
  `first_seq` (the seq of the first item): pass it as the next
  `before_seq`. Start from a tail snapshot's `first_seq`
  (`session.snapshot {tail_items}`, [history](protocol/history.md#sessionsnapshot)):
  the tail and the pages before it together hold the whole conversation
  and every turn and approval of the session, each page's turns are
  those its items name plus those created between its first item and
  the item at `before_seq`. `before_seq` and `after_seq` are exclusive.
  Older daemons ignore `before_seq` (they list from the start).
- `conversation.get {item_id}` → `Item`
- `conversation.history {session_id, include_rewound?}` → `{items: [Item]}`

Items hidden by `session.rewind` are left out unless `include_rewound`;
then they carry `rewound: true` ([history](protocol/history.md#4-rewind)).

`Item = {id, session_id, turn_id, type, content, seq, created_at}` with
core types `user_message | assistant_message | tool_call | tool_result | system | reasoning | context | api_system`
and area types (`user_shell, question, plan, todo_list, compaction, inbound_message, subagent, steer`, …).
`context` = `{text, source}`: extra model context attached to the turn's user message.
An `assistant_message` (`{text}`) and a `tool_call` (`{call_id, name, arguments, response_id}`)
also carry the provider's `message_id` (the Messages API's `msg_…`, a chat
completion's id) and `request_id` (the response's `request-id` or
`x-request-id` header) when the provider gave them (feature `item_api_ids`):
`sxh -p --output-format stream-json` writes them as Claude Code's
`message.id` and `request_id`. With feature `item_start_usage` they also
carry `start_usage` = `{input_tokens, output_tokens, cache_read_input_tokens,
cache_creation_input_tokens}`, the usage of the response's first event
(Anthropic `message_start`), which stream-json writes as each assistant
message's `usage`, as Claude Code writes it while streaming.
A `tool_call` of the `Bash` tool also carries `only_reads` (a boolean,
feature `tool_call_only_reads`): whether the command only reads, whatever
paths it names and with nothing left to the shell to expand. It is for a
client's count of calls by kind (`tool_calls` of a `sxh -p` result) and is
never an input to a permission decision; a client that gets no `only_reads`
(an older daemon) counts the call as one that may change something.
The first item of a model response (its `assistant_message`, else its first
`tool_call`) also carries `thinking_replay: {model, blocks}` when the response
had signed thinking (feature `item_thinking_replay`): the provider's own
thinking and redacted_thinking blocks with their signatures, and the model
that wrote them. The daemon sends them back with that message to the same
model, after a daemon restart too, as Claude Code replays them from its
transcript. Model context only: clients ignore the field.
A `user_message` sent with `turn.submit` carries `client`, the client id of the
connection that sent it (feature `prompt_client`), when another client was attached
to the session at that time: that client marks such a prompt (`from <client>`);
a prompt sent with no other client attached, and inputs that come from no client
(schedules, monitors, messages), have none.
A command turn's `user_message` is `{text: "/name args", slash_command: {name, args?}}`
and its prompt is the `context` item of source `command` that follows it;
clients show the first as typed and hide the second (feature `command_invocation`).
`api_system` = `{kind, text, state}`: what the daemon tells the model about the
session as it goes (`kind` `environment | model | deferred_tools | skills | date | auto_memory`, among others),
sent as Claude Code's mid-conversation system message; `state` is what was
announced, so only changes are announced again. Model context only: clients
hide it, and exports leave it out (feature `api_system_items`,
[prompt caching](cc-parity/prompt-caching.md#mid-conversation-notices-in-sxh)).

### events
- `events.subscribe {session_id, cursor?, buffer?, accept?}` → `{subscription_id, cursor}`
  — `accept: ["compact_delta"]` as on `session.attach`; `"context.changed"`
  adds the pushed context level to this subscription (feature
  `context_changed_event`, above)
  — Unix/WS: race-free replay-to-live pump pushing `event` notifications.
  HTTP: returns the current page + cursor for polling (no live push).
- `events.unsubscribe {subscription_id}`
- `events.replay {session_id, after, limit?, types?, records?}` → `{events: [Envelope], cursor}` — `cursor` is the sequence of the last returned event (`after` when the page is empty); page until `events` is empty. `records: true` attaches the inline records (below) as live frames carry them (feature `event_records_inline`)
- `events.latest {session_id}` → `{sequence, exists}`

`event` notification params:
`{subscription_id, session_id, kind: durable|ephemeral, envelope}` where
`Envelope = {id, type, version, session_id, sequence, occurred_at, correlation?, causation?, payload}`.

**Inline records** (feature `event_records_inline`). A durable event
that announces a record carries it in the envelope, in the form the
matching read answers, so a client needs no follow-up request:

| Event | Envelope field | Same as |
|---|---|---|
| `message.created`, `message.updated` | `item` | `conversation.get {item_id}` |
| `turn.*` (`turn.queued`, `turn.started`, `turn.completed`, ...) | `turn` | `turn.get {session_id, turn_id}` |
| `permission.requested` | `approval` | `permission.get {approval_id}` |

The record is the one the daemon had when it delivered the event (from
the commit, or read right after it). Events delivered by a subscription
always carry it, replayed ones included; `events.replay` carries it with
`records: true`. Stored events keep their ids only, and the fields are
absent when the record no longer exists and from older daemons: fetch
it then, as before.

**Tool summaries** (feature `event_tool_summary`). The `item` of a
`tool_call` carries `tool_name` (as the model named the tool) and
`call_id`; the `item` of a `tool_result` carries `call_id`, `exit_code`
when the result reports one (a shell command), and `memory_kind`
(`read`, `write` or `search`) when the result reports memory activity.
These fields are optional and appear only in event records, never in
`conversation.get` / `conversation.list` answers.

A subscription delivers every durable event exactly once and in order;
it heals internal gaps from the store. It never stops silently:
- `events.gap {subscription_id, session_id, expected, got, cursor}` —
  events could not be recovered; the subscription is closed. Call
  `events.replay` from `cursor` (or resubscribe with it).
- `events.closed {subscription_id, session_id, reason, cursor}` — the
  subscription ended for another reason; resubscribe from `cursor`.

Ephemeral envelopes have `sequence == 0` and may be dropped (text
deltas merge instead: feature `merged_deltas`, [Framing](#framing)).

### permissions
Area page: [protocol/permissions.md](protocol/permissions.md) (modes,
grants, rules, protected paths, workspace trust) and
[protocol/interactions.md](protocol/interactions.md) (questions, plan
approval, plan files).

- `permission.list {session_id?, state?}` → `{approvals: [Approval]}`
- `permission.get {approval_id}` → `Approval`
- `permission.approve {approval_id, note?, scope?, rule?, then_mode?, updated_input?}` → `Approval`
  — `updated_input` (feature `approval_updated_input`, a JSON object) is
  the input the tool runs with instead of the model's, Claude Code's
  `updatedInput`; it is recorded in the approval's `applied`. The
  amended input is checked again before it runs (feature
  `permission_amend`, docs/protocol/permissions.md).
- `permission.deny {approval_id, note?, block_outside_reads?}` → `Approval`
- `permission.rules.list/add/remove`, `permission.blocked.list/retry`,
  `permission.auto_mode.rules/critique/reset`,
  `workspace.trust.get/set`, `interaction.list/get/answer/cancel`,
  `plan.get/update`: see the area pages.

`Approval = {id, session_id, turn_id, call_id, tool, operation, resource, input, summary, state, requested_by, resolved_by?, resolution_note?, created_at, updated_at, resolved_at?, expires_at, title, risk, reason, effects, grant_options, then_modes, applied, deny_options?, auto_block?}`
States: `PENDING APPROVED DENIED EXPIRED CANCELLED`. Duplicate decisions
fail with -32002. Pending approvals are cancelled when their turn is
cancelled or the daemon restarts (`permission.cancelled`, reason
`"requesting execution cancelled"` or `"daemon restart"`). Evaluation
order: explicit deny > plan mode > settings ask rules > the other modes >
session grants > workspace grants > settings allow rules > configuration
rules > default effect; within a grant or configuration layer the most
specific rule wins (see [protocol/permissions.md](protocol/permissions.md#evaluation-order)).

- `ide.diff.open {approval_id, ide_name?, running_in_windows?}` → `{opened, ide_name?, tab_name?, reason?}`
  (feature `ide_diff`, role approver): shows the pending `Edit` or `Write` of an approval as a diff in
  the session's connected editor; what the person does there answers the approval (decider `ide`,
  changed text through `updated_input`); events `ide.diff_opened`, `ide.diff_closed`. Feature
  `ide_diagnostics`: the editor's new problems after an edit reach the model as the notice
  `ide_diagnostics` ([ide](protocol/ide.md)).

### settings
Area page: [protocol/settings.md](protocol/settings.md); file format and
keys: [config.md](config.md). Capabilities: `settings`, `settings.validation` (`validation_errors`).

- `settings.get {session_id? | workspace_path?}` → the effective value of
  every settings key with the scope and file it comes from, the scope
  files and their diagnostics.
- `settings.update {session_id, scope, key, op?, value?}` → writes one key
  of a scope file (`set`, `unset`, `add`, `remove`).
- Event `settings.changed` (ephemeral): a settings file of the session's
  workspace changed.

### profiles
Area page: [protocol/profiles.md](protocol/profiles.md); concept:
[config.md](config.md#profiles). Capability: `profiles`.

- `profiles.list {session_id? | workspace_path?}` → `{profiles: [Profile], active, default, …}`
- `profiles.get {name, scope?, session_id? | workspace_path?}` → the
  profile's content and the settings that would result from it.
- `profiles.save {session_id, name, scope, content}` → validates and
  writes a profile file (mode 0600, atomically).
- `profiles.delete {session_id, name, scope}` → removes a profile file.
- Session configuration keys `profile` and `settings`
  (`session.configure`, approver).

### client preferences

Per-principal client state (feature `client_prefs`, HUB-18): one JSON object
per `(principal, key)`, shared by every client of the principal so they agree
across clients and restarts. The principal is `local` for every connection
that presented no configured auth token (on a local daemon all clients belong
to the user who owns the socket); a connection that authenticated with a
configured token (`runtime.auth`, or the HTTP/WebSocket bearer token when
`auth.tokens` is set) has the principal `token:<digest>` (a SHA-256 prefix,
never the token). No attachment or role is needed: a client reads and writes
only its own principal's documents.

- `client.prefs.get {key}` → `{key, principal, value, revision, updated_at?,
  updated_by?}` — `value` is `null` and `revision` 0 when nothing was written.
- `client.prefs.set {key, value, expected_revision?}` → the stored document,
  `unchanged: true` when the value equals the stored one (no new revision).
  `value` must be a JSON object (at most 256 KiB compacted); `key` is 1-64 of
  `a-z 0-9 _ . -`. With `expected_revision` the write applies only when the
  stored revision (0 when none) matches, else -32002 `{reason:
  "revision_mismatch", revision}`; without it the last writer wins.
- Notification `client.prefs.changed {key, revision, updated_by}` goes to the
  principal's other live connections after a write (droppable: a client also
  re-reads when it opens the view the document belongs to).

Key `hub` holds the hub's choices (the shape the TUI writes; the daemon does
not interpret it): `{pinned: [session_id], order: {group: [session_id]},
collapsed: [group], group_by: "" | "workspace", seen: {session_id:
last_activity_at}, warned: [workspace_path]}`.
The TUI reads it when the agents view opens (with none stored it sends its
local copy, `<state>/tui/hub.json`, which it keeps as the fallback for a
daemon without `client_prefs`), writes it on every change (last writer wins)
and reads it again on `client.prefs.changed`. The grouping itself is the
machine's, as in Claude Code: `fleetViewGroupMode` (`state` or `directory`)
in `~/.sxh.json`, read when the view opens and written by its switch-views
key; `group_by` of the document counts only where that key is unset.

### workers
- `worker.list` → `{workers: [Worker]}`
- `worker.get {worker_id}` → `Worker`
- `worker.cancel {execution_id}` → `{cancelled}`

### tools
- `tools.list` (`session_id` optional) → `{tools: [{name, description, input_schema, effects}]}`; with `session_id` (feature `session_tools_list`), the tools of that session's own registry (its per-session tools too: `Workflow`, `ToolSearch`, `Skill`, the connected MCP servers' tools; deferred tools included), narrowed to those it is offered (its `tools` / `disallowed_tools`, agent definition and permission deny rules), as Claude Code 2.1.351's `system/init` lists them — `effects ⊆ read, write, shell, network, agent`
- `tools.get {name}` → tool descriptor

Feature `claude_code_tools`: the tools are Claude Code 2.1.337's, with its
names (`Bash`, `Read`, `Agent`, ...), input schemas and descriptions; tool
events, approvals, grants and rules name them so. Stored items of older
sessions keep the snake_case names of sxh 0.1.34 and earlier (`execute_shell`,
`read_file`, ...); a client maps them with the table in
[tools.md](tools.md#names-before-the-claude-code-names). Glob and Grep
are listed only when `daemon.tools.optIn` names them; the task tools
(`TaskCreate`, `TaskGet`, `TaskList`, `TaskUpdate`) and `TodoWrite` are
offered per session by Claude Code's gates and are not in `tools.list`
(feature `tasks`, [workspace](protocol/workspace.md#task-list)). Feature
`agent_fork`: the `Agent` tool takes `subagent_type: "fork"` (the child
starts with a copy of the caller's conversation;
[agents](protocol/agents.md#2-tool-agent)).

## Event payloads (Phase 0 additions)

Durable:

| Type | Payload |
|---|---|
| `turn.queued` | `{turn_id, session_id, position, source}` |
| `turn.started` | `{turn_id, session_id, from, source?, joined?}` — `joined`: the queued turns whose prompts start the turn with it ([turns](protocol/turns.md#mid-turn-delivery)) |
| `turn.queued_put_back` | `{session_id, turn_id, from_turn_id, queued_turn_id, item_id, input}` — a prompt the cancelled turn `turn_id` took mid-turn is queued again as `queued_turn_id`; its item `item_id` left the conversation (feature `cancel_put_back`, [turns](protocol/turns.md#93-put-back-on-interrupt-feature-cancel_put_back)) |
| `turn.suspended` | `{turn_id, session_id, reason}` — feature `turn_resume` ([turns](protocol/turns.md#6-turns-across-daemon-restarts)) |
| `runtime.restarting` | ephemeral, every live session: `{session_id, reason: settings\|provider\|binary, phase: pending\|restarting\|invalid\|failed, keys, version?, message}` — feature `daemon_auto_restart` ([transport](protocol/transport.md#automatic-restarts)) |
| `turn.resumed` | `{turn_id, session_id, reason, resume_count, max_resumes, completed_calls, interrupted_calls, rerun_calls}` — feature `turn_resume` |
| `turn.status_changed` | `{turn_id, session_id, from, to, reason?}` — approval window enter/leave |
| `session.created` | `{session_id, status, name, workspace_path, kind, parent_session_id, parent_turn_id, parent_call_id, forked_from_turn_id}` |
| `session.config_changed` | `{session_id, changed: {key: value}, by}` (`""` = cleared) |
| `usage.recorded` | `{turn_id, item_id, iteration, provider, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, duration_ms, stop_reason, tool_calls?}` (`tool_calls`, feature `usage_tool_calls`: how many tool call items of this response follow; absent when none) + area fields (e.g. `cost_micro_usd`, `priced`, `session_totals`). `input_tokens` excludes cache reads/writes. `purpose: "auto_mode"` marks a request of the auto mode classifier ([turns](protocol/turns.md)); `purpose: "side_question"` (or the side query's purpose) with `query_id` and an empty `turn_id` marks a side query ([history](protocol/history.md)). `dropped: true` marks the reply of a request sent early while hooks held the tools and dropped because they added context, blocked or stopped the turn (OWN-046, [extensions](extensions.md) `holdsTools`). |
| `permission.requested` | adds `call_id, input, summary, effects` |
| `permission.cancelled` | the approval resolution payload (approval fields, `resolved_by`, `note`, `resolved_at`) plus `reason`: `"requesting execution cancelled"` or `"daemon restart"` |
| `checkpoint.taken` | carries `checkpoint_id` |
| `agent.failed` | `{turn_id, error, iteration?}` — the agent loop of a turn failed |
| `artifact.stored` | `{artifact_id, sha256, size, content_type}` — a blob stored in the artifact store |

Ephemeral:

| Type | Payload |
|---|---|
| `message.delta` | `{turn_id, iteration, item_id, index, attempt, delta}` — `item_id` is the id the persisted `assistant_message` will have; `index` counts the stream's deltas and may skip where deltas merged (feature `merged_deltas`) |
| `agent.thinking` | same shape, reasoning text |
| `tool.output` | `{turn_id, call_id, tool, stream: stdout|stderr, chunk, offset}` — live shell output (4 KiB chunks, 2 MiB cap per call). `Bash` events also carry `cwd`, `timeout_ms` and `description` ([shell](protocol/shell.md)) |

## Delivery and consistency guarantees

- Durable events: per-session total order, persisted before ack, replayable.
- Ephemeral events: best-effort, droppable, never persisted; text
  deltas merge rather than drop, so streamed text is complete and in
  order (feature `merged_deltas`).
- Subscriptions: no lost or duplicated durable events across the
  replay→live handoff or bus overflow; a subscription that cannot
  continue says so (`events.gap` / `events.closed`); a client that
  stops reading is disconnected rather than silently skipped.
- Idempotency: `session.create` / `turn.submit` accept client keys;
  replays return the original entity.

## Two-phase start (feature `two_phase_boot`)

A daemon that advertises `two_phase_boot` in `runtime.capabilities`
binds its sockets before its recovery is done (PERF-BOOT-11). Until
then:

- `runtime.health` answers with `status: "starting"` (a new value of the
  existing field; `ok` once the daemon is ready, `degraded` as before,
  which takes precedence). A client that only checks that the call
  succeeds needs no change.
- `runtime.capabilities`, `runtime.auth` and `settings.get` without
  `session_id` are answered at once, with the same answers as after the
  start.
- Every other request waits inside the daemon until recovery, the
  modules' recovery, the resumed turns and the queue drain are done,
  then is served as it would have been by a daemon that bound its
  socket after them. The wait does not count against the request's own
  time limit; it is bounded (2 minutes), after which the request fails
  with `unavailable` ("sxh-daemon is still starting …").
- When the start fails after the sockets were bound, waiting and later
  requests fail with `unavailable`, data `"sxh-daemon exited during
  start-up: daemon: <why>"`, and the daemon exits as a failed start
  always did (the same message on its stderr, status 1).
- When the daemon is stopped while it starts (SIGINT or SIGTERM; a
  `runtime.shutdown` or `sxh daemon stop` request waits like any other
  and stops the daemon once it is ready), the recovery is cut off and
  the daemon stops as any stop does: waiting and later requests fail
  with `unavailable`, data `"daemon is shutting down"`, and it exits
  with status 0. The next start recovers.

The autostart readiness pipe (`SXH_DAEMON_READY_FD`) carries two bytes
from such a daemon: `b` when the sockets are bound, then `1` when the
start is done; it closes without the `1` when the start fails. A client
that reads one byte only takes the daemon as started at the first.
Older daemons write `1` only and never answer `starting`.

## Launch in one request (feature `session_open`)

A daemon that advertises `session_open` in `runtime.capabilities`
answers `session.open` (PERF-BOOT-10): the requests a client sends from
its launch to its first frame, sent as one. Each call in it is run as
if it had been sent on its own on the same connection: the same
authorization, ready gate, scope checks and answer. Older daemons
answer `method not found`; the client then sends the calls one by one,
as before.

Request:

```json
{"session_id": "ses_…",            // optional
 "open_id": "o1",                   // required when reads are given
 "steps": [ {"method": "session.create", "params": {…}},
            {"method": "session.attach", "params": {"session_id": "$session", …}},
            {"method": "session.snapshot", "params": {"session_id": "$session"}},
            {"method": "settings.get", "params": {"session_id": "$session"}, "view": "values"},
            {"method": "session.code_mode", "params": {…}, "stop_if": {"state": "opt_in"}},
            {"method": "session.tasks", "params": {…}, "optional": true} ],
 "reads": [ {"method": "model.list", "params": {"session_id": "$session"}}, … ]}
```

- `steps` run in order, each through the same dispatch as a request of
  its own. They stop at the first step that fails, unless the step has
  `optional: true` (its error is answered and the next step runs).
  `stop_if` (an object) stops the steps after a step whose result has
  every member it lists with the same value; the client acts on that
  answer (a question to the user) before it sends what follows.
- The string `"$session"` as a top-level member of `params` stands for
  `session_id`, or for the id of the session a `session.create`,
  `session.fork` or `session.create_worktree` step made. A step that
  uses it before there is a session fails with `invalid params`.
- `view: "values"` (only on `settings.get`) answers the settings view
  without what does not change from launch to launch: each entry keeps
  `key`, `set`, `value` (when set), `scope`, `by_scope` and `redacted`;
  `type`, `description`, `default`, `enum` and the like are left out
  (PERF-BOOT-06). The view has `"view": "values"`; every other member of
  the settings view is the same.
- `reads` are calls of the daemon's read lane only (any other method is
  `invalid params`); they need a streaming connection. They start after
  the steps, concurrently (at most `MaxReadsPerConn` at a time), and the
  response does not wait for them. Each is answered with the
  notification `session.open.read`:
  `{"open_id": "o1", "index": 0, "method": "model.list", "result": …}`
  or `… "error": {code, message, data}`.
- `session.open` cannot be nested; at most 64 calls in all.

Response:

```json
{"session_id": "ses_…",
 "steps": [ {"method": "session.create", "result": {…}},
            {"method": "session.get", "error": {"code": -32602, …}} ],
 "stopped": true,        // when a step failed or stop_if matched
 "reads": 17}            // how many session.open.read notifications follow
```

The answers are the ones the calls would have had when the open ran;
reads are taken after the steps, so after the snapshot's cursor, and
what changes later comes as events. The TUI keeps each answer for the
first call of the launch that asks the same method and params (once,
for 10 s); a call it did not plan that may change state drops the
answers kept, and the calls after it go to the daemon.
