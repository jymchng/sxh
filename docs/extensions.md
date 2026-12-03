# Extensions: custom commands, skills, hooks, MCP servers, plugins

sxh can be extended with files on disk. The **daemon** discovers and runs
every extension, so all clients attached to a session see the same commands,
skills, hooks and MCP tools. The protocol side is in
[`protocol/extensions.md`](protocol/extensions.md).

| Extension | What it is | Where it lives |
|---|---|---|
| Custom command | A prompt template run as `/name args` | `commands/**/*.md` |
| Skill | Instructions the model loads on demand | `skills/<dir>/SKILL.md` |
| Hook | A shell command run at fixed points of a session | daemon config `hooks`, `.sxh/settings.json` |
| MCP server | External tools, prompts and resources | daemon config `mcp.servers`, `.mcp.json` |
| Plugin | A directory bundling all of the above | `plugins/<name>/plugin.json` |

## Scopes and trust

There are two scopes.

- **User scope**: the user extension directory, `$XDG_CONFIG_HOME/sxh`
  (normally `~/.config/sxh`; override with the config key
  `extensions.user_dir` or `SXH_EXTENSIONS_USER_DIR`), plus the `hooks` and
  `mcp.servers` keys of the daemon configuration. User-scope extensions
  always load.
- **Project scope**: files inside the session workspace (`.sxh/`, `.claude/`,
  `.mcp.json`). Project files can run code and steer the model, so they load
  **only when the workspace is trusted**. In an untrusted workspace project
  extensions are not loaded: they are absent from every list, their hooks
  do not run and their MCP servers do not start. (`extensions.preview`
  lists them, without running anything, so a trust dialog can show what
  trusting would load.)

Trust is decided by the daemon's workspace-trust module. **A daemon
without a trust module treats every workspace as untrusted**, and so does
a failing trust check: project extensions then never load.

On top of workspace trust:

- every **project MCP server** needs its own approval (`mcp.approve`) before
  it is started; the approval is stored per workspace and is bound to the
  server definition, so editing the command or URL asks again;
- every **plugin** (user or project) is inert until it is enabled
  (`plugin.enable`); enabling is bound to a digest of the plugin's files, so a
  plugin that changed on disk is switched off until it is enabled again.

A session started with extensions off (session config `extensions: off`, the
client flag `--bare`) loads **no** extension of either scope: no custom
commands, skills, hooks, MCP servers or plugins. `extensions.disabled: true`
in the daemon configuration does the same for every session.

When both scopes define the same name, the first of this order wins and the
others are reported as shadowed: `.sxh/` (project), `.claude/` (project),
user directory, plugins.

## Custom commands

A command is a Markdown file. Its name is its path below the `commands`
directory without `.md`; a subdirectory becomes a `dir:` prefix.

| File | Command |
|---|---|
| `.sxh/commands/review.md` | `/review` |
| `.sxh/commands/git/commit.md` | `/git:commit` |
| `.claude/commands/fix.md` | `/fix` (read for Claude Code compatibility) |
| `~/.config/sxh/commands/standup.md` | `/standup` |

The name shown in the command menu, the name completion inserts and the name
that runs are always the same string.

```markdown
---
description: Review a pull request
argument-hint: [pr-number] [focus]
allowed-tools: read_file, search_text, execute_shell
model: big-model
---
Review pull request $1 with a focus on $2.

Full request: $ARGUMENTS
```

Frontmatter keys (all optional):

| Key | Meaning |
|---|---|
| `description` | Shown in the command menu. Defaults to the first line of the body. |
| `argument-hint` | Shown after the name in the menu. |
| `allowed-tools` | Tool names the command wants; returned by `commands.render` so the client can pass them to the turn. A list or a comma-separated string. |
| `model` | Model to use for the turn; returned by `commands.render`. |

Substitutions in the body:

- `$ARGUMENTS` is replaced by everything typed after the command name;
- `$1` … `$9` are replaced by the positional arguments (quotes group words:
  `/fix "src/a b.go" fast` gives `$1` = `src/a b.go`); a missing argument
  becomes empty;
