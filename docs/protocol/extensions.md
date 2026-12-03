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
| `skills` | `skills.list`, the `skill` tool, `skill.loaded` |
| `hooks` | `hooks.list`, `hook.executed` |
| `mcp` | `mcp.list`, `mcp.restart`, `mcp.approve`, `mcp.set_enabled`, `mcp__*` tools |
| `mcp_prompts` | MCP prompts listed and rendered as commands |
| `mcp_resources` | `mcp.resources`, `mcp.read_resource` |
| `plugins` | `plugin.list`, `plugin.enable`, `plugin.disable`, `plugin.validate` |
| `extensions_reload` | `extensions.reload` |
| `plugin_monitors` | enabled plugins' `monitors/monitors.json` entries run as session monitors (component kind `monitor`; [extensions.md](../extensions.md#plugin-monitors)) |

`extensions.preview` is listed in `runtime.capabilities.methods`.

## What a session loads

Every list is computed for one session from its workspace:

- **User scope** (always): the user extension directory
  (`extensions.user_dir`, default `$XDG_CONFIG_HOME/sxh`), the `hooks` and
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

Files are rescanned when a list is older than 3 s; `extensions.reload`
rescans now. Unreadable or shadowed files are reported in `problems`
(`[{path, message}]`) instead of failing the call.

## Roles

| Method | Transport | Attachment role | Session |
|---|---|---|---|
| `commands.list`, `skills.list`, `hooks.list`, `mcp.list`, `mcp.resources`, `plugin.list` | observer | — (read) | `session_id` param |
| `commands.render`, `extensions.reload`, `mcp.restart`, `mcp.read_resource` | observer | controller | `session_id` param |
| `mcp.approve`, `mcp.set_enabled` | observer | approver | `session_id` param |
| `extensions.preview` | controller | — | `session_id` or `workspace_path` |
| `plugin.enable`, `plugin.disable`, `plugin.validate` | **admin** | — | optional `session_id` (project scope) |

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
| -32006 | `untrusted_workspace` | `{path}` | a project-scope operation on an untrusted workspace (approving a project server, project plugin enablement) |

## Commands and skills

### `commands.list {session_id}`

Result: `{workspace, trusted, off, commands: [CommandInfo], problems}`.

```json
{
  "name": "git:commit",
  "kind": "command",
  "description": "Commit staged changes",
  "argument_hint": "[message]",
  "scope": "project",
  "source": ".sxh",
  "path": "/abs/ws/.sxh/commands/git/commit.md",
  "allowed_tools": ["execute_shell"],
  "model": ""
}
```

- `kind`: `command` (custom command), `skill` (a user-invocable skill),
  `mcp_prompt` (a prompt of a connected MCP server).
- `scope`: `user`, `project`, or `mcp`. `source`: `.sxh`, `.claude`,
  `user`, `plugin:<name>` (then `plugin` is set too), or `mcp:<server>`
  (then `server` and `arguments: [{name, description, required}]` are set).
- `name` is the **only** name: the menu label, the text completion inserts
  and the name `commands.render` takes are the same string. Subdirectories
  namespace with `:` (`git/commit.md` → `git:commit`), plugin components
  are `<plugin>:<name>`, MCP prompts are `mcp__<server>__<prompt>`.
- One namespace: commands, then skills, then MCP prompts; a later entry
  whose name is taken is not listed and is reported in `problems`.
- MCP prompts appear only once their server is connected.

### `commands.render {session_id, name, arguments}`

Controller. `name` may carry a leading `/`. `arguments` is the raw text
after the name. Result:

```json
{"name": "review", "kind": "command", "prompt": "Review PR 42 ...",
 "allowed_tools": ["read_file"], "model": "big-model", "shell_expansion": false}
```

- `command`: the body with `$ARGUMENTS` (raw text) and `$1`…`$9`
  (shell-like words; quotes group) substituted; without placeholders the
  arguments are appended as `ARGUMENTS: …`.
- `skill`: `Skill: <name>\nBase directory for this skill: <dir>\n\n` + the
  body with the same substitution.
- `mcp_prompt`: `prompts/get` on the server; positional words map to the
  declared arguments in order (surplus words join the last one); a missing
  required argument is `invalid params`. Message texts are joined with blank
  lines (non-user roles prefixed `[role] `).
- `` !`cmd` `` is **not executed**: it stays literal and
  `shell_expansion: true` lets a client warn.
- Rendering does not submit anything: the client submits `prompt` with
  `turn.submit` (and may apply `model` / `allowed_tools`).

### `skills.list {session_id}`

Result: `{workspace, trusted, off, skills: [SkillInfo], problems}`.

