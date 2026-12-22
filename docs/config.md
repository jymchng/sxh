# Settings reference

sxh reads Claude Code's `settings.json` files, with sxh's names (`.sxh`
for `.claude`, `~/.sxh.json` for `~/.claude.json`,
`/etc/sxh/managed-settings.json` for `/etc/claude-code/...`). Every key
of Claude Code 2.1.337's schema is known to sxh, validated with Claude
Code's rules and merged with Claude Code's rules; sxh adds its own keys
(`providers`, `daemon`, `defaultProfile` and the client keys) to the same
files. This page is the reference of the files, their precedence, the
merge and validation rules, the `env` block and every key. The practical
guide is [configuration.md](configuration.md); the daemon's own keys are
in [daemon-settings.md](daemon-settings.md).

The daemon is the reader: it merges and validates the files, applies
them, watches them for changes and serves them over the protocol
([protocol/settings.md](protocol/settings.md)). Clients change them with
`settings.update`; you may also edit the files by hand, or from the
shell with `sxh config` (`set`, `add`, `get --show-origin`, `list`,
`keys`, `describe <key>`, `edit`, `validate`: [cli.md](cli.md#sxh-config-sxh-only),
[configuration.md, Quick start](configuration.md#quick-start)), which
needs no daemon.

## Files and precedence

| Source | File | Who sets it | Loads |
|---|---|---|---|
| `managed` | `/etc/sxh/managed-settings.json` (macOS: `/Library/Application Support/sxh/managed-settings.json`), then `managed-settings.d/*.json` beside it | the machine's administrator; never written by sxh | always |
| `flag` | the settings a client gave the session (`sxh --settings <file-or-json>`), and the session's profile ([Profiles](#profiles)) | you, for one session | always |
| `local` | `<workspace>/.sxh/settings.local.json` | you, for one workspace; git-ignored | trusted workspaces only |
| `project` | `<workspace>/.sxh/settings.json` | the team; checked in | trusted workspaces only |
| `user` | `~/.sxh/settings.json` (`$SXH_CONFIG_DIR/settings.json`) | you, for every workspace | always |
| `system` | `sxh-daemon --settings` (the daemon's own flag settings) | the machine's owner | always |
| `global` | the `env` of `~/.sxh.json` | you | always (only `env` is read) |

Precedence, highest first:
**managed > flag (session settings > profile) > local > project > user > system > global**,
as Claude Code's `user < project < local < flag < policy`.

- **Managed drop-ins.** The files of `managed-settings.d/` whose name
  ends in `.json` and does not start with `.` merge over the managed file
  in name order, each with the rules below; a drop-in with an error is
  skipped alone. sxh-daemon reads the same list for its own keys.
- **`--setting-sources user,project,local`** limits which of the user,
  project and local files load (`""` loads none of them); the managed
  files and the flag scope always load, as in Claude Code.
- A session's own configuration (`session.configure`, `--model`,
  `--permission-mode`, `--effort`) is not a file: it wins over the
  `model`, `effortLevel`, `outputStyle` and `permissions.defaultMode`
  settings, which are defaults for sessions that set nothing.
  `permissions.deny`, `disableBypassPermissionsMode`, `disableAutoMode`,
  `availableModels`, `deniedModels` and `maxEffortLevel` bind the
  session's own choices too.
- Project and local files load only for a trusted workspace
  (`workspace.trust.set`); `settings.get` lists them as skipped until
  then. A session whose client cannot ask (a non-interactive run) in a
  folder nobody has trusted loads them anyway, as Claude Code's `-p`,
  but ignores their `permissions.allow` entries with Claude Code's
  message ("Ignoring 2 permissions.allow entries from
  .sxh/settings.json: this workspace has not been trusted. …").
- `SXH_SETTINGS_USER_FILE` (an absolute path) replaces the user file.
- `--managed-settings <json>` (Claude Code's SDK parent tier) gives a
  session managed settings of its own: only what restricts is kept, and
  it is the managed scope alone when no managed file exists; under
  managed files it is left out unless they set
  `parentSettingsBehavior: "merge"` (then it merges under them).
- **A managed source is read value by value** (as Claude Code). A user,
  project or local file with a schema error is skipped whole; a managed
  file, a drop-in or `--managed-settings` never is, so a typo cannot
  drop the policy. A switch that can only restrict takes its
  restrictive value (`allowManagedHooksOnly` true,
  `permissions.disableBypassPermissionsMode` "disable",
  `enableAllProjectMcpServers` false, `sandbox.enabled` true, …); a
  block that should be an object and is not gives every such switch
  below it that value; an allowlist (`availableModels`,
  `allowedMcpServers`, `strictKnownMarketplaces`, …) becomes empty;
  `permissions.allow`, `additionalDirectories` and `defaultMode` are
  withheld while `deny` or `ask` beside them cannot be read (the same
  for `autoMode` and the sandbox's network and filesystem lists); any
  other invalid field is ignored alone. `sxh doctor` and `/status` list
  each repair as a warning.

## Merging

Claude Code merges the sources lowest first, and so does sxh:

| Value | Rule |
|---|---|
| scalar (string, number, boolean) | the highest source that sets it wins |
| object | merged member by member, with the same rules at every depth |
| list | concatenated lower source first, duplicates dropped (`permissions.allow`, `deny`, `ask`, `hooks.<Event>`, `companyAnnouncements`, …) |
| `env` | per variable: the highest source that sets a variable wins |

Exceptions, as Claude Code's:

| Key | Rule |
|---|---|
| `fallbackModel`, `modelPicker` | the highest source that sets the key replaces it whole |
| `extraKnownMarketplaces`, `managedMcpServers` | merged one level deep: a higher source's entry replaces the same entry whole |
| `availableModels`, `enforceAvailableModels`, `deniedModels`, `modelPicker` | when the managed files set the key, their value (the managed files merged among themselves) replaces the merged one: a user list cannot widen a managed one |
| `maxEffortLevel`, `remoteControl.shareHostProfile` | the lowest value of any source wins |
| `disableClaudeAiConnectors`, `disableArtifact`, `permissions.denyInsteadOfPrompting` | `true` in any source wins |
| `enableArtifact` | `false` in any source wins |

Some keys are read with their own rule rather than the merged value:
`permissions.blockReadsOutsideWorkingDirectories` and
`autoMode.classifyAllShell` are on when any source turns them on,
`useAutoModeDuringPlan` is off when any source turns it off, and
`disableAutoMode` or `permissions.disableAutoMode` set to `"disable"` by
any source turns the auto mode off.

## Validation

As in Claude Code:

- A file that is not JSON, or whose top level is not an object, is
  **skipped whole** ("Invalid or malformed JSON").
- A value that does not match the schema **skips the whole file**, not
  just the key ("Expected number, but received string", "Invalid value.
  Expected one of: …"). Other sources still load.
- **Unknown keys are tolerated** without a word: they stay in the file
  and are not reported.
- A **malformed permission rule** drops only that rule ("Invalid
  permission rule "Bash(ls" was skipped: Malformed Tool(content) rule.
  …"); the rest of the file loads.
- The **lenient keys** (marked in the table below, for example
  `effortLevel`, `maxEffortLevel`, `modelSettings`, `spinnerVerbs`) are
  treated as unset when their value is invalid; the file loads.
- A key a source may not set (the "Only from" column: `autoMode` from a
  project file, a managed-only key from the user file, sxh's daemon keys
  from a project file) is ignored with a note; the file loads.

The messages are Claude Code's, with its "Suggested fix" and "Learn
more" link where it has them (`permissions.defaultMode`,
`cleanupPeriodDays`, `env` values, rule lists, `additionalDirectories`,
`apiKeyHelper`, `includeCoAuthoredBy`).

Where the problems are shown:

| Where | What |
|---|---|
| interactive start of `sxh` | the **Settings Error** dialog (a file is skipped) or **Settings Warning** (only rules were dropped): the files and their problems, the suggestions, and `Fix with sxh` (sends a prompt asking the model to fix them), `Exit and fix manually`, `Continue without these settings`. Esc exits after an error and continues after a warning. |
| `sxh doctor` | the "Invalid settings" list: `- <file> › <key>: <message>`, with `  Suggested fix: …` |
| `sxh -p` | nothing, as Claude Code (the files are skipped silently) |
| `settings.get` | `validation_errors` (Claude Code's list) and `diagnostics` (with line and column, and sxh's notes) |

sxh's own keys are validated the same way: `providers` and `daemon` with
the daemon's own loader, so a file sxh-daemon would refuse is reported
wherever the settings are checked.

**Hot reload.** The daemon checks the files about once a second; a
change applies from the next tool call (rules, modes), model call
(`model`, effort) or turn (`env`, directories), and is announced with
`settings.changed`. A file that becomes invalid while the daemon runs is
skipped whole like any invalid file, but its **last valid version stays
in effect** until it is fixed (`kept_last_valid` in the diagnostics): a
typo made while sessions run does not drop the file's deny rules.
Claude Code also watches its settings files and applies an edit while
it runs ([cc-parity/settings-reload.md](cc-parity/settings-reload.md));
after a daemon restart an invalid file contributes nothing.

## The `env` block

`env` is an object of strings; numbers and booleans are turned into
strings. Sources, lowest first: the `env` of `~/.sxh.json`, then the
user, project, local, flag and managed files; a higher source wins per
variable. The result **replaces the inherited value** of the same
variable in every command the session runs (shell commands, hooks,
status line, MCP servers started for it), from the next turn. The
network and provider variables of the session's `env` (proxy and
`NO_PROXY`, CA and client certificate, `API_TIMEOUT_MS`, retries, the
provider's key and custom headers) also govern the daemon's own requests
for that session ([configuration.md](configuration.md#the-env-block)).

An entry is ignored with Claude Code's message (`Env key X from user
settings is ignored: it isn't a valid environment variable name.`) when
its name is not a variable name or its value contains a NUL character.

**Variables refused from project and local files.** A repository cannot
set the variables Claude Code refuses from `projectSettings` and
`localSettings` (section 7.2 of the study: `HOME`, `PATH`-like system
variables, `XDG_*`, `TMPDIR`, the `OTEL_*` exporters, `CLAUDE_CONFIG_DIR`
and the other `CLAUDE_CODE_*` internals; the list is
`internal/settings/env_names.go`), nor sxh's own
(`SXH_CONFIG_DIR`, `SXH_DATA_DIR`, `SXH_RUNTIME_DIR`, `SXH_SOCKET_PATH`,
`SXH_DAEMON_SETTINGS`, `SXH_SETTINGS_USER_FILE`,
`SXH_SETTINGS_MANAGED_FILE`, `SXH_DB_PATH`, `SXH_ARTIFACTS_DIR`,
`SXH_EXTENSIONS_USER_DIR`, `SXH_REQUIRE_TRUST`, `SXH_AUTH_TOKEN`). The
`SXH_` spelling of a refused `CLAUDE_` name is refused too. Messages, as
Claude Code's:

- `HOME in .sxh/settings.json is ignored — project-scoped settings can't
  set this key. Set it in ~/.sxh/settings.json or managed settings
  instead.`
- variables that only turn something off (`DISABLE_TELEMETRY`,
  `DO_NOT_TRACK`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`, …) are
  accepted with a true value;
- `CLAUDE_CODE_ENABLE_CFC` only with `"0"`,
  `CLAUDE_CHROME_PERMISSION_MODE` only with `"ask"`,
  `CLAUDE_CODE_MODEL_CATALOG` only with `"off"`,
  `BUN_ENABLE_CRASH_REPORTING` only with a false value, each with
  Claude Code's message.

Claude Code reduces a project's `env` to an allowlist (its section 7.3)
in a session that ignores the persisted trust
(`--ignore-persisted-trust`, `CLAUDE_CODE_IGNORE_PERSISTED_TRUST`) or a
remote session. sxh has `--ignore-persisted-trust` (and
`SXH_IGNORE_PERSISTED_TRUST`): such a session, like a session that
cannot ask in a folder nobody trusted, reads the project's files and
applies the project's `env` as Claude Code's `-p` does, without the
allowlist; sxh has no remote sessions.

## Keys

What sxh does with a key:

- **applied**: the daemon (or, for client keys, the client) acts on the
  value; the note says how.
- **stored**: the value is validated, merged, served by `settings.get`
  and written by `settings.update`, but sxh has no such feature; the note
  says why.

The most used keys:

| Key | Effect in sxh |
|---|---|
| `permissions.allow`, `ask`, `deny` | the permission rules ([Permission rules](#permission-rules)) |
| `permissions.defaultMode` | the start mode of sessions that set none; `"manual"` is `"default"`; `bypassPermissions` only from the user and managed files, user profiles and session settings |
| `permissions.additionalDirectories` | extra roots for the file tools |
| `permissions.disableBypassPermissionsMode`, `disableAutoMode` | forbid those modes |
| `autoMode.*`, `useAutoModeDuringPlan` | the auto mode classifier's rules ([protocol/permissions.md](protocol/permissions.md#auto-mode)); `autoMode` only from the user, flag and managed files |
| `env` | [The env block](#the-env-block) |
| `model` | the model of sessions that set none: an alias, a model id or `provider/model` |
| `availableModels`, `deniedModels`, `enforceAvailableModels`, `availableModelsMatch` | the models a session may select, as Claude Code: unset allows every model, a list what it names (a family alias the whole family, a version prefix the ids that extend it, `availableModelsMatch: "exact"` only exact ids), an empty list only the default model; the default model is exempt unless `enforceAvailableModels`; `deniedModels` (managed only) subtracts. `/model` and `session.configure` refuse the others with `Model 'x' is not available. Your organization restricts model selection.`; a family alias whose newest model is not allowed gives the newest allowed one; `sxh --model x`, a settings `model` and `ANTHROPIC_MODEL` outside them run on the default model and print `Model "x" is restricted by your organization's settings. Using <default> instead.` on stderr; with `enforceAvailableModels` a default model outside the list gives way to the model it replaced as default, else to the first entry's; a skill's, command's or subagent's `model` outside them gives an allowed model of its family or the session's; prompt hooks and the small, fast model follow only `deniedModels`; `/model` lists only allowed models |
| `fallbackModel` | models tried in order when a turn's model is overloaded or not available (`--fallback-model` wins over every file), with Claude Code's notice `Switched to X due to high demand for Y` |
| `alwaysThinkingEnabled` | `false` turns reasoning off; absent or `true`, models that support thinking think by default (`--thinking`) |
| `modelPicker` | the rows of the `/model` picker (labels, descriptions), added after the provider models or replacing them |
| `effortLevel`, `modelSettings.<model>.effortLevel`, `maxEffortLevel`, `modelSettings.<model>.maxEffortLevel` | the effort of every model call: the session's own, else the model's, else `effortLevel`, clamped to the lowest ceiling |
| `language` | Claude Code's "# Language" section of the system prompt |
| `outputStyle` | the output style of sessions that set none |
| `hooks` | hook commands; the hooks of every source run ([extensions.md](extensions.md)) |
| `cleanupPeriodDays` | sessions idle for that many days are deleted (default 30) |
| `statusLine` | the TUI's status line command |
| `apiKeyHelper`, `sandbox` | read by sxh-daemon ([daemon-settings.md](daemon-settings.md)) |
| `providers`, `daemon` | sxh's extension: the model providers and the daemon's own settings ([daemon-settings.md](daemon-settings.md)); only from the user, flag and managed files |
| `defaultProfile` | the profile of sessions that name none; user and managed files only |

Every key follows. "Only from" lists the sources that may set the key
(empty: all); "Merge" the key's own merge rule (empty: the default).

<!-- keys:begin (generated by internal/settings/docgen_test.go) -->

### Claude Code's keys

| Key | Type | Description | Only from | Merge | sxh |
|---|---|---|---|---|---|
| `$schema` | string | JSON Schema reference for Claude Code settings |  |  | stored: Editor support only; no program reads it. |
| `apiKeyHelper` | string | Path to a script that outputs authentication values |  |  | applied: Daemon-level: the key helper of the default provider when that provider names none (user, flag and managed settings; docs/daemon-settings.md). |
| `customHeadersHelper` | string | Command that outputs a JSON object of HTTP headers to add to model requests. | user, flag, managed |  | applied: Daemon-level: the header helper of the default provider when that provider names none (user, flag and managed settings); its JSON object of headers is added to the provider's model requests, which then follow no redirect. It never makes a provider, so it causes no request to Anthropic by itself. |
| `proxyAuthHelper` | string | Shell command that outputs a Proxy-Authorization header value (EAP) |  |  | applied: Daemon-level (user, flag and managed settings): with CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER, its output is the Proxy-Authorization of the daemon's requests through the proxy, kept CLAUDE_CODE_PROXY_AUTH_HELPER_TTL_MS (best guess, docs/differences-from-cc.md). |
| `awsCredentialExport` | string | Path to a script that exports AWS credentials |  |  | stored: sxh reaches models through the daemon's providers (docs/daemon-settings.md), which have no AWS, Google Cloud or proxy credential helper. |
| `awsAuthRefresh` | string | Path to a script that refreshes AWS authentication |  |  | stored: sxh reaches models through the daemon's providers (docs/daemon-settings.md), which have no AWS, Google Cloud or proxy credential helper. |
| `gcpAuthRefresh` | string | Command to refresh GCP authentication (e.g., gcloud auth application-default login) |  |  | stored: sxh reaches models through the daemon's providers (docs/daemon-settings.md), which have no AWS, Google Cloud or proxy credential helper. |
| `processWrapper` | string | Corporate launcher argv prefix for the background-agent supervisor, the sessions and workers it hosts, and the other covered background processes listed in the Claude Code corporate-launcher documenta… | user, flag, managed |  | applied: The corporate launcher: an argv prefix for the processes sxh starts of itself (sxh-daemon and its restart, the pull-request watcher, teammate panes); CLAUDE_CODE_PROCESS_WRAPPER wins when set. Read when sxh-daemon starts. |
| `policyHelper` | object | Executable that computes managed settings at startup. | managed |  | applied: Run by sxh-daemon from the managed settings at start and every refreshIntervalMs; its output's managedSettings replace the managed tier (best guess of the helper's exchange, docs/differences-from-cc.md). Lenient: an invalid value is treated as unset. |
| `policyHelpers` | object of any | Per-OS variant of policyHelper, keyed by platform: macos, linux, windows, wsl, plus an optional "default" entry that is a STATIC settings payload (a JSON object of managed settings, not a helper). | managed |  | applied: Per-OS policy helpers (path, or an inline sh script), with retries, onFailure, outputBehavior and static defaultSettings / default payloads, run by sxh-daemon from the managed settings (best guess of the helper's exchange, docs/differences-from-cc.md). Lenient: an invalid value is treated as unset. |
| `fileSuggestion` | object | Custom file suggestion configuration for @ mentions |  |  | applied: The TUI runs the command for @ completion (stdin {session_id, cwd, hook_event_name, query}; the paths are its stdout lines), under the statusLine hook policy. |
| `fileSuggestion.type` | `command` | Member of `fileSuggestion`. |  |  | applied: The TUI runs the command for @ completion (stdin {session_id, cwd, hook_event_name, query}; the paths are its stdout lines), under the statusLine hook policy. |
| `fileSuggestion.command` | string | Member of `fileSuggestion`. |  |  | applied: The TUI runs the command for @ completion (stdin {session_id, cwd, hook_event_name, query}; the paths are its stdout lines), under the statusLine hook policy. |
| `respectGitignore` | boolean | Whether file picker should respect .gitignore files (default: true). |  |  | applied: The TUI's @ completion lists ignored files too when false (workspace.files respect_gitignore, feature workspace_files_ignored). |
| `breakReminder` | object | Opt-in break reminder. |  |  | stored: Claude Code 2.1.337 does not ship the wellbeing nudges ("Wellbeing settings aren't available in this version"), so the key has no effect there either. |
| `breakReminder.enabled` | boolean | Show a friendly nudge after sustained continuous use (default false). |  |  | stored: Claude Code 2.1.337 does not ship the wellbeing nudges ("Wellbeing settings aren't available in this version"), so the key has no effect there either. |
| `breakReminder.intervalMinutes` | integer > 0 | Minutes of continuous use before the reminder fires (default 30). |  |  | stored: Claude Code 2.1.337 does not ship the wellbeing nudges ("Wellbeing settings aren't available in this version"), so the key has no effect there either. |
| `breakReminder.breakThresholdMinutes` | integer > 0 | Minutes of inactivity that count as a break and reset the timer (default 10) |  |  | stored: Claude Code 2.1.337 does not ship the wellbeing nudges ("Wellbeing settings aren't available in this version"), so the key has no effect there either. |
| `breakReminder.message` | string | Custom reminder text. |  |  | stored: Claude Code 2.1.337 does not ship the wellbeing nudges ("Wellbeing settings aren't available in this version"), so the key has no effect there either. |
| `quietHours` | object | Opt-in quiet hours. |  |  | stored: Claude Code 2.1.337 does not ship the wellbeing nudges ("Wellbeing settings aren't available in this version"), so the key has no effect there either. |
| `quietHours.enabled` | boolean | Show a one-time nudge when you start or keep using the CLI inside your quiet-hours window (default false). |  |  | stored: Claude Code 2.1.337 does not ship the wellbeing nudges ("Wellbeing settings aren't available in this version"), so the key has no effect there either. |
| `quietHours.start` | string matching `^([01]?\d\|2[0-3]):[0-5]\d$` | Start of the quiet-hours window, 24-hour local time "HH:MM". |  |  | stored: Claude Code 2.1.337 does not ship the wellbeing nudges ("Wellbeing settings aren't available in this version"), so the key has no effect there either. |
| `quietHours.end` | string matching `^([01]?\d\|2[0-3]):[0-5]\d$` | End of the quiet-hours window, 24-hour local time "HH:MM". |  |  | stored: Claude Code 2.1.337 does not ship the wellbeing nudges ("Wellbeing settings aren't available in this version"), so the key has no effect there either. |
| `cleanupPeriodDays` | integer > 0 | Number of days to retain chat transcripts before automatic cleanup (default: 30). |  |  | applied: Sessions without activity for that many days are deleted with their files (default 30). The sweep is daemon-wide: the user and managed settings count. |
| `desktopSessionCleanupPeriodDays` | integer >= 0 | Retention ceiling in days for session transcripts created or last written by a desktop-host surface (Claude Desktop, Cowork), which are otherwise exempt from the cleanupPeriodDays sweep. |  |  | stored: Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have. |
| `syncClaudeAiSkills` | boolean | Set to false to turn off syncing of the skills you have enabled on claude.ai. | user, local, flag, managed |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `syncClaudeAiPlugins` | boolean | Set to false to turn off syncing of the plugins you have enabled on claude.ai. | user, local, flag, managed |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `skillListingMaxDescChars` | integer > 0 | Per-skill description character cap in the skill listing sent to Claude (default: 1536). |  |  | applied: Each skill's description in the model's skill listing (with its when_to_use) is cut at this many characters with … (default 1536). |
| `skillListingBudgetFraction` | number > 0 <= 1 | Fraction of the context window (in characters) reserved for the skill listing sent to Claude (default: 0.01 = 1%). |  |  | applied: The skill listing fits in this share (default 0.01) of the model's context window at 4 characters a token (SLASH_COMMAND_TOOL_CHAR_BUDGET replaces it); past it, the remaining skills are listed by name only. |
| `wslInheritsWindowsSettings` | boolean | When set to true in either admin-only Windows source — the HKLM SOFTWARE/Policies/ClaudeCode registry key or C:/Program Files/ClaudeCode/managed-settings.json — WSL reads managed settings from the ful… | managed |  | stored: sxh's managed policy is one folder (/etc/sxh/managed-settings.json and managed-settings.d, or CLAUDE_CODE_MANAGED_SETTINGS_PATH): no MDM source or Windows registry. |
| `env` | object of string | Environment variables to set for Claude Code sessions |  |  | applied: Variables of the commands the session runs; they replace inherited values of the same name. Network and provider variables also govern the daemon's requests for the session. |
| `attribution` | boolean or object | Customize attribution text for commits and PRs. |  |  | stored: sxh adds no attribution text to commits or pull requests, so there is nothing to change. |
| `attributionProject` | string | The claude.ai Project this session names for your organization's usage reports: the Project's ID, starting with "claude_proj_" or "chan_", or the UUID of a "claude_proj_" Project. |  |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `attributionProjectPolicy` | object | Your organization's default for attributionProject. | managed |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `attributionProjectPolicy.default` | string | The Project used when neither CLAUDE_CODE_ATTRIBUTION_PROJECT nor attributionProject names one: its ID, starting with "claude_proj_" or "chan_", or the UUID of a "claude_proj_" Project. | managed |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `includeCoAuthoredBy` | boolean | Deprecated: Use attribution instead. |  |  | stored: sxh adds no co-author trailer to commits, so there is nothing to switch off. |
| `includeGitInstructions` | boolean | Include built-in commit and PR workflow instructions in Claude's system prompt (default: true) |  |  | stored: sxh's system prompt has no separate commit and pull request section. |
| `permissions` | object | Tool usage permissions configuration |  |  | applied: See the permissions.* keys. |
| `permissions.allow` | list of permission rule | List of permission rules for allowed operations |  |  | applied: Matching tool calls run without asking. |
| `permissions.deny` | list of permission rule | List of permission rules for denied operations |  |  | applied: Matching tool calls are refused. A deny rule of any source beats every allow rule. |
| `permissions.ask` | list of permission rule | List of permission rules that should always prompt for confirmation |  |  | applied: Matching tool calls always ask. |
| `permissions.defaultMode` | `acceptEdits`, `auto`, `bypassPermissions`, `default`, `dontAsk`, `plan` | Default permission mode when Claude Code needs access ('manual' is accepted as an alias for 'default') |  |  | applied: Permission mode of sessions that have none set; "manual" is read as "default". bypassPermissions is honoured from the user and managed settings, user profiles and session settings only. |
| `permissions.disableBypassPermissionsMode` | `disable` | Disable the ability to bypass permission prompts |  |  | applied: "disable" forbids the bypassPermissions mode. |
| `permissions.blockReadsOutsideWorkingDirectories` | boolean | Refuse file-tool reads (Read, Grep, Glob, LSP) outside the working directories in every permission mode; true in any settings source wins. |  |  | applied: The file tools refuse reads outside the working directories in every mode; a shell command naming such a path asks. True in any source wins. |
| `permissions.blockFileToolReadsOutsideWorkingDirectories` | boolean | For the program that starts Claude Code: read only from --settings at the launch; ignored in settings sent to a running session and in user, project, local and managed settings. | flag |  | stored: Read by Claude Code only from the program that starts it (the desktop app, the SDK); sxh has no such host. |
| `permissions.blockWritesOutsideWorkingDirectories` | boolean | Refuse file-tool writes (Write, Edit, NotebookEdit) outside the working directories in every permission mode; true in any settings source wins. |  |  | applied: The file tools refuse writes outside the working directories (and to settings files inside them) in every mode, with Claude Code's text; no allow rule lifts it; the session's plan file, job folder and project memory are let through. true in any source wins and latches for the session. |
| `permissions.blockReadsExemptPaths` | list of string | For the program that starts Claude Code: read only from --settings and from settings that program sends while the session runs; ignored in user, project, local and managed settings. | flag |  | stored: Read by Claude Code only from the program that starts it (the desktop app, the SDK); sxh has no such host. Lenient: an invalid value is treated as unset. |
| `permissions.workingDirectoriesAsGiven` | list of string | For the program that starts Claude Code: read only from --settings and from settings that program sends while the session runs; ignored in user, project, local and managed settings. | flag |  | stored: Read by Claude Code only from the program that starts it (the desktop app, the SDK); sxh has no such host. Lenient: an invalid value is treated as unset. |
| `permissions.workingDirectoriesExclude` | list of string | For the program that starts Claude Code: read only from --settings and from settings that program sends while the session runs; ignored in user, project, local and managed settings. | flag |  | stored: Read by Claude Code only from the program that starts it (the desktop app, the SDK); sxh has no such host. Lenient: an invalid value is treated as unset. |
| `permissions.disableAutoMode` | `disable` | Disable auto mode |  |  | applied: "disable" turns the auto mode off: sessions cannot select it and do not start in it. |
| `permissions.denyInsteadOfPrompting` | boolean | Never wait for a person to answer a tool permission prompt: a call that would prompt is denied at once, the model is told, and the turn carries on. | user, flag, managed | true wins | applied: A call that would prompt is denied at once with Claude Code's text after rules, mode, classifier and PermissionRequest hooks; 20 refusals in a row cancel the turn; AskUserQuestion and the plan mode tools are not offered; MCP elicitations are cancelled; subagents inherit it. |
| `permissions.webFetchAllowRulesSkipAsk` | boolean | Managed settings only (Claude Code 2.1.345; the bundle carries no schema text): WebFetch fetches the sites that a WebFetch(domain:...) allow rule names without asking, even if an ask rule makes it ask… | managed |  | applied: Managed settings only: a WebFetch(domain:…) allow rule that covers the site answers before the ask rules, so an ask rule on WebFetch asks only about the other sites. Deny rules still win. Lenient: an invalid value is treated as unset. |
| `permissions.additionalDirectories` | list of string | Additional directories to include in the permission scope |  |  | applied: Directories the file tools may use besides the workspace root. |
| `additionalDirectoryConfigRoots` | object of string | For the program that starts Claude Code only: read from --settings and from settings that program sends while the session runs; ignored in settings files. | flag |  | stored: Read by Claude Code only from the program that starts it (the desktop app, the SDK); sxh has no such host. Lenient: an invalid value is treated as unset. |
| `model` | string | Override the default model used by Claude Code |  |  | applied: Model of sessions that have none set: an alias, a model id or provider/model. Below /model, --model and the ANTHROPIC_MODEL (SXH_ANTHROPIC_MODEL) environment variable, above ANTHROPIC_DEFAULT_MODEL. |
| `fallbackModel` | list of string | Fallback model(s) tried in order when the primary model is overloaded or unavailable. |  | replaced whole | applied: The models a turn switches to, in order, when its model stays overloaded (two consecutive 503/529 or 5xx answers) or is not available (unknown model, no access), with Claude Code's notice (model.fallback notice); "default" is the default model, references are provider/model, aliases or ids; models outside availableModels or in deniedModels are skipped. --fallback-model (the flag scope) wins over every file. The next turn tries the main model again. Without it the provider's fallback_model applies. |
| `availableModels` | list of string | Allowlist of models that users can select. |  | managed re-asserted | applied: The models a session may select: session.configure refuses the others and a settings "model" outside the list is ignored. The default model stays available unless enforceAvailableModels is true. A managed value replaces every other source's. |
| `enforceAvailableModels` | boolean | When true and availableModels is a non-empty array, the Default model selection is also constrained: if the default model for the user tier is not in availableModels, Default resolves to the first all… |  | managed re-asserted | applied: With true the default model must be in availableModels too. A managed value replaces every other source's. |
| `availableModelsMatch` | `prefix`, `exact` | How availableModels entries match model IDs. | managed |  | applied: "exact" makes availableModels entries match one model id instead of a family or a prefix (managed settings). |
| `deniedModels` | list of string | Models users cannot select, even when availableModels allows them. | managed | managed re-asserted | applied: Models no session may select, whatever availableModels says: session.configure refuses them and a settings "model" naming one is ignored (managed settings). |
| `modelOverrides` | object of string | Override mapping from Anthropic model ID (e.g. |  |  | stored: sxh maps model names per provider in the daemon's `providers` key (aliases, allowedModels). |
| `modelPicker` | object | Curate the /model picker: an ordered list of models with your own labels, independent of the built-in lineup and of Claude Code releases. | user, flag, managed | replaced whole | applied: Shapes model.list for a session (feature model_picker): the rows follow the provider models in their order with their labels and descriptions, or replace them (replaceBuiltInOptions: only the default model stays); availableModels and deniedModels apply to the rows; model.list picker carries the resolved rows. |
| `modelPicker.options` | list of object | Rows to show in the /model picker, in order. | user, flag, managed |  | applied: Shapes model.list for a session (feature model_picker): the rows follow the provider models in their order with their labels and descriptions, or replace them (replaceBuiltInOptions: only the default model stays); availableModels and deniedModels apply to the rows; model.list picker carries the resolved rows. |
| `modelPicker.replaceBuiltInOptions` | boolean | When true, the picker shows only the Default row and these options — the built-in lineup, gateway-discovered models and ANTHROPIC_CUSTOM_MODEL_OPTION are hidden. | user, flag, managed |  | applied: Shapes model.list for a session (feature model_picker): the rows follow the provider models in their order with their labels and descriptions, or replace them (replaceBuiltInOptions: only the default model stays); availableModels and deniedModels apply to the rows; model.list picker carries the resolved rows. |
| `modelPricing` | object | Price usage at your organization's contracted rates instead of list price. | managed |  | applied: Managed settings only. overrides prices a model id at the given USD-per-million-token rates (a longPrompt row for prompts above its size) in place of the daemon's `providers` prices; multiplier scales the price of the other models. Every spend figure follows (/usage, the status line, total_cost_usd, --max-budget-usd). |
| `modelPricing.multiplier` | number > 0 <= 10 | Member of `modelPricing`. | managed |  | applied: Managed settings only. overrides prices a model id at the given USD-per-million-token rates (a longPrompt row for prompts above its size) in place of the daemon's `providers` prices; multiplier scales the price of the other models. Every spend figure follows (/usage, the status line, total_cost_usd, --max-budget-usd). |
| `modelPricing.overrides` | object of object | Member of `modelPricing`. | managed |  | applied: Managed settings only. overrides prices a model id at the given USD-per-million-token rates (a longPrompt row for prompts above its size) in place of the daemon's `providers` prices; multiplier scales the price of the other models. Every spend figure follows (/usage, the status line, total_cost_usd, --max-budget-usd). |
| `modelCatalogUrl` | string | URL of the published model-catalog document Claude Code reads for sessions the model-selector service does not serve per user: first-party sessions with no claude.ai login (an API key or Console key, … | managed |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `modelCatalogPublicKey` | string | PEM-encoded RSA public key (SubjectPublicKeyInfo, "-----BEGIN PUBLIC KEY-----", at least 2048 bits) that a self-hosted model-catalog document named by modelCatalogUrl must be signed with: the ".raw-si… | managed |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `enableAllProjectMcpServers` | boolean | Whether to automatically approve all MCP servers in the project |  |  | applied: true approves every server of the project's .mcp.json without asking. |
| `enabledMcpjsonServers` | list of string | List of approved MCP servers from .mcp.json |  |  | applied: The .mcp.json servers approved by name; the approval dialog writes it in the local settings file. |
| `disabledMcpjsonServers` | list of string | List of rejected MCP servers from .mcp.json |  |  | applied: The .mcp.json servers rejected by name; a rejection beats an approval of any scope. |
| `disableClaudeAiConnectors` | boolean | When true in any settings source, claude.ai MCP cloud connectors are not auto-fetched or connected, and a claudeai-proxy server passed explicitly (e.g. |  | true wins | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `skillOverrides` | object of `on`, `name-only`, `user-invocable-only`, `off` | Per-skill listing overrides keyed by skill name. |  |  | applied: Per user or project skill: name-only lists it without its description; user-invocable-only hides it from the model but keeps /name; off hides it from both (skills.list reports the override). |
| `disableBundledSkills` | boolean | Disable the skills and workflows that ship with Claude Code: bundled skills and workflows are removed entirely; built-in slash commands stay typable but are hidden from the model. |  |  | applied: true removes the bundled skills (dataviz, update-config, verify, debug, simplify, batch, fewer-permission-prompts, loop, run, run-skill-generator, code-review, artifact-design, artifact-diagramming, design-sync) from the "/" menu and the model's listing; /doctor stays, /security-review stays typable but hidden from the model. CLAUDE_CODE_DISABLE_BUNDLED_SKILLS does the same. |
| `disableDirectMcpSkills` | boolean | When true in managed settings, Claude Code lists and loads no skill of an MCP server that it connects to directly, reads no listed file of a loaded one, and lists no directory of the server. | managed |  | applied: true in the managed settings lists and loads no skill of an MCP server and reads none of a connected one; each server keeps its tools. sxh has no plans, so these skills are on unless the managed settings set it. In a user, project or local settings file it has no effect. |
| `disableMcpEvents` | boolean | When true in managed settings, Claude Code subscribes to no MCP events, and a running subscription ends. | managed |  | applied: true in the managed settings refuses McpEvents (listing and subscribing) and stops every running MCP event subscription with a notice. sxh has no plans, so MCP events are on unless the managed settings set it. |
| `managedMcpServers` | object of object | MCP servers the organization provides to every user, keyed by server name, each with the .mcp.json entry shape; only "http" and "sse" servers are accepted (nothing that names a program to run, no ${VA… | managed | one level deep | applied: MCP servers the organization delivers (http and sse only, no ${VAR} reference), merged one level deep from the managed sources; they need no allow-list entry. |
| `allowedMcpServers` | list of object | Enterprise allowlist of the MCP servers users may use. |  |  | applied: The MCP allow list (serverName, serverCommand or serverUrl entries), joined across sources; a set empty list allows no server outside the organization's own. |
| `deniedMcpServers` | list of object | Enterprise denylist of MCP servers that are explicitly blocked. |  |  | applied: The MCP deny list, joined across every source; it wins over every allow list and refuses mcp add. |
| `hooks` | object | Custom commands to run before/after tool executions |  |  | applied: Hooks by event (command, http, prompt, agent and mcp_tool handlers); the hooks of every source run. |
| `worktree` | object | Git worktree configuration: the CLI --worktree flag, EnterWorktree and agent isolation, plus the location Claude Code Desktop uses for SSH-session worktrees on this machine. |  |  | applied: baseRef picks the branch point, sparsePaths runs a cone-mode sparse checkout (Claude Code's error and cleanup on failure), symlinkDirectories links folders from the main checkout: for -w, EnterWorktree and agent isolation; bgIsolation blocks writes to the shared checkout in background sessions. |
| `worktree.symlinkDirectories` | list of string | Directories to symlink from main repository to worktrees to avoid disk bloat. |  |  | applied: baseRef picks the branch point, sparsePaths runs a cone-mode sparse checkout (Claude Code's error and cleanup on failure), symlinkDirectories links folders from the main checkout: for -w, EnterWorktree and agent isolation; bgIsolation blocks writes to the shared checkout in background sessions. |
| `worktree.sparsePaths` | list of string | Directories to include when creating worktrees, via git sparse-checkout (cone mode). |  |  | applied: baseRef picks the branch point, sparsePaths runs a cone-mode sparse checkout (Claude Code's error and cleanup on failure), symlinkDirectories links folders from the main checkout: for -w, EnterWorktree and agent isolation; bgIsolation blocks writes to the shared checkout in background sessions. |
| `worktree.baseRef` | `fresh`, `head` | Which ref new worktrees branch from. |  |  | applied: baseRef picks the branch point, sparsePaths runs a cone-mode sparse checkout (Claude Code's error and cleanup on failure), symlinkDirectories links folders from the main checkout: for -w, EnterWorktree and agent isolation; bgIsolation blocks writes to the shared checkout in background sessions. |
| `worktree.bgIsolation` | `worktree`, `none` | Isolation mode for background sessions in this repo. |  |  | applied: baseRef picks the branch point, sparsePaths runs a cone-mode sparse checkout (Claude Code's error and cleanup on failure), symlinkDirectories links folders from the main checkout: for -w, EnterWorktree and agent isolation; bgIsolation blocks writes to the shared checkout in background sessions. Lenient: an invalid value is treated as unset. |
| `worktree.location` | string | Directory under which Claude Code Desktop creates the worktrees of SSH sessions that run on this machine (an absolute path or one starting with ~/), instead of <project>/.claude/worktrees. |  |  | stored: Read only by Claude Code Desktop for SSH-session worktrees; the CLI, like sxh, does not read it. Lenient: an invalid value is treated as unset. |
| `disableAllHooks` | boolean | Disable all hooks and statusLine execution: the hooks defined in settings files and by installed plugins. |  |  | applied: true in the managed settings runs no hook; true in another file runs only the managed settings' hooks (hooks.list lists the hooks that run). The TUI's status line command does not honour it yet. |
| `disableReplyCheck` | boolean | Disable the reply check in Claude Tag sessions on a self-hosted runner. | managed |  | stored: sxh has no reply check. |
| `disableAgentView` | boolean | Disable agent view (`claude agents`, `--bg`, /background, the on-demand daemon). |  |  | applied: The TUI keeps the hub closed (/hub, ←) and `sxh agents` and --bg exit with the reason; SXH_DISABLE_AGENT_VIEW does the same. |
| `disableRemoteControl` | boolean | Disable Remote Control (claude.ai/code, `claude remote-control`, `--remote-control`/`--rc`, auto-start, and the in-session toggle). |  |  | stored: Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have. |
| `disableWorkflows` | boolean | Disable the Workflows feature. |  |  | applied: true removes the Workflow tool, /workflows commands and the authoring skill (managed scope: "disabled by managed settings"). |
| `disableArtifact` | boolean | Deprecated: use enableArtifact: false. |  | true wins | applied: true turns the Artifact tool off. |
| `enableArtifact` | boolean | Turn Artifacts on or off. |  | false wins | applied: false turns the Artifact tool off; it is offered when the daemon's HTTP server is on or artifacts.publishDir is set. |
| `enableWorkflows` | boolean | Enable or disable the Workflows feature for this user. |  |  | applied: false removes the Workflow tool, /workflows commands and the authoring skill (default true). |
| `workflowSizeGuideline` | `unrestricted`, `small`, `medium`, `large` | Advisory size guideline for the dynamic workflows Claude writes: "small" aims for fewer than 5 agents, "medium" fewer than 10, "large" fewer than 50, and "unrestricted" sends no guideline. |  |  | applied: The size guideline at the end of the Workflow tool's description: small, medium (default), large or unrestricted. |
| `workflowKeywordTriggerEnabled` | boolean | Enable the "ultracode" keyword trigger: including the keyword in a prompt opts that turn into the Workflow tool. |  |  | applied: false: the ultracode keyword adds no workflow reminder. |
| `disableSkillShellExecution` | boolean | Disable inline shell execution in skills and custom slash commands from user, project, or plugin sources. |  |  | applied: Shell expansions of skills and custom commands are not run; each becomes [shell command execution disabled by policy]. |
| `disableWindowsBashCommandSplit` | boolean | Windows only. | managed |  | stored: sxh does not run on Windows. |
| `defaultShell` | `bash`, `powershell` | Default shell for input-box ! commands. |  |  | stored: sxh's shell tool runs bash; it has no PowerShell tool. |
| `bashEditDiffEnabled` | boolean | Whether the Bash tool shows a diff of the files a Bash command changed (PostToolUse Bash hooks get the changed-file list in tool_response). |  |  | applied: After a Bash call the files it changed are diffed and attached as bashEditDiff (also in the PostToolUse tool_response); default on only in auto and bypassPermissions modes; only user, flag or managed settings turn it on elsewhere; CLAUDE_CODE_BASH_EDIT_DIFF wins. |
| `bashOutputMaxChars` | integer > 0 | How many characters of a successful Bash or PowerShell command's output Claude receives inline (default 30000; values clamp to 4000-128000). |  |  | applied: The output a successful shell command sends inline, for the model's Bash tool and the user's ! commands (clamped to 4000-128000; default 30000, or the daemon's tools.shell_output_limit); above it the output is saved and the model gets a preview. Lenient: an invalid value is treated as unset. |
| `taskOutputMaxChars` | integer > 0 | Deprecated: no longer has any effect (the TaskOutput tool was removed). |  |  | stored: Deprecated in Claude Code 2.1.337, which ignores it too (its TaskOutput tool was removed). Lenient: an invalid value is treated as unset. |
| `respondToBashCommands` | boolean | Whether Claude responds after an input-box ! bash command runs. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `allowManagedHooksOnly` | boolean | When true (and set in managed settings), only hooks from managed settings and from plugins that managed settings enable run. | managed |  | applied: In the managed settings: only the managed settings' hooks run; user, project, local, daemon-config and plugin hooks are ignored. |
| `allowedHttpHookUrls` | list of string | Allowlist of URL patterns that HTTP hooks may target. |  |  | applied: URL patterns (* is a wildcard) an http hook may call; when set, an http hook whose URL matches none is not sent. The lists of every settings file merge; a managed hook follows the managed list only. |
| `httpHookAllowedEnvVars` | list of string | Allowlist of environment variable names HTTP hooks may interpolate into headers. |  |  | applied: The environment variables http hook headers may read ($VAR): a hook's allowedEnvVars are cut down to this list. The lists of every settings file merge. |
| `allowManagedPermissionRulesOnly` | boolean | When true (and set in managed settings), permission rules from user, project, local, and --settings files and allow rules from --allowedTools are ignored; only managed settings can add allow rules thr… | managed |  | applied: Only managed settings add allow rules: allow rules of the other settings files, --allowedTools, grants and the daemon config are listed with not_in_effect; prompts offer only once. |
| `allowManagedMcpServersOnly` | boolean | When true (and set in managed settings), allowedMcpServers is only read from managed settings. | managed |  | applied: With true in the managed settings, only the managed allowedMcpServers counts. |
| `disableLocalMcpServers` | boolean | When true in an administrator's managed settings (not HKCU or --managed-settings), a stdio MCP server, other than a managed-mcp.json entry with no variable in its command or arguments, loads only if t… |  |  | applied: With true in an administrator's managed settings (not --managed-settings), a stdio server other than a managed-mcp.json entry without ${VAR} loads only if the highest managed allowedMcpServers admits it. |
| `desktopMcpServersListScope` | string | Claude desktop app only. | managed |  | stored: Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have. Lenient: an invalid value is treated as unset. |
| `allowAllClaudeAiMcps` | boolean | When true (and set in managed settings), claude.ai cloud MCP connectors load alongside managed-mcp.json instead of being suppressed by its exclusive-control lockdown. | managed |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `allowClaudeInChromeWithManagedMcp` | boolean | When true (and set in device managed settings: MDM, the managed-settings.json file, or a policy helper those configure), the built-in Claude in Chrome MCP server can run alongside managed-mcp.json ins… |  |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `strictPluginOnlyCustomization` | boolean or list of `skills`, `agents`, `hooks`, `mcp` | When set in managed settings, blocks non-plugin customization sources for the listed surfaces. | managed |  | applied: Locks MCP to plugin, managed and enterprise servers when the managed settings set true or a list with "mcp"; "skills", "agents" and "hooks" lock those surfaces the same way: the user's, the project's and the local ones do not load. Lenient: an invalid value is treated as unset. |
| `statusLine` | object | Custom status line display configuration |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `statusLine.type` | `command` | Member of `statusLine`. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `statusLine.command` | string | Member of `statusLine`. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `statusLine.padding` | number | Member of `statusLine`. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `statusLine.refreshInterval` | number >= 1 | Re-run the status line command every N seconds in addition to event-driven updates |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). Lenient: an invalid value is treated as unset. |
| `statusLine.hideVimModeIndicator` | boolean | Hide the built-in `-- INSERT --` / `-- VISUAL --` indicator below the prompt. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `prUrlTemplate` | string | URL template for PR links in the footer link badges and inline messages. |  |  | applied: The TUI's pull request badge in the footer (gh pr view) links to the template ({host} {owner} {repo} {number} {url}). |
| `footerLinksRegexes` | list of any | Extra clickable footer badges that appear when a regex matches turn output (tool results and assistant responses). | user, flag, managed |  | applied: The TUI adds a footer badge for each match in the turn's output (managed, flag, user and daemon settings only; at most 5; /clear removes them). Lenient: an invalid value is treated as unset. |
| `subagentStatusLine` | object | Deprecated: still works, and will stop working in a future release. |  |  | applied: The TUI runs the command for the agent panel's rows (JSON on stdin, {id, content} lines back) and shows Claude Code's deprecation notice. Lenient: an invalid value is treated as unset. |
| `subagentStatusLine.type` | `command` | Member of `subagentStatusLine`. |  |  | applied: The TUI runs the command for the agent panel's rows (JSON on stdin, {id, content} lines back) and shows Claude Code's deprecation notice. |
| `subagentStatusLine.command` | string | Member of `subagentStatusLine`. |  |  | applied: The TUI runs the command for the agent panel's rows (JSON on stdin, {id, content} lines back) and shows Claude Code's deprecation notice. |
| `enabledPlugins` | object of list of string or boolean | Enabled plugins using plugin-id@marketplace-id format. |  |  | applied: Turns marketplace plugins on or off per scope (internal/plugins/market, /plugin); the cc-plugin-agents-md entry turns that built-in plugin's AGENTS.md loading on or off. |
| `prependPlugins` | list of string | Managed plugins (plugin@marketplace ids that managed enabledPlugins sets true) whose hooks run first, outermost, in the listed order: the first id listed sees every event before any other plugin and e… | user, managed |  | applied: Managed: the mods (plugins with a hooks module) seated first, outermost, in the listed order (internal/application/mods_host.go). Lenient: an invalid value is treated as unset. |
| `appendPlugins` | list of string | Managed plugins (plugin@marketplace ids that managed enabledPlugins sets true) whose hooks run last among plugins, innermost, in the listed order: the last id listed sits just above the built-in plugi… | user, managed |  | applied: Managed: the mods seated after the user's, in the listed order (internal/application/mods_host.go). Lenient: an invalid value is treated as unset. |
| `extraKnownMarketplaces` | object of object | Additional marketplaces to make available for this repository. |  | one level deep | applied: Marketplaces known in addition to the ones added with /plugin; written by /plugin when a marketplace is added to a settings scope. |
| `additionalMarketplaces` | object of object | Alias for extraKnownMarketplaces: this key is read exactly as if it were spelled extraKnownMarketplaces. |  |  | applied: Alias of extraKnownMarketplaces; a file that sets both keeps extraKnownMarketplaces and gets a warning. |
| `strictKnownMarketplaces` | list of object | Enterprise strict list of allowed marketplace sources. | managed |  | applied: Managed: only marketplace sources matching an entry may be added or used. |
| `allowedMarketplaces` | list of object | Alias for strictKnownMarketplaces (managed settings only): this key is read exactly as if it were spelled strictKnownMarketplaces. | managed |  | applied: Alias of strictKnownMarketplaces. |
| `blockedMarketplaces` | list of object | Enterprise blocklist of marketplace sources. | managed |  | applied: Managed: marketplace sources matching an entry may not be added or used. |
| `pluginRedirects` | object of string | Moves users from one plugin id to another: { "<plugin>@<old-marketplace>": "<plugin>@<new-marketplace>" }. | managed |  | applied: Managed: moves users from one plugin id to another once the new marketplace is declared by managed settings, allowed, and lists the plugin. |
| `disableCommandPluginSources` | boolean | Controls the `command` plugin source, whose plugin directory is produced by running a marketplace-declared command on this machine. | managed |  | stored: sxh installs no plugin from a `command` source, with or without this key. |
| `disableSideloadFlags` | boolean | When true (and set in managed settings), rejects the --plugin-dir, --plugin-url, --agents, and non-sdk --mcp-config CLI flags at startup. | managed |  | applied: Managed: a session refuses --plugin-dir, --plugin-dir-no-mcp, --plugin-url, --agents and a --mcp-config that brings a server. |
| `pluginSuggestionMarketplaces` | list of string | Marketplace names whose plugins may surface as contextual install suggestions (relevance-based tips). | managed |  | stored: sxh shows no plugin suggestions from marketplaces. |
| `forceLoginMethod` | `claudeai`, `console`, `gateway` | Force a specific login method: "claudeai" for a Claude subscription (individual, Team, or Enterprise plans), "console" for Console billing, "gateway" for the Cloud gateway OIDC device flow |  |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. Lenient: an invalid value is treated as unset. |
| `forceLoginGatewayUrl` | non-empty string | Cloud gateway URL to pre-fill during login, alongside forceLoginMethod: "gateway". | user, managed |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. Lenient: an invalid value is treated as unset. |
| `gatewayInternalNetworks` | list of string | IPv4 CIDR blocks (at most 4, each /8 to /32, not overlapping) your Cloud gateway sits in: the public block your organization numbers its internal network from, which lets /login reach a gateway there. | managed |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. Lenient: an invalid value is treated as unset. |
| `inferenceIdpOidc` | object | The identity provider that people sign in to, with /login or claude auth login, for the gateway that ANTHROPIC_BASE_URL names in the same managed settings' env. | managed |  | applied: Daemon-level, managed settings only: with ANTHROPIC_BASE_URL in the same managed env, `sxh auth login` signs in to the identity provider (OIDC, PKCE, http://127.0.0.1:<port>/gateway-sign-in/callback), and the token is the only credential sxh-daemon sends to that gateway (internal/gatewayidp). Lenient: an invalid value is treated as unset. |
| `parentSettingsBehavior` | `first-wins`, `merge` | Controls whether the SDK parent tier (Options.managedSettings / --managed-settings) layers under this admin tier. | managed |  | applied: How a session's inline managed settings (--managed-settings) meet the managed files: first-wins (default) drops them, merge puts their restrictions under the files'. |
| `managedSourcesBehavior` | `first-wins`, `merge` | Controls how the managed settings sources compose. | managed |  | stored: sxh's managed policy is one folder (/etc/sxh/managed-settings.json and managed-settings.d, or CLAUDE_CODE_MANAGED_SETTINGS_PATH): no MDM source or Windows registry. |
| `forceLoginOrgUUID` | string matching `^[0-9a-fA-F]{8}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{12}$` or list of string matching `^[0-9a-fA-F]{8}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{12}$` | Organization UUID to require for OAuth login. | managed |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `allowNestedModelAccessUnderForceLogin` | boolean | Self-hosted runner hosts only. | managed |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `allowedProviders` | list of `anthropic`, `customEndpoint`, `bedrock`, `vertex`, `foundry`, `anthropicAws`, `mantle`, `gateway` | Managed settings only (managed-settings.json, MDM, or server-managed). | managed |  | stored: Names Anthropic's provider kinds; sxh's providers are the entries of the daemon's `providers` key. Lenient: an invalid value is treated as unset. |
| `allowedAdminConsoleOrgUUIDs` | string or list of string | Organization UUID, or an array of UUIDs, whose admin console settings this computer takes when a person signs in to that organization. | managed |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `forceRemoteSettingsRefresh` | boolean | When set in managed settings, the CLI blocks startup until remote managed settings are freshly fetched, and exits if the fetch fails |  |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `otelHeadersHelper` | string | Path to a script that outputs OpenTelemetry headers |  |  | stored: sxh exports no OpenTelemetry data. |
| `outputStyle` | string | Controls the output style for assistant responses |  |  | applied: Output style of sessions that have none set. |
| `viewMode` | `default`, `verbose`, `focus` | Default transcript view mode on startup |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). Lenient: an invalid value is treated as unset. |
| `language` | string | Preferred language for Claude responses and voice dictation (e.g., "japanese", "spanish") |  |  | applied: The language of the replies: Claude Code's "# Language" section is added to the system prompt. |
| `skipWebFetchPreflight` | boolean | Skip the WebFetch blocklist check for enterprise environments with restrictive security policies |  |  | applied: true skips the domain safety check before WebFetch, as the daemon's web.fetch.skip_preflight does. |
| `sandbox` | object | Sandbox configuration (no top-level describe text in the bundle) |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.enabled` | boolean | Run Bash commands inside the sandbox. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.failIfUnavailable` | boolean | Exit with an error at startup if sandbox.enabled is true but the sandbox cannot start (missing dependencies or unsupported platform). |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.autoAllowBashIfSandboxed` | boolean | macOS and Linux/WSL only: approve a Bash command that will run inside the sandbox without a permission prompt, unless a deny rule, a command-specific ask rule or a safety check stops it. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.allowUnsandboxedCommands` | boolean | Allow commands to run outside the sandbox via the dangerouslyDisableSandbox parameter. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network` | object | Member of `sandbox`. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.allowedDomains` | list of string | Domains sandboxed commands may reach without a prompt (wildcards such as *.example.com supported). |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.deniedDomains` | list of string | Domains that are always blocked, even if matched by allowedDomains. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.strictAllowlist` | boolean | When true, the sandbox runtime deterministically denies hosts not in allowedDomains instead of prompting. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.allowManagedDomainsOnly` | boolean | When true (and set in managed settings), only allowedDomains and WebFetch(domain:...) allow rules from managed settings are respected. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.allowUnixSockets` | list of string | macOS only: Unix socket paths to allow. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.allowAllUnixSockets` | boolean | If true, allow all Unix sockets (disables blocking on both platforms). |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.allowLocalBinding` | boolean | macOS only: If true, sandboxed commands can bind to localhost ports. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.allowLocalPorts` | list of integer | macOS only: localhost TCP ports that sandboxed commands can connect to directly. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.allowMachLookup` | list of string | macOS only: Additional XPC/Mach service names to allow looking up. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.httpProxyPort` | number | Local TCP port of your own HTTP proxy for sandboxed traffic, used instead of the proxy Claude Code runs. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.socksProxyPort` | number | Local TCP port of your own SOCKS5 proxy for sandboxed traffic, used instead of the proxy Claude Code runs. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.tlsTerminate` | object | [EXPERIMENTAL] Enable in-process TLS termination so the per-request filter can see HTTPS request bodies. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.tlsTerminate.caCertPath` | non-empty string | Member of `sandbox.network.tlsTerminate`. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.network.tlsTerminate.caKeyPath` | non-empty string | Member of `sandbox.network.tlsTerminate`. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.filesystem` | object | Member of `sandbox`. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.filesystem.allowWrite` | list of string | Additional paths to allow writing within the sandbox. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.filesystem.denyWrite` | list of string | Additional paths to deny writing within the sandbox. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.filesystem.denyRead` | list of string | Additional paths to deny reading within the sandbox. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.filesystem.allowRead` | list of string | Paths to re-allow reading within denyRead regions. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.filesystem.allow` | list of any | Paths that sandboxed commands may write, each a path or { "path": … } (path may be a list). |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.filesystem.deny` | list of any | Paths that sandboxed commands may not read or write, each a path or { "path": …, "access": "write" }, which leaves reads alone. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.filesystem.ask` | list of any | Paths that stay closed to sandboxed commands until you allow them on a prompt, written as in denyRead, or as {path, access, reason, yesLasts}: access "write" closes writing only, reason is shown in th… |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.filesystem.allowManagedReadPathsOnly` | boolean | When true (set in managed settings), only allowRead paths from policySettings are used. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.filesystem.disabled` | boolean | macOS and Linux/WSL only: skip filesystem isolation entirely while keeping network and seccomp isolation. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.credentials` | object | Member of `sandbox`. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.credentials.preset` | `standard`, `none` | Whether sandboxed commands are kept from reading the known credential stores: SSH, AWS, Google Cloud, Azure, Okta, Vault, Terraform, GnuPG and Claude Code's sign-in tokens, in their default places in … |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.credentials.files` | list of object | Credential files or directories to protect. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.credentials.envVars` | list of object | Environment variables to protect. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.credentials.allowPlaintextInject` | boolean | Allow sentinel→real substitution on the plain-HTTP proxy path. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.credentials.awsPairs` | list of object | Explicit groupings of masked env vars into AWS credential pairs for SigV4 re-signing, for non-standard variable names. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.credentials.sigv4` | object | Policies for AWS SigV4 request shapes the proxy cannot re-sign (streaming, presigned, sigv4a) when they reference a masked credential pair: `deny` (default) or `passthrough`. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.windows` | object | Settings of the sandbox on native Windows. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.windows.backend` | `sandboxuser`, `mxc` | Windows only: how sandboxed commands are confined. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.ignoreViolations` | object of list of string | Sandbox violations to leave unreported: a map of command patterns ("*" for every command) to the filesystem paths whose violations are ignored. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.enableWeakerNestedSandbox` | boolean | Linux only: Run without the fresh /proc mount, for hosts such as unprivileged Docker containers that cannot create one. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.allowNestedUserNamespaces` | boolean | Linux/WSL only: Let sandboxed commands create user namespaces of their own, which the sandbox refuses by default. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.enableWeakerNetworkIsolation` | boolean | macOS only: Allow access to com.apple.trustd.agent in the sandbox. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.allowAppleEvents` | boolean | macOS only: Allow sandboxed commands to send Apple Events (and look up the appleeventsd Mach service). |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.excludedCommands` | list of string | Command patterns (Bash permission-rule syntax) for commands to run outside the sandbox. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.allowManagedExcludedCommandsOnly` | boolean | When true (and set in managed settings), only excludedCommands entries from managed settings count. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.ripgrep` | object | Custom ripgrep configuration for bundled ripgrep support. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.ripgrep.command` | string | Member of `sandbox.ripgrep`. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.ripgrep.args` | list of string | Member of `sandbox.ripgrep`. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). |
| `sandbox.allowNewRepositories` | boolean | macOS only (Claude Code 2.1.346; the bundle carries no schema text): with it on, sandboxed commands can clone or create git repositories inside the project. |  |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). Lenient: an invalid value is treated as unset. |
| `sandbox.bwrapPath` | string | Linux/WSL only: Absolute path to the bwrap (bubblewrap) binary. | managed |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). Lenient: an invalid value is treated as unset. |
| `sandbox.socatPath` | string | Linux/WSL only: Absolute path to the socat binary used for the sandbox network proxy. | managed |  | applied: Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset "standard", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking). Lenient: an invalid value is treated as unset. |
| `feedbackSurveyRate` | number >= 0 <= 1 | Probability (0–1) that the session quality survey appears when eligible. |  |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `feedbackDrafts` | `notify`, `quiet`, `off` | Model-drafted feedback (the SendFeedback tool). |  |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `spinnerTipsEnabled` | boolean | Whether to show tips in the spinner |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `clawdFileProgressEnabled` | boolean | Whether to show Clawd, Claude Code's mascot, carrying the file on the progress line when a file goes to or from a connector |  |  | stored: Animates files moving to or from claude.ai connectors; sxh has no claude.ai connectors. |
| `spinnerVerbs` | object | Customize spinner verbs. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `spinnerVerbs.mode` | `append`, `replace` | Member of `spinnerVerbs`. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `spinnerVerbs.verbs` | list of string | Member of `spinnerVerbs`. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `spinnerTipsOverride` | object | Add your organization's own tips to the spinner tip rotation. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). Lenient: an invalid value is treated as unset. |
| `spinnerTipsOverride.excludeDefault` | boolean | Member of `spinnerTipsOverride`. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). Lenient: an invalid value is treated as unset. |
| `spinnerTipsOverride.tips` | list of string or object | Member of `spinnerTipsOverride`. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `spinnerTipsOverride.tipsFile` | string | Absolute or ~/ local path to a JSON file holding an array of tips (same shapes as `tips`); honored from user, --settings and on-disk managed settings only. | user, flag, managed |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). Lenient: an invalid value is treated as unset. |
| `spinnerTipsOverride.label` | string | Prefix shown before your tips in the spinner (default "Tip") |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). Lenient: an invalid value is treated as unset. |
| `syntaxHighlightingDisabled` | boolean | Whether to disable syntax highlighting in diffs |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `maxProseWidth` | integer >= 40 | Maximum width, in terminal columns, of the prose in Claude's responses (paragraphs, headings, lists, blockquotes). |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). Lenient: an invalid value is treated as unset. |
| `spellcheck` | object | Underline misspelled words in the prompt input as you type, using an installed ${J8t.slice(0,-1).join(", ")} or ${J8t.at(-1)} (off unless "enabled" is true; does nothing if none is installed). | user, flag, managed |  | applied: The TUI underlines misspelled prompt words with aspell, hunspell or ispell (managed, flag, user and daemon settings only). Lenient: an invalid value is treated as unset. |
| `spellcheck.enabled` | boolean | Turn on spell checking of the prompt input (default: false) | user, flag, managed |  | applied: The TUI underlines misspelled prompt words with aspell, hunspell or ispell (managed, flag, user and daemon settings only). Lenient: an invalid value is treated as unset. |
| `spellcheck.checker` | string | Which spell checker to run: ${J8t.map((l)=>${l}).join(", ")}, or "auto" (default) for the first of those found on PATH | user, flag, managed |  | applied: The TUI underlines misspelled prompt words with aspell, hunspell or ispell (managed, flag, user and daemon settings only). Lenient: an invalid value is treated as unset. |
| `spellcheck.language` | string | Dictionary to use, passed to the checker as-is (aspell --lang, hunspell -d, ispell -d), e.g. | user, flag, managed |  | applied: The TUI underlines misspelled prompt words with aspell, hunspell or ispell (managed, flag, user and daemon settings only). Lenient: an invalid value is treated as unset. |
| `spellcheck.color` | string | Color of misspelled words (they are also underlined): a terminal color name such as "red" or "magenta", "#rrggbb", "rgb(r,g,b)", "ansi256(n)" or "ansi:<name>". | user, flag, managed |  | applied: The TUI underlines misspelled prompt words with aspell, hunspell or ispell (managed, flag, user and daemon settings only). Lenient: an invalid value is treated as unset. |
| `terminalTitleFromRename` | boolean | Whether /rename updates the terminal tab title (defaults to true). |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `promptCacheTtl` | `5m`, `1h` | Prompt cache TTL for the main conversation (interactive, -p and SDK turns, plus the helpers that run inline with it): "5m" or "1h". |  |  | applied: Prompt cache lifetime (5m or 1h) of the main conversation's requests on an anthropic provider, its compaction, side questions and auto mode classifier included. Unset: 5m, or 1h under ENABLE_PROMPT_CACHING_1H; CLAUDE_CODE_PROMPT_CACHE_TTL wins. Lenient: an invalid value is treated as unset. |
| `subagentPromptCacheTtl` | `5m`, `1h` | Prompt cache TTL for everything outside the main conversation — subagents, workflows, background and helper requests: "5m" or "1h". |  |  | applied: Prompt cache lifetime (5m or 1h) of subagents' requests on an anthropic provider. Unset: the agent definition's experimental.cacheTtl, else 5m, or 1h under ENABLE_PROMPT_CACHING_1H; CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL wins. Lenient: an invalid value is treated as unset. |
| `alwaysThinkingEnabled` | boolean | When false, thinking is disabled. |  |  | applied: false: model calls request no reasoning (Anthropic: no thinking; OpenAI-compatible: no reasoning_effort). Absent or true: models that support thinking think by default, as Claude Code (Anthropic adaptive thinking even without an effort). --thinking sets it in the flag scope. |
| `effortLevel` | `low`, `medium`, `high`, `xhigh` | Persisted effort level for supported models. |  |  | applied: Reasoning effort of sessions that have none set; modelSettings.<model>.effortLevel beats it for that model. As in Claude Code, the user settings' level is left out for the models whose default is medium (Haiku 5.5, Opus and Sonnet 5.5 and 5.6, Fable 5.2, Mythos 5.2). Lenient: an invalid value is treated as unset. |
| `lockedEffortLevel` | `low`, `medium`, `high`, `xhigh` | Effort level that people cannot change: it applies instead of /effort, --effort, CLAUDE_CODE_EFFORT_LEVEL, effortLevel, and the effort of skills and agents. | managed |  | applied: Managed settings only: the effort of every call (instead of /effort, --effort, the environment, effortLevel and the effort of skills and agents), under maxEffortLevel; /effort offers no other level. Lenient: an invalid value is treated as unset. |
| `maxEffortLevel` | `low`, `medium`, `high`, `xhigh`, `max` | Maximum effort level. |  | lowest wins | applied: Ceiling of the reasoning effort of every model call, the session's own choice included; the lowest value of any source wins; modelSettings.<model>.maxEffortLevel replaces it for that model. Lenient: an invalid value is treated as unset. |
| `modelSettings` | object of object | Per-model settings keyed by canonical model name. |  |  | applied: Per model: effortLevel is the effort of sessions on that model that have none set (it beats the top-level effortLevel), maxEffortLevel its ceiling. autoCompactWindow is stored. Lenient: an invalid value is treated as unset. |
| `modelSettings.<model>.effortLevel` | `low`, `medium`, `high`, `xhigh` | Persisted effort level for this model. |  |  | applied: Per model: effortLevel is the effort of sessions on that model that have none set (it beats the top-level effortLevel), maxEffortLevel its ceiling. autoCompactWindow is stored. Lenient: an invalid value is treated as unset. |
| `modelSettings.<model>.maxEffortLevel` | `low`, `medium`, `high`, `xhigh`, `max` | Maximum effort level for this model. |  |  | applied: Per model: effortLevel is the effort of sessions on that model that have none set (it beats the top-level effortLevel), maxEffortLevel its ceiling. autoCompactWindow is stored. Lenient: an invalid value is treated as unset. |
| `modelSettings.<model>.autoCompactWindow` | `auto` or integer >= 100000 | Auto-compact window for this model, in tokens (at least 100000), or "auto" for the window tuned for the model. |  |  | applied: The auto-compact window of one model, merged as Claude Code merges it ("auto" is the model's own window). Lenient: an invalid value is treated as unset. |
| `ultracode` | boolean | Enable ultracode for the session: standing dynamic-workflow orchestration at any effort level. |  |  | applied: User turns get the ultracode notices (on, still on, off) and the first loads the workflow-authoring reference (docs/protocol/workflows.md). Lenient: an invalid value is treated as unset. |
| `autoCompactWindow` | integer >= 100000 | Auto-compact window size |  |  | applied: Lowers the window of the auto-compact threshold (window - min(max output, 20000) - 13000); CLAUDE_CODE_AUTO_COMPACT_WINDOW wins; below 100000 counts as 100000. Lenient: an invalid value is treated as unset. |
| `advisorModel` | string | Advisor model for the server-side advisor tool. |  |  | applied: Model of the Advisor tool of sessions that name none with --advisor: the tool is offered when either is set. |
| `fastMode` | boolean | When true, fast mode is enabled. |  |  | applied: Fast mode at the start of a session (docs/protocol/models.md, Fast mode); /fast saves it. sxh -p takes it from --settings and the managed settings only. |
| `fastModePerSessionOptIn` | boolean | When true, fast mode does not persist across sessions. |  |  | applied: A saved fastMode is ignored: each session starts without fast mode. |
| `promptSuggestionEnabled` | boolean | When false, prompt suggestions are disabled. |  |  | applied: The TUI suggests the next prompt after a turn (session.side_query purpose prompt_suggestion). |
| `emojiCompletionEnabled` | boolean | When false, the :emoji: shortcode typeahead (the suggestion popup and the :name: inline replacement) is disabled. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `awaySummaryEnabled` | boolean | When false, the session recap (shown when you return after being away for 5+ minutes) is disabled. |  |  | applied: The TUI adds a "※ recap" when you come back to an idle session (session.side_query purpose away_summary). |
| `responseComparisonEnabled` | boolean | Set to false to stop Claude Code from showing two answers to one message and asking which is better. |  |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `showClearContextOnPlanAccept` | boolean | When true, the plan-approval dialog offers a "clear context" option. |  |  | applied: The TUI's plan pane offers "Yes, clear context and …": the plan is implemented in a new session in that mode. |
| `askUserQuestionTimeout` | `60s`, `5m`, `10m`, `never` | Idle time before Claude's questions in the terminal auto-continue with any answers selected so far. | user, flag, managed |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). Lenient: an invalid value is treated as unset. |
| `dialogExpiry` | `60s`, `5m`, `10m`, `never` | Max time a permission/user dialog forwarded to a remote client stays parked awaiting an answer, and how long a HELD cross-session message awaits approval, before either resolves to its safe no-action … | user, flag, managed |  | stored: Shown and written by /config (Dialog expiry). It times out dialogs parked for a remote client, which sxh does not have; sxh-daemon's own deadline is daemon.permissions.interactionTimeout. Lenient: an invalid value is treated as unset. |
| `agent` | string | Name of an agent (built-in or custom) to use for the main thread. |  |  | applied: The named agent runs the main thread: its prompt replaces the system prompt, and its model (unless the session set one), effort, memory, tools and disallowedTools apply. |
| `modelProposedGoals` | `auto`, `alwaysAsk`, `disabled` | Controls the session goal tools (model-proposed goals). | user, flag, managed |  | applied: SetGoal, GetGoal and PauseGoal are offered in interactive main sessions: auto sets the goal directly, alwaysAsk asks the user first (forced when project or local settings set the key), disabled withholds the tools. Lenient: an invalid value is treated as unset. |
| `companyAnnouncements` | list of string | Company announcements to display at startup (one will be randomly selected if multiple are provided) |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `pluginConfigs` | object of object | Per-plugin configuration including MCP server user configs, keyed by plugin ID (plugin@marketplace format) |  |  | applied: The options of cc-plugin-agents-md (instructionFiles, projectInstructions) choose which AGENTS.md files load; managed options of cc-plugin-sec-default@builtin (allowManagedModsOnly, allowModsToOverrideDenyRules) set the organization's guard; a mod reads its own options; other plugins' options are stored. |
| `pluginConfigs.<id>.mcpServers` | object of object of string or number or boolean or list of string | User configuration values for MCP servers keyed by server name |  |  | applied: The options of cc-plugin-agents-md (instructionFiles, projectInstructions) choose which AGENTS.md files load; managed options of cc-plugin-sec-default@builtin (allowManagedModsOnly, allowModsToOverrideDenyRules) set the organization's guard; a mod reads its own options; other plugins' options are stored. |
| `pluginConfigs.<id>.options` | object of string or number or boolean or list of string | Non-sensitive option values from plugin manifest userConfig, keyed by option name. |  |  | applied: The options of cc-plugin-agents-md (instructionFiles, projectInstructions) choose which AGENTS.md files load; managed options of cc-plugin-sec-default@builtin (allowManagedModsOnly, allowModsToOverrideDenyRules) set the organization's guard; a mod reads its own options; other plugins' options are stored. |
| `remote` | object | Cloud session configuration |  |  | stored: Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have. |
| `remote.defaultEnvironmentId` | string | Default environment ID to use for cloud sessions |  |  | stored: Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have. |
| `autoUpdatesChannel` | `latest`, `stable`, `rc` | Release channel for auto-updates (latest or stable) |  |  | applied: sxh update and sxh install follow the channel (latest or stable); sxh publishes one release line, so both name the latest release. |
| `minimumVersion` | string | Minimum version to stay on - prevents downgrades when switching to stable channel |  |  | applied: sxh update skips a release below it. |
| `requiredMinimumVersion` | string | Minimum Claude Code version required to start. | managed |  | applied: Managed: sxh refuses to start below it, except update, install and doctor. |
| `requiredMaximumVersion` | string | Maximum Claude Code version allowed to start. | managed |  | applied: Managed: sxh update skips a release above it and sxh refuses to start above it. |
| `downloadsMirrorUrl` | string | Anthropic-run mirror from which native installs download Claude Code releases (claude install, claude update, and auto-updates), instead of https://downloads.claude.ai. | managed |  | applied: Managed: an https URL that replaces the release site of sxh install and sxh update. |
| `plansDirectory` | string | Custom directory for plan files, relative to project root. |  |  | applied: Plan files go to this folder of the workspace; a value outside it (also through symlinks), with a backslash or naming a reserved folder logs Claude Code's error and keeps the default. |
| `tui` | `default`, `fullscreen` | Terminal UI renderer. |  |  | applied: Both values map to the TUI's alternate-screen renderer: sxh has no main-screen renderer (plan A5, owner decision); the linear layout is --linear or axScreenReader. |
| `voice` | object | Voice mode settings (hold-to-talk / tap-to-toggle dictation) |  |  | stored: sxh has no voice input. |
| `voice.enabled` | boolean | Member of `voice`. |  |  | stored: sxh has no voice input. |
| `voice.mode` | `hold`, `tap` | 'hold' (default): hold to talk. |  |  | stored: sxh has no voice input. |
| `voice.autoSubmit` | boolean | Submit the prompt when hold-to-talk is released (hold mode only) |  |  | stored: sxh has no voice input. |
| `channelsEnabled` | boolean | Managed-org opt-in for channel notifications (MCP servers with the claude/channel capability pushing inbound messages). |  |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `allowedChannelPlugins` | list of object | Managed-org allowlist of channel plugins. |  |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `prefersReducedMotion` | boolean | Reduce or disable animations for accessibility (spinner shimmer, flash effects, etc.) |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `timeFormat` | `auto`, `12-hour`, `24-hour`, `24-hour-utc`, or another string | Clock format for times shown in the UI: "auto" (default, follows the locale), "12-hour", "24-hour", "24-hour-utc" ("18:05Z"), or a strftime pattern such as "%H:%M" (any value containing "%"; other val… |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `timeZone` | string | IANA time zone for times shown in the UI, e.g. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `doneMeansMerged` | boolean | When true, Claude keeps working until the PR is ready for you to merge, a cron/Monitor is armed to resume later, or it hands you a self-contained next step. |  |  | applied: true adds a system-prompt section: a task is done only once its change is merged, a resume is armed, or a self-contained next step is handed over. |
| `totalTokensReminder` | `off`, `infinite`, `fixed`, `countdown`, `padded-countdown` | Emit a <total_tokens>N tokens left</total_tokens> block in the system prompt, after each tool result, and (when totalTokensReminderAfterUserTurn is on) after each regular user prompt. |  |  | applied: Adds <total_tokens>N tokens left</total_tokens> to the system prompt and after tool results and user prompts (off, infinite, fixed, countdown, padded-countdown); default padded-countdown for the models with Claude Code's total_tokens_reminder capability (not claude-sonnet-5-5 and -5-6, claude-opus-5-5 and -5-6, claude-fable-5-2, claude-mythos-5-2), off for others. |
| `totalTokensReminderBudget` | integer > 0 | Starting budget (tokens) for totalTokensReminder 'padded-countdown' mode. |  |  | applied: The padded countdown's budget (default 15000000); CLAUDE_CODE_TOTAL_TOKENS_REMINDER_BUDGET wins. |
| `totalTokensReminderAfterUserTurn` | boolean | When true, emit the totalTokensReminder block after each regular user prompt and (for 'padded-countdown') re-anchor the task budget to the full configured value at the start of each user turn. |  |  | applied: The reminder also follows each regular user prompt and restarts the padded countdown (default true). |
| `autoMemoryEnabled` | boolean | Enable auto-memory for this project. |  |  | applied: false at any scope withholds the memory tools and the memory system-prompt section. |
| `autoMemoryDirectory` | string | Custom directory path for auto-memory storage. |  |  | applied: The auto-memory directory (~ expanded); ignored in project settings; relative and UNC paths are rejected. |
| `autoDreamEnabled` | boolean | Enable background memory consolidation (auto-dream). |  |  | applied: true turns on background memory consolidation (auto-dream; off by default): after a turn, 24 hours and 5 sessions after the last consolidation, a background fork consolidates the memory directory; a permission rule that refuses or asks for memory writes skips it, with Claude Code's notice. |
| `showThinkingSummaries` | boolean | Request API-side thinking summaries and show them in the conversation and in the transcript view (ctrl+o). |  |  | applied: false asks the model for its reasoning without the summary (Anthropic thinking.display omitted); the TUI then shows "∴ Thinking" without text. |
| `skipDangerousModePermissionPrompt` | boolean | Whether the user has accepted the bypass permissions mode dialog |  |  | applied: The TUI skips the bypassPermissions warning; in bypassPermissions mode the daemon approves the pending .mcp.json servers without asking (user and managed settings). |
| `skipWorkflowUsageWarning` | boolean | Whether the user has accepted the multi-agent workflow usage warning. |  |  | stored: sxh's auto mode has no multi-agent workflow usage warning to skip: a workflow call goes through the auto-mode classifier like other writes. |
| `disableAutoMode` | `disable` | Disable auto mode |  |  | applied: Same as permissions.disableAutoMode, which Claude Code reads as well. |
| `remoteTools` | object | How this computer serves tool calls to cloud sessions |  |  | stored: Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have. |
| `remoteTools.allowUnattendedServing` | boolean | When false in managed or user settings, a cloud session in auto mode may not run commands on this computer without a person approving each one, whatever consent the computer has given; a project, loca… | user, managed |  | stored: Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have. |
| `sshConfigs` | list of object | SSH connection configurations for remote environments. |  |  | stored: Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have. |
| `sshConfigs[].id` | string | Unique identifier for this SSH config. |  |  | stored: Stored: validated, merged and served by settings.get. |
| `sshConfigs[].name` | string | Display name for the SSH connection |  |  | stored: Stored: validated, merged and served by settings.get. |
| `sshConfigs[].sshHost` | string | SSH host in format "user@hostname" or "hostname", or a host alias from ~/.ssh/config |  |  | stored: Stored: validated, merged and served by settings.get. |
| `sshConfigs[].sshPort` | integer | SSH port (default: 22) |  |  | stored: Stored: validated, merged and served by settings.get. |
| `sshConfigs[].sshIdentityFile` | string | Path to SSH identity file (private key) |  |  | stored: Stored: validated, merged and served by settings.get. |
| `sshConfigs[].startDirectory` | string | Default working directory on the remote host. |  |  | stored: Stored: validated, merged and served by settings.get. |
| `sshHostCommands` | any | SSH connections in Claude Desktop whose host comes from a command. |  |  | stored: Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have. |
| `claudeMd` | string | CLAUDE.md-style instructions injected as organization-managed memory. | managed |  | applied: The managed text loads as organization-managed instructions, after the managed instruction file and before the managed rules. |
| `claudeMdExcludes` | list of string | Glob patterns or absolute paths of CLAUDE.md files to exclude from loading. |  |  | applied: picomatch globs (dot, ! negation) on the absolute and resolved path skip user, project and local instruction files; managed files are never excluded. |
| `pluginTrustMessage` | string | Custom message to append to the plugin trust warning shown before installation. | managed |  | applied: Managed: text added to the trust warning /plugin shows before a plugin is installed. |
| `theme` | `auto`, `dark`, `light`, `light-daltonized`, `dark-daltonized`, `light-ansi`, `dark-ansi`, or another string | Color theme for the UI |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). Lenient: an invalid value is treated as unset. |
| `editorMode` | `normal`, `vim` | Key binding mode for the prompt input |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). Lenient: an invalid value is treated as unset. |
| `keybindingFlavor` | `classic`, `readline` | Deprecated: no longer has any effect. |  |  | stored: Deprecated in Claude Code 2.1.337 and without effect there: the prompt's word-editing keys always follow readline, as in sxh. Lenient: an invalid value is treated as unset. |
| `vimInsertModeRemaps` | object of any | Vim INSERT-mode key-sequence remaps, e.g. |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). Lenient: an invalid value is treated as unset. |
| `verbose` | boolean | Show full tool output instead of truncated summaries |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `preferredNotifChannel` | `auto`, `iterm2`, `terminal_bell`, `iterm2_with_bell`, `kitty`, `ghostty`, `notifications_disabled` | Preferred OS notification channel |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). Lenient: an invalid value is treated as unset. |
| `autoCompactEnabled` | boolean | Automatically compact conversation when context fills |  |  | applied: false turns off automatic compaction (the session's auto_compact wins); /compact still works. |
| `precomputeCompactionEnabled` | boolean | Precompute the compaction summary in the background before it is needed. |  |  | applied: From 80% of the effective window the summary is written in the background and used at the threshold (auto-compact on, configured window of at least 200000). |
| `precomputeArmTokens` | integer > 0 | Read from the flag settings only, for a host that sends /compact below the automatic threshold: the main conversation starts its background compaction summary at this many tokens, when that is sooner … | flag |  | stored: Read by Claude Code only from the program that starts it (the desktop app, the SDK); sxh has no such host. Lenient: an invalid value is treated as unset. |
| `autoCompactRaisedForLoad` | boolean | Read from the flag settings only, in Claude Desktop's Code tab: true lets a conversation compact at twice what is still in each request after a summary (system prompt, tools, instruction files), where… | flag |  | applied: Read from the flag settings only (a session's --settings or profile, sxh-daemon --settings), true and nothing else, in print/SDK sessions only (OWN-051, OWN-056): a window of at least 300000 tokens configured in the user settings is raised to twice what loads with every request plus the compaction buffer and the answer's room, when that load is over half of its threshold; /context shows the raise. Lenient: an invalid value is treated as unset. |
| `autoCompactOfferAnswer` | object | Read from the flag settings only, in Claude Desktop's Code tab: the person's answer to the app's offer of a lower auto-compact window, which Claude Code records on this computer. | flag |  | stored: Read by Claude Code only from the program that starts it (the desktop app, the SDK); sxh has no such host. Lenient: an invalid value is treated as unset. |
| `autoCompactOfferAnswer.model` | non-empty string | Member of `autoCompactOfferAnswer`. | flag |  | stored: Read by Claude Code only from the program that starts it (the desktop app, the SDK); sxh has no such host. |
| `autoCompactOfferAnswer.choice` | `accept`, `keep`, `undo` | Member of `autoCompactOfferAnswer`. | flag |  | stored: Read by Claude Code only from the program that starts it (the desktop app, the SDK); sxh has no such host. |
| `autoCompactOfferAnswer.tokens` | integer > 0 | Member of `autoCompactOfferAnswer`. | flag |  | stored: Read by Claude Code only from the program that starts it (the desktop app, the SDK); sxh has no such host. |
| `autoCompactOfferAnswer.at` | integer > 0 | Member of `autoCompactOfferAnswer`. | flag |  | stored: Read by Claude Code only from the program that starts it (the desktop app, the SDK); sxh has no such host. |
| `idleCompaction` | boolean | Set to false to stop Claude Code from compacting a long conversation while the session is idle, or before your first message when you resume one whose prompt cache has expired. |  |  | applied: An idle interactive session of at least 200000 tokens is compacted at 90% of a 1-hour prompt cache's lifetime; false turns it off. Claude Code's resume-from-summary path needs a claude.ai subscription and never fires with an API key. |
| `switchModelsOnFlag` | boolean | When safeguards flag a message, automatically switch to a different model to keep chatting. |  |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `autoContinueAtUsageLimit` | boolean | When a claude.ai usage limit stops your session, wait for the limit to reset and continue the task automatically. |  |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `autoScrollEnabled` | boolean | Auto-scroll the conversation view to bottom (fullscreen mode only) |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `wheelScrollAccelerationEnabled` | boolean | Ramp mouse-wheel scroll speed during fast scrolls (fullscreen mode only) |  |  | applied: For clients: the TUI ramps the mouse-wheel scroll speed during fast scrolls in fullscreen. Unset, it is on, except in Terminal.app, Ghostty and Rex, where it is off; true turns it on there too, false turns it off everywhere (the daemon serves it with settings.get). |
| `fileCheckpointingEnabled` | boolean | Snapshot files before edits so /rewind can restore them. |  |  | applied: false: no file pre-images, so rewind cannot restore files; a non-interactive session honours only the managed value. |
| `showTurnDuration` | boolean | Show "Cooked for Nm Ns" after each assistant turn |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `showMessageTimestamps` | boolean | Stamp each message with its arrival time |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `terminalProgressBarEnabled` | boolean | Emit OSC 9;4 progress sequences during long operations |  |  | applied: For clients: the TUI acts on it (the daemon serves it with settings.get). |
| `todoFeatureEnabled` | boolean | Enable the todo / task tracking panel |  |  | applied: false: the terminal client does not draw the task panel; the model keeps its tools. |
| `teammateMode` | `auto`, `tmux`, `iterm2`, `in-process` | How spawned teammates execute (tmux, iterm2, in-process, auto) |  |  | stored: Selects how agent teams' teammates run (tmux, iTerm2, in-process); sxh runs every teammate in-process (agent teams: CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS, docs/protocol/agents.md §7), so the value is kept but not used. Lenient: an invalid value is treated as unset. |
| `remoteControlAtStartup` | boolean | Start Remote Control bridge automatically each session |  |  | stored: Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have. |
| `remoteControl` | object | Remote Control (`claude remote-control`) options |  |  | stored: Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have. |
| `remoteControl.shareHostProfile` | `off`, `basic`, `full` | What a Remote Control environment reports about this machine when it registers: 'off' reports nothing, 'basic' the OS, architecture and detected developer tools, 'full' also the names of MCP servers c… |  | lowest wins | stored: Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have. Lenient: an invalid value is treated as unset. |
| `isolatePeerMachines` | boolean | Require explicit approval before SendMessage can reach a peer session on another machine via Remote Control |  |  | stored: Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have. |
| `daemonColdStart` | `transient`, `ask` | When no background service is running: 'transient' spawns one for this login session; 'ask' offers to install it persistently |  |  | stored: Names Claude Code's own background daemon; sxh-daemon is started by its service or by the client. |
| `crossSessionInbound` | `accept`, `hold`, `refuse` | Inbound cross-session peer messages (SendMessage from your other sessions): 'accept' delivers them, 'hold' parks them for your review without letting Claude act, 'refuse' opts this session out. |  |  | applied: Messages from the user's other sessions (SendMessage; not the session's own agents): refuse turns them away, hold queues them without waking the model (they are read at the next turn the user starts), accept and unset deliver them. Lenient: an invalid value is treated as unset. |
| `remoteMessageReceipts` | `on`, `always`, `off` | Delivery notices for messages between this session and cloud or Remote Control sessions. | user, managed |  | stored: Shown and written by /config (Delivery notices to and from cloud and Remote Control sessions). It governs notices about cloud and Remote Control sessions, which sxh does not have. Lenient: an invalid value is treated as unset. |
| `autoUploadSessions` | boolean | Mirror local sessions to claude.ai as view-only (no remote control) |  |  | stored: Needs an Anthropic account, organization or claude.ai service; sxh signs in to none. |
| `inputNeededNotifEnabled` | boolean | Push to mobile when a permission prompt or question is waiting |  |  | applied: A waiting approval or question is pushed to the pushNotifications channels when the user is away from the terminal. |
| `agentPushNotifEnabled` | boolean | Allow Claude to push proactive mobile notifications |  |  | applied: PushNotification sends to the pushNotifications channels (ntfy, a webhook); off, it answers that push is disabled in /config. |
| `skipAutoPermissionPrompt` | boolean | Whether the user has accepted the auto mode opt-in dialog |  |  | applied: The TUI leaves out the one-time auto-mode notice (managed, flag, user and daemon settings only). |
| `useAutoModeDuringPlan` | boolean | Whether plan mode uses auto mode semantics when auto mode is available (default: true) |  |  | applied: false in any source stops plan mode from sending what it would ask about to the auto mode classifier. |
| `autoMode` | object | Auto mode classifier prompt customization | user, flag, managed |  | applied: The auto mode classifier's rules (allow, soft_deny, hard_deny, environment; "$defaults" keeps the built-in entries) and classifyAllShell. Read from the user, flag and managed settings only. |
| `autoMode.allow` | list of string | Rules for the auto mode classifier allow section. | user, flag, managed |  | applied: The auto mode classifier's rules (allow, soft_deny, hard_deny, environment; "$defaults" keeps the built-in entries) and classifyAllShell. Read from the user, flag and managed settings only. |
| `autoMode.soft_deny` | list of string | Rules for the auto mode classifier SOFT BLOCK section — destructive/irreversible actions that user intent can clear. | user, flag, managed |  | applied: The auto mode classifier's rules (allow, soft_deny, hard_deny, environment; "$defaults" keeps the built-in entries) and classifyAllShell. Read from the user, flag and managed settings only. |
| `autoMode.hard_deny` | list of string | Rules for the auto mode classifier HARD BLOCK section — security boundaries that user intent does NOT clear. | user, flag, managed |  | applied: The auto mode classifier's rules (allow, soft_deny, hard_deny, environment; "$defaults" keeps the built-in entries) and classifyAllShell. Read from the user, flag and managed settings only. |
| `autoMode.environment` | list of string | Entries for the auto mode classifier environment section. | user, flag, managed |  | applied: The auto mode classifier's rules (allow, soft_deny, hard_deny, environment; "$defaults" keeps the built-in entries) and classifyAllShell. Read from the user, flag and managed settings only. |
| `autoMode.classifyAllShell` | boolean | When true, every Bash/PowerShell allow rule is suspended while auto mode is active so all shell commands are routed through the classifier (higher safety, more classifier calls). | user, flag, managed |  | applied: The auto mode classifier's rules (allow, soft_deny, hard_deny, environment; "$defaults" keeps the built-in entries) and classifyAllShell. Read from the user, flag and managed settings only. |
| `disableDeepLinkRegistration` | `disable` | Prevent claude-cli:// protocol handler registration with the OS |  |  | applied: `disable` stops sxh from registering its sxh-cli:// deep link handler with the operating system at an interactive start (cmd/sxh). |
| `voiceEnabled` | boolean | Enable voice mode (hold-to-talk dictation) |  |  | stored: sxh has no voice input. |
| `defaultView` | `chat`, `transcript` | Default transcript view: chat (SendUserMessage checkpoints only) or transcript (full) |  |  | applied: "chat": the TUI runs its sessions in brief mode (session config brief, as --brief) and shows the chat view: "You" and "Claude" messages without tool calls; ctrl+o shows everything. "transcript" is the full view. |
| `axScreenReader` | boolean | Render screen-reader friendly output (flat text, no decorative borders or animations). |  |  | applied: The TUI's linear (screen-reader) layout, from the managed, flag, user and daemon settings only. |

### sxh's keys

| Key | Type | Description | Only from | Merge | sxh |
|---|---|---|---|---|---|
| `defaultMode` | string | The top-level spelling of permissions.defaultMode that some settings files carry. | user, managed |  | applied: A top-level "default" (user and managed settings) starts interactive sessions in manual mode, as Claude Code 2.1.341; other values are ignored. Lenient: an invalid value is treated as unset. |
| `defaultProfile` | string | Profile of sessions that select none. | user, managed |  | applied: Profile of new sessions whose client names none (user and managed settings). |
| `providers` | object | The model providers of the daemon, by name (docs/daemon-settings.md). | user, flag, managed |  | applied: Daemon-level: read by sxh-daemon from the user, flag and managed settings (docs/daemon-settings.md), not per session; ignored with a warning in a project, local or profile file. |
| `daemon` | object | The daemon's own configuration: data directory, socket, limits (docs/daemon-settings.md). | user, flag, managed |  | applied: Daemon-level: read by sxh-daemon from the user, flag and managed settings (docs/daemon-settings.md), not per session; ignored with a warning in a project, local or profile file. |
| `pushNotifications` | object | Channels of PushNotification and of "Push when actions required": an ntfy server and topic, a webhook URL; the token and the header value come from the environment variables tokenEnv and headerEnv nam… | user, flag, managed |  | applied: PushNotification and input-needed pushes go to these channels. |
| `artifacts` | object | Where the Artifact tool publishes pages: publishDir, a directory a static web server serves at baseUrl, instead of the daemon's HTTP server (docs/configuration.md, "Artifacts"). | user, flag, managed |  | applied: The Artifact tool's static publish directory and its URL. |
| `designSync` | object | Turns on the DesignSync tool, on a local design store: dir, the folder of its design-system projects (default <data_dir>/design) (docs/configuration.md, "DesignSync"). | user, flag, managed |  | applied: Turns on DesignSync and names its local design store. |
| `sxhTui` | object | Preferences of the sxh terminal client that Claude Code has no key for: approvalNotify, approvalTitleBadge, autostart, focusView, footerStatus, highContrast, hyperlinks, motion, mouse, planSidebar, sc… |  |  | stored: Read by the terminal client; the daemon stores and serves it. |

<!-- keys:end -->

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
| `Skill(name)`, `Skill(name *)`, `Skill(skill:name)` | one skill (the three forms name the same skill) |
| `Cd`, `Cd(~/code/**)` | where `/cd` may move a session: a deny rule `Cd` turns `/cd` off, a deny rule with a path excludes those folders, and allow rules make an allowlist (ask rules do not apply). A `/x` path is rooted at the project for a project or local rule and at the settings file's folder for a user, managed or `--settings` rule. |

**Shell rules** match per command. An allow rule covers a compound
command (`a && b`, pipes) only when every part matches and nothing is
redirected to a file or hidden in a substitution; a deny or ask rule
applies as soon as one part matches. Wrappers (`timeout`, `time`,
`nice`, `nohup`, `stdbuf`, `command`, `builtin`, `noglob`, `xargs`) are
stripped before matching. Shell rules match text and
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
| `Bash` | `Bash` |
| `Read` | `Read`, and without a specifier also `Glob`, `Grep` |
| `Edit(path)` | every file edit tool (`Edit`, `Write`, `NotebookEdit`) |
| `Edit`, `NotebookEdit` | in an allow rule that tool alone, in a deny or ask rule every file edit tool |
| `Write` | `Write`; `Write(path)` in an allow rule allows nothing, write `Edit(path)` |
| `MultiEdit` | `Edit` in a deny or ask rule; an allow rule allows nothing |
| `Glob`, `Grep` | `Glob`, `Grep` (opt-in tools) |
| `Agent`, `Task` | `Agent` |
| `Skill`, `TodoWrite`, `TaskCreate`, `TaskGet`, `TaskList`, `TaskUpdate`, `SendMessage`, `ListAgents`, `Monitor` | the tool of that name |
| `TaskStop`, `KillShell`, `KillBash` | `TaskStop` |
| `WebFetch`, `WebSearch` | `WebFetch`, `WebSearch` ([cc-parity/web-tools.md](cc-parity/web-tools.md)) |

`Read(path)` does not restrict `Grep` and `Glob`: their
argument is a query, not a path.

**Evaluation order** for a tool call:

1. a deny rule from any source denies;
2. plan mode denies tools that write or execute;
3. a settings `ask` rule asks;
4. `bypassPermissions` allows; `acceptEdits` allows file edits;
5. a settings `allow` rule allows ("don't ask again" in a prompt writes
   one to the project's `.sxh/settings.local.json`);
6. the daemon's own rules (`daemon.permissions.rules`), then its default
   effect.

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
  session settings run like those of the other settings files (Claude
  Code's flagSettings); `statusLine` is served to clients like every
  stored key.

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
  select that mode (an admin attachment, or `daemon.permissions.allowBypass` in
  the daemon configuration).

When the daemon creates `settings.local.json` in a git repository it adds
the file to the clone's `info/exclude`, so git ignores it without any
tracked file changing. New user and local files are created with mode
`0600` (they may hold `env` values), project files with `0644`.

## Example

A complete user file, with a comment on every key, is
[settings.example.jsonc](settings.example.jsonc) (`sxh config init`
writes it as `~/.sxh/settings.example.jsonc`); the same file as plain
JSON is [examples/settings.json](../examples/settings.json).
A short one, `~/.sxh/settings.json`:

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
  "hooks": {"PostToolUse": [{"matcher": "Edit|Write", "command": "gofmt -l ."}]}
}
```

With both files and a trusted workspace: `make test` runs silently,
`git push origin main` asks even after "don't ask again", and reading
`config/.env` is refused.