- when the body has no placeholder and arguments were given, they are
  appended as a final `ARGUMENTS: …` line.

**Shell expansion:** `` !`command` `` (at the start of a line or after a
space) and fenced blocks that open with `` ```! `` are replaced by the
command's output when you run the command or skill. Each command runs as a
shell tool call of your session, under its permission rules: if the rules do
not already allow it you get the usual approval prompt, and if you deny it
(or the command fails) the command or skill is not sent. Nothing runs
without passing those rules, and text you type as an argument is never
treated as an expansion. Clients that do not ask for it
(`commands.render` without `run_shell`) get the text as written and
`shell_expansion: true`.

## Skills

A skill is a directory with a `SKILL.md` file, plus any scripts or reference
files the instructions mention:

```
.sxh/skills/pdf/
├── SKILL.md
└── scripts/extract.py
```

```markdown
---
name: pdf-tools
description: Extract text and tables from PDF files. Use when the user gives a .pdf.
---
Run `python scripts/extract.py <file>` from this skill's directory …
```

Locations: `.sxh/skills/*/SKILL.md`, `.claude/skills/*/SKILL.md` (project),
`~/.config/sxh/skills/*/SKILL.md` (user), and plugin skills.

| Key | Meaning |
|---|---|
| `name` | Skill name (default: the directory name). No spaces, `:` or `/`. |
| `description` | When to use the skill. The model sees only this and the name until it loads the skill, so write it carefully. |
| `when_to_use` | Extra trigger text appended to the description. |
| `argument-hint` | Shown in the command menu. |
| `allowed-tools`, `model` | As for commands; returned by `commands.render`. |
| `effort` | Reasoning effort (`low`, `medium`, `high`, `xhigh`, `max`) while the skill is in use: the rest of the turn that loaded it, or the turn `/name` starts. |
| `context: fork` | Run the skill in a subagent; only its result comes back to the conversation. `agent` picks the subagent type (default `general-purpose`). |
| `paths` | Glob list (`src/**/*.ts`, `*.md`). The model is offered the skill only after it read or changed a matching file in this session; `/name` always works. |
| `disable-model-invocation: true` | Hide the skill from the model; only `/name` runs it. |
| `user-invocable: false` | Do not list the skill as a slash command. |

How a skill is used:

1. Every model call carries a short list of skill names and descriptions.
2. When a task matches, the model calls the `skill` tool with the name. The
   tool returns the body of `SKILL.md` and the skill's directory, and the
   session records `skill.loaded`.
3. A user can run a skill directly as `/name args`; the body is then the
   prompt (with the same `$ARGUMENTS` substitution as commands).

Skills are reloaded with `/reload-skills` (`extensions.reload`); the daemon
also rescans on its own within a few seconds of a change.

## Hooks

A hook is a handler the daemon runs at a fixed point: by default a shell
command, or one of Claude Code's other handler types (below). Hooks are
configured per event as a list of `{matcher, command, timeout}`.

User hooks, in the daemon configuration file:

```json
{
  "hooks": {
    "PreToolUse": [
      {"matcher": "execute_shell", "command": "~/.config/sxh/hooks/check-command.sh", "timeout": 5}
    ],
    "PostToolUse": [
      {"matcher": "write_file|edit_file", "command": "gofmt -l . >&2 || true"}
    ]
  }
}
```

Project hooks, in `<workspace>/.sxh/settings.json` under the `hooks` key
(trusted workspaces only), with the same shape. The Claude Code shape
`{"matcher": "...", "hooks": [{"type": "command", "command": "..."}]}` is
accepted too, with every Claude Code handler type (next section).

| Field | Meaning |
|---|---|
| `matcher` | Which tools the hook applies to: empty or `*` for all, `|` separates alternatives, each alternative is a glob (`mcp__*`, `write_file|edit_file`). For events without a tool the matcher is compared with the trigger (see the table below). |
| `command` | Run with `sh -c` in the workspace directory, with the daemon's environment plus `SXH_PROJECT_DIR`, `CLAUDE_PROJECT_DIR`, `SXH_HOOK_EVENT` and `SXH_SESSION_ID`. |
| `timeout` | Seconds (number) or a duration string (`"1500ms"`). Default 60 s (30 s for `prompt` hooks), maximum 10 min. On timeout the hook's whole process group is killed and the action **continues** (unless `onFailure` is `"block"`). |
| `type` | `command` (default), `http`, `prompt`, `agent` or `mcp_tool` (below). |
| `args` | Exec form of a command hook: `command` is an executable spawned directly with these arguments, no shell parses anything. |
| `shell` | `bash` runs the command with `bash -c`, `powershell` with `pwsh -Command` (default `sh -c`). |
| `if` | One permission-rule string (`"Bash(git *)"`, `"Edit(*.go)"`, sxh tool names work too): the hook runs only when the tool call matches it. Read on `PreToolUse`, `PostToolUse` and `PermissionRequest`; ignored elsewhere. |
| `onFailure` | `"continue"` (default) or `"block"` (any other value reads as `"block"`): with `"block"` a hook that fails (cannot start, times out, exits with a code other than 0 or 2, prints invalid JSON, a failed request or tool call, a model error) blocks the action like exit 2. Ignored for async hooks and on `Stop`, `SubagentStop` and `SessionStart`. |
| `async` | Command hooks only: the hook runs in the background and cannot block; its `additionalContext` or `systemMessage` reaches the model at the session's next turn. On other types the key is ignored, as in Claude Code. |
| `asyncRewake` | Implies `async`; when the hook exits 2 a turn starts with `Stop hook blocking error from command "<Event>[:<tool>]": <stderr>` (`rewakeMessage` replaces the prefix). |
| `statusMessage`, `once` | The activity-line text; `once` is accepted and ignored (Claude Code honours it in skill frontmatter only). |

### Handler types

| Type | Fields | What it does |
|---|---|---|
| `command` | `command`, `args`, `shell` | The shell command above. |
| `http` | `url`, `headers`, `allowedEnvVars` | POSTs the hook input as JSON (`Content-Type: application/json`) to `url`; redirects are not followed. Header values may use `$VAR`/`${VAR}` for the names listed in `allowedEnvVars` only (others become empty; CR/LF are removed). A 2xx answer with an empty body is a success; a JSON body is read like a command's stdout (`decision`, `hookSpecificOutput`, `additionalContext`, …). Another status, a non-JSON body (`HTTP hook must return JSON, but got non-JSON response body: …`) or a failed request is a non-blocking failure. |
| `prompt` | `prompt`, `model`, `continueOnBlock` | One model call on the session's provider (and `model`, when set) with Claude Code's evaluator system prompt. `$ARGUMENTS` in the prompt is replaced by the hook input JSON (appended when absent). The model answers `{"ok": bool, "reason": "…"}`: `ok: false` blocks with `[<prompt>]: <reason>` and, unless `continueOnBlock` is true, ends the turn (it is cancelled after the denial). On `Stop`/`SubagentStop` the conversation is sent too, `ok: false` keeps the session working (`Stop hook feedback:`) and `{"ok": false, "impossible": true}` lets it stop. An answer without that JSON is a failure. |
| `agent` | `prompt`, `model` | Runs a verifier subagent (a foreground child session, like the `task` tool, with the session's tools and permission rules) on the prompt; it ends with the same JSON. `ok: false` blocks with `Agent hook condition was not met: <reason>` (the turn goes on, as Claude Code treats agent hooks like `continueOnBlock`). Default timeout 60 s. |
| `mcp_tool` | `server`, `tool`, `input` | Calls `tool` on an MCP server the session can use (`server` is its name, or `plugin:<plugin>:<server>` for a plugin's server; an unapproved project server counts as not connected). String values of `input` interpolate `${path}` from the hook input (`"${tool_input.path}"`). The tool's text is read like a command's stdout; an error result or a failed call is a failure. |

`hooks.list` reports each hook's `type` (the `command` field then holds the
URL, the prompt or `server/tool`), `async`, `if` and `on_failure`.

### Events

| Event | When | Matcher subject | A blocking hook… |
|---|---|---|---|
| `PreToolUse` | Before a tool runs (before the permission check) | tool name | denies the call; the model receives the reason as the tool result |
| `PostToolUse` | After a tool ran | tool name | appends the reason to the tool result |
| `UserPromptSubmit` | When a turn starts, before the first model call: a typed prompt, and each automatic input (monitor event, background-process exit, agent completion, scheduled prompt) with `source` set to its trigger | — | fails the turn; the reason is shown to the user and is not sent to the model |
| `Stop` | When a turn ends | — | keeps the agent working: the reason is sent as the next input (`Stop hook feedback:`), whose `Stop` hooks get `stop_hook_active: true`; after 8 blocks in a row (`CLAUDE_CODE_STOP_HOOK_BLOCK_CAP`) the block is overridden |
| `SessionStart` | The first turn of a session (and the first turn after a daemon restart) | `startup` (`resume` after a restart) | cannot block |
| `Notification` | When the session needs the user (an approval is requested) | notification type | cannot block |
| `PreCompact` | Before conversation compaction | `manual` or `auto` | cannot block |
| `PermissionRequest` | When a permission prompt is raised | tool name | denies the request; `{"hookSpecificOutput": {"decision": {"behavior": "allow"}}}` approves it |

### Input and output

The hook receives one JSON object on stdin. Field names follow Claude Code:

```json
{
  "session_id": "sess_…", "turn_id": "turn_…", "cwd": "/path/to/workspace",
  "hook_event_name": "PreToolUse",
  "tool_name": "execute_shell", "tool_input": {"command": "rm -rf build"},
  "tool_use_id": "call_…"
}
```

`PostToolUse` adds `tool_response` (`{output, is_error}`), `UserPromptSubmit`
has `prompt`, `Stop` has `last_assistant_message`, `SessionStart` has
`source`, `Notification` has `message` and `notification_type`, `PreCompact`
has `trigger`.

Usage context (Claude Code's fields): `SessionStart` with source `resume`
adds `model`, `seconds_since_last_response`, `context_tokens` (the last
response's input + cache read + cache write + output tokens),
`prompt_cache_likely_expired` (more than 5 minutes since that response) and,
when the model has a price list with a cache-write price,
`estimated_cache_write_usd` (the cost of caching `context_tokens` again).
`Stop` adds `usage` when the provider reported the turn's usage:
`{input_tokens, output_tokens, cache_read_input_tokens,
cache_creation_input_tokens, requests}`, plus `cost_usd` when every call was
priced. Fields the daemon does not know are left out, never estimated.

The result is read from the exit code and, optionally, JSON on stdout.

| Result | Effect |
|---|---|
| exit `0` | Continue. Stdout may be a JSON object (below). |
| exit `2` | **Block.** Stderr is the reason. |
| any other exit code, a timeout, a command that cannot start | Continue; the failure is recorded in `hook.executed`. |

```json
{"decision": "block", "reason": "use the staging database", "additionalContext": "…"}
```

- `decision`: `"block"` or `"deny"` blocks like exit 2 with `reason`;
  `"allow"`/`"approve"` is recorded but **never bypasses the permission
  system**: a hook can only make a call stricter. The exception is
  `PermissionRequest`, which runs only when the user would be asked:
  `{"hookSpecificOutput": {"hookEventName": "PermissionRequest",
  "decision": {"behavior": "allow"}}}` answers the prompt for the user
  (`"deny"` with `"message"` refuses it).
- `additionalContext`: text added for the model (to the tool result for tool
  events, to the system prompt of the turn for `UserPromptSubmit` and
  `SessionStart`). For those two events plain non-JSON stdout is treated as
  additional context.
- The Claude Code form `{"hookSpecificOutput": {"permissionDecision":
  "deny", "permissionDecisionReason": "…"}}` and `{"continue": false,
  "stopReason": "…"}` are understood.

Example: refuse `rm -rf` in shell commands.

```sh
#!/bin/sh
# ~/.config/sxh/hooks/check-command.sh
cmd=$(jq -r '.tool_input.command // ""')
case "$cmd" in
  *"rm -rf"*) echo "rm -rf is not allowed in this project" >&2; exit 2 ;;