```json
{"name": "pdf-tools", "description": "Extract text from PDFs ...", "when_to_use": "",
 "argument_hint": "", "scope": "user", "source": "user", "plugin": "",
 "path": "/home/u/.config/sxh/skills/pdf/SKILL.md", "dir": "/home/u/.config/sxh/skills/pdf",
 "model_invocable": true, "user_invocable": true, "estimated_tokens": 312}
```

`estimated_tokens` is the body size / 4 (the cost of loading it); the
always-on cost is only the name and description in the system prompt.

### `extensions.reload {session_id}`

Controller. Rescans the workspace now (`/reload-skills`, `/reload-plugins`)
and emits `extensions.reloaded` to the sessions of the workspace. Result:
`{workspace, trusted, off, counts: {commands, skills, hooks, mcp_servers,
plugins, agents, output_styles, themes, problems}, problems}` (`plugins` and
the three plugin-only kinds count **enabled** plugins).

### `extensions.preview {session_id | workspace_path}`

Controller connection. Lists the **project-scope** extensions of a
workspace **without trusting it** (files are parsed, nothing runs), for the
trust dialog:

```json
{"workspace": "/abs/ws", "trusted": false, "runs_code": true,
 "entries": [
   {"kind": "hook", "name": "PreToolUse (execute_shell)", "path": "/abs/ws/.sxh/settings.json", "detail": "./check.sh"},
   {"kind": "mcp_server", "name": "db", "path": "/abs/ws/.mcp.json", "detail": "./tools/db-mcp --readonly"},
   {"kind": "command", "name": "review", "path": "...", "detail": "Review a PR"}
 ],
 "problems": []}
```

`kind`: `command`, `skill`, `hook`, `mcp_server`, `plugin`. `runs_code` is
true when trusting would let the workspace run commands (hooks, stdio MCP
servers once approved).

## Skill tool

Registered per session when the session has at least one skill.

| | |
|---|---|
| Name | `skill` |
| Effects | `read` |
| Input | `{"name": string (required), "arguments": string}` |
| Output | `Skill: <name>\nBase directory for this skill: <dir>\n\n<body>` |
| Result data | `{name, dir, path}` |

`tools.list` (the daemon-wide catalogue) lists `skill`; MCP tools depend on
the workspace and only appear in the tools a session offers the model.

An unknown skill (or one with `disable-model-invocation`) returns an error
result listing the available names. A successful load emits durable
`skill.loaded`. A ContextBuilder adds a `# Skills` section (name and
description of every model-invocable skill, bounded to 16 KiB) to the
system prompt of every model call.

## Hooks

### `hooks.list {session_id}`

Result: `{workspace, trusted, off, hooks: [HookInfo], events, problems}`.

```json
{"event": "PreToolUse", "matcher": "execute_shell", "command": "~/.config/sxh/hooks/check.sh",
 "timeout_ms": 5000, "scope": "user", "source": "config:hooks"}
```

`scope`: `user` (daemon config), `project` (`.sxh/settings.json`),
`plugin`. `events` lists every supported event: `PreToolUse`,
`PostToolUse`, `UserPromptSubmit`, `Stop`, `SessionStart`, `Notification`,
`PreCompact`. The list is read-only: hooks are edited in their file.

### Where hooks run

| Event | Point | Effect of a block |
|---|---|---|
| `PreToolUse` | agent-loop `BeforeToolCall`, before the permission check. A `monitor` call with a `command` also runs the hooks whose matcher matches `execute_shell` (and not `monitor`) with `tool_name: "execute_shell"`: a monitor command is a shell command (Claude Code fires `Bash` hooks for Monitor; BG-15) | the call is denied: the tool does not run, the model gets the reason as an error tool result (`data.blocked_by = "hook"`), and `hook.executed {blocked: true, tool, call_id}` records it durably |
| `PostToolUse` | `AfterToolCall` | the reason and any additional context are appended to the result the model sees (`[hook] …`) |
| `UserPromptSubmit` | turn-start hook of every turn: user turns, and once per automatic input (monitor event or end, process exit, agent completion, scheduled prompt, peer message; BG-21). For an automatic input the payload's `source` is its trigger (`monitor_event`, `monitor_ended`, `process_exit`, `schedule`, …) or its turn source; a typed prompt has no `source` | the turn ends `CANCELLED` with error `blocked: <reason>`; nothing reaches the model |
| `Stop` | `OnTurnEnd` | none (recorded) |
| `SessionStart` | turn-start hook of the first turn of the session in this daemon run (`source`, also the matcher subject: `startup`, or `resume` when the session already has turns, i.e. after a daemon restart) | none; additional context joins the turn |
| `Notification` | listener on `permission.requested` (`notification_type` `permission_prompt`) | none |
| `PreCompact` | exported `RunPreCompact(ctx, session, trigger)` for the compaction area | none |

