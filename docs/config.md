# Settings reference

sxh has two kinds of configuration:

| What | Where | Holds |
|---|---|---|
| **Daemon configuration** | one JSON file for the machine ([configuration.md](configuration.md)) | infrastructure: data directory, socket, HTTP and auth, providers, limits |
| **Settings** (this page) | layered `settings.json` files | session behaviour: permission rules and default mode, environment, default model, hooks, output style |
| **Client preferences** | `~/.sxh/tui.json`, `keybindings.json` | theme, keybindings, editor mode, motion, mouse; `skipDangerousModePermissionPrompt` (the bypass-permissions warning was accepted once, as in Claude Code) |

Settings follow Claude Code's `settings.json` model with sxh names. The
daemon is the only writer and the only reader of the settings files: it
merges and validates them, applies them, watches them for changes and
serves them over the protocol ([protocol/settings.md](protocol/settings.md)).
Clients change them with `settings.update`; you may also edit the files
by hand.

## Scopes and precedence

| Scope | File | Who sets it | Loads |
|---|---|---|---|
| `managed` | `/etc/sxh/managed-settings.json` (macOS: `/Library/Application Support/sxh/managed-settings.json`) | the machine's administrator; read-only for the daemon | always |
| `local` | `<workspace>/.sxh/settings.local.json` | you, for one workspace; git-ignored | trusted workspaces only |
| `project` | `<workspace>/.sxh/settings.json` | the team; checked in | trusted workspaces only |
| `user` | `~/.sxh/settings.json` (`$SXH_CONFIG_DIR/settings.json` when that is set) | you, for every workspace | always |
| `system` | the daemon configuration file (`permissions` section) | the machine's owner | always |