esac
exit 0
```

Every hook run is recorded in the session as a durable `hook.executed` event
(event, matcher, command, exit code, whether it blocked, duration, message),
so every client shows the same thing. `/hooks` lists the configured hooks
with their scope and source file; the list is read-only (edit the file).

Hooks run with the daemon user's rights. Only trust a workspace whose
`.sxh/settings.json` you have read.

## MCP servers

sxh is an MCP client for **stdio**, **streamable HTTP** and legacy
**HTTP+SSE** servers, with OAuth sign-in for remote servers.

User servers, in the daemon configuration:

```json
{
  "mcp": {
    "servers": {
      "github": {"command": "github-mcp-server", "args": ["stdio"], "env": {"GITHUB_TOKEN": "${GITHUB_TOKEN}"}},
      "docs":   {"url": "https://mcp.example.com/mcp", "headers": {"Authorization": "Bearer ${DOCS_TOKEN}"}}
    },
    "startup_timeout": "15s",
    "call_timeout": "120s"
  }
}
```

Project servers, in `<workspace>/.mcp.json`:

```json
{"mcpServers": {"db": {"command": "./tools/db-mcp", "args": ["--readonly"], "cwd": "."}}}
```

| Field | Meaning |
|---|---|
| `command`, `args`, `env`, `cwd` | A stdio server process. `cwd` defaults to the workspace; a relative `cwd` is relative to it. The process gets the daemon's environment plus `env`, `SXH_PROJECT_DIR` and `CLAUDE_PROJECT_DIR`. |
| `url`, `headers` | A remote endpoint (streamable HTTP unless `type` is `sse`). |
| `type` | Optional: `stdio`, `http` or `sse` (the legacy HTTP+SSE transport: `url` is the event stream; the endpoint it names must be on the same origin). |
| `oauth` | Optional, remote servers: `{"clientId": "...", "callbackPort": 8080, "scope": "..."}` for a server that does not support dynamic client registration or needs a fixed redirect port. |
| `disabled` | `true` keeps the server defined but never started. |

Local servers (Claude Code's `local` scope) are yours alone, for one
project, and stay out of the repository: `mcp-local.json` in the user
extension directory (`~/.config/sxh/`), shaped like Claude Code's
`~/.claude.json`:

```json
{"projects": {"/home/me/src/app": {"mcpServers": {"scratch": {"command": "scratch-mcp"}}}}}
```

They need no approval and shadow project and user servers of the same name.

`${VAR}` and `${VAR:-default}` in `command`, `args`, `env`, `cwd`, `url` and
`headers` are replaced from the daemon's environment. Server names use
letters, digits, `-` and `_`.

Behaviour:

- **Approval.** A project server is not started until someone with the
  approver role decides (`mcp.approve`): use this server, use this and all
  future servers of this project, or do not use it. Until then the session
  shows `mcp.server_approval_required`. The decision is stored per workspace.
  If the server's definition changes, it is asked again.
- **Lazy start, restart.** A server starts when a session of its workspace
  first needs it. If it fails or exits it is retried with exponential backoff
  (1 s doubling to 60 s, five automatic attempts, then on next use).
  `mcp.restart` reconnects immediately. `mcp.status_changed` reports every
  change.
- **OAuth.** A remote server that answers HTTP 401 is shown as *needs
  authentication* and is not retried on its own. Choose **Authenticate** in
  `/mcp` (or run `/mcp auth <server>`): sxh-daemon discovers the
  authorization server, registers itself, and opens the sign-in page; the
  browser comes back to `http://localhost:<port>/callback` on the daemon's
  machine. If the browser runs elsewhere, paste the URL it was sent to with
  `/mcp auth <server> <url>`. The grant is kept in the daemon's data
  directory (`mcp-oauth.json`, readable only by you) and refreshed when it
  expires; **Clear authentication** forgets it.