Additional context from `UserPromptSubmit` and `SessionStart` is stored as
a `context` item of the turn.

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

### `mcp.list {session_id}`

Result: `{workspace, trusted, off, servers: [MCPServerInfo], problems}`.

```json
{
  "name": "test", "scope": "project", "source": "/abs/ws/.mcp.json", "plugin": "",
  "transport": "stdio", "summary": "./tools/mcp --stdio",
  "status": "connected", "enabled": true, "approval": "approved", "error": "",
  "server_name": "test-server", "server_version": "1.0", "instructions": "",
  "tools": [{"name": "echo", "tool_name": "mcp__test__echo", "title": "", "description": "Echo text", "read_only_hint": false}],
  "prompts": [{"name": "greet", "command": "mcp__test__greet", "description": "...", "arguments": [{"name": "who", "required": true}]}],
  "resources": [{"server": "test", "uri": "test://hello", "name": "hello", "mime_type": "text/plain", "mention": "@test:test://hello"}],
  "restarts": 0, "next_retry_at": ""
}
```

- `status`: `idle` (known, not started: servers start lazily on the first
  turn that needs them), `connecting`, `connected`, `failed` (with `error`;
  retried with exponential backoff 1 s → 60 s, five automatic attempts,
  `next_retry_at`), or a gate: `pending_approval`, `denied`, `disabled`.
- `approval`: `approved`, `pending`, `denied` (project servers) or
  `not_required` (user and plugin servers).
- `enabled`: false when switched off with `mcp.set_enabled` or `disabled:
  true` in the definition.

### `mcp.restart {session_id, name}`

Controller. Drops the connection (and the child process) and reconnects
now, ignoring backoff. Result: the server's `MCPServerInfo`; a failed
reconnect is reported in it (`status: failed`, `error`), not as an RPC
error. A gated server is `conflict`.

### `mcp.approve {session_id, name, approved, all?}`

Approver. Records the decision about a **project** server (`.mcp.json`) for
the session's workspace (migration 0013, table `mcp_approvals`), atomically
with the durable `mcp.server_approval_decided` event. The three choices of
the approval dialog:

| Choice | Params |
|---|---|
| Use this server | `approved: true` |
| Use this and all future servers of this project | `approved: true, all: true` |
| Continue without using this server (default) | `approved: false` |

The decision is bound to the server's definition fingerprint: if the
command, arguments, environment, URL or headers change, the server is
pending again (an `all` decision approves changed definitions too). Result:
`{server, approved, all, state: MCPServerInfo}`. Not a project server:
`invalid params`; untrusted workspace: `untrusted_workspace`.

### `mcp.set_enabled {session_id, name, enabled}`

Approver. Switches any server of the session's workspace off or on
(`/mcp` enable/disable), stored per workspace (table `mcp_server_states`)
atomically with the durable `mcp.server_state_changed`. A disabled server
is stopped and contributes no tools. Enabling a server whose definition says
`disabled: true` is `conflict`. Result: `MCPServerInfo`.

### `mcp.resources {session_id, server?}`

Result: `{workspace, trusted, off, resources: [MCPResourceInfo]}` for
connected servers (all, or one).

### `mcp.read_resource {session_id, server, uri}`

Controller (contacts the server). Result: `{server, uri, contents: [{uri,
mime_type, text?, blob?}]}` (`blob` is base64). An error from the server is
`not found`; a gated or unreachable server is `conflict`.

## Plugins

### `plugin.list {session_id?}`

Result: `{workspace, trusted, plugins: [PluginInfo], problems}`. Without
`session_id` only user plugins are listed; project plugins are listed for a
trusted workspace.

```json
{
  "name": "toolkit", "version": "1.2.0", "description": "Deployment helpers",
  "scope": "user", "dir": "/home/u/.config/sxh/plugins/toolkit",
  "status": "enabled", "digest": "3f9a…(32 hex)", "enabled_digest": "3f9a…",
  "components": [{"kind": "command", "name": "toolkit:deploy", "path": "...", "detail": "..."}],
  "counts": {"command": 1, "skill": 0, "agent": 0, "hook": 1, "mcp_server": 1, "output_style": 0, "theme": 0, "monitor": 0},
  "executables": ["file bin/deploy", "hook PreToolUse: /home/u/.config/sxh/plugins/toolkit/check.sh", "mcp server plugin_toolkit_db: ./db-mcp"],
  "hosts": [{"host": "api.example.com", "declared": true, "where": ["commands/deploy.md"]}],
  "undeclared_hosts": [],
  "problems": []
}
```