A session can add two more layers of its own, together called the
**flag scope** (see [Profiles](#profiles)):

| Scope | Source | Who sets it | Loads |
|---|---|---|---|
| `flag` | a settings object the client gave the session (`--settings`) | you, for one session | always |
| `profile` | the session's active profile, a named settings file | you (user profiles) or the team (project profiles) | project profiles: trusted workspaces only |

Precedence, highest first:
**managed > flag > profile > local > project > user > system**.

- A **scalar** key (`model`, `permissions.defaultMode`, …) takes the value
  of the highest scope that sets it.
- A **list** key (`permissions.allow`, `ask`, `deny`,
  `additionalDirectories`, the MCP lists) is the union of every scope.
- A **map** key (`env`) merges per entry; for the same entry the highest
  scope wins.
- **Hooks** of every scope run.

A session's own configuration (`session.configure`, launch flags such as
`--model` or `--permission-mode`) is not a file scope: it applies to one
session and wins over the `model`, `outputStyle` and
`permissions.defaultMode` settings, which are defaults for sessions that
set nothing. `permissions.deny` and
`permissions.disableBypassPermissionsMode` cannot be overridden by a
session.

Project and local files are read only when the workspace is trusted
(`workspace.trust.set`); until then `settings.get` lists them as skipped.
`SXH_SETTINGS_USER_FILE` (an absolute path) replaces the user file.

Differences from Claude Code: profiles exist (Claude Code has only
`--settings`; in sxh both form the flag scope), and the `system` layer
exists so that the daemon configuration keeps working.

## Keys

Keys the daemon applies:

| Key | Type | Merge | Effect |
|---|---|---|---|
| `permissions.allow` | list of rules | union | Matching tool calls run without asking. |
| `permissions.ask` | list of rules | union | Matching tool calls always ask, in every mode; no grant or allow rule silences them. |
| `permissions.deny` | list of rules | union | Matching tool calls are refused. A deny rule of any scope beats every allow rule. |
| `permissions.defaultMode` | `default`, `acceptEdits`, `plan`, `dontAsk`, `bypassPermissions`, `auto` | highest scope | Permission mode of sessions that have none set. Without it (and without `permissions.default_mode` in the daemon configuration) an interactive session starts in `auto`, as in Claude Code. `bypassPermissions` is honoured only in the user and managed scopes, in user profiles and in session settings; never from a project or local file or a project profile. |
| `permissions.additionalDirectories` | list of directories | union | Extra roots for the file tools, besides the workspace root. `~/` is the home directory; a relative path is relative to the workspace root. Applies from the next turn. |
| `permissions.disableBypassPermissionsMode` | `"disable"` | highest scope | No session of the workspace runs in `bypassPermissions`: selecting it is refused and a session already in it falls back to `default`. |
| `permissions.disableAutoMode` | `"disable"` | highest scope | No session of the workspace runs in `auto`: it is not the start mode, selecting it is refused, it leaves the Shift+Tab cycle, and a session already in it falls back to `default`. |
| `autoMode.allow`, `autoMode.soft_deny`, `autoMode.hard_deny`, `autoMode.environment` | lists of sentences | every scope but project and local; the lists are joined | Rules of the auto mode classifier ([protocol/permissions.md](protocol/permissions.md#auto-mode)). The built-in rules of a list apply when no source sets it, or one has the entry `"$defaults"`, which keeps them at that place. Ignored in project and local files: a repository cannot loosen the rules that review it. `/permissions` (Auto mode tab) and `sxh auto-mode` show and edit the user's lists. |
| `permissions.blockReadsOutsideWorkingDirectories` | boolean | highest scope | `true`: the file tools refuse reads outside the working directories in every mode, unless an allow rule names the path. Written to the user settings by the answer `No, and block reads outside the working directories from now on` of auto mode's one-time choice. |
| `autoMode.classifyAllShell` | boolean | any scope turns it on | In auto mode every shell command that is not read-only goes to the classifier, whatever the allow rules say. |
| `useAutoModeDuringPlan` | boolean | any scope turns it off | `false`: plan mode does not use the auto mode's checks. |
| `env` | object of strings | per variable | Variables added to the environment of commands the shell tool runs. Applies from the next turn. The session's whole effective `env` (every scope, plus the network variables of Claude Code's `~/.claude/settings.json`, `.claude/settings.json` and `.claude/settings.local.json`) also governs the daemon's own requests for that session: proxy and `NO_PROXY`, CA and client certificate, `API_TIMEOUT_MS`, retries, the provider's key and custom headers, read per turn without changing the daemon's environment. Claude Code names are accepted under their `SXH_` names too. See [configuration.md, network](configuration.md#network). |
| `model` | string | highest scope | Model of sessions that have none set. Applies from the next model call. |
| `effortLevel` | `low`, `medium`, `high`, `xhigh`, `max` | highest scope | Reasoning effort of sessions that have none set. Applies from the next model call. |
| `promptCacheTtl` | `5m`, `1h` | highest scope | Prompt cache lifetime of the main conversation's requests (with its compaction, side questions and auto mode classifier) on an anthropic provider. Unset: `5m`, or `1h` under `ENABLE_PROMPT_CACHING_1H`. `CLAUDE_CODE_PROMPT_CACHE_TTL` / `SXH_PROMPT_CACHE_TTL` wins. See [prompt-caching.md](cc-parity/prompt-caching.md). |
| `subagentPromptCacheTtl` | `5m`, `1h` | highest scope | Prompt cache lifetime of subagents' requests. Unset: the agent definition's `experimental.cacheTtl`, else as above. `CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL` / `SXH_SUBAGENT_PROMPT_CACHE_TTL` wins. |
| `outputStyle` | string | highest scope | Output style of sessions that have none set. |
| `defaultProfile` | profile name | highest scope | Profile of new sessions whose client names none. Honoured in the user and managed scopes only. |
| `hooks` | object: event → list of `{matcher?, command, timeout?}` | all scopes run | Hook commands ([extensions.md](extensions.md)). |

Keys the daemon validates, merges, serves and writes but does not act on
(`settings.get` reports them with `status: "stored"` and a note):

| Key | Type | Status |
|---|---|---|
| `statusLine` | `{type: "command", command, padding?, refreshInterval?}` | For clients: the TUI reads it through `settings.get` (CFG-07). |
| `includeCoAuthoredBy` | boolean | Gap: `git_commit` adds no co-author trailer yet. |
| `cleanupPeriodDays` | whole number, at least 1 | Applied by the daemon (user and managed settings): sessions without activity for that many days are deleted with their files. Default 30, as in Claude Code ([retention](protocol/storage.md#retention)). |
| `enableAllProjectMcpServers`, `enabledMcpjsonServers`, `disabledMcpjsonServers` | boolean, lists | Gap: project MCP servers are approved per server with `mcp.approve` (stored in the daemon database); these keys are not consulted. |

Any other key is kept in the file untouched and reported as a warning
(`unknown key`). `$schema` is ignored.

## Permission rules

A rule is `Tool` or `Tool(specifier)`.

| Form | Meaning |
|---|---|
| `Bash` | every shell command. In `deny`, a rule without a specifier also removes the tool from what the model is offered. |
| `Bash(npm run test:*)` | prefix: `npm run test` alone or followed by arguments |
| `Bash(npm run *)` | wildcard: `*` matches any run of characters. The space matters: `Bash(ls *)` covers `ls -la` but not `lsof`; `Bash(ls*)` covers both. |
| `Read(src/**)`, `Edit(/docs/*.md)` | file rules, see below |
| `WebFetch(domain:example.com)` | the host of the call's URL (`*.example.com` covers subdomains only) |
| `mcp__github` | every tool of the MCP server `github` |
| `mcp__github__create_issue` | one MCP tool |
| `Agent(Explore)` | a subagent type |
| `git_*` | sxh tool names, with `*` wildcards in the name |

**Shell rules** match per command. An allow rule covers a compound
command (`a && b`, pipes) only when every part matches and nothing is
redirected to a file or hidden in a substitution; a deny or ask rule
applies as soon as one part matches. Wrappers (`timeout`, `nohup`,
`time`, `nice`) are stripped before matching. Shell rules match text and
are not a security boundary.

**File rules** follow `.gitignore`: `*` and `?` stay inside one path
component, `**` crosses components, and a rule naming a directory covers
everything below it.

| Anchor | Resolved against |
|---|---|
| `//path` | the filesystem root (an absolute path) |
| `~/path` | the home directory |
| `/path`, `./path` | the workspace root |
| `dir/file` (a `/` inside) | the workspace root |
| `name` (no `/`) | any depth below the workspace root |

**Tool names.** Rules take sxh tool names; Claude Code names are aliases:

| Claude Code name | sxh tools |
|---|---|
| `Bash` | `execute_shell` |
| `Read` | `read_file`, `list_directory`, and without a specifier also `search_files`, `search_text` |
| `Edit`, `NotebookEdit` | every file edit tool (`edit_file`, `write_file`) |
| `Write` | `write_file` |
| `MultiEdit` | `edit_file` |
| `LS`, `Glob`, `Grep` | `list_directory`, `search_files`, `search_text` |
| `Agent`, `Task` | `task` |
| `Skill`, `TodoWrite`, `SendMessage`, `Monitor` | `skill`, `todo_write`, `send_message`, `monitor` |
| `BashOutput`, `KillShell` | `process_output`, `process_stop` |
| `WebFetch`, `WebSearch` | `web_fetch`, `web_search` ([cc-parity/web-tools.md](cc-parity/web-tools.md)) |

`Read(path)` does not restrict `search_text` and `search_files`: their
argument is a query, not a path.

**Evaluation order** for a tool call:

1. a deny rule from any source denies;
2. plan mode denies tools that write or execute;
3. a settings `ask` rule asks;
4. `bypassPermissions` allows; `acceptEdits` allows file edits;
5. session grants, then workspace grants ("don't ask again");
6. a settings `allow` rule allows;
7. the rules of the daemon configuration file, then its default effect.

Among settings rules there is no "most specific wins": deny beats ask
beats allow. Protected paths (`.git`, `.sxh`, shell start-up files, …)
still ask unless an allow rule names exactly that file. An allow rule
must name a tool: `*` is refused (use the `bypassPermissions` mode).

## Profiles

A **profile** is a named settings file: the same keys as `settings.json`
plus an optional `"description"` shown in lists. A session has at most
one active profile; switching it changes the session's model, permission
rules and mode, environment and every other setting at once.

```json
{
  "description": "Review only: nothing is written",
  "model": "gpt-6-luna",
  "effortLevel": "high",
  "permissions": {
    "defaultMode": "plan",
    "deny": ["Edit", "Bash(git push:*)"]
  },
  "env": {"CI": "1"}
}
```

| Kind | File | Loads |
|---|---|---|
| user profile | `~/.sxh/profiles/<name>.json` (next to the user settings file) | always |
| project profile | `<workspace>/.sxh/profiles/<name>.json` (checked in) | trusted workspaces only |

- Names match `^[a-z0-9][a-z0-9_-]{0,63}$`. Other files in the
  directories are ignored.
- A project profile **shadows** a user profile of the same name (in a
  trusted workspace).
- The active profile ranks above the local, project and user files and
  below the managed policy. Lists are unioned and `env` merges per
  variable, as for every scope: a profile adds rules, it does not remove
  the rules of other scopes. A `deny` rule of any scope still wins.
- `permissions.defaultMode: "bypassPermissions"` is honoured from a
  **user** profile only. In a project profile it is ignored with a warning
  (and `profiles.save` refuses it). The managed
  `disableBypassPermissionsMode` still applies.
- `defaultProfile` inside a profile is ignored. `hooks` in a profile or in
  session settings are not run yet (ignored with a warning); `statusLine`
  is served to clients like every stored key.

**Selecting a profile.** The client names it when it creates the session
(`session.create {profile}`; launchers: `--profile <name>` or
`SXH_PROFILE`). When it names none, `defaultProfile` of the user (or
managed) settings applies, if that profile exists and is valid. The
selection is stored with the session and survives a daemon restart.
`session.configure {profile: "<name>"}` switches it (`""` = none) and
needs the **approver** role, because a profile can change the permission
rules. Subagent and fork sessions use their parent's profile and session
settings unless they have their own.

**Session settings (`--settings`).** A client may also give a session a
settings object of its own (`session.create {settings}`,
`session.configure {settings}`; a launcher resolves a file path to its
content). It ranks above the profile. It is stored in the session
configuration; `session.get` and events show the names of its `env`
variables, never their values. Values of `env` from any scope are served
to approvers only (`settings.get`, `profiles.get`).

**Clients.** `sxh --profile <name>` (or `SXH_PROFILE`) starts a session
on a profile, `sxh --settings <file-or-json>` gives it session settings
and `sxh --setting-sources user,project,local` limits the settings files
it loads, as in Claude Code (the managed policy, the flag scope and the
profile always load). `sxh profile list|show|create|edit|delete` manages
the files through the daemon; in the TUI, `/profile` lists, switches and
shows profiles and `/status` names the active one. Details:
[protocol/profiles.md](protocol/profiles.md#clients).

A profile that is deleted, or a project profile whose workspace loses its
trust, contributes nothing; the session keeps the name and `settings.get`
reports the problem. Profiles are managed with `profiles.list`,
`profiles.get`, `profiles.save` and `profiles.delete`
([protocol/profiles.md](protocol/profiles.md)); the files may also be
edited by hand and are hot-reloaded like the other settings files.

## Hot reload and invalid files

The daemon checks the files about once a second. A change applies from
the next tool call (rules, modes), model call (`model`) or turn (`env`,
directories), never in the middle of a call, and is announced with the
`settings.changed` event. Hooks are re-read with the other extension
files (within a few seconds, or at once with `extensions.reload`).

An invalid file never stops the daemon:

- a file that is not a JSON object keeps the values of its last valid
  version;
- a key with an invalid value keeps its last valid value; the other keys
  of the file apply;
- an invalid entry of a list (a malformed rule) is dropped; the other
  entries apply.

Each problem is reported by `settings.get` with file, line, column, key
and message. After a daemon restart there is no "last valid version": an
invalid key contributes nothing until it is fixed.

## Writing

`settings.update` (and the clients built on it) writes one key of one
scope: `set`, `unset`, and `add` / `remove` for lists; one `env` variable
is addressed as `env.NAME`. The write is atomic, keeps every key the
daemon does not know, and keeps the order of keys. It is refused when:

- the scope is `managed` (read-only);
- the scope is `project` or `local` and the workspace is not trusted;
- the caller is not an approver on a session of the workspace;
- the value is invalid, or the file on disk has syntax errors (the daemon
  does not overwrite what it cannot read back);
- it would make `bypassPermissions` the default without the right to
  select that mode (an admin attachment, or `permissions.allow_bypass` in
  the daemon configuration).

When the daemon creates `settings.local.json` in a git repository it adds
the file to the clone's `info/exclude`, so git ignores it without any
tracked file changing. New user and local files are created with mode
`0600` (they may hold `env` values), project files with `0644`.

## Example

`~/.sxh/settings.json`:

```json
{
  "model": "gpt-6-luna",
  "permissions": {
    "defaultMode": "acceptEdits",
    "allow": ["Bash(git status)", "Bash(git diff:*)", "Read(~/notes/**)"],
    "deny": ["Read(.env)", "Read(~/.ssh/**)", "Bash(curl:*)"]
  },
  "env": {"EDITOR": "vim"}
}
```

`<workspace>/.sxh/settings.json`:

```json
{
  "permissions": {
    "allow": ["Bash(make:*)", "Bash(go test:*)", "Edit(/docs/**)"],
    "ask": ["Bash(git push:*)"]
  },
  "hooks": {"PostToolUse": [{"matcher": "edit_file|write_file", "command": "gofmt -l ."}]}
}
```

With both files and a trusted workspace: `make test` runs silently,
`git push origin main` asks even after "don't ask again", and reading
`config/.env` is refused.

## Migrating from the daemon configuration

Nothing has to change: the `permissions` section of the daemon
configuration keeps working as the **system** layer, below every settings
file.

| Daemon configuration | Becomes | Notes |
|---|---|---|
| `permissions.default_mode` | `permissions.defaultMode` in a settings file | The settings value wins when both are set. |
| `permissions.rules[]` `{tools, resources, effect}` | `permissions.allow` / `ask` / `deny` entries | `{"tools": ["execute_shell"], "resources": ["npm test *"], "effect": "allow"}` becomes `"Bash(npm test *)"` in `allow`. Settings rules are consulted before configuration rules, so they can relax a configuration `ask`; a configuration `deny` still denies. |
| `permissions.rules[]` selected by `effects` (`write`, `network`, …) | stays in the daemon configuration | Settings rules select tools by name only. The shipped defaults (shell, writes and network ask) are such rules. |
| `permissions.default_effect` | stays in the daemon configuration | |
| `permissions.allow_bypass` | stays in the daemon configuration | A settings file can only restrict (`disableBypassPermissionsMode`). |
| `permissions.disable_auto_mode` | `permissions.disableAutoMode: "disable"` in a settings file | Either one turns the auto mode off. |
| `auto_mode.allow`, `.soft_deny`, `.hard_deny`, `.environment` | `autoMode.*` in the user, flag, profile or managed settings | The lists are joined, the configuration's entries first. |
| `auto_mode.classify_all_shell`, `auto_mode.use_during_plan` | `autoMode.classifyAllShell`, `useAutoModeDuringPlan` | The stricter value wins. |
| `auto_mode.provider`, `auto_mode.model`, `auto_mode.timeout` | stay in the daemon configuration | The classifier's model (default: the session's, which also answers when the configured one fails) and the time one decision may take (default `60s`). |
| `hooks` | `hooks` in a settings file | Same shape. Both sources run. |
| `<workspace>/.sxh/settings.json` with `hooks` only | unchanged | The file is now the project scope and takes the other keys too. |
| "Don't ask again in this workspace" grants | unchanged | They stay in the daemon database (`permission.rules.*`), separate from the settings files. |