- **Tools** are named `mcp__<server>__<tool>` and have the `network` effect,
  so permission rules can target them: `mcp__github__*`, `mcp__*`.
  Server-provided hints such as "read only" are shown but never trusted:
  whether a call asks for approval depends only on the daemon's permission
  policy for network tools and your rules. If your policy allows tools by
  default (`permissions.default_effect: allow`), add
  `{"tools": ["mcp__*"], "effect": "ask"}` to be asked for every MCP call.
- **Prompts** are slash commands named `mcp__<server>__<prompt>`: the same
  string in the menu, in completion and when run. Arguments are positional,
  in the order the server declares them.
- **Resources** can be mentioned as `@<server>:<uri>`; clients list them with
  `mcp.resources` and read them with `mcp.read_resource`.

- **Elicitation.** A server can ask you for input while its tool runs: the
  TUI shows Claude Code's dialog (*MCP server “name” requests your input*)
  with the server's form; **Accept** sends the form, **Decline** refuses,
  `Esc` cancels.
- **Many tools.** When the MCP tool definitions would take 10% or more of
  the model's context window, they are deferred: the model sees their names
  and loads the ones it needs with the `ToolSearch` tool
  (`"tool_search": "auto"`; `"auto:N"`, `"true"` or `"false"` to change
  it).