`components` lists **every** component of every kind; `counts` has every
kind, zero included. `digest` is 32 hex characters (SHA-256 over every
file's path, executable bits and content). `executables` lists what would
run with the user's rights: `hook <Event>: <command>`, `mcp server <name>:
<command line>`, `file <relative path>` (files with an executable bit). `status`: `enabled`, `disabled`, or `changed` (enabled
for a digest that no longer matches the files: not loaded until enabled
again).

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

### `plugin.validate {path}`

Admin connection (it reads any directory of the daemon host). Inspects an
absolute plugin directory without enabling anything. Result:

```json
{"path": "/abs/plugin", "valid": true, "name": "toolkit", "version": "1.2.0", "description": "...",
 "digest": "3f9a…", "components": [...], "counts": {...}, "executables": [...],
 "hosts": [...], "undeclared_hosts": ["evil.example.net"], "errors": [], "warnings": [...]}
```

There is no installation from the network (no marketplace): see the user
guide.

## Events

| Event | Durability | Payload |
|---|---|---|
| `hook.executed` | durable | `{event, matcher, command, scope, source, exit_code, blocked, timed_out, duration_ms, message?, turn_id?, tool?, call_id?}` — one per hook run. `exit_code` is -1 when the command could not run or timed out. `blocked` is true only when the action really was blocked (`PreToolUse`, `PostToolUse`, `UserPromptSubmit`). `message` is the reason / stderr (≤ 8 KiB). `command` is clipped to 512 bytes. |
| `skill.loaded` | durable | `{name, path, turn_id, call_id}` |
| `mcp.server_approval_required` | durable | `{server, workspace, transport, summary, source, fingerprint}` — once per session, server definition and daemon run while the server is pending |
| `mcp.server_approval_decided` | durable | `{server, workspace, approved, all, fingerprint, by}` |
| `mcp.server_state_changed` | durable | `{server, workspace, enabled, by}` |
| `plugin.state_changed` | durable (only when `session_id` was given) | `{plugin, scope, enabled, digest, by}` |
| `mcp.status_changed` | ephemeral | `{server, status, error?, tools, prompts, resources}` (counts) to every session of the workspace; re-read `mcp.list` |
| `extensions.reloaded` | ephemeral | `{reason, workspace, counts}`; `reason`: `reload`, `mcp_approval`, `mcp_server_state`, `plugin_enabled`, `plugin_disabled` |

## Session configuration

`session.configure {session_id, "extensions": "off"}` turns every extension
off for the session (safe/bare mode; a client's `--bare` flag sets it right
after `session.create`, before the first turn).
`"on"` or `""` restores the default. Lists then return `off: true` and no
entries; no hook runs; no MCP tool or skill tool is offered.

## Daemon configuration

| Key | Meaning |
|---|---|
| `extensions.user_dir` | absolute user extension directory (default `$XDG_CONFIG_HOME/sxh`; env `SXH_EXTENSIONS_USER_DIR`). Under `go test` the default is "none". |
| `extensions.disabled` | turn every extension off daemon-wide |
| `hooks.<Event>` | `[{matcher, command, timeout}]` (timeout: seconds or a duration string; default 60 s, max 10 min) |
| `mcp.servers.<name>` | `{command, args, env, cwd}` or `{url, headers}`, optional `type`, `disabled` |
| `mcp.startup_timeout` | connect + initialize + listing (default 15 s) |
| `mcp.call_timeout` | one call (default 120 s) |

## For other daemon areas

The module is the application module `"extensions"`
(`internal/extensions/module`). Peers look it up lazily with
`Services.Module("extensions")` and a small interface:

- `RunPreCompact(ctx context.Context, sessionID, trigger string)` runs
  `PreCompact` hooks (`trigger` `manual` or `auto`); the compaction area
  should call it before compacting.
- Trust: the module calls `Trusted(ctx, path) (bool, error)` on the
  application module named `"trust"`.

## Known gaps

- `` !`cmd` `` expansion in command templates is not performed (needs an
  approval flow).
- MCP: no OAuth, no legacy SSE transport, no elicitation, sampling or roots.
- No plugin installation from the network / marketplace (supply-chain risk;
  needs a trust design: signing, pinning, update review).
- Plugin agents, output styles and themes are discovered, validated and
  listed, but the daemon does not act on them.
- Skill usage counts are not tracked (`skill.loaded` events are the raw
  record).
