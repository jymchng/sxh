# Extensions: custom commands, skills, hooks, MCP servers, plugins

sxh can be extended with files on disk. The **daemon** discovers and runs
every extension, so all clients attached to a session see the same commands,
skills, hooks and MCP tools. The protocol side is in
[`protocol/extensions.md`](protocol/extensions.md).

| Extension | What it is | Where it lives |
|---|---|---|
| Custom command | A prompt template run as `/name args` | `commands/**/*.md` |
| Skill | Instructions the model loads on demand | `skills/<dir>/SKILL.md` |
| Hook | A shell command run at fixed points of a session | the `hooks` key of a settings file (`~/.sxh/settings.json`, `.sxh/settings.json`, …) |
| MCP server | External tools, prompts and resources | `~/.sxh.json`, `.mcp.json`, `sxh mcp add` ([Adding a server](#adding-a-server)) |
| Plugin | A directory bundling all of the above | `plugins/<name>/plugin.json` |

## Scopes and trust

There are two scopes.

- **User scope**: the user extension directory, `~/.sxh`
  (`$SXH_CONFIG_DIR` when that is set; override with the setting
  `daemon.extensions.userDir` or `SXH_EXTENSIONS_USER_DIR`), plus the `hooks` of the
  settings and the MCP servers of `~/.sxh.json`. User-scope extensions
  always load. Older versions used the XDG configuration directory; its
  content is moved into `~/.sxh` automatically
  ([details](cc-parity/claude-storage.md)).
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
  it is started; the approval names the server and is stored in the
  project's local settings (`enabledMcpjsonServers`), as in Claude Code;
- every **plugin** is inert until it is enabled. A folder plugin (in
  `~/.sxh/plugins/` or `.sxh/plugins/`) is enabled with `plugin.enable`,
  bound to a digest of its files, so a plugin that changed on disk is
  switched off until it is enabled again. A plugin installed from a
  marketplace is switched by the `enabledPlugins` setting (managed, local,
  project and user files; `sxh plugin enable|disable`). A plugin that
  your own user settings turn on and that is not installed on this
  computer (settings copied from another machine) is downloaded in the
  background when the first session of a trusted folder starts, from the
  marketplace your user settings or the managed settings name, and loads
  without a restart. A project's `enabledPlugins` entry downloads
  nothing, nor does a marketplace that only a project declares; the
  managed `blockedMarketplaces` and `strictKnownMarketplaces` rules
  apply, and nothing is fetched while
  `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` is set. A plugin in a
  skills folder (`<skills dir>/<name>/.claude-plugin/plugin.json`, loaded
  as `<name>@skills-dir`) is on unless disabled.

A session started with `--bare` loads no installed plugin and no hook,
and keeps skills and commands out of the lists (they still run as
`/name`); only the MCP servers of `--mcp-config` connect. `--safe-mode`
loads none of the user's or the project's customizations.
`daemon.extensions.disabled: true` turns extensions off for every
session.

When two skills or commands have the same name, the first of this order
wins and the others are reported as shadowed: the managed skills folder,
the user's (`~/.sxh/`), then the project's (`.sxh/` and `.claude/`, from
the workspace up to the root of its repository, or outside a repository up
to the home folder, never the home folder itself; then, in a linked git
worktree whose root has no such folder of its own, the main checkout's, as
Claude Code). Project agents come from the same folders. Plugin components are
namespaced (`<plugin>:<name>`), so they never collide.

## Custom commands

A command is a Markdown file. Its name is its path below the `commands`
directory without `.md`; a subdirectory becomes a `dir:` prefix.

| File | Command |
|---|---|
| `.sxh/commands/review.md` | `/review` |
| `.sxh/commands/git/commit.md` | `/git:commit` |
| `.claude/commands/fix.md` | `/fix` (read for Claude Code compatibility) |
| `~/.sxh/commands/standup.md` | `/standup` |

The name shown in the command menu, the name completion inserts and the name
that runs are always the same string.

```markdown
---
description: Review a pull request
argument-hint: [pr-number] [focus]
allowed-tools: Read, Grep, Bash
model: big-model
---
Review pull request $0 with a focus on $1.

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
- `$ARGUMENTS[N]`, or `$N` for short, is the N-th argument **counted from
  0**, as in Claude Code (quotes group words: `/fix "src/a b.go" fast`
  gives `$0` = `src/a b.go` and `$1` = `fast`); a placeholder without its
  argument stays as written;
- when the body has no placeholder and arguments were given, they are
  appended as a final `ARGUMENTS: …` line.

**Shell expansion:** `` !`command` `` (at the start of a line or after a
space) and fenced blocks that open with `` ```! `` are replaced by the
command's output when you run the command or skill. Each command runs as a
shell tool call of your session, under its permission rules plus the
skill's `allowed-tools`, and never prompts: a command the rules do not
allow fails ("Shell command permission check failed for pattern …"), and
a failing command stops the command or skill from being sent.
`PreSkillShellCommand` hooks can block an expansion. Nothing runs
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

Locations:

- `~/.sxh/skills/*/SKILL.md` (user);
- `.sxh/skills/*/SKILL.md` and `.claude/skills/*/SKILL.md` (project), in
  the workspace and every folder above it up to the repository root
  (outside a repository up to the home folder, excluded), the main
  checkout's in a git worktree without its own, and in nested folders once
  a file below them is read or edited;
- the skills folders of `--add-dir` directories;
- the managed folder `<managed settings dir>/.claude/skills` (Claude
  Code's policy skills);
- plugin skills, and `<skills dir>/<name>/.claude-plugin/plugin.json`,
  loaded as the plugin `<name>@skills-dir`.

The name `anthropic-skills` is reserved.

| Key | Meaning |
|---|---|
| `name` | Skill name (default: the directory name). No spaces, `:` or `/`. |
| `description` | When to use the skill. The model sees only this and the name until it loads the skill, so write it carefully. |
| `when_to_use` | Extra trigger text appended to the description. |
| `argument-hint` | Shown in the command menu. |
| `allowed-tools`, `model` | As for commands; returned by `commands.render`. |
| `effort` | Reasoning effort (`low`, `medium`, `high`, `xhigh`, `max`) while the skill is in use: the rest of the turn that loaded it, or the turn `/name` starts. |
| `context: fork` | Run the skill in a subagent; only its result comes back to the conversation. `agent` picks the subagent type (default `general-purpose`). |
| `paths` | Glob list (`src/**/*.ts`, `*.md`). The skill is available, to the model and as `/name`, only after a matching file was read or changed in this session. |
| `disable-model-invocation: true` | Hide the skill from the model; only `/name` runs it. |
| `user-invocable: false` | Do not list the skill as a slash command. |
| `arguments` | Named arguments (`$name` in the body, in order of the typed words). |
| `disallowed-tools` | Tools the model may not use while the skill is in use. |
| `shell` | The shell of `` !`cmd` `` expansions. |
| `hooks` | Hooks that apply while the skill is in use. |
| `background` | Run a `context: fork` skill as a background agent. |

In the body, `\$` keeps a literal `$`, and `${CLAUDE_SKILL_DIR}`,
`${CLAUDE_SESSION_ID}`, `${CLAUDE_PROJECT_DIR}` and the other
`${CLAUDE_*}` variables are replaced. Permission rules name skills as
`Skill(name)`.

Settings that change the skills (Claude Code 2.1.337 keys, from any
settings file the session reads):

| Setting | Effect |
|---|---|
| `skillOverrides` | A record from skill name to `"on"`, `"name-only"` (listed without its description), `"user-invocable-only"` (hidden from the model's list and the `skill` tool, still runs as `/name`) or `"off"` (hidden from both). It names the skills of the user and project directories; a plugin's skills follow the plugin. |
| `skillListingMaxDescChars` | Cap on one skill's description in the model's list (default 1536); a longer one is cut with `…`. |
| `skillListingBudgetFraction` | Share of the model's context window, at 4 characters a token, the list may take (default 0.01). Over it no skill is dropped: descriptions are kept in list order while they fit and the other skills are listed by name only. `SLASH_COMMAND_TOOL_CHAR_BUDGET` (the session's `env`, then the daemon's environment) sets the budget in characters instead. |
| `disableSkillShellExecution` | Shell expansions of skills and commands do not run: each one becomes `[shell command execution disabled by policy]`. |

How a skill is used:

1. Every model call carries a short list of skill names and descriptions.
2. When a task matches, the model calls the `Skill` tool with the name. The
   tool returns the body of `SKILL.md` and the skill's directory, and the
   session records `skill.loaded`.
3. A user can run a skill directly as `/name args`; the body is then the
   prompt (with the same `$ARGUMENTS` substitution as commands). As in
   Claude Code the conversation shows the line you typed (`❯ /name args`),
   not the body: the model gets the command and, after it, the body.

Skills are reloaded with `/reload-skills` (`extensions.reload`); the daemon
also watches Claude Code's skill, command and agent folders and reloads about
a second after a change, telling the sessions (`extensions.reloaded`, reason
`files_changed`) so the `/` menu and the `@` agents follow at once; the
folders it does not watch are read again only then or at `/reload-skills`; a
`ConfigChange` hook of matcher `skills` may block that reload (see
[docs/adding-skills.md](adding-skills.md)).

## Hooks

A hook is a shell command the daemon runs at a fixed point. Hooks are
configured per event as a list of `{matcher, command, timeout}`.

User hooks, under the `hooks` key of the user settings file
(`~/.sxh/settings.json`; the daemon's own `--settings` are read too):

```json
{
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "command": "~/.sxh/hooks/check-command.sh", "timeout": 5}
    ],
    "PostToolUse": [
      {"matcher": "Write|Edit", "command": "gofmt -l . >&2 || true"}
    ]
  }
}
```

Project hooks, in `<workspace>/.sxh/settings.json` under the `hooks` key
(trusted workspaces only; `.sxh/settings.local.json` and the managed
settings are read too), with the same shape. The Claude Code shape
`{"matcher": "...", "hooks": [{"type": "command", "command": "..."}]}` is
accepted too. A handler is a `command` (the default), an `http` request,
a `prompt` or an `agent` (a model judges the event) or an `mcp_tool`
call, with Claude Code 2.1.337's fields (`async`, `asyncRewake`,
`onFailure`, `if`, `once`, `args`, `shell`, `url`, `headers`,
`allowedEnvVars`, `prompt`, `model`, `server`, `tool`, `input`); the
table is in [protocol/extensions.md](protocol/extensions.md#handler-types).
An entry that does not fit is dropped with a warning; the rest of the
file loads. http hooks follow Claude Code's trust model: project hooks
run once the workspace is trusted, and the managed settings
`allowedHttpHookUrls` and `httpHookAllowedEnvVars` limit the URLs and the
environment variables their headers may read.

Which hooks run follows Claude Code 2.1.337's settings (any settings file
the session reads: user, project, local, `--settings`, managed):

| Setting | Hooks that run |
|---|---|
| `"disableAllHooks": true` in the managed settings | none |
| `"allowManagedHooksOnly": true` (managed settings only) | the hooks of the managed settings; user, project and local hooks, the daemon configuration's hooks and the hooks of plugins are ignored |
| `"disableAllHooks": true` in any other file (`sxh --bare` sets it) | the hooks of the managed settings only |

`hooks.list` lists the hooks that run in the session. `disableAllHooks`
also stops the status line command, which the client runs: it reads the
key from `settings.get`.

A hook entry's `holdsTools` key is Claude Code's internal key for the
`UserPromptSubmit` hooks of Anthropic's official `security-guidance`
plugin, and sxh honours it for that plugin only (the plugin
`security-guidance` installed from one of Anthropic's own marketplaces,
names that only a repository of `github.com/anthropics` can register):
the prompt goes to the model without waiting for the hook, the hook's
output is ignored, and the session's tools and Stop hooks wait until the
hook exits or times out. It applies to a command hook without `once`
whose timeout is at most 30 seconds. A held hook that times out, cannot
start or fails is reported in the conversation.

On a `PostToolUse` hook of that plugin (a command hook without `async`,
`asyncRewake` or `once`, with a stated timeout of at most 30 seconds, in
the main session) the key holds the tools after the call (OWN-046,
Claude Code 2.1.337 `bNe`): the call's result goes on at once, the next
model request is sent while the hook still runs, nothing of its reply is
shown and no tool runs until the hook ends; then the reply is dropped
and the request sent again when the hook added context, blocked or
stopped the turn (the dropped reply's usage is recorded with `dropped:
true`), and the hook cannot rewrite the tool's output. As in Claude
Code, this needs the session's provider to be of type `anthropic` (any
base URL) and Claude Code's flags available: not with
`CLAUDE_CODE_DISABLE_FEATURE_FLAGS`, `DISABLE_GROWTHBOOK` or
`DO_NOT_TRACK` true, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`,
`DISABLE_TELEMETRY` or `CLAUDE_CODE_CUSTOM_OAUTH_URL` set, or a
`CLAUDE_CODE_USE_<cloud>` variable true; otherwise the hook is an
ordinary `PostToolUse` hook. In every other hook the key is ignored.

| Field | Meaning |
|---|---|
| `matcher` | Which tools the hook applies to: empty or `*` for all; a matcher of letters, digits, `_` and `|` (for most events also `,`, space and `-`) is a list of exact names (`Write|Edit`); anything else is a regular expression searched in the name (`mcp__.*__query`, `^Notebook`), as Claude Code 2.1.337 reads it. For events without a tool the matcher is compared with the trigger (see the table below). |
| `command` | Run with `sh -c` in the workspace directory, with the daemon's environment plus `SXH_PROJECT_DIR`, `CLAUDE_PROJECT_DIR`, `SXH_HOOK_EVENT` and `SXH_SESSION_ID`. |
| `timeout` | Seconds (number) or a duration string (`"1500ms"`). Default 10 min, as in Claude Code (30 s for `UserPromptSubmit`, `Interrupt`, `PreModelSwitch`, `PostModelSwitch` and `prompt` hooks, 60 s for `agent` hooks, 10 s for `MessageDisplay`); there is no maximum. `SessionEnd` hooks get 1.5 s, or their own timeout up to 60 s, or `CLAUDE_CODE_SESSIONEND_HOOKS_TIMEOUT_MS`. On timeout the hook's whole process group is killed and the action **continues**. |

### Events

| Event | When | Matcher subject | A blocking hook… |
|---|---|---|---|
| `PreToolUse` | Before a tool runs (before the permission check) | tool name | denies the call; the model receives the reason as the tool result |
| `PostToolUse` | After a tool ran | tool name | appends the reason to the tool result |
| `UserPromptSubmit` | When a turn starts, before the first model call: a typed prompt, and each automatic input (monitor event, background-process exit, agent completion, scheduled prompt) with `source` set to its trigger | — | fails the turn; the reason is shown to the user and is not sent to the model |
| `Stop` | When a turn ends | — | keeps the agent working: the reason is sent as the next input (`Stop hook feedback:`), whose `Stop` hooks get `stop_hook_active: true`; after 8 blocks in a row (`CLAUDE_CODE_STOP_HOOK_BLOCK_CAP`) the block is overridden |
| `SessionStart` | The first turn of a session (and the first turn after a daemon restart), and after a compaction | `startup`, `resume` (after a restart), `fork` (a forked session), `clear` (after `/clear`), `compact` | cannot block |
| `Notification` | When the session needs the user: a permission prompt, a question or a plan dialog nobody answered for 6 s (`permission_prompt`), a session idle for 60 s (`idle_prompt`), an MCP elicitation (`elicitation_dialog`, `elicitation_response`), a background agent that waits or ended (`agent_needs_input`, `agent_completed`) | notification type | cannot block |
| `PreCompact` | Before conversation compaction | `manual` or `auto` | cannot block |
| `PermissionRequest` | When a permission prompt is raised | tool name | denies the request; `{"hookSpecificOutput": {"decision": {"behavior": "allow"}}}` approves it |
| `TaskCreated` | After `TaskCreate` wrote a task (`task_id`, `task_subject`, `task_description`) | — | undoes the creation; the model gets `TaskCreated hook feedback:` and the reason |
| `TaskCompleted` | Before `TaskUpdate` marks a task completed | — | the task stays open; the model gets `TaskCompleted hook feedback:` and the reason |

These are the common events. sxh runs every hook event of Claude Code
2.1.339, also `SessionEnd`, `SubagentStart`, `SubagentStop`,
`PostCompact`, `InstructionsLoaded`, `ConfigChange`, `Setup`,
`PostToolUseFailure`, `PostToolBatch`, `UserPromptExpansion`,
`StopFailure`, `Interrupt`, `PreModelSwitch`, `PostModelSwitch`,
`PermissionDenied`, `TeammateIdle`, `Elicitation`, `ElicitationResult`,
`WorktreeCreate`, `WorktreeRemove`, `CwdChanged`, `FileChanged`,
`DirectoryAdded`, `MessageDisplay` and `PreSkillShellCommand`: their
input and what a block does are in
[protocol/extensions.md, Hooks](protocol/extensions.md#hooks).

### Input and output

The hook receives one JSON object on stdin. Field names follow Claude Code:

```json
{
  "session_id": "sess_…", "turn_id": "turn_…", "cwd": "/path/to/workspace",
  "hook_event_name": "PreToolUse",
  "tool_name": "Bash", "tool_input": {"command": "rm -rf build"},
  "tool_use_id": "call_…"
}
```

Turn-scoped events add `prompt_id` and `permission_mode` (`default`,
`acceptEdits`, `plan`, `auto`, …), tool and stop events `effort:
{"level": …}`; inside a subagent `session_id` is the main session and
`agent_id` / `agent_type` name the subagent. `PostToolUse` adds
`duration_ms` and `tool_response`, the tool's own result object as
Claude Code gives it (Bash `{stdout, stderr, interrupted, …}`, Read
`{type, file}`, the text for other tools); `PermissionRequest` has
`permission_suggestions`; `UserPromptSubmit` has `prompt` and, when the
prompt has images, `attachments` (`[{type: "image", media_type,
file_path}]`, each image saved as `image-<sha256>.<ext>` in the session's
`tool-results` folder; Claude Code 2.1.348); `Stop` has
`last_assistant_message`, `background_tasks` and `session_crons`;
`SessionStart` has `source` (and, on resume,
`seconds_since_last_response`, `context_tokens`,
`prompt_cache_likely_expired`); `Notification` has `message` and
`notification_type`; `PreCompact` has `trigger`.

The result is read from the exit code and, optionally, JSON on stdout.

| Result | Effect |
|---|---|
| exit `0` | Continue. Stdout may be a JSON object (below). |
| exit `2` | **Block.** Stderr is the reason. |
| any other exit code, a timeout, a command that cannot start | Continue (unless the hook sets `"onFailure": "block"`); the transcript shows `<Event>:<tool> hook error` with `Failed with non-blocking status code: <stderr>`, and the failure is recorded in `hook.executed`. |

```json
{"decision": "block", "reason": "use the staging database", "additionalContext": "…"}
```

- `decision`: `"block"` or `"deny"` blocks like exit 2 with `reason`.
- `PreToolUse`: `{"hookSpecificOutput": {"hookEventName": "PreToolUse",
  "permissionDecision": "allow" | "deny" | "ask" | "defer",
  "permissionDecisionReason": "…", "updatedInput": {…}}}`. Across hooks
  deny wins over defer, ask and allow. `allow` skips the permission
  prompt (deny and ask rules still apply), `ask` forces the prompt,
  `updatedInput` replaces the call's input.
- `PermissionRequest` (runs only when the user would be asked):
  `{"hookSpecificOutput": {"hookEventName": "PermissionRequest",
  "decision": {"behavior": "allow", "updatedInput": {…},
  "updatedPermissions": […]}}}` answers the prompt for the user;
  `"deny"` with `"message"` refuses it and `"interrupt": true` also
  stops the turn. For an `AskUserQuestion` dialog,
  `updatedInput.answers` answers the questions.
- `PostToolUse`: `updatedToolOutput` replaces the result the model reads.
- `additionalContext`: text added for the model (to the tool result for tool
  events, to the system prompt of the turn for `UserPromptSubmit` and
  `SessionStart`). For those two events plain non-JSON stdout is treated as
  additional context; a `PreCompact` hook's stdout joins the summary
  instructions.
- `{"continue": false, "stopReason": "…"}` stops the agent;
  `systemMessage` is shown to the user; `sessionTitle` (`SessionStart`,
  `UserPromptSubmit`) renames the session; `reloadSkills` rereads the
  skills. Texts over 10,000 characters are saved to a file and the model
  gets a 2,000-character preview.

Example: refuse `rm -rf` in shell commands.

```sh
#!/bin/sh
# ~/.sxh/hooks/check-command.sh
cmd=$(jq -r '.tool_input.command // ""')
case "$cmd" in
  *"rm -rf"*) echo "rm -rf is not allowed in this project" >&2; exit 2 ;;
esac
exit 0
```

The transcript shows what hooks did the way Claude Code does: a hook
error, a blocking error, `<hook> says: <systemMessage>`, `<hook> hook
stopped Claude` for `continue: false`, and after the `Stop` hooks of a
turn `Ran N stop hooks` with their errors (nothing when all went well).
A `Stop` hook that answers `continue: false` ends the turn.

Every hook run is recorded in the session as a durable `hook.executed` event
(event, matcher, command, exit code, whether it blocked, duration, message),
so every client shows the same thing. `/hooks` lists the configured hooks
with their scope and source file; the list is read-only (edit the file).

Hooks run with the daemon user's rights. Only trust a workspace whose
`.sxh/settings.json` you have read.

## MCP servers

sxh is an MCP client for **stdio**, **streamable HTTP**, legacy
**HTTP+SSE** and WebSocket (`ws`) servers, with OAuth sign-in for remote
servers. The daemon
starts and talks to the servers; every client attached to a session sees
the same tools.

### Adding a server

Use `sxh mcp` (Claude Code's `claude mcp`, same arguments, messages and
exit codes) or edit the files below. First choose who the server is for:

| Scope | For | File | Key | Approval |
|---|---|---|---|---|
| **local** (default of `sxh mcp add`) | you, in one project; kept out of the repository | `~/.sxh.json` | `projects["<project>"].mcpServers` | none |
| **project** | everyone who works in the repository; checked in | `<project>/.mcp.json` | `mcpServers` | trusted workspace, then per server |
| **user** | you, in every project | `~/.sxh.json` | `mcpServers` (top level) | none |
| **managed** | your organization | the `managedMcpServers` setting of the managed settings | | none |
| **enterprise** | your organization; read-only | `managed-mcp.json` beside the managed settings (`/etc/sxh/managed-mcp.json` on Linux) | `mcpServers` | none; **exclusive**: when the file exists, no other server is used |
| **dynamic** | one session | `sxh --mcp-config <file or JSON>` (session key `mcp_config`); `--strict-mcp-config` uses only these | `mcpServers` | none |
| **plugin** | whoever enables the plugin | the plugin's `.mcp.json` or `plugin.json` `mcpServers` ([Plugins](#plugins)) | `mcpServers` | enabling the plugin |

`<project>` is the git root of the directory you work in (for a linked
worktree, the main checkout), else the directory itself, as in Claude
Code. Every file is read again when it changes (within 3 s); no restart
is needed.

When two scopes define the same name, the stronger one wins, in Claude
Code's order: plugin < user < project < local < managed < dynamic. The
weaker definition is reported as shadowed. A local or user server hides a
project server of the same name only once that one is approved.

```sh
sxh mcp add scratch -- npx -y scratch-mcp                 # local scope
sxh mcp add -s user -t http docs https://mcp.example.com/mcp -H "Authorization: Bearer ${DOCS_TOKEN}"
sxh mcp add -s project db -e DB_URL=${DB_URL} -- ./tools/db-mcp --readonly
sxh mcp add-json -s user github '{"command":"github-mcp-server","args":["stdio"]}'
sxh mcp list                                              # with health checks
sxh mcp get docs
sxh mcp remove scratch
sxh mcp login docs                                        # OAuth sign-in
sxh mcp logout docs                                       # forget the sign-in
sxh mcp reset-project-choices                             # forget .mcp.json approvals
sxh mcp serve                                             # sxh's tools as an MCP server
```

**A server for the team** (`<project>/.mcp.json`, checked in; what
`sxh mcp add -s project` writes):

```json
{
  "mcpServers": {
    "db": {"type": "stdio", "command": "./tools/db-mcp", "args": ["--readonly"], "env": {}}
  }
}
```

Put secrets in the environment and refer to them with `${VAR}`, never in
a checked-in file.

The files of sxh 0.1.29 and older are not read: move the servers of
`mcp-local.json` (`projects[...].mcpServers`) into `~/.sxh.json`
`projects[...].mcpServers`, and those of the daemon configuration's
`mcp.servers` into `~/.sxh.json` `mcpServers` (or re-add them with
`sxh mcp add -s user`).

#### Server fields

The entry schema is Claude Code's; unknown keys are dropped.

| Transport | Fields |
|---|---|
| stdio (`type` optional, `"stdio"`) | `command` (required), `args`, `env`, `timeout` (ms), `alwaysLoad` |
| `http` (`streamable-http` is accepted), `sse` | `url` (required), `headers`, `headersHelper`, `oauth` `{clientId, callbackPort, authServerMetadataUrl (https), scopes}`, `timeout`, `alwaysLoad` |
| `ws` | `url` (required), `headers`, `headersHelper`, `timeout`, `alwaysLoad` |

- A remote server needs a `type`: `{"url": …}` alone is refused with
  "it has a "url" but no "type"".
- `${VAR}` and `${VAR:-default}` in `command`, `args`, `env`, `url` and
  `headers` are replaced from the environment of the process that reads
  the entry; an unset variable without a default stays as written and is
  reported.
- `headersHelper` is a shell command whose output is a JSON object of
  headers (it gets `CLAUDE_CODE_MCP_SERVER_NAME` and
  `CLAUDE_CODE_MCP_SERVER_URL`); for a local or project server it runs only
  in a trusted workspace.
- `alwaysLoad: true` keeps the server's tools out of `ToolSearch`
  deferral.
- `timeout` below 1000 ms is ignored, as in Claude Code.
- Server names use letters, digits, `-` and `_`.

#### Organization policy

The settings `allowedMcpServers` and `deniedMcpServers` (entries
`{serverName}`, `{serverCommand: [...]}` or `{serverUrl: "https://*.example.com/*"}`)
decide which servers may run; the deny list wins. `sxh mcp add` refuses a
server the policy blocks, and `allowManagedMcpServersOnly` keeps only the
organization's servers.

`strictPluginOnlyCustomization` in the managed settings (`true`, or a
list that names `mcp`) allows only the servers of plugins and of the
organization (`managedMcpServers`, `managed-mcp.json`): the user,
project and local scopes are left out of sessions, `sxh mcp list` and
`sxh mcp get`, with their warnings (their errors still show), and
`sxh mcp add`, `add-json` and `add-from-claude-desktop` refuse. `sxh mcp
remove` still edits the files, and `--mcp-config` servers still run, as
in Claude Code. A value of the wrong shape locks, as in Claude Code.

#### Checking that it works

1. `sxh mcp list` connects to each server and shows its status, or open
   `/mcp` in the TUI. A file that does not parse, or a definition that is
   invalid or shadowed, is listed under **problems** with its file.
2. A **project** server waits for approval: the session shows a prompt
   (`mcp.server_approval_required`); approve this server, or all servers of
   the project. `/mcp` lists the servers still waiting under
   `Pending approval (restart sxh and approve when asked)` and the declined
   ones under ``Rejected (run `sxh mcp reset-project-choices`, restart, and
   approve)``; neither opens from the list. Approvals are stored in the settings keys
   `enabledMcpjsonServers`, `disabledMcpjsonServers` and
   `enableAllProjectMcpServers` (the local settings file), as in Claude
   Code. If the workspace is not trusted, its `.mcp.json` is not read.
3. A remote server that needs sign-in shows *needs authentication*: run
   `sxh mcp login <server>`, choose **Authenticate** in `/mcp`, or run
   `/mcp auth <server>`.
4. The server's tools appear as `mcp__<server>__<tool>`. Allow or ask
   for them with permission rules (`mcp__<server>__*`).

Editing a server's definition drops its running connection, and the new
definition is used from then on. `/reload-plugins` re-reads every
extension file now, and `/mcp reconnect <server>` reconnects one server.
`/mcp disable <server>` and `/mcp enable <server>` switch a server off
and on for the project without editing the file.

In a terminal, `sxh mcp` writes as `claude mcp` does: ✔ ✘ ⚠ before its
messages (words instead in screen reader mode, `SXH_TUI_SCREEN_READER`),
errors in red, Claude Code's colours at chalk's level (`NO_COLOR`,
`FORCE_COLOR`, `TERM`, `COLORTERM`, tmux), lines wrapped at the
terminal's width, and the "Checking MCP server health…" line replaced by
the result. `sxh mcp list` ends with Claude Code's "MCP config
diagnostics" block when a file has errors or warnings or a server is
defined in several scopes with different endpoints.
`sxh mcp add-from-claude-desktop` opens Claude Code's multi-select
dialog (↑/↓, Space, Enter, Esc).

#### Differences from Claude Code

- `sxh mcp add --web` (claude.ai connectors) does not exist; neither do claude.ai connectors in `sxh mcp list`.
- `sxh mcp serve` offers sxh's built-in tools, under sxh's names.
- When standard input is not a terminal, `sxh mcp add-from-claude-desktop`
  imports the servers whose names are free (Claude Code waits for keys
  that cannot come).

### Behaviour

- **Approval.** A project server is not started until someone with the
  approver role decides (`mcp.approve`): use this server, use this and all
  future servers of this project, or do not use it. Until then the session
  shows `mcp.server_approval_required`. The decision names the server and
  is stored in the project's local settings; an edited definition keeps it,
  as in Claude Code.
- **Lazy start, restart.** A server starts when a session of its workspace
  first needs it. A stdio server runs once per session, as in Claude Code (a
  subagent uses its main session's process), with the session's variables
  (`CLAUDE_CODE_SESSION_ID`, `CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS`, ...;
  docs/protocol/shell.md `session.child_env`); the process stops when the
  session ends or is archived, and when its last client detaches or its
  connection drops (or a turn
  ends with no client attached, as after `-p`) while no turn runs. The next
  use starts it again with the same variables. A remote server keeps one connection for the
  workspace's sessions. If a server fails or exits it is retried with
  exponential backoff (1 s doubling to 60 s, five automatic attempts, then on
  next use). A server that was connected and is lost (its process ended, or
  a remote server forgot the session) is connected again at the next call
  without waiting, and a call that it refused for its old session is made
  again. An `mcp_tool` hook connects its server at every call, whatever the
  backoff; when the session is forgotten under its call it calls once more,
  so it can run twice. `mcp.restart` reconnects the session's own process (a remote
  server's shared connection) immediately. `mcp.status_changed` reports
  every change.
- **OAuth.** A remote server that answers HTTP 401 is shown as *needs
  authentication* and is not retried on its own. Choose **Authenticate** in
  `/mcp` (or run `/mcp auth <server>`): sxh-daemon discovers the
  authorization server, registers itself, and opens the sign-in page; the
  browser comes back to `http://localhost:<port>/callback` on the daemon's
  machine. If the browser runs elsewhere, paste the URL it was sent to with
  `/mcp auth <server> <url>`. The grant is kept in the daemon's data
  directory (`mcp-oauth.json`, readable only by you) and refreshed when it
  expires; **Clear authentication** forgets it. As in Claude Code, the
  model can start the sign-in too: while a server waits for one, it offers
  `mcp__<server>__authenticate` (answers with the page for you to open)
  and `mcp__<server>__complete_authentication` (takes the redirect URL you
  paste when the page could not load) in place of its tools. Both are
  deferred behind `ToolSearch`. The browser step alone finishes the
  sign-in. A redirect URL that sxh submits asks you first, with No
  selected, in every permission mode: approve it only if you started the
  sign-in and copied the URL from your own browser. A session that cannot
  ask (`dontAsk`, `permissions.denyInsteadOfPrompting`) does not take such
  a URL; paste it in `/mcp` there.
- **Tools** are named `mcp__<server>__<tool>` and have the `network` effect,
  so permission rules can target them: `mcp__github__*`, `mcp__*`.
  Server-provided hints such as "read only" are shown but never trusted:
  whether a call asks for approval depends only on the daemon's permission
  policy for network tools and your rules. If your policy allows tools by
  default (`daemon.permissions.defaultEffect: allow`), add
  `{"tools": ["mcp__*"], "effect": "ask"}` to `daemon.permissions.rules` to be asked for every MCP call.
- **Prompts** are slash commands named `mcp__<server>__<prompt>`: the same
  string in the menu, in completion and when run. Arguments are positional,
  in the order the server declares them.
- **Resources** can be mentioned as `@<server>:<uri>`; clients list them with
  `mcp.resources` and read them with `mcp.read_resource`.

- **Elicitation.** A server can ask you for input while its tool runs: the
  TUI shows Claude Code's dialog (*MCP server “name” requests your input*)
  with the server's form; **Accept** sends the form, **Decline** refuses,
  `Esc` cancels.
- **Tool search.** As in Claude Code 2.1.337, MCP tool definitions are
  deferred by default: the model sees their names and loads the ones it
  needs with the `ToolSearch` tool (the rarely used built-ins, such as
  `WebFetch` or `CronCreate`, are deferred with them). `"toolSearch"`
  under `daemon.mcp`, or Claude Code's `ENABLE_TOOL_SEARCH` variable
  (which wins), changes it: `"auto"` defers only when the definitions
  take 10% or more of the model's context window (`"auto:N"`: N%),
  `"false"` never defers. `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` turns
  it off unless the value is `"force"`. Models without tool search in
  Claude Code (Claude 3.x: `claude-3-opus`, `claude-3-5-sonnet`,
  `claude-3-7-sonnet`, ...) get every definition inline. A server entry
  with `"alwaysLoad": true` keeps its tools inline.
- **Long calls.** A call still running after 2 minutes moves to the
  background as an MCP task; the turn goes on and the result arrives as an
  automatic message when the call ends. The model stops one with
  `TaskStop` (`daemon.mcp.autoBackground`: `"5m"` or `"off"`;
  `daemon.mcp.backgroundTimeout` bounds a backgrounded call, default 30 min).
- **Channels.** A server that pushes channel messages (chat bridges,
  alerts; Claude Code's `--channels`) is heard only when listed:
  `daemon.mcp.channels: ["chat"]`. Each message reaches the workspace's sessions as
  `<channel source="chat" …>…</channel>`.

`roots/list` is answered with the session's working folder, and a server
may ask the user to open a URL (URL-mode elicitation). The model reads
resources with `ListMcpResourcesTool` and `ReadMcpResourceTool`
(`ReadMcpResourceDirTool` is offered too and, as in Claude Code 2.1.339,
answers that directory listing is not enabled).

Sampling is not offered, as in Claude Code: the client declares the
`roots` and `elicitation` capabilities only, and a server's
`sampling/createMessage` is answered with the error -32601 "Method not
found". A channel server answers permission prompts only when
`daemon.mcp.channelPermissionRelay` is `true` (default off). The `ws`
transport and OAuth client secrets (`sxh mcp add --client-secret`) are
supported.

## Plugins

A plugin is a directory with a `plugin.json` manifest:

```
~/.sxh/plugins/toolkit/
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
| `commands`, `skills`, `agents`, `outputStyles`, `themes`, `workflows` | Optional path or list of paths (relative, inside the plugin) replacing the default directories `commands/`, `skills/`, `agents/`, `output-styles/`, `themes/`, `workflows/` (workflow scripts, `*.js`). |
| `hooks` | Optional path to a hooks file or an inline hooks object. Default `hooks/hooks.json`. Its `"modules"` key (a list of one path) names a hooks module, the code of a mod ([cc-parity/knowledge/22-mods.md](cc-parity/knowledge/22-mods.md)). |
| `userConfig` | Optional options the user sets, as Claude Code's: `{"<key>": {"type": "string"\|"number"\|"boolean"\|"directory"\|"file", "title", "description", "required", "sensitive", "multiple", "default", "min", "max", "options"}}`. Set them with `sxh plugin install <plugin> --config KEY=VALUE` (repeatable), `sxh plugin configure <plugin>` (`--values-stdin` takes a JSON object of strings), `/plugin configure <plugin>`, or `/plugin` → the plugin → **Configure options**; turning on a plugin a required option of which has no value asks for them. Plain values are kept in the user settings' `pluginConfigs["<plugin id>"].options`, sensitive ones in the credential store ([Plugin options](daemon-settings.md#plugin-options)). `${user_config.KEY}` in the plugin's MCP server definitions is replaced by the value (or the option's `default`); a server that uses an option without a value is not started (`Plugin option "KEY" isn't set. Open /plugin manage to configure it, …`). The plugin's hooks get `$CLAUDE_PLUGIN_OPTION_<KEY>` (and `$SXH_PLUGIN_OPTION_<KEY>`) for each saved option; an exec-form hook (`command` + `args`) gets `${user_config.KEY}` replaced (an option without a saved value fails the hook), a shell-form hook that names one fails (the value would be re-parsed by the shell). Skill, command and agent text gets a plain option's value or default; a sensitive one reads `[sensitive option 'KEY' not available in skill content]`. A monitor whose command names an option is not started. Uninstalling the plugin (last scope) or removing its marketplace deletes them. |
| `mcpServers` | Optional path to a server file, an inline server map, an MCPB bundle (`.mcpb` or `.dxt`: a path inside the plugin or an `https` URL), or an array of those. Default `.mcp.json`. A bundle is unpacked once per content in `<plugins folder>/mcpb/<sha256[:20]>` (`SXH_PLUGIN_MCPB_DIR` / `CLAUDE_CODE_PLUGIN_MCPB_DIR` names another folder); its `manifest.json` `server.mcp_config` (`command`, optional `args`, `env`, `platform_overrides`) is the server, named by the manifest's `name`, run in the session's folder. `${__dirname}`, `${HOME}`, `${DESKTOP}`, `${DOCUMENTS}`, `${DOWNLOADS}`, `${/}` and `${user_config.KEY}` are replaced; an option's value comes from settings `pluginConfigs["<plugin id>"].mcpServers["<server>"]` (a `--plugin-dir` or folder plugin's id is `<name>@inline`) or its `default` (sensitive ones from the credential store; set them with `--config <server>.<key>=VALUE` or `/plugin` → the plugin → **Configure**). A bundle with a required option without a value is not started (the problem says so), as in Claude Code. A plugin that declares `mcpServers` also gets the servers of its `.mcp.json`; on a name clash the plugin.json server wins, as in Claude Code 2.1.351. |
| `monitors` | Optional path to a monitors file or an inline array. Default `monitors/monitors.json`. |
| `hosts` | Network hosts the plugin contacts. `plugin.validate` flags every other host it finds. |

Locations: `~/.sxh/plugins/<name>/` (user) and
`<workspace>/.sxh/plugins/<name>/` (project, trusted workspaces only). A
manifest at `.claude-plugin/plugin.json` is accepted. `sxh --plugin-dir
<path>` loads a plugin for one session. Marketplace
installs live in `~/.sxh/plugins/cache/<marketplace>/<plugin>/<version>/`,
recorded in `~/.sxh/plugins/installed_plugins.json`; the added
marketplaces are in `~/.sxh/plugins/known_marketplaces.json`.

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
sxh plugin validate [--json] [--strict] [--profile directory] <plugin directory | path to plugin.json | path to marketplace.json>
```

It prints what Claude Code 2.1.353 prints, in its words: the manifest's
errors and warnings; a section per checked file (`Validating skill:`,
`Validating agent:`, `Validating command:`, `Validating hooks:`,
`Validating mcp:`, `Validating plugin: <dir>/bin` for the bin/ note);
when there is no error, `Provides:` (`hooks: PreToolUse Bash command
"echo hi"`, `mcpServers: w http https://…`, `skills: <plugin>:<name>`,
…), `Runs:` (server environments, headers helpers, skill hooks, inline
shell commands, option defaults) and the hosts lines (`Hosts:` with the
`network.hosts` declared and the hosts of HTTP hooks and remote MCP
servers, `Hosts not read for: hooks (1), …`, `Hosts not declared: …`);
then the plugin directory checks, `About these checks:`, the README
advice (`ℹ Advice (does not change the verdict):` with the
`/plugin install <name> --marketplace <owner>/<repo>` line) and the
verdict: `✔ Validation passed` (exit 0, also "with warnings") or
`✘ Validation failed` (exit 1). A folder with no plugin.json is checked
too (`Validating components in: <dir>`). `--json` prints Claude Code's
report (`success`, `manifest`, `contents`, `provides`, `hosts`, `runs`,
`advice`, `directory`).

- Manifest errors: schema errors as Claude Code's schema words them and
  in its order (`version: Invalid input: expected string, received
  number`, `agents.0: Invalid string: must end with ".md"`, `homepage:
  Invalid URL`, `name: Plugin name cannot contain spaces. …`), then
  listed paths that do not exist (`Path not found: …`), and a manifest
  that is not JSON (`json: Invalid JSON syntax: JSON Parse error: …`).
- Warnings: a name that is not kebab-case (it still loads); a file
  listed in `commands`, `outputStyles` or `workflows` that does not end
  in lowercase `.md` (`.js` for workflows); unknown fields in the
  file's order, with `did you mean '<field>'?` for a near miss, the kind
  of manifest a field is commonly seen in (npm, VS Code, MCP server,
  MCPB), Claude Code's name for another tool's spelling
  (`user_config`); fields that belong in marketplace.json; top-level
  `monitors`/`themes`; malformed `engines`, `network`, `experimental`;
  no `version`, `description` or `author` (not after a schema error).
- `--strict` fails on warnings
  (`✘ Validation failed (--strict treats warnings as errors)`). The
  directory checks and the advice do not count.
- The **plugin directory checks** are a subset of what the plugin
  directory (the catalog that plugins are submitted to) runs: README
  (`README_MISSING`, `README_TRIVIAL`: under 40 words), licence
  (`LICENSE_MISSING`), icon (`ICON_MISSING`, `ICON_INVALID`, a
  manifest `icon` that names no file), `PATH_TRAVERSAL`,
  `LISTING_URL_SCHEME`, system files, unreadable hooks or MCP files,
  `PRIVACY_URL_MISSING` for a plugin with a remote MCP server or HTTP
  hook, and for a folder with no plugin.json `MANIFEST_NOT_FOUND` and
  the name rules; rules that could not be decided are named under
  `About these checks:`. A README or LICENSE at the repository root
  counts for a plugin in a sub-folder. They do not change the result
  unless `--profile directory` is given, which fails on the problems the
  directory refuses a submission for and, with `--strict`, on its
  warnings.

- Enabling a folder plugin records the digest of its files. If any file changes,
  the plugin stops loading (`status: "changed"`) until it is enabled again.
- A plugin never changes permission rules; its tools go through the same
  permission policy as every other tool.
- Plugin MCP servers start lazily like any other server once the plugin is
  enabled (project plugin servers need no extra per-server approval:
  enabling the plugin after reviewing the listing is the approval).
- `plugin.disable` switches every component off at the next model call.

Plugins are also installed from **marketplaces**, as in Claude Code: add
one with `sxh plugin marketplace add <owner/repo | git URL | URL | folder>`
or in the Marketplaces tab of `/plugin`, then install with `sxh plugin
install <name>@<marketplace>` or from the Discover tab. sxh fetches only
the sources you add (with `git` or an HTTP GET) and nothing from
Anthropic: its official plugin directory is not offered. Claude Code's
built-in plugins (`cc-plugin-<name>@builtin`) are sxh's own features,
listed in the Built-in tab of `/plugin` and switched by `enabledPlugins`
(Privacy is left out). Plugins can run code on your computer: install only from
sources you trust.

A repository that keeps files in **Git LFS** installs without git-lfs:
the plugin and marketplace git commands switch the LFS filters off, the
files arrive as pointers, and the install line ends with `. Note:
"<plugin>" came with Git LFS pointers in place of some files. If it
doesn't work, ask its author to move them out of Git LFS`.

`sxh plugin disable --all` turns off every enabled plugin except the
built-in plugins that are on by default; its line (and `--json`'s
`builtinsLeftOn`) says how many stay on. `sxh plugin install --config
KEY=VALUE` prints `Configuration saved.` when it stored the values.
`sxh plugin list --json` shows each plugin's `mcpServers` as declared:
`${user_config.KEY}` stays a placeholder, for an `.mcpb` or `.dxt`
server too, so saved values and secrets are never printed.

`/reload-plugins` also starts again a plugin's local MCP server that
had failed to start, without waiting for its retry delay.

**Redirects.** The managed setting `pluginRedirects`
(`{"<plugin>@<old-marketplace>": "<plugin>@<new-marketplace>"}`) moves
users from one plugin id to another. The new marketplace must be
registered from the source that managed `extraKnownMarketplaces`
declares under that name, be allowed by `strictKnownMarketplaces` and
`blockedMarketplaces`, and list the plugin; until then the entry does
nothing. A user who has the old id enabled or turned off counts as
having done so to the new id (where both are set, the higher scope
decides; a managed `false` on the old id stays a block). Where the
user's own or managed settings enabled the old id, the new id is
fetched at the next session start or `/reload-plugins`; once it is on
the machine the old copy no longer loads and the `enabledPlugins` entry
and `pluginConfigs` options in the user's own settings files move to
the new id (a repository's files are left alone). A load whose fetch
fails loads neither id that time. Secrets and the plugin's data folder
stay under the old id; `$.store` data is copied unless the new id has
some. Chains are ignored, and so are ids listed in managed
`prependPlugins` or `appendPlugins`. Not in sxh: the stay of a managed
plugin under its old id in a session where only managed hooks may run.

`sxh plugin` manages them from the shell: `install`, `uninstall`,
`enable`, `disable`, `update`, `list`, `details`, `configure`, `prune`,
`validate`, `init` (scaffold a plugin in `~/.sxh/skills/<name>/`), `tag`,
`eval`, `test` (a mod's tests), `restore-set-aside`, and
`marketplace add|list|remove|update`. Each takes `--help`.

The user's plugins folder (`installed_plugins.json`,
`known_marketplaces.json`, `cache/`, `marketplaces/`, `data/`) is
`~/.sxh/plugins`, or the folder `CLAUDE_CODE_PLUGIN_CACHE_DIR`
(`SXH_PLUGIN_CACHE_DIR`) names in the environment of the daemon and of
`sxh plugin`.

### Marketplace transport, auto-update and reloading

A GitHub marketplace (`owner/repo`) is cloned over SSH
(`git@github.com:owner/repo.git`) when SSH to GitHub is set up
(`ssh -T git@github.com` authenticates), else over HTTPS; when the first
transport fails the other one is tried. `CLAUDE_CODE_PLUGIN_PREFER_HTTPS`
(`SXH_PLUGIN_PREFER_HTTPS`) or `CLAUDE_CODE_REMOTE` makes it HTTPS only.

A marketplace **auto-updates** when its entry in a settings file says so
(`extraKnownMarketplaces.<name>.autoUpdate`; `additionalMarketplaces` is
read as the same key) or, without that, when it was switched on in
`/plugin` → Marketplaces → *Turn on auto-update* (`autoUpdate` in
`known_marketplaces.json`). Marketplaces you add do not auto-update
until you switch it on. When the first session of a project starts, the
daemon refreshes those marketplaces and updates their installed plugins
in the background, and the terminal says `Plugin updated: <name>`
followed by ` · reloaded for this session` or, when the update waits,
` · Run /reload-plugins to apply`. `DISABLE_AUTOUPDATER` switches this
off unless `FORCE_AUTOUPDATE_PLUGINS` is set.

`/reload-plugins` re-reads every extension file now. A change that adds
or removes a plugin's MCP server changes the tools of the next request;
in a conversation that sends its tool definitions in full (tool search
off) and has already made a request, that would make the next message
re-read the whole conversation instead of using the prompt cache. The
daemon then keeps the plugin MCP servers as they were, and
`/reload-plugins` says `This reload changes MCP tools (<server>) — your
next message will re-read the whole conversation instead of using the
cache. Run /reload-plugins --force to apply.` `/reload-plugins --force`
applies it. Until then nothing of the plugins changes, as in Claude
Code: their skills, commands, agents and hooks stay as they were too;
`--force` applies everything at once.

The managed setting `pluginTrustMessage` adds the administrator's text
to the trust warning shown before a plugin is installed.

### Plugin dependencies

A plugin lists the plugins it needs in `plugin.json`'s `dependencies`
(a name, a `name@marketplace` id, or `{"name", "version", "marketplace"}`
with a semver range such as `~2.1.0`). `sxh plugin install` installs and
enables them at the same scope and lists them; `sxh plugin enable` turns
on the installed ones that are off; `sxh plugin disable` refuses a plugin
another enabled plugin needs and prints the commands that disable both;
`sxh plugin uninstall` leaves them, and `sxh plugin prune` (or `uninstall
--prune`) removes the auto-installed ones nothing needs any more. A plugin
whose dependency is missing, off or outside its range does not load;
`sxh plugin list` shows why. The details, the error texts and the
cross-marketplace allowlist are in
[protocol/extensions.md](protocol/extensions.md#plugin-dependencies).

### Evaluating a plugin

`sxh plugin eval [target]` runs a plugin's eval suite, as Claude Code's
`claude plugin eval` does: each case's prompt goes to a fresh print-mode
session (`sxh -p`) that loads only the plugin, in an empty working
folder, with no settings, instructions, MCP servers or plugins of yours
or of a project, no permission prompts (`dontAsk`) and only the
read-only built-in tools (Read, Glob, Grep, Skill, Agent, TodoWrite and
the task tools) unless the case or `--allow-tools` grants more; shell
grants run in the sandbox. By default each case also runs without the
plugin, and the table reports both scores and their difference:

```
CASE        WITH  W/OUT Δ      RUNS COST    NOTES
first-case  1.00  0.33  +0.67  6    $0.41

1 case(s) · mean Δ +0.67 · 74s · $0.41
Report: /path/my-plugin/evals/results/2026-12-09T17-02-11-482Z/report.html
```

A suite lives in `evals/` (or `experimental.evals` in plugin.json, or
`--eval-dir`): one folder per case with `prompt.md` (frontmatter `name`,
`description`, `tags`, `plugins`, `runs` (default 3), `model`,
`max_turns` (10), `timeout_seconds` (300), `allowed_tools`,
`disallowed_tools`, `append_system_prompt`, `env` with `EVAL_*` keys;
the body is the prompt), an optional `case.yaml` (`schema_version:
"1.1"`, `name`, `context.scaffold_script`, `context.history_file`,
`context.add_dirs`, `execution.*`, `graders`) and `graders/<name>.md`
(frontmatter `type`, `weight`, `arm` and the options; the body is a
regex grader's pattern or an llm grader's rubric). Grader types:
`regex` (`pattern`, `flags`, `match`: contains, `not_contains`,
`count:N`; `target`: `last_message`, `trace`, `files`, `{source: file,
path}`, `mock_calls`), `tool_used` (`tool`, `input_match`, `min`,
`max`), `tool_order` (`before`, `after`), `file_exists` (`path`,
`exists`; files the run created), `llm` (`criteria`, `focus`; the judge
model — `--judge-model`, default `haiku` — votes three times, two PASS
votes pass) and `baseline` (`baseline_file`, a reference `.jsonl`
transcript). MCP servers of the plugin are replaced by mocks from
`evals/mocks/<server>/<tool>.md` (`--mocks record`, the default; a
server without mocks does not start unless `--allow-real-servers`).

The run writes `aggregate-result.json` (`schemaVersion: 1`, camelCase
fields), `report.html` and each run's `trace.jsonl` under
`<eval dir>/results/<timestamp>/` (or `--output-dir`); `--json [path]`
prints or writes the same document. Exit codes: 0 passed, 1 a case
below `--threshold` (default 1.0) or a failed load or run, 2 a partial
run (`--max-cost-usd` reached), 130 interrupted, 143 terminated. The
first run of a plugin folder asks whether you trust it (`--trust-plugin`
for CI). `sxh plugin eval init` interviews you in an sxh session and
writes the cases; `sxh plugin eval init --bare <name>` writes a blank
case. The runs use your configured provider through sxh-daemon; the
report is never published (`--publish-report` is not available).

Which components are used today: commands (also offered to the model
through the skill tool, unless `disable-model-invocation: true`), skills,
hooks, MCP servers, agents (`<plugin>:<name>` for the task tool; a plugin
agent cannot set its permission mode) and output styles
(`<plugin>:<name>`), themes (offered in `/theme`), workflows
(`<plugin>:<name>`), hooks modules and monitors (see above). LSP servers
are not supported.