- **Long calls.** A call still running after 2 minutes moves to the
  background as an MCP task; the turn goes on and the result arrives as an
  automatic message when the call ends. The model stops one with
  `mcp_task_stop` (`"auto_background": "5m"` or `"off"`;
  `"background_timeout"` bounds a backgrounded call, default 30 min).
- **Channels.** A server that pushes channel messages (chat bridges,
  alerts; Claude Code's `--channels`) is heard only when listed:
  `"channels": ["chat"]`. Each message reaches the workspace's sessions as
  `<channel source="chat" …>…</channel>`.

Not supported: sampling and roots (server requests for them are answered
with "method not supported"), URL-mode elicitation, answering permission
prompts from a channel, OAuth client secrets, and the WebSocket
transport.

## Plugins

A plugin is a directory with a `plugin.json` manifest:

```
~/.config/sxh/plugins/toolkit/
├── plugin.json
├── commands/deploy.md          → /toolkit:deploy
├── skills/review/SKILL.md      → skill toolkit:review
├── agents/helper.md            → agent toolkit:helper
├── hooks/hooks.json
├── .mcp.json                   → MCP server plugin_toolkit_<name>
├── output-styles/terse.md      → output style toolkit:terse
├── themes/night.json           → theme toolkit:night
└── monitors/monitors.json      → background monitors toolkit:<name>
```

```json
{
  "name": "toolkit",
  "version": "1.2.0",
  "description": "Deployment helpers",
  "hosts": ["api.example.com", "*.internal.example"]
}
```

| Key | Meaning |
|---|---|
| `name` | Required. Lowercase letters, digits, `-`, `_`. Must equal the directory name. |
| `version`, `description` | Shown in the plugin list. |
| `commands`, `skills`, `agents`, `outputStyles`, `themes` | Optional path or list of paths (relative, inside the plugin) replacing the default directories `commands/`, `skills/`, `agents/`, `output-styles/`, `themes/`. |
| `hooks` | Optional path to a hooks file or an inline hooks object. Default `hooks/hooks.json`. |
| `mcpServers` | Optional path to a server file or an inline server map. Default `.mcp.json`. |
| `monitors` | Optional path to a monitors file or an inline array. Default `monitors/monitors.json`. |
| `hosts` | Network hosts the plugin contacts. `plugin.validate` flags every other host it finds. |

Locations: `~/.config/sxh/plugins/<name>/` (user) and
`<workspace>/.sxh/plugins/<name>/` (project, trusted workspaces only). A
manifest at `.claude-plugin/plugin.json` is accepted.

`${SXH_PLUGIN_ROOT}` (or `${CLAUDE_PLUGIN_ROOT}`) in hook commands, monitor
commands and MCP server definitions is replaced by the plugin directory. Paths that leave the
plugin directory (absolute, `..`, symlinks to outside) are rejected.

Components are namespaced with the plugin name: `/toolkit:deploy`, skill
`toolkit:review`. MCP servers are named `plugin_<plugin>_<server>` because
tool names cannot contain `:`; their tools are
`mcp__plugin_toolkit_db__<tool>`.

### Plugin monitors

`monitors/monitors.json` (Claude Code's format) declares background watches
the daemon starts for every session that uses the plugin:

```json
[
  {"name": "errors", "command": "tail -F ${CLAUDE_PLUGIN_ROOT}/../app.log | grep --line-buffered ERROR",
   "description": "app errors"},
  {"name": "deploys", "command": "./scripts/watch-deploys.sh", "description": "deploy status",
   "when": "on-skill-invoke:deploy"}
]
```

| Key | Meaning |
|---|---|
| `name` | Required, unique in the plugin. A monitor is not started again while one with its name is active in the session. |
| `command` | Required. Runs with the user's shell in the session's workspace, with `SXH_PLUGIN_ROOT`, `CLAUDE_PLUGIN_ROOT`, `SXH_PROJECT_DIR` and `CLAUDE_PROJECT_DIR` set. |
| `description` | Required. Shown in the tasks dialog and in the agent's events. |
| `when` | `always` (default): starts with the session's first turn in this daemon run and again on `extensions.reload` (`/reload-plugins`). `on-skill-invoke:<skill>`: starts the first time the plugin's skill is used (skill tool or `/plugin:skill`). |

A plugin monitor is an ordinary monitor (`monitor.*` events, tasks dialog,
`x` to stop, stdout lines delivered to the agent) without a deadline: it runs
until its command exits or it is stopped. It needs no permission prompt;
enabling the plugin after reviewing `plugin.validate` (which lists every
monitor command under executables) is the consent.

### Enabling a plugin

Plugins are **off until enabled**, per scope (`plugin.enable`, which needs an admin connection).
Before enabling, review what `plugin.validate` (or `plugin.list`) reports:
every component of every kind, everything that would execute with your
user's rights (hook commands, stdio MCP servers, executable files) and every
network host, with the undeclared ones flagged.

The same report is available without a daemon from the command line:

```
sxh plugin validate [--json] <plugin directory | path to plugin.json>
```

It prints `Provides:` (every component, as `<manifest key>: <name>`),
`Runs (with your user's rights):`, `Hosts:` with `Hosts not declared:`, the
errors and warnings, and `✔ Validation passed` (exit 0, also "with
warnings") or `✘ Validation failed` (exit 1). `--json` prints the
`plugin.validate` report.

- Enabling records the digest of the plugin's files. If any file changes,
  the plugin stops loading (`status: "changed"`) until it is enabled again.
- A plugin never changes permission rules; its tools go through the same
  permission policy as every other tool.
- Plugin MCP servers start lazily like any other server once the plugin is
  enabled (project plugin servers need no extra per-server approval:
  enabling the plugin after reviewing the listing is the approval).
- `plugin.disable` switches every component off at the next model call.

There is **no installation from the network** and no marketplace: copy or
clone a plugin into the plugins directory yourself. Installing code from a
registry needs a trust design (signing, pinning, review of updates) that sxh
does not have yet.

Which components are used today: commands (also offered to the model
through the skill tool, unless `disable-model-invocation: true`), skills,
hooks, MCP servers, agents (`<plugin>:<name>` for the task tool; a plugin
agent cannot set its permission mode) and output styles
(`<plugin>:<name>`). Themes are listed but not loaded; LSP servers and
monitors are not supported.
