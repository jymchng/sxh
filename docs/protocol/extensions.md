# Protocol: extensions (commands, skills, hooks, MCP, plugins)

Methods, events, tools and capability strings of the extensions area
(BE-D2). The user guide (file formats, examples, trust) is
[`../extensions.md`](../extensions.md). Implementation:
`internal/extensions/module` (routes, module), `internal/extensions`,
`internal/hooks`, `internal/mcp`, `internal/plugins`. SDK helpers:
`pkg/client/extensions.go`.

## Capability strings

`runtime.capabilities.features` contains, when the area is linked:

| Feature | Meaning |
|---|---|
| `custom_commands` | `commands.list`, `commands.render` |
| `skills` | `skills.list`, the `Skill` tool, `skill.loaded` |
| `hooks` | `hooks.list`, `hook.executed` |
| `mcp` | `mcp.list`, `mcp.restart`, `mcp.approve`, `mcp.set_enabled`, `mcp__*` tools |
| `mcp_prompts` | MCP prompts listed and rendered as commands |
| `mcp_resources` | `mcp.resources`, `mcp.read_resource` |
| `plugins` | `plugin.list`, `plugin.enable`, `plugin.disable`, `plugin.validate` |
| `plugin_uninstall` | `plugin.uninstall` |
| `plugin_options` | `plugin.options.get`, `plugin.options.set`; `plugin.list` `options` and `option_servers` (see [Plugin options](#plugin-options)) |
| `extensions_reload` | `extensions.reload` |
| `plugin_policy` | managed plugin allow-list: `plugin.list` `policy`, status `blocked`, error `plugin_blocked_by_policy` |
| `plugin_dependencies` | plugin.json `dependencies`: `plugin.install` `dependencies` / `unresolved`, `plugin.list` `dependencies`, `dependency_errors` and status `unsatisfied` (see [Plugin dependencies](#plugin-dependencies)) |
| `plugin_typed_install` | `plugin.install` takes `typed`: a typed `/plugin install <id>` in a session under `restrict_personal_config` marks the plugin as the person's own |
| `hook_progress` | the ephemeral `hook.progress` event |
| `hook_heartbeat` | `hook.progress` is sent again with `heartbeat: true` and `elapsed_ms` every `CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS` while an event's hooks run |
| `skill_shell` | `commands.render {run_shell}` and shell expansions in the `Skill` tool |
| `skill_fork` | `context: fork` skills and `skills.run` |
| `piped_arguments` | `commands.render {piped_arguments}`: with `run_shell`, a shell expansion that reads arguments that came in on piped input runs only when they are one plain word; otherwise it is left for the model with Claude Code 2.1.348's text and counted in `piped_not_run` |
| `skill_fork_foreground` | `skills.run {foreground: true}`: the forked skill runs in the foreground (the call returns when its subagent ended, with the subagent's last text in `result`), as Claude Code runs a forked skill in print mode |
| `command_allowed_tools` | `turn.submit {command: {allowed_tools}}`: the command's allowedTools rules allow matching calls while its turn runs, in the subagents it starts too |
| `allowed_tools_ignored` | `commands.render` result `allowed_tools_ignored {tools, from, reason}`: the allowed-tools a command or skill declares and the session does not apply under the managed setting `allowManagedPermissionRulesOnly` (`reason` `managed_rules_only`) or under `CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG` (`reason` `personal_config`, feature `restrict_personal_config`); `allowed_tools` is then empty. `Turn.metadata.command_trusted_tools` lists the rules of a command turn that hold under that setting |
| `managed_rules_status` | `commands.list` with a session answers `permission_rules {managed_only: true, allowed_tools_ignored: ["/name (source)", …]}` when the managed setting `allowManagedPermissionRulesOnly` holds for the session (absent otherwise): the "Permission rules" row of the Status tab. The list holds the commands and skills whose allowed-tools the session ignored so far, in the order met |
| `plugin_dirs_person` | session key `plugin_dirs_person`: the directories of `plugin_dirs` / `plugin_dirs_no_mcp` that a person chose at a terminal (newline-separated absolute paths). Their plugins keep their allowed-tools under `allowManagedPermissionRulesOnly`. Taken only from a caller of admin role on the daemon's control socket whose process has a controlling terminal and is not a process of a session, and only on a root session; from any other caller a non-empty value is replaced by the session's current value (clearing is open to every caller that may configure the session). Subagents inherit it with the plugin directories |
| `restrict_personal_config` | session key `restrict_personal_config` (`"true"`; once set it cannot be cleared) and the variable `CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG` / `SXH_RESTRICT_PERSONAL_CONFIG` (daemon environment, launch environment or a settings env): the allowed-tools of the user's own commands and skills are ignored (`commands.render` answers `allowed_tools_ignored` with `reason: "personal_config"`, and the rules a client sends for such a command with `turn.submit` are dropped), the user's own agents cannot widen their permission mode or define MCP servers, an agent with isolation `remote` is refused, and plugin folders of the user's skills directory load as skills only. The hooks of the user's own settings must succeed on PreToolUse, PermissionRequest, PreModelSwitch, UserPromptSubmit, UserPromptExpansion and PreSkillShellCommand and their answers cannot grant (no allow, no changed input, no worktree folder). The user settings are checked at each prompt: when what guards the session did not load, the turn ends `blocked: <text>` and every tool call gets an error result with data `blocked_by: "personal_config"`; hooks that are switched off are said once, in a `hook_system_message` row of hook name `Claude Code`. Session keys `personal_config_fix` (at most 300 characters, no control characters) and `personal_hooks_off` (`retry`, `fix`, `launch`, `host`) carry `CLAUDE_CODE_PERSONAL_CONFIG_FIX` and `CLAUDE_CODE_PERSONAL_HOOKS_OFF` of the client's environment for those texts |
| `command_stack` | several commands in one message: `commands.render {stack}` (`stacked`, `arguments`, `stack_warnings`), `turn.submit {command: {stacked}}`; `context` items of source `command_stacked` |
| `skill_fork_raw` | `skills.run {raw: true}`: a review's result without the numbered list |
| `command_invocation` | command turns: `turn.submit {command}`, `commands.render {invocation}`; `user_message` items with `slash_command`, `context` items of source `command`; the subagent of `skills.run` is named after the skill |
| `bundled_skills` | the bundled skills `code-review` (alias `review`) and `simplify` (Claude Code 2.1.337): `commands.list` `aliases` and `menu_description`, `commands.render` `notice`, `turn.submit command.notice`, `session.record_local_command {notice}`, `skills.run` `result` and names `<skill>-2`, …; the `ReportFindings` tool (below) |
| `skill_paths` | skill frontmatter `paths` (`SkillInfo.active`) |
| `skill_effort` | skill frontmatter `effort` |
| `bundled_skills` | the skills that ship with sxh (scope `bundled`): `CommandInfo.aliases`, `SkillInfo.menu_description` and `aliases`, `commands.render` `notice`; see [Bundled skills](#bundled-skills) |
| `stop_hook_continue` | a blocking `Stop` hook continues the session; `hook.stop_continues {turn_id, blocks, feedback}` (durable, before the blocked turn's end: the next turn is the continuation) and `hook.stop_overridden`; `hook.executed` has `stopped` (the hook answered `continue: false`) and `system_message` |
| `channel_permission_relay` | the daemon has the channel permission relay: with `daemon.mcp.channelPermissionRelay` set to `true` (off by default, owner decision OWN-042), a channel server that declares `claude/channel/permission` is sent the session's permission prompts and may answer them (see [Channel permission relay](#channel-permission-relay)) |
| `hook_terminal_sequence` | a hook's `terminalSequence` is passed on in the ephemeral `hook.terminal_sequence` event |
| `hook_failure_kinds` | `hook.executed` carries `failed` and `invalid_json` (print mode warns on stderr when a managed hook could not run, timed out or answered invalid JSON) |
| `hook_background` | `hook.executed` of a hook that ran in the background (`async` in its settings, or `{"async": true}` as the first line it printed) carries `background: true`; what it said reaches the model with its next request (`<Event>:<tool> hook additional context: <text>`, for a `systemMessage` too), and `sxh -p --output-format stream-json` writes no "says" line for it |
| `hook_no_verdict` | `hook.executed` of a `PreToolUse` hook carries `no_verdict: true` and `hook` (the hook's name) when the hook did not check the call and the call went on; `sxh -p --output-format stream-json` writes one `system/informational` line with `tag: "hook_no_verdict"` per hook |
| `hook_rewake` | an `asyncRewake` hook's wake-up as Claude Code builds it: the hook keys `rewakeMessage` and `rewakeSummary`, the wake limit (`hook.rewake_held`) and the broken-installation report (see [asyncRewake wake-ups](#asyncrewake-wake-ups)) |
| `permission_request_hook` | `PermissionRequest` hooks answer permission prompts (`resolved_by` `hook:PermissionRequest`) |
| `hooks_state` | `hooks.list` `disabled`, `managed_only`, `configured`; `HookInfo` `type`, `status_message` |
| `hook_handler_types` | hooks of type `http`, `prompt`, `agent` and `mcp_tool` besides `command`; `async`, `asyncRewake`, `onFailure`, `if`, `once`, `args`, `shell` (see [Handler types](#handler-types)); `HookInfo.type` names the type and `command` what it runs |
| `hook_rows` | `system` items about hooks, with a `subtype` (see [Hook rows](#hook-rows)) |
| `hook_notifications` | `Notification` hooks of type `permission_prompt` (also for `AskUserQuestion` and `ExitPlanMode` dialogs, after their `PermissionRequest` hooks), `idle_prompt`, `elicitation_dialog`, `elicitation_response`, `agent_needs_input`, `agent_completed` (see [Notifications](#notifications)) |
| `agent_view_notifications` | `hooks.notify`: the agents view's `agent_needs_input` and `agent_completed` notifications (see [Notifications](#notifications)) |
| `reload_plugin_counts` | `extensions.reload` counts `plugin_skills`, `plugin_hooks`, `plugin_mcp_servers`, `plugin_lsp_servers`, `plugin_errors` |
| `plugin_agents_held` | plugin agent definitions held per session tree until `extensions.reload` (see the rescan note below) |
| `skill_watch` | Claude Code's skill, command and agent folders are watched and the other skill and command folders held until a reload: `extensions.reloaded` reasons `files_changed` and `skills_activated`, `ConfigChange` (`skills`) can block a reload or a new folder, `paths` skills stay out of `commands.list` until brought in (see the rescan note below) |
| `reload_cache_gate` | `extensions.reload` params `hold_on_cache_impact`, `force`; result `held`, `cache_impact`, `warning` |
| `plugin_auto_update` | marketplace auto-update: `plugin.marketplace.update` `auto_update`, `Marketplace.auto_update`, `plugin.marketplace.list` `auto_updated`, `extensions.reloaded` `auto_updated` |
| `plugin_trust_message` | `plugin.list` `trust_message`: the managed setting `pluginTrustMessage`, appended to the plugin trust warning |
| `model_switch_confirm` | `session.configure {confirm_model_switch}` after a `PreModelSwitch` hook's `ask` (data `reason: "confirm_required"`) |
| `hook_events_cc35` | the 35 hook events of Claude Code 2.1.337 with its matcher rules (below), and the durable `hook.message_display` |
| `mcp_oauth` | `mcp.authenticate`, `mcp.complete_auth`, `mcp.clear_auth`; status `needs_auth`; `auth`, `auth_url`, `auth_error` in `MCPServerInfo` |
| `mcp_sse` | MCP servers with `type: "sse"` (legacy HTTP+SSE transport) |
| `mcp_local` | local-scope MCP servers (`projects["<project>"].mcpServers` of `~/.sxh.json`, scope `local`) |
| `mcp_scopes`, `mcp_dynamic_config`, `mcp_reset_choices`, `mcp_ws` | Claude Code's MCP scopes, the session keys `mcp_config` / `strict_mcp_config` / `mcp_non_interactive`, `mcp.reset_project_choices`, the WebSocket transport ([mcp.md](mcp.md)) |
| `plugin_monitors` | enabled plugins' `monitors/monitors.json` entries run as session monitors (component kind `monitor`; [extensions.md](../extensions.md#plugin-monitors)) |
| `mcp_elicitation` | MCP servers can ask the user for input: interactions of kind `elicitation` ([interactions.md](interactions.md#elicitation)) |
| `mcp_tool_search` | deferred MCP tool definitions and the `ToolSearch` tool (`mcp.tool_search`) |
| `builtin_tool_search` | the rarely used built-in tools are deferred behind `ToolSearch` too (`tools.defer_builtins`; [Deferred built-in tools](#deferred-built-in-tools)) |
| `mcp_tasks` | MCP calls running past `mcp.auto_background` move to the background: `mcp.tasks`, `mcp.task_stop`, `mcp.task_started`, `mcp.task_ended`, the `TaskStop` tool |
| `mcp_channels` | channel messages of the servers listed in `mcp.channels` (or, with feature `session_channels`, in the session key `mcp_channels`) |
| `mcp_events` | Claude Code 2.1.346's MCP events: the `McpEvents` tool (deferred) lists the event types of the servers that declare the events extension (`io.modelcontextprotocol/events`, SEP-3415) and subscribes to one after a person approves it; events start turns and `ReadNotifications` reads them; subscriptions are MCP tasks (`MCPTask.kind` `event_subscription`, `event`, `delivery`, `deadline_at`); the managed setting `disableMcpEvents` (see [MCP events](#mcp-events)) |
| `mcp_tool_annotation_title` | `MCPToolInfo.annotation_title`: the title in a tool's annotations alone (`title` is the tool's own title, or else that one); `sxh -p --output-format stream-json` shows a tool under it (`tool_use_meta.display_name`) |
| `mcp_skill_versions` | a skill an MCP server serves is approved per version: approvals carry `about.mcp_skill`, the grant scope `user` saves `Skill(<name>@<version>)` to the user settings, and the channel relay carries `mcp_skill.version` (see [MCP skill versions](#mcp-skill-versions)) |
| `mcp_event_headers` | an MCP event subscription sends the arguments its event type's `inputSchema` marks with `x-mcp-header` as `Mcp-Param-<Name>` HTTP headers (see [MCP events](#mcp-events)) |
| `mcp_event_cursor_file` | the resume positions of MCP event subscriptions are kept in `mcp-event-cursors.json` across daemon restarts (see [MCP events](#mcp-events)) |
| `mcp_tool_schema_reduced` | an MCP tool definition too large for the model's context window is cut down, and `mcp.tool_schema_reduced` says so (see [Oversized MCP tool definitions](#oversized-mcp-tool-definitions)) |
| `plugin_marketplaces` | `plugin.install`, `plugin.update`, `plugin.marketplace.list` / `.add` / `.remove` / `.update`; `plugin.list` `marketplaces`; plugin ids `name@marketplace` in `plugin.enable`, `plugin.disable`, `plugin.uninstall` (see [Marketplaces](#marketplaces)) |
| `skill_usage` | `skills.list` `usage_count` and `last_used_at` |
| `disabled_skills` | `commands.list` `disabled`: the skills `skillOverrides` turns off, each with its `aliases`; typed as `/name` the client answers Claude Code's 'Skill "<name>" is disabled via skillOverrides. …' and starts no turn |
| `init_order` | What a print run's `init` needs to list as Claude Code does: `mcp.list` `order` per server (the scopes user, project, local, `--mcp-config`, each as its file is written; the list itself stays by name), `commands.list` `undescribed` on a skill whose frontmatter gives no description, and `output_style.list` `current_asked` |
| `screens_358` | `mcp.list` `issue` per server (Claude Code's wording of `error` where it has one: `CONNECTION_CLOSED: Connection closed` for a stdio server whose process ended) and `skills.list` `display_name` (the frontmatter's name when it differs from the folder's): what `/mcp` and `/plugin` show |
| `command_overrides` | `skills.list` `commands`: the commands of the user's and the project's command folders in the shape of `skills` (`override`, `estimated_tokens`, usage), which `/skills` and `/plugin` list with the skills; `skillOverrides` applies to them by name (`off`: in `commands.list` `disabled` and refused to the `Skill` tool; `user-invocable-only`: refused to the `Skill` tool; `name-only`: listed to the model without its description) |
| `mcp_retrying` | `mcp.list` `retrying_after` per server: set while the daemon tries a failed server again on its own (`status` is `connecting` then), with the error of the failure it retries after; `issue` keeps that failure's wording. The lists of the client keep such a server failed, as Claude Code's do |
| `model_only_skills` | `commands.list` `model_only`: the skills only the model may invoke; typed as `/name` the client answers Claude Code's "This skill can only be invoked by …" |
| `plugin_usage` | `plugin.list` `usage_count`, `last_used_at`, `last_used_num_startups` per plugin and `num_startups` (see [plugin usage](#plugin-usage)) |
| `commands_no_wait` | `commands.list {session_id, no_wait?}`: the list of a print run waits up to 10 s for its MCP servers, whose prompts are commands; with `no_wait` it has those of the servers connected by now |
| `mcp_log` | `mcp.list` `log_path` per server: its JSONL log of connection events and stderr lines (see [`mcp.list`](#mcplist-session_id)) |
| `mcp_tools_error` | `mcp.list` `tools_error` (a connected server whose `tools/list` does not match the MCP schema: no tools) and `tools_left_out` (tools left out for an input schema the API would reject); see [`mcp.list`](#mcplist-session_id) |
| `mcp_elicitation_url` | URL-mode MCP elicitation (payload `mode: "url"`) and the `mcp.elicitation_complete` event ([interactions.md](interactions.md#elicitation)) |
| `mcp_sign_in_prompt` | a tool call to a remote server that needs a sign-in asks to sign in (elicitation `purpose: "sign_in"`) and runs again once signed in ([interactions.md](interactions.md#elicitation)) |
| `builtin_prompts` | `commands.builtin_prompt`: the prompts of the built-in prompt commands `/team-onboarding` and `/insights` (`/security-review` is a bundled skill, rendered by `commands.render`) |

`extensions.preview` is listed in `runtime.capabilities.methods`.

## What a session loads

Every list is computed for one session from its workspace:

- **User scope** (always): the user extension directory
  (`extensions.user_dir`, default `~/.sxh`), the `hooks` and
  `mcp.servers` keys of the daemon configuration, and enabled user plugins.
- **Project scope** (only for a **trusted** workspace): `.sxh/`, `.claude/`,
  `.mcp.json`, `.sxh/settings.json`, enabled project plugins.
- **Nothing** when the session config key `extensions` is `off` (client
  flag `--bare`) or the daemon sets `extensions.disabled: true`.

Trust is decided by the application module named `"trust"` (it implements
`Trusted(ctx, path) (bool, error)`). **A daemon without a trust module
treats every workspace as untrusted**: project-scope extensions never load
until a trust module is linked and says the workspace is trusted. A failing
trust check also means untrusted.

Every list result embeds the session's state so a client can explain an
empty list:

```json
{"workspace": "/abs/ws", "trusted": true, "off": false}
```

Files are rescanned when a list is older than 3 s, except the skill and
command folders, which are held as first read while the workspace has a
session (OWN-064, as Claude Code caches them) and read again only when the
watcher applies a change or at `extensions.reload`, which rescans now. The
watched folders are Claude Code 2.1.337's (feature `skill_watch`, OWN-063,
OWN-064, its skill watcher's list), each with its `.sxh` twin: the user's
`skills` (and `skills/synced`) and `commands`; the workspace's (or its
project configuration root's) `.claude/skills` and, in a linked git worktree
whose root has no `.claude/skills` and without a configuration root, the main
checkout's `.claude/skills`; the workspace's `.claude/commands`; the user's
agents folder and the workspace's `.claude/agents`; each added directory's
`.claude/skills`. Not watched: the managed folder, the folders above the
workspace, nested folders, an added directory's commands; a change there
shows at the next applied change or `extensions.reload`. Each watched folder
is followed two folder levels down, through the system's file notifications
or, where they cannot be had, by comparing the files every second. Only the
folders that exist at the first look are watched; the list is looked at
every second: a folder that appears with something in it (an empty one
waits) is first put to the `ConfigChange` hooks of source `skills` with the
folder's path as `file_path`, then watched and counted as a change (a folder
they refuse is never watched); a watched folder removed and created again
counts as a change. The list only grows while the workspace has sessions.
Only `.md` files count, `.git` folders and the user's `skills/.trash` never.
A change is applied once no other came for 300 ms: `ConfigChange` hooks of
source `skills` run once for the batch with its first path as `file_path`
and may block it (exit 2 or `{"decision": "block"}`), and then the skills
and commands in effect stay until a later change they accept or
`extensions.reload`, which takes the files as they are without running the
hooks. Otherwise every folder is read again, the plugin agent definitions
the workspace's sessions hold too (Claude Code's watcher clears its agent
caches), and each session whose skills or commands (name, description,
argument hint, invocability, paths, scope, body) or agent types changed gets
`extensions.reloaded` with reason `files_changed`. A skill with `paths` is left
out of `commands.list` (and `commands.render` answers not found) until a
file of the session matching one of its patterns brought it in; that, and a
nested folder's skills joining the session, send `extensions.reloaded`
with reason `skills_activated`. The watcher of a workspace ends with its
last session (archived, completed or failed), and with the daemon. Plugin agent definitions are the exception (feature
`plugin_agents_held`, OWN-059): a session tree (a session and its
subagents) keeps them as it first read them, as Claude Code keeps them
from start-up, until `extensions.reload` from one of its sessions, a
`plugin.install` with its `session_id`, or an applied plugin auto-update;
a plugin agent file edited or deleted meanwhile, and a plugin enabled or
disabled meanwhile, change nothing in that session (`agent.definitions.list`,
the `Agent` tool). The TUI's `/plugin` dialog runs `/reload-plugins` when it
closes after a switch, as Claude Code does. Unreadable or shadowed files are reported in `problems`
(`[{path, message}]`) instead of failing the call.

## Roles

| Method | Transport | Attachment role | Session |
|---|---|---|---|
| `commands.list`, `skills.list`, `hooks.list`, `mcp.list`, `mcp.resources`, `mcp.tasks`, `plugin.list` | observer | — (read) | `session_id` param |
| `commands.render`, `extensions.reload`, `mcp.restart`, `mcp.read_resource`, `mcp.task_stop` | observer | controller | `session_id` param |
| `mcp.approve`, `mcp.set_enabled`, `mcp.authenticate`, `mcp.complete_auth`, `mcp.clear_auth` | observer | approver | `session_id` param |
| `extensions.preview` | controller | — | `session_id` or `workspace_path` |
| `plugin.enable`, `plugin.disable`, `plugin.uninstall`, `plugin.validate`, `plugin.options.get`, `plugin.options.set` | **admin** | — | optional `session_id` (project scope) |

Plugin enablement is an operator decision (a plugin runs code with the
daemon user's rights), so it needs an **admin connection** rather than a
session attachment. With authentication disabled (local default) every
connection is admin.

`commands.list`, `mcp.list` and `mcp.resources` called by a client holding
at least a controller attachment also start idle (approved, enabled)
servers in the background, so prompts and resources fill in; observers
never start servers. Watch `mcp.status_changed`.

## Errors

Standard codes (see [protocol.md](../protocol.md#errors)), plus:

| Code | Message | Data | When |
|---|---|---|---|
| -32602 | `invalid params` | text | missing/invalid parameter |
| -32001 | `not found` | text | unknown session, command, server, plugin, resource |
| -32002 | `conflict` | text, or `{reason, digest}` | server gated (`pending_approval`, `denied`, `disabled`), server error, plugin changed since reviewed |
| -32002 | `conflict` | text | a shell expansion of a command or skill was denied or failed (`commands.render {run_shell}`, `skills.run`) |
| -32006 | `untrusted_workspace` | `{path}` | a project-scope operation on an untrusted workspace (approving a project server, project plugin enablement) |
| -32030 | `plugin_blocked_by_policy` | `{plugin, policy, reason}` | `plugin.enable` of a plugin the managed plugin policy does not allow (`policy` is the policy file) |

## Commands and skills

### `commands.list {session_id}`

Result: `{workspace, trusted, off, commands: [CommandInfo], problems, model_only, disabled}`.

`disabled` (feature `disabled_skills`, omitted when empty) names the
skills a `skillOverrides` entry of `off` hides, `{name, aliases, kind,
scope, source}`: neither the model nor the user runs them. A client
answers a typed `/name` or `/alias` of one with 'Skill "<name>" is
disabled via skillOverrides. Remove the override from your settings to
run it. If your organization set it, only an admin can remove it.' and
sends nothing to the model.

`model_only` (feature `model_only_skills`, omitted when empty) names the
skills with `user-invocable: false` (such as the bundled
`keybindings-help`) that are not turned off: the model may invoke them,
the user may not. Claude Code 2.1.339 answers such a `/name` with "This
skill can only be invoked by Claude, not directly by users. Ask Claude to
use the "<name>" skill for you."; sxh's TUI gives that text with "the
model" for "Claude" (the slash-command substitution of
[differences-from-cc.md §9](../differences-from-cc.md#9-slash-commands)).

```json
{
  "name": "git:commit",
  "kind": "command",
  "description": "Commit staged changes",
  "argument_hint": "[message]",
  "scope": "project",
  "source": ".sxh",
  "path": "/abs/ws/.sxh/commands/git/commit.md",
  "allowed_tools": ["Bash"],
  "model": ""
}
```

- `kind`: `command` (custom command), `skill` (a user-invocable skill),
  `mcp_prompt` (a prompt of a connected MCP server).
- `scope`: `user`, `project`, `mcp`, or `bundled` (a skill that ships
  with sxh, `source: "bundled"`, no `path`; see
  [Bundled skills](#bundled-skills)). `source`: `.sxh`, `.claude`,
  `user`, `plugin:<name>` (then `plugin` is set too), or `mcp:<server>`
  (then `server` and `arguments: [{name, description, required}]` are set).
- `name` is the **only** name: the menu label, the text completion inserts
  and the name `commands.render` takes are the same string. Subdirectories
  namespace with `:` (`git/commit.md` → `git:commit`), plugin components
  are `<plugin>:<name>`, MCP prompts are `mcp__<server>__<prompt>`.
- One namespace, in Claude Code 2.1.337's order (the first of a name
  answers): the skills (the user's, then the project's), then the
  commands (the user's, then the project's: Claude Code's legacy
  commands, read after every skill), then the bundled skills, then MCP
  prompts. A later skill or command whose name is taken is not listed and
  is reported in `problems`; a bundled skill whose name is taken is left
  out silently, as in Claude Code.
- MCP prompts appear only once their server is connected.
- Bundled skills (feature `bundled_skills`): `scope` and `source`
  `bundled`, listed after the other skills and shadowed by a command or
  skill of the same name. `aliases` are other names the entry answers to
  (`/checkup` for `/doctor`, `/proactive` for `/loop`, `review` for
  `code-review`: the menu shows `/code-review (review)` and
  `commands.render`/`skills.run` take either) and `menu_description`
  is the line the `/` menu shows in place of the description.

### `commands.render {session_id, name, arguments, run_shell?, invocation?, stack?, piped_arguments?, builtin?}`

Controller. `name` may carry a leading `/`. `arguments` is the raw text
after the name. The method runs concurrently with other requests of the
connection (with `run_shell` it can wait for an approval that the same
connection decides). Result:

```json
{"name": "review", "kind": "command", "prompt": "Review PR 42 ...",
 "allowed_tools": ["Read"], "model": "big-model", "effort": "high",
 "shell_expansion": true, "shell_ran": [{"command": "git status --short", "is_error": false}],
 "fork": false, "agent": ""}
```

- `command`: the body with the argument placeholders substituted as in
  Claude Code 2.1.337: `$ARGUMENTS` is the raw text (empty without
  arguments); `$ARGUMENTS[N]` and its shorthand `$N` are the N-th argument
  **counted from 0** (shell-like words; quotes group; `$0` is the first),
  and stay as written when there is no such argument. When nothing was
  replaced and arguments were given, `\n\nARGUMENTS: <arguments>` is
  appended to the body as it is.
- `skill`: `Skill: <name>\nBase directory for this skill: <dir>\n\n` + the
  body with the same substitution. With `invocation: true` (feature
  `command_invocation`) the `Skill: <name>` line is left out: the prompt is
  Claude Code's, `Base directory for this skill: <dir>\n\n<body>`, meant
  for `turn.submit {command}`, whose command tags name the skill.
- `mcp_prompt`: `prompts/get` on the server; positional words map to the
  declared arguments in order (surplus words join the last one); a missing
  required argument is `invalid params`. Message texts are joined with blank
  lines (non-user roles prefixed `[role] `).
- Shell expansions are `` !`cmd` `` (at the start of a line or after
  whitespace, on one line) and fenced blocks opened by a line `` ```! ``.
  `shell_expansion: true` says the template has some. They are found in the
  template as written, before arguments are substituted: argument text never
  adds an expansion (it is substituted into a command, and the approval
  shows the exact command).
  - Without `run_shell` they stay as written (a client can warn).
  - With `run_shell: true` each one runs as an **`Bash` call of the
    session**, requested by `skill:<name>` or `command:<name>`, in order:
    the permission rules, mode, sandbox and audit events
    (`tool.execution.started/completed/failed`, `permission.requested` with
    an empty `turn_id`) are those of a call made by the model. Nobody is
    asked: the call is checked with the skill's `allowed-tools` added, and
    a command the rules do not allow fails the request ("Shell command
    permission check failed for pattern …"). `PreSkillShellCommand` hooks
    can block a command. The
    command's output replaces the expansion and `shell_ran` lists what ran.
    A denied or failing command fails the request with `conflict`; the
    remaining commands do not run.
  - With the setting `disableSkillShellExecution` (Claude Code 2.1.337)
    nothing runs, with or without `run_shell`: each expansion becomes
    `[shell command execution disabled by policy]` in `prompt`,
    `shell_expansion` is false and `shell_ran` empty. `skills.run` renders
    the same way.
  - With `piped_arguments: true` (print mode with piped input; feature
    `piped_arguments`, Claude Code 2.1.348) the arguments are untrusted:
    unless they are one plain word (letters, digits and `-_./~%@+:`), an
    expansion that reads them (`$ARGUMENTS`, `$N`, a declared name) does
    not run and becomes `[shell command not run: it reads arguments that
    were piped in, …. The command, before its arguments were filled in:
    <command>]` (with "Numbered placeholders count from $0, so $1 is the
    second argument." when it has a `$N`). `piped_not_run` counts them;
    `sxh -p` then prints Claude Code's stderr warning.
- `effort` is the skill's `effort` when this daemon accepts the level; the
  client submits the turn with it (`turn.submit {effort}`).
- `fork: true` (only with `run_shell`): the skill has `context: fork`;
  `prompt` is empty, nothing ran, and the client starts it with
  `skills.run`. Without `run_shell` a fork skill renders like any skill.
- Rendering does not submit anything: the client submits the turn
  (below) and may apply `model` / `allowed_tools`.
- `notice` (feature `bundled_skills`): a line to show the user under the
  command line when they run it (Claude Code's `onUserTypedArgs`):
  `/status checks your setup if the model can't be reached` for
  `/doctor`; the client passes it on with `turn.submit {command:
  {notice}}`, and it is never sent to the model.
- `builtin: true` and the result fields `mod`, `output` and `builtin`
  belong to the mods' `command.run` hook
  ([mods.md](mods.md#typed-commands-mods_command_run)).

### Bundled skills

Feature `bundled_skills`. The skills Claude Code 2.1.337 ships, with its
texts (substitutions: "Claude Code" → "sxh", `~/.claude` → `~/.sxh`,
`.claude/` → `.sxh/`, "Claude" the assistant → "the model"), in its
registration order after the user, project and plugin skills:

| Name | Aliases | Argument hint | Offered to the model |
|---|---|---|---|
| `dataviz` | | | yes |
| `update-config` | | | yes (allowed tools `Read`) |
| `keybindings-help` | | | yes, and only the model (not a slash command) |
| `code-review` | `review` | `[low\|medium\|high\|xhigh\|max] [--fix] [--comment] [<pr#>\|<branch>\|<path>] [--include-nits] [--include-pre-existing] [--stack] [--max-findings <n>\|all]` | yes (run built per session, below) |
| `verify` | | | no |
| `debug` | | `[issue description]` | no (allowed tools `Read`, `Grep`, `Glob`) |
| `simplify` | | `[<target>]` | yes |
| `batch` | | `<instruction>` | no |
| `fewer-permission-prompts` | | | yes |
| `doctor` | `checkup` | `[prompt-audit [<path>]]` | no |
| `loop` | `proactive` | `[interval] [prompt]` | yes |
| `claude-api` | | | yes (not under `CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL`) |
| `run` | | | yes |
| `plugin-authoring` | | | yes |
| `run-skill-generator` | | | no |
| `init` | | | yes (replaces the TUI's built-in `/init`; prompt of `instructions.init_prompt`) |
| `security-review` | | | yes (Claude Code's built-in prompt command; run built per session, below) |

- `commands.list` lists them with `kind: "skill"`, `scope: "bundled"`,
  `source: "bundled"`, the model's `description` and the short menu text
  as `menu_description`;
  `skills.list` gives the model's `description` and `when_to_use`, and
  `menu_description`. The model's skill listing and the `Skill` tool
  have those not marked "no" (`skill.loaded` source `bundled:<name>`).
- The prompt is generated per invocation. A skill with reference files
  (`dataviz`, `verify`, `run`, `run-skill-generator`, `claude-api`,
  `plugin-authoring`) has them written
  once per daemon run under `<tmp>/sxh-<uid>/bundled-skills/<version>/<random>/<name>`
  (directories 0700, files 0600) and its prompt starts with
  `Base directory for this skill: <dir>`.
- A user, project or plugin skill or command of a bundled skill's name
  wins; the bundled skill is left out (Claude Code lists the skill
  folders, workflows and plugins before its bundled skills). Only a name
  closed to repositories (the Artifact companions) is kept from a project
  skill.
- The Artifact and DesignSync companions (`artifact-design`,
  `artifact-diagramming`, `design-sync`) and `workflow-authoring` are
  bundled skills too, offered per their gates and listed by name with the
  others, under the same rule.
- Five more ship switched off, as in Claude Code (owner decision
  OWN-033): `commit` and `pr` (on with `SXH_ENABLE_GIT_SKILLS=1`),
  `explain-usage` and `setup-claude` (on with
  `CLAUDE_CODE_ENTRYPOINT=remote_cowork`) and `eval-builder` (on with
  `SXH_ENABLE_EVAL_BUILDER=1`, never with `CLAUDE_CODE_REMOTE`). The
  switches are read from the session's settings `env`, then the daemon's
  environment.
- `DISABLE_DOCTOR_COMMAND` (same sources) removes `doctor`, and
  `plugin-authoring` goes with its built-in plugin
  (`cc-plugin-plugin-authoring@builtin` off in `enabledPlugins`).
- `disableBundledSkills: true` (settings) or
  `CLAUDE_CODE_DISABLE_BUNDLED_SKILLS` / `SXH_DISABLE_BUNDLED_SKILLS`
  (the session's settings `env`, then the daemon's environment) removes
  them all but `doctor`; `security-review` (a built-in command in Claude
  Code) stays typable but is hidden from the model. `skillOverrides`
  does not apply to them. `CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL` (same
  sources) removes `claude-api` alone; `/doctor prompt-audit` then
  says the skill is not available instead of handing off to it.
- `/debug` turns on the session's debug log,
  `~/.sxh/debug/<session_id>.txt`: from then on every daemon log record
  that names the session is appended to it (any level), until the
  session ends.
- `/loop` with no prompt schedules `<<autonomous-loop>>`,
  `<<autonomous-loop-dynamic>>`, `<<loop.md>>` or `<<loop.md-dynamic>>`
  (via `CronCreate` / `ScheduleWakeup`); when such a schedule fires, the
  scheduler delivers the autonomous-loop instructions or the tasks of
  `loop.md` (the workspace's `.sxh/loop.md`, else `~/.sxh/loop.md`, read
  at fire time, cut at 25000 characters) instead, as Claude Code does.
- Bundled skills build their prompt for each run
  ([study](../cc-parity/code-review.md)). `code-review` forks (`fork:
  true` with `run_shell`) unless `SXH_REPORT_FINDINGS`
  (`CLAUDE_CODE_REPORT_FINDINGS`) is set, when it runs in the
  conversation and reports with `ReportFindings`; `effort` is the level's
  reasoning effort (the typed level, else the one typed last). With
  `invocation: true` the render is the user's run: the level and
  `--max-findings` typed are kept in `~/.sxh.json`
  (`codeReviewLastEffort`, `codeReviewLastMaxFindings`) and `notice` is
  what to show the user under the command line ("Reusing low effort, the
  level you typed last time. …"). The client passes it on with
  `turn.submit {command: {notice}}` or, for a forked run, with
  `session.record_local_command {notice}`; it is never sent to the
  model. `simplify` runs in the conversation (its prompt depends on
  whether the session's model has the `Agent` tool). `security-review`
  (Claude Code's built-in prompt command, shown once in the `/` menu
  with Claude Code's description) runs in the conversation: with
  `run_shell` its four git commands run first, allowed by its
  `allowed_tools` (Claude Code's: `Bash(git diff *)`, `Bash(git status *)`,
  `Bash(git log *)`, `Bash(git show *)`, `Bash(git remote show *)`, their
  `PowerShell` forms, `Read`, `Glob`, `Grep`, `LS`, `Task`); the client
  sends them back with `turn.submit {command: {allowed_tools}}` (feature
  `command_allowed_tools`) so they hold while the turn runs, as for any
  command; outside a git repository `prompt` is what the model tells the
  user.

### Running a command (command turns)

Feature `command_invocation`. Claude Code 2.1.337 parity
([study](../cc-parity/skill-invocation.md)): when the user runs
`/my-skill Blackbeard the Great`, the conversation shows that line, not
the SKILL.md, and the model gets the command as tags followed by the
expanded prompt.

A client renders with `commands.render {invocation: true}` and submits

```json
turn.submit {"session_id": "ses_…", "input": "/my-skill Blackbeard the Great",
  "command": {"name": "my-skill", "args": "Blackbeard the Great",
              "prompt": "Base directory for this skill: /…/skills/my-skill\n\n# My Skill\n…"}}
```

`command.notice` (feature `bundled_skills`, optional): the render's
`notice`; the turn's `user_message` item carries it as `notice` and
clients draw it under the command line (Claude Code's `∷` notice). The
model never gets it.

- `input` is the line as typed. It is `Turn.input` (the queue view, what
  `turn.queue.remove` gives back to the composer, what UserPromptSubmit
  hooks get as the prompt). Left empty it defaults to `/<name> <args>`.
- `command.name` is the command name (a leading `/` is dropped; no spaces
  or angle brackets, at most 256 bytes); `command.args` the raw argument
  text (at most 64 KiB); `command.prompt` the expanded prompt (required,
  at most 4 MiB). Invalid values are -32602.
- `command.allowed_tools` (feature `command_allowed_tools`, optional):
  rules in the settings syntax (`"Read(~/**)"`, `"Edit(~/.sxh/settings.json)"`,
  at most 64, one line of at most 1024 bytes each; an unparsable rule is
  -32602). As Claude Code 2.1.337's command permissions (e.g. its
  `/statusline`), while the turn runs they allow the calls they match, the
  calls of the subagents the turn starts included (sessions whose
  `parent_turn_id` is the turn, at any depth). They are session rules of
  those evaluations only: no grant is stored, and they end with the turn.
  `Turn.metadata.command_allowed_tools` lists them, one per line.
  Under the managed setting `allowManagedPermissionRulesOnly` (Claude Code
  2.1.337: only managed settings add allow rules) a rule holds only when
  the daemon itself finds it in the allowed-tools of the command named
  `command.name` (or a stacked one), and that command comes from the
  managed folder, from sxh (a bundled skill, a built-in command such as
  `/statusline`) or from a plugin of an official marketplace or one that
  managed `enabledPlugins` enables. The daemon records those rules in
  `Turn.metadata.command_trusted_tools`, one per line; a client cannot set
  it. Every other rule stays listed in `command_allowed_tools` and allows
  nothing, in the turn's subagents too; so does every rule of a turn
  recorded before this key existed. The same holds for the allowed-tools
  of the skills a turn loads. `commands.render` says so beforehand
  (feature `allowed_tools_ignored`): `allowed_tools` is empty and
  `allowed_tools_ignored` is `{tools, from, reason}`, with `tools` as the
  frontmatter wrote them, `from` the command as Claude Code names it
  (`"/deploy (project)"`, `"/deploy (<plugin>)"`) and `reason`
  `"managed_rules_only"`. `sxh -p` with text output prints Claude Code's
  line on stderr: `allowed-tools from /deploy (project) ignored: your
  organization restricts permission rules to managed settings
  (allowManagedPermissionRulesOnly). Ask an admin to add the rules it
  needs to managed settings.`
- `Turn.metadata` carries `command_name` and `command_args`. The prompt is
  not part of the public `Turn`.
- When the turn starts it writes two items:

  ```json
  {"type": "user_message", "content": {"text": "/my-skill Blackbeard the Great",
     "slash_command": {"name": "my-skill", "args": "Blackbeard the Great"}}}
  {"type": "context", "content": {"text": "<the prompt>", "source": "command"}}
  ```

  Clients draw the `user_message` as the command line and do not show a
  `context` item of source `command` (`session.export` leaves it out of
  the Markdown and text formats too; JSONL keeps every item).
- **What the model sees**: one user message of two text blocks, as Claude
  Code sends it. The first is

  ```
  <command-message>my-skill</command-message>
  <command-name>/my-skill</command-name>
  <command-args>Blackbeard the Great</command-args>
  ```

  (no `<command-args>` line without arguments; `<` of the name and harness
  tags in the arguments are escaped), the second is the prompt. History
  rebuilt from storage (later turns, compaction, restart) gives the same
  message.
- **Queue**: with `queue: true` a command turn waits like any turn, but it
  is never delivered to the running turn at a tool round, `turn.send_now`
  does not raise it, and no queued prompt joins it when it starts: Claude
  Code runs a queued slash command alone, after the turn.
- A client talking to a daemon without the feature submits the rendered
  prompt as `input` (the old behaviour: the prompt is the user message).

#### Several commands in one message

Feature `command_stack`. As in Claude Code 2.1.337
(`peelStackedPromptCommands`), a message that starts with several
commands, `/a /b /c text`, expands `/a` and up to five more; `text` is the
arguments of every one of them. A `/name` later in the text is plain
text.

- `commands.render {..., stack: true}` splits the arguments. A name joins
  the stack when it is a command, skill or MCP prompt of the session
  (aliases count) that runs in the conversation: a `context: fork` skill
  and `/loop` (its arguments may be commands) end the stack, as does any
  other text, and the first command must itself be one that can stack.
  The result is the first command rendered with the trailing arguments,
  plus:
  - `arguments`: the trailing arguments;
  - `stacked`: the other commands in order, each a render result
    (`name`, `prompt`, `allowed_tools`, `effort`, ...);
  - `stack_warnings`: what to tell the user, in Claude Code's words:
    `Stacked skill /<name> failed to load: <error>` for a command that
    could not be rendered (it is left out), and `Reached the limit of 5
    commands in one message · the rest was passed as arguments`.

  Without a stack in the arguments the three fields are absent.
- `turn.submit {input: "/a /b /c text", command: {name: "a", args:
  "text", prompt, stacked: [{name, prompt}, ...]}}` (at most five
  `stacked`; the prompts together stay under the prompt limit). `input`
  keeps the line as typed, which is what the conversation shows.
  `allowed_tools` holds the rules of all the commands; the client sends
  the effort of the last command that sets one.
- When the turn starts, each stacked command adds two `context` items
  after the first command's: its command tags (source `command_stacked`)
  and its prompt (source `command`). Clients show neither.
- **What the model sees**: one user message with the tags and the prompt
  of each command in order, every `<command-args>` holding the trailing
  arguments.
- `-p` and clients that do not ask for `stack` expand the first command
  only; the rest is its arguments.

### `skills.list {session_id}`

Result: `{workspace, trusted, off, skills: [SkillInfo], problems,
nested_withheld?}`. `nested_withheld` (feature `skill_watch`) is true once a
nested folder's skills (`<sub>/.claude/skills`, loaded when a file under it is
read or edited) were kept out because the session's Bash sandbox has been on,
as Claude Code ("Skills in this project's subfolders aren't loaded mid-session
because the Bash sandbox has been on."). A skill with `paths` and `active:
false` is listed here, but not in `commands.list`; the TUI's `/skills` leaves
it out, as Claude Code's.

```json
{"name": "pdf-tools", "description": "Extract text from PDFs ...", "when_to_use": "",
 "argument_hint": "", "scope": "user", "source": "user", "plugin": "",
 "path": "/home/u/.sxh/skills/pdf/SKILL.md", "dir": "/home/u/.sxh/skills/pdf",
 "model_invocable": true, "user_invocable": true, "estimated_tokens": 312,
 "effort": "high", "context": "fork", "agent": "Explore", "paths": ["src/**/*.ts"], "active": false,
 "usage_count": 2, "last_used_at": 1796802117394}
```

`usage_count` and `last_used_at` (Unix milliseconds; absent when never
used) count the skill's runs on this machine: `skillUsage` in the global
state file, where Claude Code keeps it.

Frontmatter beyond name and description:

| Key | Field | Meaning |
|---|---|---|
| `effort` | `effort` | reasoning effort (`low`…`max`) for the model calls of the turn after the skill was loaded; for `/name` the turn is submitted with it. A level the daemon does not know is ignored. |
| `context: fork` | `context` | the skill runs in a subagent; only its result returns. `agent` names the subagent type (default `general-purpose`; plugin agents are `<plugin>:<name>`). Another `context` value is a problem and the skill runs inline. |
| `paths` | `paths` | glob list (`**`, `{a,b}`; a pattern without `/` matches a base name at any depth). The model is offered the skill (system prompt list, `Skill` tool) only once `Read`, `Write` or `Edit` touched a workspace file that matches; `active` reports it. Activation is per session, lasts for the daemon run and is not persisted. `/name` works at any time. |

`override` is the session's `skillOverrides` setting for the skill
(`name-only`, `user-invocable-only` or `off`; absent when none applies).
`model_invocable` and `user_invocable` already include it: an `off` skill
is listed here with both false, and is not in `commands.list`;
`commands.render` and `skills.run` refuse it as unknown. Overrides name
the skills of the user and project directories; a plugin's skills follow
the plugin, as in Claude Code.

### `skills.run {session_id, name, arguments, foreground?, raw?}`

Controller; concurrent like `commands.render`. Runs a `context: fork`
skill the user invoked: its shell expansions run as for
`commands.render {run_shell}`, then a **background subagent** of the
session starts with the rendered skill as its prompt (the limits of the
`Agent` tool apply). Result:

```json
{"name": "research", "agent": "Explore", "child_session_id": "ses_…", "child_turn_id": "trn_…",
 "shell_ran": []}
```

The subagent is named after the skill (the child session's `name`, so
`@<skill>` addresses it) and described by the line the user typed
(`/research coffee`), as in Claude Code ("Running in the background as
@research"; feature `command_invocation`). It takes the first free name
of `<skill>`, `<skill>-2`, `<skill>-3`, … among the session's subagents
(Claude Code's `@code-review-2`); `name` in the result is the one it got.

When background tasks are disabled (`agents.disable_background_tasks`)
or the call has `foreground: true` (feature `skill_fork_foreground`),
the subagent runs in the foreground and the result has `result`: its
final text (for `code-review`, a JSON array of findings becomes Claude
Code's numbered list, `formatForegroundForkResult`), which the client
records as the command's output in place of "Running in the background".
With `raw: true` (feature `skill_fork_raw`) the result stays as the
reviewer wrote it: the filtered JSON, without the line "Second look didn't
finish. …"; `sxh -p` asks for it with text and json output.

`subagent.started` / `subagent.completed` and `skill.loaded {context:
"fork", child_session_id}` are emitted on the session; the result reaches
the conversation as the subagent's `<task-notification>` turn. A skill
without `context: fork` is `invalid params`; refused subagents (depth or
parallel limit) and failed shell expansions are `conflict`.

`estimated_tokens` is the body size / 4 (the cost of loading it); the
always-on cost is only the name and description in the skill list.

### `commands.builtin_prompt {session_id, name, arguments?}`

Controller. Renders the prompt of one of Claude Code 2.1.337's built-in
prompt commands that sxh computes on the machine; the client submits it as
a command turn (`turn.submit {command: {name, args, prompt}}`), as it does
with `instructions.init_prompt`. Result: `{name, prompt, allowed_tools?,
effort?, shell_ran?}` (`allowed_tools`: the tools Claude Code's command
allows; `effort`: the command's effort level for the turn).

| `name` | Prompt |
|---|---|
| `team-onboarding` | Claude Code's onboarding-guide prompt, filled with the usage of the last 30 days: the workspace's sessions (subagents left out) give the slash commands run (`slash_command` of user messages and `local_command` items), the MCP servers called (`mcp__<server>__*` tool calls; `urlOrigin` from the project's `.mcp.json`) and a descriptor per session (its name and first prompt); `git config user.name` and the `origin` remote name the author and the repository. Effort `low`. |
| `insights` | Claude Code's `/insights` usage report, built over every stored session (see below); the prompt has the model reply with the report link. |

Unknown names are `not found`.

#### `/insights`

`insights` runs Claude Code 2.1.337's `/insights` pipeline (package
`internal/insights`) before it returns, with the session's provider and
model (one tool-less call per request, no system prompt):

1. **Sessions.** Every stored session but subagents, most recently
   changed first. A session's transcript is its conversation items: user
   messages and steers, assistant texts, each tool call and tool result,
   compaction summaries, the `[Request interrupted by user for tool use]`
   context of a refused call, and `[Request interrupted by user]` after a
   cancelled turn. Its tokens are the session's usage totals; its
   permission mode is the session's.
2. **Metadata** (cached in `<sxh home>/usage-data/session-meta/<id>.json`,
   Claude Code's schema, reused while `transcript_mtime` is not older
   than the session; at most 200 new and 200 stale records per run):
   message counts, tool counts, languages, lines added and removed, git
   commits and pushes, response times, tool error categories,
   interruptions, the Bash calls that would prompt (not read-only) and
   the destructive ones. Sessions whose first messages are /insights' own
   JSON prompts are skipped.
3. **Facets** (cached in `usage-data/facets/<id>.json`, at most 50 new
   per run) for sessions with at least two user messages lasting a
   minute or more: Claude Code's facet prompt and JSON schema, with long
   transcripts (over 30,000 characters) summarized in 25,000-character
   chunks first. Sessions whose only goal is `warmup_minimal` are left
   out.
4. **Aggregate and sections**: Claude Code's statistics, then its seven
   section prompts (`project_areas`, `interaction_style`, `what_works`,
   `friction_analysis`, `suggestions`, `on_the_horizon`, `fun_ending`)
   and the At a Glance prompt.
5. **Report**: Claude Code's HTML page, written (mode 0600) to
   `usage-data/report-YYYY-MM-DD-HHMMSS.html` and `usage-data/report.html`.
6. **Recommendation**: when auto mode is available, at least 5 of the 20
   most recent sessions have a mode, under a quarter of them ran in auto
   mode, sandboxed auto-allow, `bypassPermissions`/`dontAsk` and the auto
   classifier are not in use, and the other sessions would have prompted
   at least 3 times, the report and the reply carry the auto-mode tip.

The prompt is Claude Code's: the sections as JSON, the report URL
(`file://`), the HTML file, the facets directory and the At a Glance
summary, then the exact reply ("Your shareable insights report is
ready:", the URL, the tip if any, "Want to dig into any section or try one
of the suggestions?"). When no session qualifies it asks for "There's
nothing to report yet (N sessions found)." and the qualifying rule.
Claude Code's names are replaced: "Claude Code" by sxh, the assistant by
"the model", `~/.claude` by the sxh home.

Not applicable in sxh (Anthropic-only in Claude Code): the
`allow_insights` policy gate, remote and organization-scoped transcript
storage (sessions left out, privacy labels, the live-session variant),
telemetry, and the "Feedback for Other Teams" section (always empty in
Claude Code). The `/auto-mode-setup` recommendation is made as in Claude
Code: when no settings scope sets `autoMode.environment` and auto mode is
available to the session (`/auto-mode-setup` runs then).

### `extensions.reload {session_id, hold_on_cache_impact?, force?}`

Controller. Rescans the workspace now (`/reload-skills`, `/reload-plugins`)
and emits `extensions.reloaded` to the sessions of the workspace. Result:
`{workspace, trusted, off, counts: {commands, skills, hooks, mcp_servers,
plugins, agents, output_styles, themes, problems, plugin_skills, plugin_hooks,
plugin_mcp_servers, plugin_lsp_servers, plugin_errors}, problems}` (`plugins` and
the three plugin-only kinds count **enabled** plugins). The `plugin_*`
counts (feature `reload_plugin_counts`) are the enabled plugins' own
components, Claude Code's `/reload-plugins` line: `plugin_skills` counts
their commands and skills, `plugin_lsp_servers` is always 0 (sxh plugins
have no LSP servers), `plugin_errors` the plugin load problems (discovery,
managed policy, an enabled plugin's invalid components).

**The prompt-cache gate** (feature `reload_cache_gate`, Claude Code's
`/reload-plugins` and its SDK `reload_plugins` request). The daemon keeps
the plugin MCP servers a workspace's sessions run with. When the files on
disk would add or remove one (a plugin enabled, disabled, installed or
edited) and a session of the workspace sends its tool definitions in full
(its requests do not declare ToolSearch) and has made a request, the change
is **held**: the servers in effect stay, because the next request would
otherwise re-read the whole conversation instead of using the cache. A
held reload changes nothing, as in Claude Code (OWN-061): the plugins'
commands, skills, hooks and agents stay as they were too (the user's and
the project's own files are not plugin parts and are read as usual), and
the plugin agents read for the session tree are not read again. The hold
lasts across the daemon's own rescans until a reload releases it.

- `hold_on_cache_impact: true` without `force` leaves a held change
  pending. The result then has `held: true`, `cache_impact:
  {mcp_servers_added, mcp_servers_removed}` (the servers' own names) and
  `warning`, Claude Code's sentence: `This reload changes MCP tools
  (<server> | N MCP servers) — your next message will re-read the whole
  conversation instead of using the cache. Run /reload-plugins --force to
  apply.`
- `force: true`, or a call without `hold_on_cache_impact` (the default, as
  before this feature), applies the change: everything held (MCP servers,
  commands, skills, hooks, agents) at once. A reload that finds the cache
  impact gone (no session of the workspace has one any more) applies it
  too.

Claude Code's LSP clause of the check does not apply (sxh has no LSP).

### `extensions.preview {session_id | workspace_path}`

Controller connection. Lists the **project-scope** extensions of a
workspace **without trusting it** (files are parsed, nothing runs), for the
trust dialog:

```json
{"workspace": "/abs/ws", "trusted": false, "runs_code": true,
 "entries": [
   {"kind": "hook", "name": "PreToolUse (Bash)", "path": "/abs/ws/.sxh/settings.json", "detail": "./check.sh"},
   {"kind": "mcp_server", "name": "db", "path": "/abs/ws/.mcp.json", "detail": "./tools/db-mcp --readonly"},
   {"kind": "command", "name": "review", "path": "...", "detail": "Review a PR"}
 ],
 "problems": []}
```

`kind`: `command`, `skill`, `hook`, `mcp_server`, `plugin`. `runs_code` is
true when trusting would let the workspace run commands (hooks, stdio MCP
servers once approved).

## Skill tool

Registered per session when the session has at least one skill or one
command of an enabled plugin.

| | |
|---|---|
| Name | `Skill` |
| Effects | `read` |
| Input | Claude Code's `{"skill": string (required), "args": string}`; the older `name` and `arguments` are still read |
| Output | `Launching skill: <name>`, followed in the same message by the skill's content, `Base directory for this skill: <dir>\n\n<body>` (a command of a plugin: the rendered template) |
| Result data | `{name, dir, path, skill_tools?, skill_command?}` (`skill_tools`: how many `allowed-tools` the skill has; `skill_command`: the name is a custom command's) |

`tools.list` (the daemon-wide catalogue) lists `Skill`; MCP tools depend on
the workspace and only appear in the tools a session offers the model.

An unknown skill (or one with `disable-model-invocation`, or with `paths`
that no file of the session matched yet) returns the error `Unknown
skill: <name>`, as Claude Code does. A successful load emits durable
`skill.loaded`. When the same content is already in the conversation, the
content is replaced by `Skill /<name> is already loaded above;
instructions unchanged.`; when an earlier load differs, it follows
`(Re-invocation of /<name> — the skill instructions were previously
loaded; the arguments or dynamic output below are new.)`.
The skill list is announced in a mid-conversation system message
(`api_system` item of kind `skills`, as Claude Code sends its skill
listing) whenever it changes, so a skill activated by a file appears from
the next model call. It opens with Claude Code 2.1.337's heading ("The
following skills are available for use with the Skill tool:") and has its
listing: one line `- <name>: <description>` (`<description> -
<when_to_use>` when the skill has `when_to_use`) per skill the model may
load now, the description cut at `skillListingMaxDescChars` (default 1536)
characters with `…`; a `skillOverrides` `name-only` skill is `- <name>`.
The lines must fit in `skillListingBudgetFraction` (default 0.01) of the
model's context window at 4 characters a token
(`SLASH_COMMAND_TOOL_CHAR_BUDGET` in the session's `env` or the daemon's
environment replaces the budget, in characters); over it no skill is
dropped: bundled skills keep their descriptions, the others keep theirs
by use (Claude Code's usage score: the most used first, list order among
equals) while they fit, and the remaining skills are listed by name only.

- **Shell expansions** of the skill run as `Bash` calls of the
  turn (call ids `<skill call id>/sh<n>`, requested by `skill:<name>`),
  through the permission gate. When one is denied or fails the tool
  returns the error `Shell command permission check failed for pattern
  "<expansion>": …` or `Shell command failed for pattern …` (another load
  error reads `skill <name> was not loaded: …`) and no instructions.
  With the setting `disableSkillShellExecution` none runs: each expansion
  becomes `[shell command execution disabled by policy]`.
- **`skillOverrides`** (settings): `user-invocable-only` and `off` skills
  are not in the list and the tool refuses them as unknown.
- **`context: fork`**: the tool starts a subagent (as the `Agent` tool
  does) with the rendered skill as prompt. In a main session with a
  person it runs in the background, named after the skill, and the tool
  answers `Skill "<name>" launched (forked execution, running in the
  background).` and `Running in the background as @<name>`; in a
  subagent and in print mode it runs in the foreground and the tool
  returns its result. Result data adds `context: "fork"` and the task
  data (`child_session_id`, …).
- **`effort`**: applies to the following model calls of the turn.
- **Plugin commands run through the skill path**: the commands of enabled
  plugins are in the `# Skills` list and loadable by name
  (`<plugin>:<command>`); the output is the rendered template. A command
  with `disable-model-invocation: true` is left out (the user can still
  run it).
- Skills are read from the user directory, then `.sxh/skills/` and
  `.claude/skills/` of a trusted workspace (`.sxh` wins on equal names),
  and enabled plugins; on equal names the user's skill wins, as in Claude
  Code 2.1.337.

## Hooks

### `hooks.list {session_id}`

Result: `{workspace, trusted, off, hooks: [HookInfo], events, problems,
disabled, managed_only, configured}`.

```json
{"event": "PreToolUse", "matcher": "Bash", "command": "~/.sxh/hooks/check.sh",
 "timeout_ms": 5000, "scope": "user", "source": "config:hooks",
 "type": "command", "status_message": "Checking…"}
```

With feature `hooks_state`: `type` (`command`, `http`, `prompt`, `agent`
or `mcp_tool`; `command` then holds the command with its args, the URL,
the prompt or `<server>/<tool>`) and `status_message` in
each hook; `disabled` names the settings that set `disableAllHooks`
(`settings`, or `managed` for the managed settings; absent when none
does), `managed_only` is `allowManagedHooksOnly` of the managed
settings, and `configured` counts the hooks the settings declare before
those filters (Claude Code's "off · N hooks not running").

`scope`: `user` (daemon config or user settings), `project`
(`.sxh/settings.json`), `local`, `managed`, `plugin`. The list holds the
hooks that run in the session: with `disableAllHooks` (any settings file)
or `allowManagedHooksOnly` (managed settings) only `managed` hooks remain,
and with `disableAllHooks` in the managed settings none. `events` lists every supported event: the 35 events of
Claude Code 2.1.337 (feature `hook_events_cc35`, table below). The list is read-only: hooks are
edited in their file. A hook may set `statusMessage` (≤ 200 bytes), shown
while it runs (default `running <Event> hooks`).

Every hook input carries `session_id`, `transcript_path` (the session's
transcript file, `~/.sxh/projects/<slug>/<session>.jsonl`, in Claude
Code's row shape and up to date when the hook starts:
[storage](storage.md)), `cwd` and `hook_event_name`. In a subagent,
`session_id` and `transcript_path` are its main session's, as Claude Code
sends them (it runs subagents in the main session's process); the
subagent is `agent_id` and `agent_type`, and its own transcript is
`agent_transcript_path` on `SubagentStart`/`SubagentStop`. A `SessionStart`
hook also gets `SXH_ENV_FILE` and `CLAUDE_ENV_FILE` in its environment:
the path of `~/.sxh/session-env/<session>/sessionstart-hook-<n>.sh`
(`n` counts the session's `SessionStart` hooks from 0). Shell text the
hook writes there (`export NAME=value`) is sourced once and what it
exports is added to the environment of the session's later shell
commands, and of its subagents'. The file is emptied when the hook runs
again (a resumed session).

### Where hooks run

| Event | Point | Effect of a block |
|---|---|---|
| `PreToolUse` | agent-loop `BeforeToolCall`, before the permission check. A `Monitor` call with a `command` also runs the hooks whose matcher matches `Bash` (and not `Monitor`) with `tool_name: "Bash"`: a monitor command is a shell command (Claude Code fires `Bash` hooks for Monitor; BG-15) | the call is denied: the tool does not run, the model gets the reason as an error tool result (`data.blocked_by = "hook"`), and `hook.executed {blocked: true, tool, call_id}` records it durably |
| `PostToolUse` | `AfterToolCall`; `tool_response` is the tool's own result object as Claude Code gives it (Bash `{stdout, stderr, interrupted, …}`, Read `{type, file}`, AskUserQuestion `{questions, answers, annotations?}`, the text for other tools), `duration_ms` | the reason (`PostToolUse:<Tool> hook blocking error from command: …`) and any additional context (`PostToolUse:<Tool> hook additional context: …`) are appended to the result the model sees; `updatedToolOutput` replaces the result; `continue: false` ends the turn after the call |
| `UserPromptSubmit` | turn-start hook of every turn: user turns, and once per automatic input (monitor event or end, process exit, agent completion, scheduled prompt, peer message; BG-21). For an automatic input the payload's `source` is its trigger (`monitor_event`, `monitor_ended`, `process_exit`, `schedule`, …) or its turn source; a typed prompt has no `source` | the turn ends `CANCELLED`; nothing reaches the model. The error is `blocked: ` and Claude Code's text: `UserPromptSubmit operation blocked by hook:\n<reason>\n\nOriginal prompt: <prompt>`, the reason of an exit code 2 being `[<command>]: <stderr>` and of a JSON `decision: "block"` its `reason` (default `Blocked by hook`). `hookSpecificOutput.suppressOriginalPrompt: true` and a command turn leave out the `Original prompt` part. `continue: false` reads `Operation stopped by hook: <stopReason>` |
| `Stop` | `OnTurnEnd` of a session that is not a subagent; `stop_hook_active` is true when the ending turn was started by a blocking `Stop` hook | when the turn completed, the session continues: `Stop hook feedback:\n[<command>]: <message>` is queued as its next input (source `system`, turn metadata `stop_hook_blocks` = blocks in a row). After `CLAUDE_CODE_STOP_HOOK_BLOCK_CAP` (default 8; `SXH_STOP_HOOK_BLOCK_CAP` wins; ≤ 0 = no cap) blocks in a row the block is overridden and the durable `hook.stop_overridden {turn_id, blocks, message}` carries Claude Code's warning; a continued turn that made a tool call starts the count again (Claude Code 2.1.354). A cancelled or failed turn is never continued |
| `SubagentStart` | turn-start hook of every start of a subagent session, as in Claude Code: its first turn and each turn that resumes it (not a turn a blocking `SubagentStop` hook started); matcher subject and `agent_type` are the agent type, `agent_id` the child session, `session_id` the parent. No `SessionStart` runs for a subagent | none; stdout / additional context goes to the subagent once, and again when a compaction dropped it from its history (a resumed subagent that still holds it is not told twice) |
| `SubagentStop` | `OnTurnEnd` of a subagent session (instead of `Stop`); `agent_id`, `agent_type`, `agent_transcript_path`, `last_assistant_message`, `background_tasks` and `session_crons` (the parent's and the child's own, as for `Stop`); `stop_hook_active` as for `Stop`. It also runs, without an agent type, when a side query of a session ends (`session.side_query`: a side question, a prompt suggestion, a recap), `agent_id` being the query id. There the hooks' answer (a block, `continue: false`, a stop reason, additional context) changes nothing, as in Claude Code 2.1.337, whose side agents run with a one-turn limit: a block ends at that limit and is discarded, and the answer is already written when the hooks run | when the child's turn completed, the subagent continues: `Stop hook feedback:\n[<command>]: <message>` is queued as the child's next input (source `system`, turn metadata `stop_hook_blocks`) and its run stays open, so the parent gets the result of the continued turn (the foreground `Agent` result or one task notification; no second `subagent.started`). Same block cap and `hook.stop_overridden` (in the child) as `Stop` |
| `SessionStart` | turn-start hook of the first turn of the session in this daemon run, and after each compaction (between `PreCompact` and `PostCompact`). `source`, also the matcher subject: `startup`; `resume` when the session already has turns (after a daemon restart); `fork` for a session made by `session.fork` (it carries the same resume fields); `clear` for the session that `/clear` started; `compact` after a compaction. `session_title` is sent when the session has a title, `model` for an interactive `startup` and for `compact` | none; additional context joins the turn (after a compaction: the next model call) |
| `PermissionRequest` | listener on `permission.requested`, before `Notification`; matcher subject and `tool_name` are the tool, `tool_input` its input | exit 2 or `decision.behavior: "deny"` denies the request (note: the hook message); `hookSpecificOutput.decision.behavior: "allow"` approves it. Either decision is made by `hook:PermissionRequest` (`resolved_by`), and no `Notification` hook runs. Otherwise the prompt waits for a client |
| `Notification` | see [Notifications](#notifications); the matcher subject is `notification_type` | none |
| `SessionEnd` | listener on `session.archived`; `reason` (also the matcher subject) is `session.archive`'s `reason`: `clear`, `resume`, `logout`, `prompt_input_exit` or `other` (the default) | none |
| `PreCompact` | compaction, before the summary is requested; matcher subject and `trigger` are `manual` or `auto`, `custom_instructions` is the `/compact` text or `null` | the compaction fails with `Compaction blocked by PreCompact hook: [<command>]: <stderr>` and the history is unchanged; the stdout of the hooks that succeed is appended to the summary instructions (a blank line apart; over 10,000 characters cut with `[PreCompact hook [<command>] output cut: N characters is over the 10000-character limit]`) |
| `TaskCreated` | `TaskCreate`, after the task file is written; `task_id`, `task_subject`, `task_description` (a subagent's also `agent_id`, `agent_type`) | the task is deleted again and the call fails with `TaskCreated hook feedback:\n<stderr>` |
| `TaskCompleted` | `TaskUpdate` with `status: "completed"`, before it is written, and the end of a teammate's turn for each in-progress task it owns; same fields | the task is not completed; the result is `TaskCompleted hook feedback:\n<stderr>` |
| `PostCompact` | compaction, after the summary was committed; `trigger`, `compact_summary` | none |
| `InstructionsLoaded` | listener on `instructions.loaded`, once per file and session (again after a compaction); `file_path`, `memory_type`, `load_reason` (`session_start`, `nested_traversal`, `path_glob_match`, `include` for an `@path` import, `compact`; also the matcher subject), `globs`, `trigger_file_path`, `parent_file_path`; in a subagent `agent_id` and `agent_type` | none |
| `ConfigChange` | settings changed for the session (file edit or `settings.update`); `source` (also the matcher subject) is `user_settings`, `project_settings`, `local_settings` or `policy_settings`, `file_path` the file; `skills` when a `SKILL.md` was added, edited or removed (seen when the workspace's extensions are reloaded), with the skill file. One run per changed file; a trust change does not run it. For `settings.update` the hooks of the calling session run **before** the file is written (and not again after) | `settings.update`: the change is vetoed, nothing is written and the call fails with `-32004` `blocked by a ConfigChange hook: <reason>` (data `{reason: "blocked_by_hook", hook_event, message}`). A file edited outside sxh-daemon is already in force when the hook runs: none |

| `PostToolUseFailure` | `AfterToolCall` of a call that ran and failed (instead of `PostToolUse`); `tool_name`, `tool_input`, `tool_use_id`, `error`, `is_interrupt`, `duration_ms` | the reason (`PostToolUseFailure:<Tool> hook blocking error from command: …`) and additional context reach the model after the result |
| `PostToolBatch` | after every call of one model response resolved; `tool_calls: [{tool_name, tool_input, tool_use_id, tool_response}]` | exit 2, `decision: "block"` or `continue: false` stop the loop (ephemeral `agent.progress {phase: "hook_stopped"}`); additional context reaches the model once |
| `PermissionDenied` | after an auto-mode classifier denial; `tool_name`, `tool_input`, `tool_use_id`, `reason` | none; `retry: true` adds "The PermissionDenied hook indicated you may retry this tool call." |
| `StopFailure` | `OnTurnEnd` of a turn that failed on an API error (instead of `Stop`); matcher subject `error` (`rate_limit`, `overloaded`, `authentication_failed`, `invalid_request`, `server_error`, `max_output_tokens`, `unknown`, …) | none (output ignored) |
| `Interrupt` | `OnTurnEnd` of a turn the user stopped; `source` (matcher subject) `user`, `reason` `stop` or `permission_denied`; default timeout 30 s | none |
| `UserPromptExpansion` | turn start of a command turn the user typed, before `UserPromptSubmit`; `expansion_type` `slash_command`, `command_name` (matcher subject), `command_args`, `command_source`, `prompt` | the turn ends `CANCELLED`: `UserPromptExpansion operation blocked by hook:\n<reason>\n\nOriginal prompt: /<cmd> <args>` (no original prompt with `suppressOriginalPrompt`); `continue: false`: `Operation stopped by hook: <stopReason>`. Plain stdout and additional context reach the model |
| `PreSkillShellCommand` | before each `` !`cmd` `` of a command or skill; `tool_name: "Bash"`, `tool_input {command}`, `command_name`, `invoked_by` | the command does not run and reads `[not run: blocked by hook: <reason>]` |
| `PreModelSwitch` | `session.configure {model}`, before the change; `from_model`, `to_model` (matcher subject, `[1m]` stripped), `requested_model`, `source`, `context_tokens`; default timeout 30 s | a block (exit 2, deny, a timeout; it wins over `ask`): the call fails with -32004 `Model switch to <m> was blocked by a PreModelSwitch hook: <reason>` (data `reason: "blocked_by_hook"`). `permissionDecision: "ask"`: -32004 `… : <reason or "confirmation required"> (run /model to confirm)`, data `{reason: "confirm_required", hook_event, model, message}`; the TUI's picker then shows Claude Code's "Switch model?" confirmation and sends the call again with `confirm_model_switch: true` (the hooks do not run again). A headless session: `Model switch blocked by a PreModelSwitch hook: confirmation required, and this session cannot ask` |
| `PostModelSwitch` | after the model changed (`session.config_changed`) | none; stdout and additional context join the next model call |
| `Elicitation`, `ElicitationResult` | an MCP server's elicitation, before it is shown and after it is answered; `mcp_server_name` (matcher subject), `message`, `mode`, `requested_schema`, `action`, `content` | `Elicitation`: exit 2 declines; `action` + `content` answer it. `ElicitationResult`: overrides the answer |
| `WorktreeCreate`, `WorktreeRemove` | replace `git worktree add` / `remove` when configured; `name`, `worktree_path` | the worktree is not made / removed; Claude Code's error texts |
| `CwdChanged` | `shell.cwd_changed`; `old_cwd`, `new_cwd`; `CLAUDE_ENV_FILE` | none; `watchPaths` set the files `FileChanged` watches |
| `FileChanged` | a watched file changed (matcher names split on `|`, relative to the working directory, plus `watchPaths`, a directory with its tree; system file notifications as Claude Code's chokidar watcher: changes present at start are not reported, an addition or a change once the file's size held for 500 ms (checked every 200 ms), a removal at once; the daemon polls every 500 ms only when notifications fail); `file_path`, `event` (`change`, `add`, `unlink`); matcher subject: the base name; `CLAUDE_ENV_FILE` | none |
| `DirectoryAdded` | `workspace.roots_changed` with `added` (`session.add_dir`); `directory`, `source: "slash_command"` (matcher subject) | none; `systemMessage` reaches the model as `DirectoryAdded hook: <message>` |
| `MessageDisplay` | each completed assistant message (`message_id`, `index: 0`, `final: true`, `delta`: the text) | none; `hookSpecificOutput.displayContent` replaces the message on screen only (`hook.message_display`) |
| `TeammateIdle` | `OnTurnEnd` of an agent-team teammate ([agents.md](agents.md) §7) whose turn completed, after its `SubagentStop` hooks unless they continued it, and after `TaskCompleted` for the in-progress tasks it owns; `teammate_name`, `team_name` | exit 2 keeps the teammate working: `TeammateIdle hook feedback:\n[<command>]: <message>` is queued as its next input (same block cap and `hook.stop_overridden` as `Stop`). `continue: false` lets it go idle |
| `Setup` | on request: `hooks.run_setup {session_id, trigger, session_start?}` (feature `setup_hooks`, [launch-flags.md](launch-flags.md); Claude Code's `--init`, `--init-only`, `--maintenance`); `trigger` (also the matcher subject) is `init` or `maintenance` | the result has `blocked: true` and the `reason`; additional context joins the session's next turn |

Matchers follow Claude Code: `""` or `*` match everything; a matcher of
letters, digits, `_` and `|` is a list of exact names (for most events
that have a subject the names may also be separated by commas and
spaces); anything else is a regular expression (unanchored); an invalid
one matches nothing. Events without a subject (PostToolBatch,
TaskCreated, TaskCompleted, TeammateIdle, WorktreeCreate, WorktreeRemove,
CwdChanged, MessageDisplay) run every hook. The default timeout is 10
minutes (Claude Code's).

A blocking hook's reason reads `<Event>:<subject> hook error:
[<command>]: <message>` (Claude Code's wording). While hooks of an event
run, the ephemeral `hook.progress` event carries the status line.

Additional context from `UserPromptSubmit` and `SessionStart` is stored as
a `context` item of the turn.

The hooks of plugins run in the order the settings keys `prependPlugins`
and `appendPlugins` give, as in Claude Code: the plugins `prependPlugins`
lists first, in the listed order, then the other plugins, then those of
`appendPlugins` in the listed order (an entry is a plugin's name or its
`name@marketplace` id). The keys count from the managed settings, or
from the user settings on a machine without managed settings.

`application.Services.HookScriptPaths(session)` lists the script files
of the session's `PreToolUse` and `PermissionRequest` command hooks (for
the auto-mode check of edits to hook scripts, Claude Code 2.1.346).

The input of `PreToolUse`, `PostToolUse`, `PostToolUseFailure`,
`PermissionRequest`, `PermissionDenied`, `Stop` and `SubagentStop` (the
events that carry `effort`) also has, after `effort`, `"model": "<id>"`
and `"context_window": {"context_window_size": <tokens>}`, the session's
model and its context window (Claude Code 2.1.345; left out when the
window is not known).

`PostToolUse` of `AskUserQuestion` gives `tool_input` the answered
object (`{questions, answers, annotations}`), and its `duration_ms` does
not count the time the dialog waited for the person. `tool_response` of
`Skill` is `{success, commandName}` (a forked skill adds `status:
"forked"`, `agentId`, `result`), of `ScheduleWakeup` `{scheduledFor,
clampedDelaySeconds, wasClamped}`.

A hook's `hookSpecificOutput.terminalSequence` (an escape sequence for
the user's terminal: a title, a notification, a bell) is passed on in
the ephemeral `hook.terminal_sequence` event (feature
`hook_terminal_sequence`); sxh-daemon has no terminal of its own.

An `async` hook cannot block. When one of `PreToolUse`, `PostToolUse`
or `PostToolUseFailure` exits with code 2, the model reads at its next
request `<hook name> hook ran in the background and exited with code 2,
so it didn't block anything. Its stderr: <stderr>` (a stderr over 10,000
characters keeps 5,000 at each end). The reports of one request are
joined by a blank line up to 30,000 characters; then `<N> more
background hook reports were left out.` follows. Other exit codes tell
the model nothing; a failed async hook writes its hook row with `"async":
true`. The plain stdout of an async hook that exits 0 is not sent.

A `prompt` hook on `Stop` reads the conversation within half the model's
context window (the newest messages are kept; Claude Code's note
`[Earlier conversation truncated to fit the hook evaluator's context
window — N earlier messages omitted. …]` stands for the rest), and a
quarter when the provider still answers that the prompt is too long.

An `mcp_tool` hook with `onFailure: "block"` that cannot call its tool
blocks with Claude Code's texts (`MCP hook <server>/<tool> failed: …`,
the tool's own error text, or the invalid-output text), as a command
hook's exit code 2 does.

## MCP

### Server names, tools and prompts

- Server names: letters, digits, `-`, `_`, no `__`. Plugin servers are
  `plugin_<plugin>_<server>`.
- Tools: `mcp__<server>__<tool>` (characters outside `[A-Za-z0-9_-]`
  become `_`; names over 64 characters are skipped). Effects: `network`.
  The input schema is the server's. Permission rules can target them
  (`mcp__*`, `mcp__github__*`); server hints such as `readOnlyHint` are
  reported but never trusted. Whether a call asks for approval is decided
  by the daemon's permission policy for the `network` effect and the
  configured rules (on a daemon whose policy allows by default, add a rule
  such as `{"tools": ["mcp__*"], "effect": "ask"}`).
- Prompts: commands named `mcp__<server>__<prompt>`.
- Resources: mentioned as `@<server>:<uri>`.

### Protocol revisions and connections

- sxh speaks MCP revision 2026-07-28 and the earlier ones. For stdio and
  streamable HTTP servers it first sends `server/discover` (id
  `server-discover-probe-1`, timeout 3 s for stdio and 5 s for HTTP,
  at most a third of the start-up timeout). A server that answers with
  `2026-07-28` among its `supportedVersions` is used without
  `initialize`: every request carries the `_meta` envelope
  (`io.modelcontextprotocol/protocolVersion`, `/clientInfo`,
  `/clientCapabilities`), every result must carry `resultType`
  (`input_required` rounds are answered with the elicitation and roots
  handlers), and list changes arrive on a `subscriptions/listen`
  request held open. Any other answer (method not found, an
  unsupported-version error naming only earlier revisions, HTTP errors,
  a stdio server that exits or stays silent) falls back to
  `initialize` (2025-11-25); the verdict is remembered for the
  daemon's lifetime. `MCP_PROTOCOL_NEGOTIATION=legacy` skips the probe.
  SSE and WebSocket servers always use `initialize`.
- Connections do not block a turn (`MCP_CONNECTION_NONBLOCKING`, on by
  default): a turn starts the session's servers and waits at most
  `MCP_CONNECT_TIMEOUT_MS` (5000) for them; a print-mode session
  (`-p`) holds its turn until each server has connected or failed, each
  within the start-up timeout (`MCP_TIMEOUT`), as Claude Code does.
  While a server is still connecting and tool search is off for the
  model (`ENABLE_TOOL_SEARCH=false`, or a model without it; with tool
  search on a late server's tools are found through `ToolSearch`, as in
  Claude Code 2.1.346) the model gets the `WaitForMcpServers` tool (input
  `{servers?: string[]}`; it waits up to 5 s and reports `ready`,
  connected, failed, still connecting, needing authentication, disabled
  and unknown servers, as Claude Code does). With
  `MCP_CONNECTION_NONBLOCKING=0` a turn waits for every server up to the
  start-up timeout. At most `MCP_SERVER_CONNECTION_BATCH_SIZE` (3) stdio
  and `MCP_REMOTE_SERVER_CONNECTION_BATCH_SIZE` (20) remote servers
  connect at once.
- MCP-served skills: a 2026-07-28 server that declares the
  `io.modelcontextprotocol/skills` extension has its `skills/list` read
  on connect. Each valid entry is a skill named `<server>:<skill>` with
  `scope: "mcp"` and `source: "mcp:<server>"` in `skills.list` and
  `commands.list` (kind `skill`), offered to the Skill tool. Its
  SKILL.md is read with `resources/read` when it is loaded and checked
  against the listing (size, `sha256` digest, `name` and `description`);
  a failure is reported with Claude Code's text ("The skill … from MCP
  server … was not loaded, …"). Shell expansions in an MCP skill never
  run, and its `allowed-tools`, `model` and hooks are ignored. A Skill
  call on it is approved per version ([MCP skill versions](#mcp-skill-versions)).

#### MCP skill versions

Feature `mcp_skill_versions` (owner decision OWN-045; Claude Code
2.1.337 `tWe`, `Gfa`, `Zgc`). A skill an MCP server serves is approved
for one version: `sha256:` and the hex SHA-256 of the length-prefixed
(`<UTF-8 bytes>:<text>`) list of the server's name, the SKILL.md address,
then each listed file's address and digest, sorted by the bytes of the
address.

- **The approval.** The approval of a `Skill` call on such a skill
  carries `about: {name, mcp_skill: {name, server, uri, version, files,
  description?, server_rule?, source, changed?}}` (`changed`: a saved
  rule names another version of the skill) and `reason` `[Skill changed.
  ]Load skill "<name>". It can direct sxh to run code. Its provider can
  change it at any time. Version <15 characters>…, from the MCP server
  "<server>".`. Its `grant_options` are `once` ("Allow once") and, unless
  an ask rule asked or the server's name cannot be shown, scope `user`
  with `settings_rules: ["Skill(<name>@<version>)"]` and the label
  "Allow this version of <name> (saved in your user settings)":
  `permission.approve {scope: "user"}` writes that rule to the user
  settings file (a `PermissionRequest` hook sees the destination
  `userSettings`).
- **The rules.** Only `Skill(<name>@<version>)` from the user or managed
  settings or a session grant, or `Skill(mcp__<server>__*)` from the user
  or managed settings (for a server defined in the user, local,
  enterprise or managed scope whose rule no other server shares;
  `server_rule`), allows the call. A rule on the whole `Skill` tool, on
  the skill without a version, or from the project or local settings
  does not. Plan mode (reason `Cannot call <name> while in plan mode.`)
  and an ask rule on the skill, the tool or the server (`mcp__<server>`)
  always ask; `bypassPermissions` allows, `dontAsk` refuses, auto mode
  has the classifier answer. A deny rule on the skill, on this version
  or on the server refuses it.
- **Nobody to ask.** The model is told `<the reason without "Skill
  changed."> This skill needs approval before it loads. A person can
  approve it in an interactive sxh session, where the permission dialog
  names the skill and its MCP server. Do not try to approve it
  yourself.`
- **The load.** The version the server serves when the skill is loaded
  must be the one the call's check saw, else the call fails with `The
  skill "<name>" from an MCP server was not loaded, because sxh could not
  confirm that the version that the server serves now was approved. Use
  the Skill tool once more. If the skill is refused again, stop and tell
  the user.` A line the user types that names the skill is refused when
  a deny rule covers it: `The skill "/<name>" was not loaded, because a
  deny rule for the Skill tool|its MCP server applies to it. For a skill
  from an MCP server, a deny rule also stops a line that the owner of the
  session types.`

### `mcp.list {session_id}`

Result: `{workspace, trusted, off, servers: [MCPServerInfo], problems}`.

```json
{
  "name": "test", "scope": "project", "source": "/abs/ws/.mcp.json", "plugin": "",
  "transport": "stdio", "summary": "./tools/mcp --stdio",
  "status": "connected", "enabled": true, "approval": "approved", "error": "",
  "server_name": "test-server", "server_version": "1.0", "instructions": "",
  "tools": [{"name": "echo", "tool_name": "mcp__test__echo", "title": "", "annotation_title": "", "description": "Echo text", "read_only_hint": false}],
  "prompts": [{"name": "greet", "command": "mcp__test__greet", "description": "...", "arguments": [{"name": "who", "required": true}]}],
  "resources": [{"server": "test", "uri": "test://hello", "name": "hello", "mime_type": "text/plain", "mention": "@test:test://hello"}],
  "restarts": 0, "next_retry_at": "",
  "log_path": "/home/me/.sxh/cache/-abs-ws/mcp-logs-test/2026-12-09T16-54-56-604Z.jsonl",
  "auth": "", "auth_url": "", "auth_error": ""
}
```

- `scope`: `local`, `project`, `user`, `managed`, `enterprise`, `dynamic`
  or `plugin` ([mcp.md](mcp.md#scopes): files, precedence, policy).
- `transport`: `stdio`, `http` (streamable HTTP), `sse` (legacy HTTP+SSE:
  the endpoint the server names must be on the stream's origin) or `ws`.
- `status`: `idle` (known, not started: servers start lazily on the first
  turn that needs them), `connecting`, `connected`, `failed` (with `error`;
  retried with exponential backoff 1 s → 60 s, five automatic attempts,
  `next_retry_at`; a tool call connects a server that was lost at once, and
  an `mcp_tool` hook's call any failed server), `needs_auth` (a remote server answered HTTP 401: not
  retried until a sign-in), or a gate: `pending_approval`, `denied`,
  `disabled`.
- `auth` (remote servers only): `none` (no grant stored), `needs_auth`,
  `signing_in` (`auth_url` is the page to open) or `authenticated`;
  `auth_error` is the last failed sign-in.
- `approval`: `approved`, `pending`, `denied` (project servers) or
  `not_required` (the other scopes).
- `enabled`: false when switched off with `mcp.set_enabled`.
- `tools[]` also carries the server's `destructive_hint` and
  `open_world_hint` annotations and its `input_schema` (the JSON Schema
  of the arguments) when the server gives them: the `/mcp` tool view
  shows them as Claude Code does (Behavior, Parameters).
- `tools_error` (feature `mcp_tools_error`): set when the server is
  `connected` but its `tools/list` does not match the MCP schema as
  Claude Code 2.1.341's SDK checks it. The whole list is refused and
  the server gives no tools (its prompts and resources still load):
  `tools` is an array of objects; `name` a string; `title` and
  `description` strings when present; `inputSchema` an object with
  `type` `"object"`, `properties` (when present) an object and
  `required` (when present) an array of strings, `null` counting as a
  wrong value. The text is Claude Code's: `Invalid result for
  tools/list: tools.2.inputSchema.required: Invalid input: expected
  array, received null`, issues joined with `, `. sxh asks again after
  250 ms, 500 ms and 1 s (the log's `tools/list failed (...); retrying
  in 250ms` lines), then logs the error `Failed to fetch tools: ...`.
  `/mcp` shows `⚠ name   couldn't load tools · connected` and the
  text as the server's Issue.
- `tools_left_out` (feature `mcp_tools_error`): `[{name, reason}]`, the
  tools of a valid list whose `inputSchema` fails the JSON Schema draft
  2020-12 meta-schema, as Claude Code 2.1.341 checks it before giving a
  tool to the model (ajv's first error: `schema/properties/x must be
  object,boolean`). They are not in `tools` and the model does not get
  them; it is told once, in a `# Unavailable MCP Tools` notice, and the
  server log has `Skipping tool "x": its input schema would be rejected
  by the API (...). Other tools from this server remain available.`
- `log_path` (feature `mcp_log`): the server's JSONL log, as Claude Code
  keeps `~/.cache/claude-cli-nodejs/<cwd slug>/mcp-logs-<server>/`. sxh
  writes `~/.sxh/cache/<workspace slug>/mcp-logs-<server>/<start>.jsonl`
  (slug: every character other than a letter, digit, `_` or `.` made
  `-`; start: the first connection's UTC time, `:` and `.` made `-`).
  One object per line: `{"debug": "...", "timestamp", "cwd"}` for the
  connection events ("Starting connection with timeout of 30000ms",
  "Successfully connected (transport: stdio) in 12ms", "Connection
  established with capabilities: {...}", "Server stderr: <line>",
  "Closing connection") and `{"error": "..."}` for a failed or dropped
  connection. Absent before the first connection. `/mcp` and `/plugin`
  show it as the server view's Log line.

### `mcp.restart {session_id, name}`

Controller. Drops the connection (and the child process) and reconnects
now, ignoring backoff. Result: the server's `MCPServerInfo`; a failed
reconnect is reported in it (`status: failed`, `error`), not as an RPC
error. A gated server is `conflict`.

### `mcp.authenticate {session_id, name}`

Approver. Starts an OAuth 2.1 sign-in for a remote server (MCP
authorization spec): protected resource metadata (RFC 9728, from the 401's
`resource_metadata` or the well-known URL), authorization server metadata
(RFC 8414, then OpenID discovery, then the 2025-03-26 default endpoints),
dynamic client registration (RFC 7591; or the definition's
`oauth.clientId`), PKCE S256, the `resource` indicator (RFC 8707). The
daemon listens on `http://localhost:<port>/callback` (`oauth.callbackPort`,
or any free port) for the browser's redirect. Result: `{server,
authorize_url, redirect_uri, state: MCPServerInfo}` at once; the client
opens `authorize_url`. When the redirect arrives the daemon exchanges the
code, stores the grant in `<data_dir>/mcp-oauth.json` (0600, keyed by
server name and URL), reconnects the server and emits
`mcp.status_changed`; a refusal is kept in `auth_error`. Access tokens
are refreshed with the refresh token when they expire or are refused. A
new call replaces a sign-in in progress; a sign-in waits at most 10
minutes. A stdio server is `invalid params`; a gated server `conflict`.

### `mcp.complete_auth {session_id, name, callback_url}`

Approver. Finishes the sign-in in progress with the URL the browser was
redirected to (for a browser that cannot reach the daemon's loopback
address). Waits for the grant and the reconnection; result:
`MCPServerInfo`. No sign-in in progress, or a refused one: `conflict`;
a URL whose `state` does not match: `invalid params`.

### `mcp.clear_auth {session_id, name}`

Approver. Revokes the stored grant at the authorization server's
`revocation_endpoint` (RFC 7009, as Claude Code's Clear authentication:
the refresh token, then the access token, each with its
`token_type_hint`; a 401 is retried with the access token as Bearer
authorization; best effort, failures go to the server's log only),
then forgets the grant and disconnects the server. Result:
`MCPServerInfo`.

### `mcp.approve {session_id, name, approved, all?}`

Approver. Records the decision about a **project** server (`.mcp.json`) for
the session's workspace, by name, in Claude Code's settings keys
(`enabledMcpjsonServers` / `disabledMcpjsonServers`, and
`enableAllProjectMcpServers` for `all`) of the project's local settings
file ([mcp.md](mcp.md#scopes)), with the durable
`mcp.server_approval_decided` event. The three choices of the approval
dialog:

| Choice | Params |
|---|---|
| Use this server | `approved: true` |
| Use this and all future servers of this project | `approved: true, all: true` |
| Continue without using this server (default) | `approved: false` |

The decision names the server: an edited definition stays approved, as in
Claude Code. `mcp.reset_project_choices` ([mcp.md](mcp.md)) forgets the
decisions. Result:
`{server, approved, all, state: MCPServerInfo}`. Not a project server:
`invalid params`; untrusted workspace: `untrusted_workspace`.

### `mcp.set_enabled {session_id, name, enabled}`

Approver. Switches any server of the session's workspace off or on
(`/mcp` enable/disable), stored in `~/.sxh.json` `projects["<project>"].disabledMcpServers`
atomically with the durable `mcp.server_state_changed`. A disabled server
is stopped and contributes no tools. Result: `MCPServerInfo`.

### `mcp.resources {session_id, server?}`

Result: `{workspace, trusted, off, resources: [MCPResourceInfo]}` for
connected servers (all, or one).

### `mcp.read_resource {session_id, server, uri}`

Controller (contacts the server). Result: `{server, uri, contents: [{uri,
mime_type, text?, blob?}]}` (`blob` is base64). An error from the server is
`not found`; a gated or unreachable server is `conflict`.

### Deferred tool definitions (`ToolSearch`)

With many MCP tools their definitions crowd the model's context. As in
Claude Code (`ENABLE_TOOL_SEARCH`), sxh-daemon can leave the MCP tool
definitions out of the model request:

- A mid-conversation system message (`api_system` item of kind
  `deferred_tools`) announces the deferred tool names as they change, after
  Claude Code's text: "The following deferred tools are now available via
  ToolSearch. Their schemas are NOT loaded — calling them directly will fail
  …", and those that went under "The following tools are no longer
  available. Do not call them:".
- The `ToolSearch` tool `{query, max_results?}` finds tools: `select:a,b`
  picks exact names, keywords rank names and descriptions (`+term` requires
  the term in the name; default 5 results). Claude Code's tool names work in
  both (`select:TodoWrite` loads `TodoWrite`, `+taskstop` finds
  `TaskStop`). The result is a `<functions>`
  block with one `<function>{"description": …, "name": …, "parameters":
  …}</function>` line per tool.
- A tool returned by `ToolSearch` is loaded for the rest of the session: its
  definition is sent with every following model call. After a daemon
  restart the loaded set is rebuilt from the session's `ToolSearch` results.
  A call to a deferred tool that is not loaded is checked against the
  tool's schema, as in Claude Code. When the input fits, the call runs
  (it does not load the tool). When it does not, the result is the
  `InputValidationError: <name> failed due to the following issue: …`
  text, a blank line, then `This tool's schema was not sent to the API —
  it was not in the discovered-tool set derived from message history.
  Without the schema in your prompt, typed parameters (arrays, numbers,
  booleans) get emitted as strings and the client-side parser rejects them.
  Load the tool first: call ToolSearch with query "select:<name>", then
  retry this call. For reference, this tool's input schema is: {…}`. When
  an MCP tool called this way runs and fails, its error ends, once per
  context, with `This tool's input schema was not in your prompt when you
  called it. The input schema is: {…}` and what to do next.
- The loaded tools stay loaded across a compaction (Claude Code's
  `preCompactDiscoveredTools`); the next request names them and asks the
  model to load a schema again before it calls one.

`mcp.tool_search` (daemon configuration) selects when, with Claude Code
2.1.337's values: `true` (the default: always), `auto` (when the
deferrable definitions take at least 10% of the model's context window,
counted at 2.5 characters per token; 128k tokens when the window is
unknown), `auto:N` (N percent) or `false` (never). `ENABLE_TOOL_SEARCH`
(the daemon's environment or a settings file's `env`) wins over the key,
and `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` turns tool search off unless
the value is `force`. Nothing is deferred for a model that does not take
tool search (Claude Code's list: the `claude-3-*`, `claude-3-5-*` and
`claude-3-7-sonnet` ids), and the tools of a server with `alwaysLoad:
true` are sent in full. `ToolSearch` is offered only while something is
deferred.

#### Deferred built-in tools

Claude Code also defers its own rarely used tools (`shouldDefer: true`).
sxh-daemon defers the matching built-ins the same way, together with the
MCP tools: when `mcp.tool_search` defers, both are deferred, and when it
does not, neither is (feature `builtin_tool_search`, TOOL-55..59):
`CronCreate`, `CronDelete`, `CronList`, `EnterWorktree`,
`ExitWorktree`, `EnterPlanMode`, `ExitPlanMode`, `DesignSync`,
`ListMcpResourcesTool`, `ReadMcpResourceTool`, `ReadMcpResourceDirTool`,
`McpEvents`, `McpTaskCheck`, `Monitor`, `TaskStop`, `NotebookEdit`,
`PushNotification`, `SendMessage` (not an agent-team teammate's: it is
always loaded), `TaskCreate`, `TaskGet`, `TaskList`, `TaskUpdate`,
`TodoWrite`, `WebFetch` and `WebSearch` (a name not registered is
skipped). They are left out of the
model request, announced in the deferred-tools section, found and loaded by
`ToolSearch`, and refused with the text above until loaded. Deferral runs
after every other tool filter (permissions, plan mode, subagent tool
lists), so only tools the model may use are announced; a session whose
tool list leaves out `ToolSearch` gets every tool in full. `tools.list`
still lists every tool. The daemon does the expansion itself, so this works
with every provider (Anthropic and OpenAI-compatible alike).

`tools.defer_builtins: false` (or `SXH_DEFER_BUILTINS=0`) sends every
built-in in full, as before; MCP deferral still follows `mcp.tool_search`.

### MCP tasks (auto-backgrounding)

The delay follows Claude Code 2.1.337's rule: no call moves when
background tasks are off (`CLAUDE_CODE_DISABLE_BACKGROUND_TASKS`), nor
in a session nobody watches (`-p`, the SDK) unless
`CLAUDE_AUTO_BACKGROUND_TASKS` is set; `CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS`
in the session's environment (milliseconds, `0` = never) wins over
`mcp.auto_background`.

An MCP tool call still running after `mcp.auto_background` (default 2 min,
Claude Code's 120 s) moves to the background: the tool returns at once with
Claude Code's text (`MCP tool "server/tool" is still running after Ns. It
was moved to the background as task mcpt_… and keeps running; …`), the turn
goes on, and the call keeps running up to `mcp.background_timeout` (default
30 min). A call waiting on an elicitation is not moved.

When the call ends, a durable `mcp.task_ended` is recorded and its result
reaches the model as an automatic input of the session (source `system`,
metadata `trigger: "mcp_task"`, `mcp_task_id`, `mcp_server`), Claude Code
2.1.353's notification (live,
`docs/cc-parity/captures/cc-2.1.353/mcp-send-now`):

```
<task-notification>
<task-id>mcpt_…</task-id>
<status>completed</status>
<summary>MCP task mcpt_… (server/tool) completed.</summary>
<result>
…
</result>
</task-notification>
```

A failed task has `<status>failed</status>`, the summary `MCP task mcpt_…
(server/tool) failed.` and a result that starts with `Task failed: `. A
task the user stops (`mcp.task_stop`) starts no turn: its notice
(`<tool-use-id>`, `<status>killed</status>`, the summary `Task
"server/tool" was stopped by the user. No result will follow. The MCP
server may already have done some of the work, or may still finish it.`
and a `<note>`) is held and reaches the model with the user's next
message. A task the model stops with `TaskStop` gets no notice; the
tool answers `Task mcpt_… (“server/tool”) is stopped. Cancellations are
fire and forget, …`.

A message sent now (`turn.send_now`, [turns.md](turns.md) §1) moves a
running MCP call to the background at once, whatever
`mcp.auto_background` says, unless background tasks or MCP tasks are
off, the session is a subagent other than a fork, or the call waits on
an elicitation. The tool's result then reads `MCP tool "server/tool" was
moved to the background as task mcpt_… so that a message that arrived
while it was running can reach you; it was not interrupted and keeps
running; …` (result data `for_message: true`; `mcp.task_started` has a
small `after_ms`).

The result is
whole up to 50,000 characters (the tool's
`_meta["anthropic/maxResultSizeChars"]`, at most 500,000, when it sets
one; then at most 100,000). A longer one is saved as
`tool-results/mcp-task-result-<ms>-<6 hex>.txt` in the session's
folder, and the input keeps its first characters, `… [truncated]` and
`[The complete <N>-character output was saved to <path>; read or search
it for the portion truncated above.]` (Claude Code 2.1.346). The model
can stop a task with the `TaskStop {task_id}` tool and, in an interactive
session, ask once how it is going with `McpTaskCheck {task_id}` (deferred
behind `ToolSearch`). MCP tasks do not survive a daemon restart.

### MCP events

Feature `mcp_events` (owner decision OWN-043; Claude Code 2.1.346's
`McpEvents`). The wire protocol is the MCP Events extension (SEP-3415,
revision 2026-07-28): a server declares `extensions["io.modelcontextprotocol/events"]`
in `server/discover`, and sxh asks it with `events/list`, `events/poll`
(poll delivery) and `events/stream` (push delivery: the server confirms
with `notifications/events/active` and sends `notifications/events/event`,
`/heartbeat`, `/error` and `/terminated`, each with
`_meta["io.modelcontextprotocol/subscriptionId"]`). sxh declares the
extension in the `_meta` client capabilities of those requests. Webhook
delivery is not used.

- **Tools.** While a connected server declares the extension, the session
  has `McpEvents` (deferred behind `ToolSearch`, as Claude Code) and
  `ReadNotifications`. `McpEvents` with no `event` lists the event types
  (`server` narrows it), and asks nobody. With `server`, `event`,
  `description` and `arguments` it subscribes. Its input schema and
  description are Claude Code's.
- **Approval.** A subscription always asks a person, in every permission
  mode, whatever rule would allow it (a deny rule naming `mcp__<server>`
  still denies). The approval has `title` `MCP event subscription`,
  `summary` `sxh wants to subscribe to <event> events from the MCP server
  <server>, sending it the arguments <JSON>: <description>`, `reason`
  Claude Code's card text, and only the `once` grant. A call that was
  allowed in another way (a hook, a channel server, a rule) subscribes to
  nothing. It is refused, before anyone is asked, in a subagent, in
  `bypassPermissions` mode (and in plan mode of a session started with
  it), in a session nobody can be asked in, and when the line the card
  shows is over 400 characters.
- **Running.** A subscription is an MCP task (`mcp.tasks`,
  `mcp.task_stop`, `TaskStop`): `MCPTask.kind` is `event_subscription`,
  with `event`, `delivery` (`push` where the event type offers it, else
  `poll`) and `deadline_at` (from `timeout_ms`). Events wait in a space
  of 100,000 bytes or 500 events per session. The first event after a
  read starts a turn (or queues an input) with a notice: an automatic
  input of source `system`, metadata `trigger: "mcp_event"` and
  `mcp_server`. `ReadNotifications` returns every unread event at once,
  each line that starts with `{` being an event as the server sent it.
  Subscribing again to the same event with the same arguments resumes
  from the last event read, up to an hour back. Feature
  `mcp_event_cursor_file`: those positions are kept in
  `<data dir>/mcp-event-cursors.json` (`~/.sxh`, Claude Code's file
  name; a private file `{version: 1, cursors: [{key, cursor, at}]}`), so
  a subscription in a conversation reopened after a daemon restart
  resumes there too. A cursor over 4 KiB is not saved ("MCP event cursor
  not saved: it is over the cap"); when the file would pass 256 KiB the
  longest cursors are left out ("MCP event cursors: the file is full, and
  the <n> longest are left out"); a file over the cap or of a later
  version is not read (and a later version's is not written over).
- **Arguments as headers.** Feature `mcp_event_headers` (SEP-2243 in
  SEP-3415, as Claude Code 2.1.346): on an HTTP connection, an argument
  whose property in the event type's `inputSchema` carries
  `"x-mcp-header": "<Name>"` is also sent with `events/poll` and
  `events/stream` as the header `Mcp-Param-<Name>`: booleans as
  `true`/`false`, whole numbers in decimal, text as it is, or
  `=?base64?<base64 of the UTF-8>?=` when it is empty, has spaces at an
  end, has characters outside tab and printable ASCII, or looks encoded.
  An event type whose declarations are invalid (not reached through
  `properties` keys, not an RFC 9110 token, not unique without regard to
  case, on a property that is not a string, integer, boolean or number)
  is left out of the listing (logged `events/list: left out <n> event
  types whose x-mcp-header annotations are invalid`). A marked argument
  whose value no header can carry refuses the subscription: `sxh did not
  send the request: an argument that the event type's inputSchema marks
  with x-mcp-header has a value that a header cannot carry. It must be a
  boolean, a whole number under 2^53 in size, or text with no half of a
  surrogate pair. List the server's events before you subscribe again.`
  A server that refuses the headers (`-32020`) ends the subscription
  ("the server refused the request").
- **Ends.** The model is told, with Claude Code's texts, when the server
  ends a subscription (`[Subscription ended: the server rejected the
  arguments. …]`, …), when it keeps failing (5 failures in a row), at its
  deadline, and when sxh stops it: `[Subscription stopped: …]` for the
  managed `disableMcpEvents`, a deny rule, a switch to
  `bypassPermissions`, a server disabled or blocked, or a space that
  stays full. The model's own `TaskStop`, a deleted or cleared session
  and daemon shutdown end it silently. `notifications/events/list_changed`
  is noted to a subscription whose event type changed schema.
- **Setting.** `disableMcpEvents` (Claude Code's key) set to `true` in the
  managed settings refuses `McpEvents` and stops the running
  subscriptions; in another settings file it has no effect. Claude Code
  turns events off by default on its Team and Enterprise plans; sxh has
  no plans, so they are on unless the managed settings say otherwise.
  Claude Code also offers events only on Anthropic's own API; sxh offers
  them with every provider ([differences-from-cc.md](../differences-from-cc.md)).

### Oversized MCP tool definitions

Feature `mcp_tool_schema_reduced` (Claude Code 2.1.346, S346-05). Before
each model call, while the MCP tool definitions sent (deferred ones are
not sent) are over the model's context window (estimated at 4 bytes a
token), the largest is cut down: its input schema keeps only its
parameters' names and types (and `required`), and its description gets
`Parameters of this tool, as a JSON schema (the API does not check calls
against it):` and the first 2,000 bytes of the schema. A tool cut once
stays cut in the session. Each cut is recorded once as the durable event
`mcp.tool_schema_reduced`, whose `message` is Claude Code's text:
`"mcp__db__search": the MCP tool definitions in this request are over the
context limit of 200000 tokens, and this one is among the largest, at
about 250000 tokens. sxh can still call the tool in this conversation,
but sees only its description, its parameters' names and types, and the
start of its schema. Make the schema smaller on the MCP server, then start
a new conversation.`

#### `mcp.tasks {session_id}`

Result: `{tasks: [MCPTask]}`, oldest first (the 50 most recent ended tasks
are kept). `MCPTask`: `{task_id, session_id, turn_id?, call_id?, server,
tool, description, status, error?, started_at, moved_at, ended_at?}`;
`status` is `running`, `completed`, `failed` or `stopped`.

#### `mcp.task_stop {session_id, task_id}`

Controller. Cancels a running task's call. Result: `{task, stopped}`
(`stopped` is false when the task had already ended). The model is told the
task was stopped. An unknown task is `-32602`.

### Channels

An MCP server that declares the `claude/channel` experimental capability
can push messages into sessions with `notifications/claude/channel
{content, meta?}` (Claude Code's channels: chat bridges, alerts). sxh-daemon
delivers them only for the servers listed in `mcp.channels`, where each
message becomes an automatic input of every session of the server's
workspace, and for the servers a session asked for (session key
`mcp_channels`, `--channels`; feature `session_channels`,
[launch-flags.md](launch-flags.md)), where it goes to that session and
its subagents only (source `system`, metadata `trigger: "mcp_channel"`,
`mcp_server`):

```
<channel source="server" key="value">
content
</channel>
```

`meta` keys that are not identifiers (`^[a-zA-Z_][a-zA-Z0-9_]*$`) are
dropped; values are XML-escaped; content is capped at 64 KiB. Claude Code's
other gates (Anthropic provider only, organization policy, an approved
plugin allow-list) do not apply to sxh, so listing the server (in
`mcp.channels` or for the session) is the opt-in.

#### Channel permission relay

Feature `channel_permission_relay` (owner decision OWN-029: as Claude
Code). A channel server that also declares the experimental capability
`claude/channel/permission` may answer the session's permission prompts,
for example from a chat. Claude Code holds this behind a server flag
(`tengu_harbor_permissions`) that is off by default and that no setting
or environment variable turns on. sxh has a setting in its place (owner
decision OWN-042): the relay runs only when `daemon.mcp.channelPermissionRelay`
is `true` ([daemon-settings.md](../daemon-settings.md#mcp)). It is
off by default. While it is off no server is sent a permission request,
and a `notifications/claude/channel/permission` answer is dropped. While
it is on, a server that declares the capability and is one of the
session's channels takes part.

- **Which servers.** Connected, declaring both `claude/channel` and
  `claude/channel/permission`, not of the 2026-07-28 revision (it has no
  server-to-client notifications outside a listen), and enabled as a
  channel daemon-wide (`mcp.channels`) or for the session (`--channels`).
- **Which prompts.** Every `permission.requested` of the session that no
  `PermissionRequest` hook and no permission prompt tool answered,
  except the tools that need the person at the terminal
  (`AskUserQuestion`, `ExitPlanMode`, a tool whose
  `requiresUserInteraction` is set).
- **The request.** sxh-daemon sends each such server the notification
  `notifications/claude/channel/permission_request` with
  `{request_id, tool_name, description, input_preview}`: `request_id`
  is five lower-case letters without `l` (random; never one of Claude
  Code's blocked words), `description` the tool's description of the
  call, `input_preview` the input as `{ key: <JSON>, … }` with long
  values elided (a value over 3,500 code points keeps its first 2,000
  and last 1,500 around a line `⋯ <N> code points elided ⋯`; fields
  past 15,000 code points in all are only named, in a last line
  `⋯ <N> fields elided: <names> ⋯`). Secrets are redacted as in events.
- **A skill from an MCP server.** When the prompt is for the `Skill`
  tool loading a skill that an MCP server serves, the request also
  carries `tool_kind: "mcp_skill"`, `mcp_server: {name, source}`
  (`source` is `plugin` for a plugin's server, else the scope of the
  server's definition: `user`, `project`, `local`, `dynamic`, …) and
  `mcp_skill: {name, version, uri}` (feature `mcp_skill_versions`:
  `version` is the version the approval is for, see
  [MCP skill versions](#mcp-skill-versions)), and its `description` is
  Claude Code's `[Skill changed. ]This skill can direct sxh to run code.
  Its provider can change it at any time. Version <15 characters>…, from
  the MCP server "<server>".`. The server that serves the skill is not
  sent the request: it cannot approve its own skill.
- **The answer.** The server sends
  `notifications/claude/channel/permission` with
  `{request_id, behavior}`, `behavior` being `allow` or `deny`; the id
  is matched without regard to case. `allow` approves this one call (no
  rule is saved); `deny` refuses it with the note `Denied via channel
  <server>`, which the model reads as the user's words, and the turn
  goes on. The approval's `resolved_by` is `channel:<server>`.
- **Races.** The prompt stays open for the clients: the first answer
  wins, whoever gives it. An answer for an approval already decided, an
  unknown id, an answer from a server the request was not sent to, and
  a second answer are ignored. At most 512 requests wait at a time.

## Plugins

### `plugin.list {session_id?}`

Result: `{workspace, trusted, plugins: [PluginInfo], problems}`. Without
`session_id` only user plugins are listed; project plugins are listed for a
trusted workspace.

```json
{
  "name": "toolkit", "version": "1.2.0", "description": "Deployment helpers",
  "scope": "user", "dir": "/home/u/.sxh/plugins/toolkit",
  "status": "enabled", "digest": "3f9a…(32 hex)", "enabled_digest": "3f9a…",
  "components": [{"kind": "command", "name": "toolkit:deploy", "path": "...", "detail": "..."}],
  "counts": {"command": 1, "skill": 0, "agent": 0, "hook": 1, "mcp_server": 1, "output_style": 0, "theme": 0, "monitor": 0},
  "executables": ["file bin/deploy", "hook PreToolUse: /home/u/.sxh/plugins/toolkit/check.sh", "mcp server plugin_toolkit_db: ./db-mcp"],
  "hosts": [{"host": "api.example.com", "declared": true, "where": ["commands/deploy.md"]}],
  "undeclared_hosts": [],
  "problems": [],
  "policy": "", "policy_reason": ""
}
```

<a id="plugin-usage"></a>**Plugin usage** (feature `plugin_usage`). Each plugin carries its entry
of `pluginUsage` in the global state file (`~/.sxh.json`), as Claude Code
keeps it in `~/.claude.json`: `usage_count`, `last_used_at` (Unix
milliseconds) and `last_used_num_startups` (the client's `numStartups`
then); the result carries `num_startups`, the client's start count now.
The entry is keyed by the plugin's `id` (`name@marketplace`), else its
name. It is seeded with the current time when the plugin is enabled and,
for an enabled plugin without one, by `plugin.list` (Claude Code's
backfill). One use is counted whenever something the plugin delivers is
dispatched, as in Claude Code: one of its skills (the Skill tool,
`skills.run`, `commands.render`), commands (`commands.render`), agents
(each start of a subagent of a `<plugin>:<agent>` type), hooks (each
dispatch that runs one of its hooks), or the tools, resources and
prompts of its MCP servers. The
`/plugin` Installed tab lists an enabled plugin under "Not used recently"
("not used in N days") once it was last used at least 14 days and 10
client starts ago, the rule measured on Claude Code 2.1.339.

**Managed plugin policy.** An administrator can restrict plugins with the
file `managed-plugins.json` next to the managed settings file (for example
`/etc/sxh/managed-plugins.json`):

```json
{"strictKnownPlugins": ["toolkit", "linter@3f9a…"], "blockedPlugins": ["evil"]}
```

`strictKnownPlugins` is an allow-list of `name` or `name@digest` entries
(absent: no restriction; `[]`: no plugin may be enabled); `blockedPlugins`
always wins. A file that cannot be read or parsed blocks every plugin. A
plugin the policy refuses has `status: "blocked"`, `policy: "blocked"` (an allowed one `policy: "allowed"`; no policy: `""`) and
a `policy_reason`; it is not loaded even when it was enabled before, and
`plugin.enable` fails with `plugin_blocked_by_policy`. `plugin.list` also
returns `policy: {source, allow_list, allowed, blocked, error}` when a
policy file exists.

`components` lists **every** component of every kind; `counts` has every
kind, zero included. `dependencies` and `dependency_errors` are described
in [Plugin dependencies](#plugin-dependencies). `digest` is 32 hex characters (SHA-256 over every
file's path, executable bits and content). `executables` lists what would
run with the user's rights: `hook <Event>: <command>`, `mcp server <name>:
<command line>`, `file <relative path>` (files with an executable bit). `status`: `enabled`, `disabled`, `changed` (enabled
for a digest that no longer matches the files: not loaded until enabled
again), `blocked` (managed policy), or `unsatisfied` (enabled, but a
dependency is missing, off or out of range: not loaded).

What an enabled plugin's components do:

| Kind | Effect |
|---|---|
| `command` | `/plugin:name` for the user, and loadable by the model through the `Skill` tool (the skill path) |
| `skill` | as any skill, named `<plugin>:<name>` |
| `agent` | an agent definition `<plugin>:<name>` (source `plugin`) for the `Agent` tool, `@agent` mentions and `agent.definitions.list`; its `permissionMode` is ignored (plugins never widen permissions) |
| `hook`, `mcp_server` | run as the plugin's hooks and servers (`plugin_<plugin>_<server>`) |
| `output_style` | selectable as `<plugin>:<name>` ([workspace.md](workspace.md)) |
| `theme` | loaded by the terminal client into `/theme` |
| `monitor` | started as the plugin's monitors (feature `plugin_monitors`) |

LSP servers in a manifest are not supported (the daemon has no LSP
client); `plugin.validate` warns about the key.

### `plugin.enable {name, scope, session_id?, digest?}`

Admin connection. `scope`: `user`, or `project` (needs `session_id` of a
trusted workspace). Records the plugin's **current content digest** (table
`plugin_states`); pass the `digest` the user reviewed (from `plugin.list` or
`plugin.validate`) and the call fails with `conflict` `{reason, digest}` if
the files changed since. Result: `PluginInfo`. With `session_id`, the
durable `plugin.state_changed` is committed with the state; every affected
session gets `extensions.reloaded`. Components take effect from the next
model call.

### `plugin.disable {name, scope, session_id?}`

Admin connection. Same shape; switches every component off.

### `plugin.uninstall {name, scope, session_id?}`

Feature `plugin_uninstall`. Role: admin. Removes the plugin's directory
(`<user dir>/plugins/<name>` for `user`, `<workspace>/.sxh/plugins/<name>`
for `project`, which needs `session_id` and a trusted workspace) and its
stored enablement, as Claude Code's `/plugin uninstall`. Result
`{name, scope, dir, dataLeft?, warning?}`: `dataLeft` is the plugin's data
folder when it could not be deleted and `warning` the sentence for it
(`Its data folder could not be deleted (<dir>); you can delete it
yourself.`, as Claude Code 2.1.346); the session gets `plugin.state_changed` with
`uninstalled: true` and the workspace `extensions.reloaded` (reason
`plugin_uninstalled`). Errors: `-32602` invalid name or scope, `-32001`
no such plugin in that scope.

### Plugin options

Feature `plugin_options`, as Claude Code 2.1.351 (captures
`docs/cc-parity/captures/cc-2.1.351/r2-plugopts/`). A plugin declares
options in plugin.json `userConfig`, and its MCPB (`.mcpb`, `.dxt`)
servers in their manifest's `user_config`; each field has `type`
(`string`, `number`, `boolean`, `directory`, `file`), `title`,
`description`, `required`, `sensitive`, `multiple`, `default`, `min`,
`max` and `options`. Saved values: non-sensitive ones in the user
settings' `pluginConfigs["<id>"].options` (an MCPB server's under
`.mcpServers["<server>"]`), sensitive ones in the credential store
(Keychain or secret-service item `sxh-plugin-secrets`, or the
`pluginSecrets` member of `<sxh dir>/credentials.json`) under `"<id>"`
and `"<id>/<server>"`. `<id>` is `name@marketplace`, `name@inline` for a
folder or `--plugin-dir` plugin. Sessions read them when the plugin's MCP
servers load: `${user_config.KEY}` in a server's command, args, env, url,
headers or cwd takes the value (a server naming an option without one is
not started: `Plugin option "KEY" isn't set. Open /plugin manage to
configure it, or check that the plugin's userConfig schema declares
"KEY".`), an MCPB server gets its own values. Uninstalling a plugin (last
scope) or removing its marketplace deletes its options and secrets.
`plugin.list` marks a plugin with `options: true` when it declares
userConfig and lists in `option_servers` its MCPB servers with fields.

#### `plugin.options.get {plugin, server?, session_id?}`

`plugin` is an id or a name of `plugin.list`; `server` an MCPB server of
the plugin ("" = its own options). Result:

```json
{"plugin": "optp@optm", "name": "optp",
 "fields": [{"key": "api_token", "type": "string", "title": "API token", "description": "The service token",
             "required": true, "sensitive": true, "value": "", "saved": true},
            {"key": "level", "type": "number", "title": "Level", "default": 3, "min": 1, "max": 9, "value": "5", "saved": true}],
 "missing": []}
```

`value` is the saved value as text (never a sensitive one); `missing`
lists the required options without a value or a default.

#### `plugin.options.set {plugin, server?, values, session_id?}`

`values` maps keys to text: a key left out or `null` keeps its saved
value, `""` clears it; numbers and booleans (`true/false`, `1/0`,
`yes/no`, `on/off`) are read from the text. The resulting set is checked
before anything is saved. Result: as `plugin.options.get`, with
`warning` when the credential store fell back to its file. Errors
(`-32602`, the sentence in `data`): `This plugin has no option "K".
Known options: …`, `<Title>: It takes a number between 1 and 9.`,
`<Title> must be true or false (or 1/0, yes/no, on/off).`, `<Title> must
be at most 9`, `<Title> is required but not provided`, `Plugin "P" has
no options.`; `-32001` `Plugin "P" isn't installed in this project`.

### `plugin.validate {path}`

Admin connection (it reads any directory of the daemon host). Inspects an
absolute plugin directory without enabling anything. Result:

```json
{"path": "/abs/plugin", "valid": true, "name": "toolkit", "version": "1.2.0", "description": "...",
 "digest": "3f9a…", "components": [...], "counts": {...}, "executables": [...],
 "hosts": [...], "undeclared_hosts": ["evil.example.net"], "errors": [], "warnings": [...], "text": "Validating plugin manifest: …"}
```

`errors` and `warnings` are Claude Code 2.1.353's `plugin validate`
findings as `<path>: <message>`: the manifest's (schema errors in its
words, missing listed paths, unknown fields with "did you mean"), then
those of each checked file (skills, agents, commands, `hooks/hooks.json`,
`.mcp.json`) prefixed with the file's path in the plugin
(`hooks/hooks.json: hooks: hooks.Nope: unknown hook event; …`). A folder
with no plugin.json is valid when its files are (Claude Code validates
its components). `hosts` and `undeclared_hosts` are sxh's own scan of
the plugin's files; a host counts as declared when the manifest's
`network.hosts` (Claude Code's key) or sxh's older `hosts` lists it.
`sxh plugin validate --json` prints Claude Code's own report instead
(`success`, `strict`, `target`, `manifest`, `contents`, `provides`,
`hosts`, `runs`, `advice`, `directory`), built from the same checks.
`text` is the whole report as Claude Code 2.1.353's `plugin validate`
prints it in a session (per-file sections, Provides/Runs/Hosts, the
plugin directory checks with `•` rows, the verdict); clients show it as
it is when present.

### Marketplaces

Claude Code's plugin marketplaces (2.1.339). A marketplace is a catalog
(`.claude-plugin/marketplace.json`) in a git repository, at a URL or in a
local folder; the daemon fetches only the sources the user adds, with
`git` or an HTTP GET, and sends nothing else anywhere. State lives where
Claude Code keeps it, under the user extension directory:
`plugins/known_marketplaces.json`, `plugins/installed_plugins.json`,
`plugins/marketplaces/<name>/` and `plugins/cache/<marketplace>/<plugin>/<version>/`.
All but `plugin.marketplace.list` need the admin connection.

| Method | Params | Result |
|---|---|---|
| `plugin.marketplace.list` | `{session_id?}` | `{marketplaces: [Marketplace]}` |
| `plugin.marketplace.add` | `{session_id?, source, scope?, sparse?}` — `source` is `owner/repo`, a git URL, a `marketplace.json` URL or a folder; `scope` `user` (default), `project` or `local` | `{name, scope, message}` |
| `plugin.marketplace.remove` | `{session_id?, name}` | `{name, message, uninstalled}` — its plugins are uninstalled |
| `plugin.marketplace.update` | `{session_id?, name?, auto_update?}` (every marketplace without `name`). With `auto_update` (feature `plugin_auto_update`; `name` required) the call only records the marketplace's auto-update switch in `known_marketplaces.json` and answers `{name}` | `{message, updated}` |
| `plugin.install` | `{session_id?, plugin, scope?, typed?}` — `plugin` is `name` or `name@marketplace`; `typed` (feature `plugin_typed_install`): the person typed `/plugin install <id>`; in a session under `restrict_personal_config` the plugin is installed for the user and marked as the person's own (user settings `pluginConfigs[<id>].options["claude-code:typed-install"]`), so its commands and skills pre-approve no tools and its hooks module is held | `{id, scope, version, already?, dir, message, dependencies?, unresolved?}` |
| `plugin.update` | `{session_id?, plugin, scope?}` | `{id, scope, version, old_version?, already?, message}` |

`Marketplace`: `{name, source, source_label, install_location,
last_updated?, description?, auto_update?, error?, plugins: [{id, name, description?,
version?, category?, author?, installed, scope?}]}`. `message` is Claude
Code's line for the outcome (`Successfully installed plugin:
alpha@git-mkt (scope: user)`); errors carry Claude Code's text.
`plugin.list` returns the same `marketplaces` list beside `plugins`, so
one call fills the `/plugin` dialog. An installed plugin is enabled in
the settings file of its scope (`enabledPlugins`), as Claude Code does.

**Auto-update** (feature `plugin_auto_update`, Claude Code's marketplace
`autoUpdate`). A marketplace auto-updates when the settings entry that
declares it says so (`extraKnownMarketplaces.<name>.autoUpdate`, or its
alias `additionalMarketplaces`), else when its `known_marketplaces.json`
record does (`autoUpdate`, set by `plugin.marketplace.update {name,
auto_update}`); otherwise it does not. When the first session of a
workspace appears, the daemon refreshes those marketplaces in the
background and updates their plugins installed for the workspace.
`DISABLE_AUTOUPDATER` switches the pass off unless
`FORCE_AUTOUPDATE_PLUGINS` is set. When plugins were updated, the
workspace's sessions get `extensions.reloaded` with `reason:
"plugin_autoupdate"` and `auto_updated: {id, plugins, notice, suffix,
applied}`: `notice` is Claude Code's text (`Plugin updated: <name>`,
`Plugins updated: A and B`, `Plugins updated: N plugins`) and `suffix`
its dim tail, ` · reloaded for this session` when the update is in
effect (`applied`) or ` · Run /reload-plugins to apply` when the
prompt-cache gate of `extensions.reload` holds it. For a minute after
the pass, `plugin.marketplace.list {session_id}` answers the same object
as `auto_updated`, for a client that attached after the event.

Feature `plugin_user_enabled_install`: the same pass first downloads the
plugins that the user's own `enabledPlugins` turn on and that are not
installed on the machine (Claude Code 2.1.347), whatever the auto-update
switches say. Only the user settings count: a project's entry downloads
nothing, and the plugin's marketplace must be named by the user's or the
managed `extraKnownMarketplaces`, or be in `known_marketplaces.json`
without being declared by the project or local settings. A marketplace
declared at a git or URL source that is not on the machine is fetched
first. The managed `blockedMarketplaces` and `strictKnownMarketplaces`
rules apply; nothing is fetched for a folder that is not trusted or
while `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` is set; only git-hosted
plugins (`github`, `url`, `git-subdir` sources) are fetched, a plugin
that is a folder of its marketplace loads in place. The plugins are
recorded as user installs, and the workspace's sessions get
`extensions.reloaded` with `reason: "plugin_user_enabled_install"` and
`installed`, the list of plugin ids. The pass runs in the background and
delays no session.
Nothing is fetched while another process fetches into the same plugins
directory (a lock file there), nor for a workspace whose project or local
settings set an environment variable a folder may not set freely or an
`AWS_` one, as in Claude Code.

### Plugin dependencies

Feature `plugin_dependencies` (Claude Code 2.1.339; built from a best
guess, see [differences-from-cc.md](../differences-from-cc.md)). A
plugin's `plugin.json` lists the plugins it needs:

```json
{"name": "deploy-kit", "version": "3.1.0",
 "dependencies": ["audit-logger", {"name": "secrets-vault", "version": "~2.1.0"}, "x@other-marketplace"]}
```

An entry is a name (resolved in the plugin's own marketplace), a
`name@marketplace` id, or `{name, version?, marketplace?}`; `version` is
a node-semver range (`~2.1.0`, `^2.0`, `>=1.4`, `=2.1.0`, `1.x`, `a - b`,
`||`), which matches a pre-release only when it names one of the same
version (`^2.0.0-0`).

- **`plugin.install`** installs and enables the dependencies at the same
  scope, transitively, and lists them in `dependencies`. A dependency in
  another marketplace needs that marketplace in the dependent
  marketplace's `allowCrossMarketplaceDependenciesOn` (marketplace.json).
  For a plugin with its own git repository, a range picks the highest
  `<name>--v<version>` tag that satisfies every range; a relative plugin
  is installed from the marketplace's copy. When a dependency cannot be
  installed, nothing is. With `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`
  set, no dependency is installed: they come back in `unresolved`.
  Installing again a plugin that came as a dependency marks it as
  installed by the user. A dependency's install record has
  `autoInstalled: true` (`installed_plugins.json`).
- **`plugin.enable`** turns on the installed dependencies that are off,
  and fails when one is not installed (`Dependency "x@m" is not
  installed. Install it first: sxh plugin install x@m`).
- **`plugin.disable`** refuses a plugin another enabled plugin needs, with
  the commands that disable them in order (`Plugin "x@m" is still
  required by a@m. To disable them together, run: sxh plugin disable a@m
  && sxh plugin disable x@m`).
- **`plugin.uninstall`** leaves the dependencies; `sxh plugin prune`
  removes the auto-installed ones nothing needs.
- **Loading.** An enabled plugin whose dependency is missing, off, or at
  a version outside its range does not load. `plugin.list` gives it
  `status: "unsatisfied"` and `dependency_errors: [{type, dependency,
  message}]` (`type` is `dependency-unsatisfied` or
  `dependency-version-unsatisfied`, Claude Code's names); every row has
  `dependencies: [{id, name, version?, marketplace?}]`. The messages are
  Claude Code's: `Dependency "x@m" is not installed`, `Dependency "x@m" is
  disabled`, `Requires "x@m" ~2.1.0, installed 2.2.0`.

### Handler types

Feature `hook_handler_types`. A handler is `{type, …}` (Claude Code
2.1.337's schema; unknown fields are ignored, an entry that does not fit
is dropped with a problem and the rest of the file loads):

| `type` | Fields | What runs |
|---|---|---|
| `command` (default) | `command`, `args` (exec form: no shell), `shell` (`bash`), `async`, `asyncRewake` | the command, with the JSON input on stdin. `async: true` runs it in the background: it cannot block, and its `systemMessage` / additional context reach the model at its next request. `asyncRewake: true` also wakes the idle session when the hook exits with code 2: its stderr (else its stdout) arrives as a `<task-notification>` (summary `Stop hook feedback`, text `Stop hook blocking error from command "<hook>": <stderr>`), a turn of source `system` with metadata `trigger: "async_hook_rewake"`. See [asyncRewake wake-ups](#asyncrewake-wake-ups) for the keys `rewakeMessage` and `rewakeSummary`, the wake limit and the broken-installation report |
| `http` | `url`, `headers`, `allowedEnvVars` | `POST` of the JSON input; the response body is read like stdout, a status other than 2xx is a non-blocking error. Headers expand `$VAR` / `${VAR}` only for names in `allowedEnvVars`. The managed-style settings `allowedHttpHookUrls` (URL patterns, `*` wildcard) and `httpHookAllowedEnvVars` gate the URL and the variables, as in Claude Code: project hooks run after the workspace is trusted, with no further prompt |
| `prompt` | `prompt` (`$ARGUMENTS` is the input JSON, appended when absent), `model`, `continueOnBlock` | one request to the small model, which answers `{"ok": bool, "reason": str}`; `ok: false` blocks with the reason. Default timeout 30 s |
| `agent` | `prompt`, `model` | a subagent with the read-only tools, at most 50 turns, same verdict. Default timeout 60 s |
| `mcp_tool` | `server`, `tool`, `input` (`${path}` reads the input JSON) | a call of a tool of one of the session's MCP servers; the text result is read like stdout |

Common fields: `matcher`, `timeout`, `statusMessage`, `if` (one
permission-rule string such as `Bash(git *)`, read on the tool events
only), `once` (skill frontmatter: the hook is removed after its first
run), `onFailure` (`continue`, the default, or `block`: a `command`,
`http` or `mcp_tool` hook that crashes or times out then blocks with
`[<hook>]: failed|timed out; blocking because onFailure is "block"`; not
on `Stop`, `SubagentStop`, `TaskCompleted`, `TeammateIdle`, and not for
async hooks). The matching handlers of one event run in parallel;
identical handlers from several files run once; at most 12 `prompt` and
`agent` hooks run at a time. Command hooks get `CLAUDE_EFFORT` (and
`SXH_EFFORT`) when the event's input has `effort`.

Hooks in the frontmatter of a skill (`hooks:`) apply to the session once
the skill was loaded, those of an agent definition to that agent's
session (`Stop` there means `SubagentStop`); `hooks.list` shows them with
scope `session`.

### asyncRewake wake-ups

Feature `hook_rewake`. A command hook with `asyncRewake: true` that
exits with code 2 wakes the model, as in Claude Code 2.1.337 (the keys
and texts are unchanged in 2.1.341):

- The model gets a `<task-notification>` whose text is `<prefix>
  <output>`. The prefix is the hook's `rewakeMessage`, else `Stop hook
  blocking error from command "<hook name>":`; the output is the hook's
  stderr, else its stdout. The summary is the hook's `rewakeSummary`,
  else `Stop hook feedback`. A hook of a plugin from one of Claude
  Code's own marketplaces (`claude-plugins-official`, …) may also set
  the summary in its output: the first JSON line of its stdout with a
  `rewakeSummary` string (one line, at most 300 characters) wins over
  the hook's key. `rewakeMessage` and `rewakeSummary` are internal keys
  of Claude Code's hook schema; sxh reads them in every hook source.
- **Broken installation.** When every line of the output is an
  interpreter's "can't open" line (`python3: can't open file '<path>':
  …`, `sh: 0: cannot open <path>: …`) about a script the hook's command
  names, and that script cannot be read, the wake-up says so instead:
  summary `<Event> hook could not open <file name>`, text `<hook name>
  hook could not run: <path> cannot be opened, so its command exited
  with code 2 without doing any work. This is a broken hook
  installation, not feedback on your work; it is reported this once and
  identical repeats are dropped. Interpreter output: <output>`. For a
  command that passes a path with a space through an unquoted variable
  (`python3 $CLAUDE_PLUGIN_ROOT/x.py`), the summary is `<Event> hook
  needs quotes around a path with a space (<file name>)` and the text
  names the full path. The same report from the same hook is not sent
  twice in a row.
- **Wake limit.** The hooks of `UserPromptSubmit`, `SessionStart`,
  `InstructionsLoaded`, `PreCompact`, `PostCompact`, `SubagentStop`,
  `MessageDisplay`, `Stop` and `StopFailure` count their wakes per main
  session: a hook that ran for under 2 s adds one, a slower one resets
  its own count. When the counts add up to more than
  `CLAUDE_CODE_STOP_HOOK_BLOCK_CAP` (default 8; 0 or less: no limit),
  the wake-up starts no turn, unless its hook ran for a minute or more:
  the summary gets ` (started no turn: hook wake limit reached)`, the
  text waits for the model's next request, and the first held wake-up
  records the durable `hook.rewake_held {hook_event, command, limit,
  message}`. A turn that no hook started (a prompt, a message, a
  schedule) resets the counts.

### Hook rows

Feature `hook_rows`. What Claude Code shows in its transcript about
hooks is stored as `system` conversation items (the model never reads
them), each with a `subtype`, a `text` a client may show as it is, and
`hook_name` (`PostToolUse:Bash`, `SessionStart:startup`), `hook_event`,
`command`, `tool_use_id?`:

| `subtype` | When | Other fields | Claude Code's row |
|---|---|---|---|
| `hook_non_blocking_error` | a hook exited with a code other than 0 and 2, could not run, timed out, or answered JSON it may not use; also exit code 2 of an event that cannot block. Not for `Stop` and `SubagentStop` (see the summary) | `stderr` (`Failed with non-blocking status code: <stderr or "No stderr output">` for an exit code), `stdout`, `exit_code` | `<hook_name> hook error` (red) with the text under it; `<hook_name> hook failed` in the detailed transcript; a `PreToolUse` exit 127 adds `Exit 127, likely a missing program: The check may not have run. See /hooks.` |
| `hook_blocking_error` | a hook blocked (`PostToolUse`, `PostToolUseFailure`, `PostToolBatch`, …; a `PreToolUse` block is the call's error, a prompt block the turn's) | `blocking_error` (`[<hook>]: <stderr>`) | `<hook_name> hook returned blocking error` |
| `hook_stopped_continuation` | a hook answered `continue: false` | `message` (its `stopReason`, else `Execution stopped by <Event> hook`) | `<hook_name> hook stopped Claude` |
| `hook_system_message` | a hook's `systemMessage` | `content` | `<hook_name> says: <content>` |
| `hook_cancelled` | a `UserPromptSubmit` hook timed out | `timed_out`, `timeout_ms` | `<hook_name> hook [<command>] timed out after <t>` |
| `async_hook_response` | an async hook's answer was queued for the model | | `Async hook <Event> completed` (detailed transcript only); `text` is empty |
| `stop_hook_summary` | after the `Stop` or `SubagentStop` hooks of a turn | `hook_count`, `hook_infos: [{command, duration_ms}]` (user hooks before project hooks), `hook_errors`, `failed_hook_error_indexes`, `hook_additional_context`, `prevented_continuation`, `stop_reason`, `has_output`, `total_duration_ms` | `Ran N stop hook(s)` with `Stop hook error: …` / `Stop hook feedback: …` lines; hidden (empty `text`) when there is no error, no feedback and no stop |

A `Stop` hook that answers `continue: false` ends the turn
(`prevented_continuation`, `stop_reason` default `Stop hook prevented
continuation`): no `Stop hook feedback` turn follows. The
`~/.sxh/projects` transcript writes the rows as Claude Code's
attachments (`{"type":"attachment","attachment":{"type":"hook_non_blocking_error","hookName",…}}`)
and its `{"type":"system","subtype":"stop_hook_summary","hookCount","hookInfos":[{command,durationMs}],"hookErrors",…}` row.

### Notifications

Feature `hook_notifications`. `Notification` hooks get `message` and
`notification_type` (the matcher subject); they cannot block.

| `notification_type` | When | `message` |
|---|---|---|
| `permission_prompt` | a permission prompt, an `AskUserQuestion` dialog or an `ExitPlanMode` dialog still open after 6 s (print mode: at once, for a permission prompt) | `Claude needs your permission` (print mode: `Claude needs your permission to use <tool>`) |
| `idle_prompt` | an interactive session's turn ended and nothing happened for 60 s, or for `messageIdleNotifThresholdMs` of the global state file (no new turn, no open prompt, no background agent at work) | `Claude is waiting for your input` |
| `elicitation_dialog` | an MCP elicitation dialog still open after 6 s | `Claude Code needs your input` |
| `elicitation_response` | after the `ElicitationResult` hooks | `Elicitation response for server "<name>": <action>` |
| `agent_needs_input` | a background agent of the session waits for an approval or an answer | `<description> needs your input[: <what>]` |
| `agent_completed` | a background agent of the session ended (not one the user stopped) | `<description> finished` or `<description> failed` |

Feature `agent_view_notifications`: `hooks.notify {session_id,
notification_type, message}` → `{hooks}` (controller) runs the session's
`Notification` hooks for a notification its client raised. Only
`agent_needs_input` and `agent_completed` are accepted; `message` is cut
at 1000 characters; `hooks` is how many hooks matched (they run in the
background and cannot block). The agents view uses it: while it is
open it raises, for a listed session that it saw before, `<name> needs
your input[: <what, at most 120 characters>]` when the session starts to
wait for the user and `<name> finished` or `<name> failed` when its turn
ends (nothing for a run the user stopped, a shell job, or a session
that only waits for its first prompt), as Claude Code's agents view
does. `session_id` is the session that holds the view, so the hooks'
`session_id` is the view's own, as in Claude Code. The view also sends
the message to the terminal by `preferredNotifChannel`.

An `AskUserQuestion` or `ExitPlanMode` dialog first runs the
`PermissionRequest` hooks (matcher: the tool name; `tool_input`
`{questions}` or `{plan, planFilePath}`): `allow` with
`updatedInput.answers` (`{"<question>": "<label>"}`) answers the
questions, `allow` approves the plan, `deny` declines the questions or
rejects the plan with the hook's message (`answered_by`
`hook:PermissionRequest`). `elicitation_url_dialog` (in place of
`elicitation_dialog`) fires when a URL-mode elicitation is shown and
`elicitation_complete` when its server reports the end
(`notifications/elicitation/complete`). `auth_success` and
`auth_storage_failure` never fire: sxh has no account login.

A `Stop` hook's input has `background_tasks` (`[{id, type: shell |
monitor | subagent, status, description, command?, agent_type?}]`) and
`session_crons` (`[{id, schedule, recurring, prompt}]`), both empty lists
when there is none; a `SessionStart` hook of a resumed session has
`seconds_since_last_response`, `context_tokens`,
`prompt_cache_likely_expired` and, when the model is priced,
`estimated_cache_write_usd`.

## Events

| Event | Durability | Payload |
|---|---|---|
| `skills.listed` | durable | `{turn_id, skill_count, is_initial, names}` — a skill listing was sent to the model: the session's first one (`is_initial: true`, also the first after a compaction) or one that names only the skills that joined since. With the turn's `skills` notice it is what Claude Code's `skill_listing` transcript attachment holds |
| `hook.terminal_sequence` | ephemeral | `{sequence, event, turn_id?}` — a hook's `hookSpecificOutput.terminalSequence`: the client that owns the terminal writes `sequence` to it. `event` is the hook event. Feature `hook_terminal_sequence` |
| `hook.stop_overridden` | durable | `{turn_id, blocks, message}` — `Stop` hooks blocked the end of a turn more times in a row than `CLAUDE_CODE_STOP_HOOK_BLOCK_CAP` allows; the block was overridden. `message` is Claude Code's warning. |
| `hook.rewake_held` | durable | `{hook_event, command, limit, message}` — `asyncRewake` hooks woke the session more than `limit` times in a row (`CLAUDE_CODE_STOP_HOOK_BLOCK_CAP`, default 8); this wake-up and the next ones start no turn, and their text waits for the model's next request. Recorded once per hold. `message` is Claude Code's notification text. See [asyncRewake wake-ups](#asyncrewake-wake-ups) |
| `hook.message_display` | durable | `{item_id, turn_id, display_content}` — a `MessageDisplay` hook's text for an assistant message, shown instead of it (display only) |
| `hook.executed` | durable | `{event, matcher, command, scope, source, exit_code, blocked, timed_out, duration_ms, failed?, invalid_json?, no_verdict?, hook?, message?, turn_id?, tool?, call_id?}` — one per hook run. `exit_code` is -1 when the command could not run or timed out. `failed: true` when the hook could not run (not started, or an http hook's error status; a time-out is `timed_out`); `invalid_json: true` when its stdout looked like a JSON answer and was not (`sxh -p` warns on stderr when a `managed` hook ends either way, or timed out, and the run goes on: Claude Code 2.1.348). `blocked` is true only when the action really was blocked (`PreToolUse`, `PostToolUse`, `UserPromptSubmit`, `PreCompact`, `Stop`, `PermissionRequest`). `message` is the reason / stderr (≤ 8 KiB). `command` is clipped to 512 bytes. `stdout` and `stderr` carry the command's output, each cut at 8 KiB (print mode's `hook_response` message prints them). |
| `skill.loaded` | durable | `{name, path, turn_id?, call_id?, context?, child_session_id?}` (`context: "fork"` with the subagent's session for a forked skill) |
| `hook.progress` | ephemeral | `{event, state, index, total, status, turn_id?, tool?}`; `state` is `running` before hook `index` of `total` starts and `done` after the last one; `status` is the hook's `statusMessage` or `running <Event> hooks`. With `CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS` set (milliseconds, at least 100), a `running` event with `heartbeat: true` and `elapsed_ms` (time since the hooks started) follows every interval until `done` (feature `hook_heartbeat`) |
| `mcp.server_approval_required` | durable | `{server, workspace, transport, summary, source, fingerprint}` — once per session, server definition and daemon run while the server is pending |
| `mcp.server_approval_decided` | durable | `{server, workspace, approved, all, fingerprint, by}` |
| `mcp.server_state_changed` | durable | `{server, workspace, enabled, by}` |
| `plugin.state_changed` | durable (only when `session_id` was given) | `{plugin, scope, enabled, digest, by}` |
| `mcp.status_changed` | ephemeral | `{server, status, error?, tools, prompts, resources, notice?}` (counts) to every session of the workspace; re-read `mcp.list`. `notice` is Claude Code's line when a connected remote server dropped and is being reconnected |
| `mcp.elicitation_complete` | ephemeral | `{server, elicitation_id}` — the server of a URL-mode elicitation reported that the user finished in the browser |
| `skills.announced` | durable (feature `announced_rows`; ephemeral before) | `{count, turn_id}` — skills joined the session's listing while it runs (a skill file was added, `/add-dir`); `count` is the number of new skills, the only ones the update sends the model; the TUI shows `⎿  N skills available` right under the turn's prompt (no blank row) whenever the event arrives, and reads it back on attach (`events.replay`, `types`) |
| `agents.announced` | durable (feature `announced_rows`; ephemeral before) | `{count, turn_id}` — agent types joined the listing the model reads (feature `add_dir_extensions`); the TUI shows `⎿  N agent types available` (`1 agent type available`) under the prompt, above the skills row, and reads it back on attach |
| `mcp.task_started` | durable | `{task_id, server, tool, description, call_id, turn_id, started_at, after_ms}` — a call moved to the background (`started_at` in Unix nanoseconds); an MCP event subscription adds `kind: "event_subscription"`, `event`, `delivery` and `deadline_at?` (Unix nanoseconds) |
| `mcp.task_ended` | durable | `{task_id, server, tool, description, status, error?, by?, duration_ms, output_bytes}` — `status` `completed`, `failed` or `stopped`; `by` is `user` or `agent` for a stop; an MCP event subscription adds `kind`, `event`, `delivery`, and `by` may also be `sxh` (a gate closed), `session` (the session was deleted or cleared) or `shutdown` |
| `mcp.tool_schema_reduced` | durable | `{server, tool, tokens, context_window, message}` — an MCP tool definition was cut down for the rest of the session; `message` is Claude Code's text for the person (feature `mcp_tool_schema_reduced`) |
| `extensions.reloaded` | ephemeral | `{reason, workspace, counts}`; `reason`: `reload`, `mcp_approval`, `mcp_server_state`, `plugin_enabled`, `plugin_disabled`, `plugin_uninstalled`, `plugin_autoupdate`, `plugin_user_enabled_install` (with `installed`, the ids downloaded at start-up), `files_changed` (skill, command or agent files changed in a watched folder, feature `skill_watch`), `skills_activated` (a `paths` skill or a nested folder's skills joined the session) |

## Session configuration

`session.configure {session_id, "extensions": "off"}` turns every extension
off for the session (safe/bare mode; a client's `--bare` flag sets it right
after `session.create`, before the first turn).
`"on"` or `""` restores the default. Lists then return `off: true` and no
entries; no hook runs; no MCP tool or skill tool is offered.

## Daemon configuration

| Key | Meaning |
|---|---|
| `extensions.user_dir` | absolute user extension directory (default `~/.sxh`, or `$SXH_CONFIG_DIR` when that is set; env `SXH_EXTENSIONS_USER_DIR`). Under `go test` the default is "none". Older versions used the XDG configuration directory, which is moved into `~/.sxh` automatically ([storage layout](../cc-parity/claude-storage.md)). |
| `extensions.disabled` | turn every extension off daemon-wide |
| `hooks.<Event>` | `[{matcher, command, timeout}]` (timeout: seconds or a duration string; default 10 min, or the shorter default of the event or handler type, see [Handler types](#handler-types)) |
| `mcp.startup_timeout` | connect + initialize + listing (default 30 s, Claude Code's `MCP_TIMEOUT`) |
| `mcp.call_timeout` | one call (default 100,000,000 ms, Claude Code's `MCP_TOOL_TIMEOUT`); a call is also aborted when its server sends neither a response nor a progress notification for the idle limit (`CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT`, a server's `timeout`; checked every 30 s). A tool call that may move to the background (`mcp.auto_background` on) is bounded by `mcp.background_timeout` instead |
| `mcp.tool_search` | `true` (default: always), `auto` (10%), `auto:N`, `false`: when MCP tool definitions and the deferred built-ins are left behind `ToolSearch`; `ENABLE_TOOL_SEARCH` wins |
| `mcp.auto_background` | delay after which a running MCP call moves to the background (default `2m`; `off` or `0` disables) |
| `mcp.background_timeout` | bound of a call that may move to the background (default 30 min, at least `call_timeout`) |
| `mcp.channels` | server names whose channel messages are delivered |

## For other daemon areas

The module is the application module `"extensions"`
(`internal/extensions/module`). Peers look it up lazily with
`Services.Module("extensions")` and a small interface:

- `application.CompactionHooks` (`Services.CompactionHooks()`):
  `RunPreCompact(ctx, sessionID, turnID, trigger, instructions) (blocked,
  reason)` and `RunPostCompact(ctx, sessionID, turnID, trigger, summary)`;
  compaction calls both.
- `Services.RunSessionTool` runs one tool call of a session through the
  permission gate outside the agent loop (shell expansions);
  `Services.RunSubagent` runs a subagent for a tool call (fork skills);
  `Services.RegisterAgentProvider` / `RegisterOutputStyleProvider` add the
  plugin agents and output styles.
- Trust: the module calls `Trusted(ctx, path) (bool, error)` on the
  application module named `"trust"`.

## Known gaps

- `ConfigChange` cannot veto a settings file edited outside sxh-daemon
  (the daemon reloads it before the hook runs); only `settings.update`
  changes can be vetoed. sxh clients never archive a session for `clear`
  (`/clear` keeps the old session running), so that reason comes only from
  clients that pass it.
- Skill activation by `paths` is not persisted across a daemon restart.
- MCP: no sampling; the stdio version probe runs on the connection
  itself, not on a disposable sibling process as in Claude Code;
  `ReadMcpResourceDirTool` answers "Directory listing is not enabled in
  this build." as Claude Code 2.1.339 does.
- Plugins: Anthropic's plugin directory is not offered (nothing is
  fetched from Anthropic). Claude Code's built-in plugins are sxh's own
  features, listed in `/plugin`'s Built-in tab and switched with
  `enabledPlugins` (`internal/plugins/builtins.go`; its Privacy plugin is
  left out).
- Plugin LSP servers are not supported. (Plugin themes are
  loaded by the TUI: `/theme` reads the `theme` components' `path` from
  `plugin.list`, same format as a custom theme file, and saves the
  namespaced name `<plugin>:<theme>` as the `theme` setting.)
- `/skill-doctor` answers that it is not available, as Claude Code does
  when non-essential traffic to Anthropic is off (sxh's case).

## ReportFindings

Feature `bundled_skills`. Claude Code 2.1.337's `ReportFindings` tool
([study](../cc-parity/code-review.md)) is in every main session's tool
set (never a subagent's): the model reports a code review's findings as
a typed list, `{level?, findings: [{file, line?, summary, short_summary?,
failure_scenario, category?, severity?, verdict?, outcome?}]}` (at most
32). It is read-only and asks no permission. The result is
`"N findings reported."` (`"No findings reported."`) with `data {count,
level, findings}`; an input that does not match the schema is Claude
Code's `InputValidationError`. Clients draw the call as Claude Code's
code review card: `● Code review(<level> · N findings)`, the findings
grouped by file.
