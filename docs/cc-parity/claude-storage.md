# What Claude Code stores, and what sxh stores

Study of Claude Code 2.1.337 (Linux), December 2026, and the storage sxh
keeps to match it. Requirement rows: `STORE-01` to `STORE-14` in
`docs/tui/research/requirements.md`.

Method. The layout was read from a real installation (names, sizes,
timestamps and the key names of records only) and from a run in an
empty directory (`CLAUDE_CONFIG_DIR=$(mktemp -d)`, model gateway on
localhost, tmux), then checked against the strings of the program.
Nothing of a user's files is reproduced here: every example value below
is invented.

Contents:

1. [What Claude Code stores](#1-what-claude-code-stores)
2. [Where sxh stored things before](#2-where-sxh-stored-things-before)
3. [The `~/.sxh` directory](#3-the-sxh-directory)
4. [Mapping table](#4-mapping-table)
5. [What was implemented](#5-what-was-implemented)
6. [Stored, unwired: account, billing, telemetry](#6-stored-unwired-account-billing-telemetry)
7. [Moving from the XDG directories by hand](#7-moving-from-the-xdg-directories-by-hand)
8. [Decisions of the owner](#8-decisions-of-the-owner)

## 1. What Claude Code stores

Claude Code keeps three things: a directory (`~/.claude`, or
`$CLAUDE_CONFIG_DIR`), one global state file (`~/.claude.json`; inside
the directory when `CLAUDE_CONFIG_DIR` is set) and a `.claude/`
directory in each project.

### 1.1 `~/.claude/`

| Entry | Content | Written when |
|---|---|---|
| `projects/<slug>/<session>.jsonl` | The transcript of a session: one JSON object per line. `<slug>` is the working directory with every character that is not a letter or a digit replaced by `-` (`/home/u/app` gives `-home-u-app`) | Every message, tool call, tool result and session fact |
| `projects/<slug>/<session>/subagents/agent-<id>.jsonl`, `agent-<id>.meta.json` | The transcript of a subagent (rows with `isSidechain: true`, `agentId`) and its description: `agentType`, `isBuiltIn`, `description`, `toolUseId`, `spawnDepth`, `model`, `finished` | A subagent runs |
| `projects/<slug>/<session>/tool-results/<id>.txt` | The full output of a tool call that was too long for the conversation; the conversation holds the path | A long tool result |
| `projects/<slug>/<session>/custom-title.json` | `{customTitle, by, at}` | `/rename` |
| `projects/<slug>/memory/MEMORY.md`, `<name>.md` | The project's memory: an index and one file per memory, with front matter (`name`, `description`, `metadata`) | The model saves a memory |
| `history.jsonl` | Every prompt typed: `{"display", "pastedContents", "timestamp", "project", "sessionId"}`. `timestamp` is in milliseconds. A paste is `{"id", "type": "text", "content"}` or, when long, `{"id", "type": "text", "contentHash"}` | Every submitted prompt |
| `paste-cache/<hash>.txt` | The text of a long paste named by `contentHash` (16 hex digits), mode 0600 | A long paste is submitted |
| `image-cache/<session>/` | Pasted images | An image is pasted |
| `plans/<words>.md` | The plan of plan mode | A plan is written |
| `todos/<session>-agent-<agent>.json` | The todo list: `[{content, status, activeForm}]` | `TodoWrite` |
| `tasks/<list>/<n>.json` | One task of a task list: `{id, subject, description, activeForm, status, blocks, blockedBy}` | Task tools |
| `file-history/<session>/<hash16>@v<n>` | A copy of a file as it was before an edit (for `/rewind`); the transcript's `file-history-snapshot` rows name them | Before the first edit of a file after each prompt, when it changed |
| `shell-snapshots/snapshot-<shell>-<time>-<random>.sh` | The user's shell environment (functions, aliases, options), sourced before each command | Session start |
| `session-env/<session>/<event>-hook-<n>.sh` | The file given to a `SessionStart` hook as `CLAUDE_ENV_FILE`; what it exports applies to later Bash commands | A hook runs |
| `sessions/<pid>.json` | The running sessions of this computer: `pid`, `sessionId`, `cwd`, `startedAt`, `version`, `kind`, `name`, `status` | A process starts and stops |
| `jobs/<id8>/state.json`, `timeline.jsonl`, `jobs/pins.json` | Background sessions: `state`, `detail`, `tempo`, `name`, `nameSource`, `intent`, `sessionId`, `cwd`, `createdAt`, `updatedAt`, `backend` | A background session changes state |
| `daemon/roster.json`, `daemon/control.key`, `daemon.lock`, `daemon.status.json`, `daemon.log` | The background service that runs those sessions | The service runs |
| `debug/<session>.txt` | The debug log of a session | `--debug` |
| `backups/.claude.json.backup.<ms>` | The five newest copies of the global state file | The file changes (at most one a minute) |
| `settings.json` | User settings (`permissions`, `env`, `hooks`, `model`, `cleanupPeriodDays`, ...) | `/config`, `/permissions`, by hand |
| `keybindings.json`, `themes/`, `agents/`, `commands/`, `skills/`, `output-styles/`, `rules/`, `plugins/`, `CLAUDE.md` | What the user configures and installs | By hand, `/agents`, `/plugin`, ... |
| `agent-memory/<agent>/` | The memory of an agent type with `memory: user` | The agent saves a memory |
| `teams/` | The members of an agent team | Agent teams |
| `ide/` | Lock files of connected editors | An editor extension connects |
| `cache/` (`changelog.md`, `model-catalog`) | Downloads kept for reuse | Start |
| `stats-cache.json`, `usage-data/` | Figures computed from the transcripts for `/stats` and `/insights` | Those commands |
| `scheduled_tasks.json` | Scheduled prompts that outlive a session | `/loop`, schedule tools |
| `mcp-needs-auth-cache.json` | MCP servers known to need a sign-in | An MCP server answers 401 |
| `.last-cleanup` | When the retention sweep last ran | The sweep |
| `.credentials.json` | OAuth tokens of the Anthropic sign-in and of MCP servers, mode 0600 | `/login` |
| `telemetry/` | Telemetry events that could not be sent | A send fails |
| `statsig/` | Feature-gate evaluations (older versions; 2.1.337 keeps them in the global file) | Start |
| `remote-settings.json`, `policy-limits.json` | Settings and limits an organization serves | Sign-in, hourly |

Transcript rows. The conversation rows are `user`, `assistant`,
`system` and `attachment`; each has `parentUuid`, `isSidechain`, `uuid`,
`timestamp`, `sessionId`, `cwd`, `version`, `gitBranch`, `userType`,
`entrypoint`. A `user` or `assistant` row carries `message` (`role`,
`content`: a string, or blocks of type `text`, `thinking`, `tool_use`,
`tool_result`), a tool result also `toolUseResult`. The other rows are
session facts without a `uuid`: `custom-title`, `ai-title`,
`agent-name`, `last-prompt` (`lastPrompt`, `leafUuid`), `mode`,
`permission-mode`, `queue-operation`, `file-history-snapshot`,
`file-history-delta`, `tools-used`, `cost-state`, `continued-in`.

Retention. `cleanupPeriodDays` (default 30, at least 1) decides how long
a session is kept. Once a day, at start, sessions older than that are
deleted with their files (`projects`, `todos`, `file-history`,
`session-env`, `shell-snapshots`, `paste-cache`, `debug`, `backups`,
...), and `.last-cleanup` records the sweep. The sweep is skipped when
the settings cannot be read reliably.

Hooks receive `session_id`, `transcript_path`, `cwd`, `permission_mode`
and `hook_event_name`; `SubagentStart`/`SubagentStop` also
`agent_transcript_path`.

### 1.2 `~/.claude.json`

One JSON object, mode 0600, about 85 keys. By subject:

| Subject | Keys |
|---|---|
| Use | `numStartups`, `firstStartTime`, `firstStartVersion`, `hasCompletedOnboarding`, `lastOnboardingVersion`, `lastReleaseNotesSeen`, `migrationVersion`, `tipsHistory`, `tipLifetimeShownCounts`, `promptQueueUseCount`, `seenNotifications`, `pluginUsage`, `skillUsage`, and counters of hints shown |
| Projects | `projects.<path>`: `allowedTools`, `mcpServers`, `enabledMcpjsonServers`, `disabledMcpjsonServers`, `mcpContextUris`, `hasTrustDialogAccepted`, `hasClaudeMdExternalIncludesApproved`, and the figures of the last session: `lastSessionId`, `lastCost`, `lastAPIDuration`, `lastToolDuration`, `lastDuration`, `lastStartTime`, `lastLinesAdded`, `lastLinesRemoved`, `lastTotalInputTokens`, `lastTotalOutputTokens`, `lastTotalCacheCreationInputTokens`, `lastTotalCacheReadInputTokens`, `lastTotalWebSearchRequests`, `lastModelUsage`, `lastGracefulShutdown`, `lastVersionBase`, `lastSessionFirstPrompt` |
| Account | `userID`, `machineID`, `oauthAccount`, `customApiKeyResponses` |
| Billing and plan | `hasAvailableSubscription`, `subscriptionNoticeCount`, `claudeCodeFirstTokenDate`, `cachedExtraUsageDisabledReason`, `cachedUsageUtilization`, `overageCreditGrantCache`, `passesEligibilityCache`, `apiCreditLinkStatusCache`, `additionalModelCostsCache`, `modelAccessCache`, `orgModelDefaultCache`, `additionalModelOptionsCache` |
| Feature flags | `cachedFeatureFlags`, `cachedGrowthBookFeatures`, `cachedStatsigGates`, `cachedDynamicConfigs`, `cachedExperimentData`, `cachedExperimentFeatures`, each with its time |

### 1.3 `<project>/.claude/`

`settings.json` (shared), `settings.local.json` (personal; "don't ask
again" adds `permissions.allow` rules here), `agents/`, `commands/`,
`skills/`, `rules/`, `output-styles/`, `CLAUDE.md`,
`agent-memory/<agent>/` and `agent-memory-local/<agent>/`, `worktrees/`.
Beside it: `.mcp.json`, `CLAUDE.md`, `CLAUDE.local.md`.

## 2. Where sxh stored things before

Up to version 0.1.27 sxh used three XDG directories and a database:

| Directory | Content |
|---|---|
| `$XDG_CONFIG_HOME/sxh` (`~/.config/sxh`) | `config.json`, `settings.json`, `tui.json`, `keybindings.json`, `themes/`, `profiles/`, `agents/`, `commands/`, `skills/`, `plugins/`, `output-styles/`, `rules/`, `AGENTS.md` |
| `$XDG_STATE_HOME/sxh` (`~/.local/state/sxh`) | `history.jsonl` (`{ts, workspace, session_id, text}`), `tui/drafts.json`, `tui/hub.json`, `crash-*.log`, `feedback-*.json` |
| `$XDG_DATA_HOME/sxh` (`~/.local/share/sxh`) | `sxh.db` (sessions, turns, conversation items, events, permissions, trust, usage, file snapshots, schedules, ...), `artifacts/` (content-addressed blobs), `memory/<hash>/`, `plans/<session>.md`, `procs/`, `sessions/`, `shell/`, `worktrees/`, `http.token`, `mcp-oauth.json`, `sxh-daemon.log` |

The conversation existed only as database rows. Nothing wrote a
transcript file, a todo file, a file-history directory, a job state
file or a global state file; hooks got no `transcript_path` and no
`CLAUDE_ENV_FILE`; `cleanupPeriodDays` was stored and ignored; deleting
a session left its plan file and blobs behind.

## 3. The `~/.sxh` directory

Owner decision (2026-12-07): `~/.claude` → `~/.sxh`, `~/.claude.json` →
`~/.sxh.json`, `CLAUDE_CONFIG_DIR` → `SXH_CONFIG_DIR`,
`<project>/.claude/` → `<project>/.sxh/` (already so). One directory,
Claude Code's names:

```
~/.sxh.json                       global state (inside the directory when SXH_CONFIG_DIR is set)
~/.sxh/
  config.json                     daemon configuration (sxh only)
  settings.json  tui.json  keybindings.json
  agents/ commands/ skills/ plugins/ output-styles/ rules/ themes/ profiles/ AGENTS.md
  history.jsonl  paste-cache/
  projects/<slug>/<session>.jsonl
  projects/<slug>/<session>/subagents/agent-<id>.jsonl  agent-<id>.meta.json
  projects/<slug>/<session>/tool-results/
  projects/<slug>/<session>/custom-title.json
  projects/<slug>/memory/   projects/<slug>/agent-memory/<agent>/
  agent-memory/<agent>/   memory/user/
  todos/<session>-agent-<session>.json   tasks/<session>/<n>.json
  plans/<session>.md
  file-history/<session>/<hash16>@v<n>
  shell-snapshots/  session-env/<session>/<event>-hook-<n>.sh
  sessions/<short>.json  jobs/<short>/state.json  timeline.jsonl
  scheduled_tasks.json  stats-cache.json  mcp-needs-auth-cache.json
  usage-data/session-meta/<session>.json  usage-data/facets/
  teams/session-<id8>/{config.json,inboxes/}  image-cache/<session>/<n>.<ext>
  ide/  cache/changelog.md  cache/model-catalog/
  backups/.sxh.json.backup.<ms>
  debug/  feedback-bundles/  tui/  .last-cleanup  daemon.log
  sxh.db  artifacts/  procs/  shell/  worktrees/  http.token  mcp-oauth.json   (sxh only)
  .credentials.json  telemetry/  statsig/  remote-settings.json  policy-limits.json   (stored, unwired: §6)
```

The database stays the source of truth for sessions. The files under
`projects/`, `todos/`, `tasks/`, `file-history/`, `jobs/`, `teams/`,
`image-cache/` and `usage-data/`, with `scheduled_tasks.json`,
`stats-cache.json` and `mcp-needs-auth-cache.json`, are written
from it after the fact, by the daemon module `internal/homestore`; a
file that is removed or falls behind is written again from the
database. Editing such a file changes nothing in sxh.

Sockets stay in the runtime directory (`SXH_RUNTIME_DIR`,
`$XDG_RUNTIME_DIR/sxh/<id>`, `/tmp/sxh-<uid>/<id>`): a socket path has a
length limit that a home directory can exceed.

`data_dir` (`SXH_DATA_DIR`) still moves the daemon's part. Then the
whole layout, the global file included, is inside that directory.

## 4. Mapping table

"File" means sxh writes the same file in the same place and shape.
"Database + file" means the database decides and the file mirrors it.

| Claude Code | sxh | How |
|---|---|---|
| `~/.claude/` | `~/.sxh/` (`SXH_CONFIG_DIR`) | Directory. STORE-01 |
| `~/.claude.json` | `~/.sxh.json` | File, mode 0600, unknown keys kept, backups. STORE-04 |
| `projects/<slug>/<session>.jsonl` | Same, under `~/.sxh` | Database + file. Rows `user`, `assistant`, `system`, `attachment` with Claude Code's keys, `custom-title`, `last-prompt`, `permission-mode`; each conversation row also has `sxh: {seq, turnId, itemType, extra}`. STORE-05 |
| `<session>/subagents/agent-<id>.jsonl`, `.meta.json` | Same | Database + file. STORE-05 |
| `<session>/tool-results/` | Same | File: the saved output of long commands (was `shell/output/<session>/`). STORE-14 |
| `<session>/custom-title.json` | Same | Database + file. STORE-05 |
| `projects/<slug>/memory/` | Same | File (was `memory/<hash>/`). STORE-14 |
| `agent-memory/<agent>/`; `<project>/.claude/agent-memory[-local]/<agent>/` | `~/.sxh/agent-memory/<agent>/`; `<project>/.sxh/agent-memory[-local]/<agent>/` (owner decision 2026-12-09, question 19, with sxh's project folder; up to 0.1.50 `~/.sxh/projects/<slug>/agent-memory/<agent>/`, moved on first use; 0.1.71 `<project>/.claude/…`, copied on first use) | File. STORE-14 |
| `history.jsonl`, `paste-cache/` | Same | File, Claude Code's line shape. STORE-02 |
| `image-cache/<session>/` | `image-cache/<session>/<n>.<ext>`: a hard link to each image artifact of the session. sxh cannot paste an image yet, so the directory stays empty until something stores an image | Database + file. STORE-15 |
| `plans/<words>.md` | `plans/<session>.md` | File (named by session; removed with it). STORE-10 |
| `todos/<session>-agent-<agent>.json` | Same | Database + file. STORE-06 |
| `tasks/<list>/<n>.json` | `tasks/<session>/<n>.json` | Database + file: one file per todo. STORE-06 |
| `file-history/<session>/<hash16>@v<n>` | Same | Database + file: a hard link to the snapshot's blob (a copy when linking fails). STORE-07 |
| `file-history-snapshot` rows | `file_snapshots` table | Database |
| `shell-snapshots/` | Same | File (was `shell/`). STORE-14 |
| `session-env/<session>/<event>-hook-<n>.sh` | Same | File; `SXH_ENV_FILE` and `CLAUDE_ENV_FILE`. STORE-12 |
| `sessions/<pid>.json` | `sessions/<short>.json`, with Claude Code's keys beside sxh's (one file per session socket: every session runs in the daemon's process, so a pid cannot name it) | File. STORE-15 |
| `jobs/<id8>/state.json` | `jobs/<short>/state.json` | Database + file: every sxh session lives in the daemon, as a background session does. STORE-08 |
| `jobs/<id8>/timeline.jsonl` | `jobs/<short>/timeline.jsonl`: `{at, state, detail, text}` per change of state (the full record stays the `events` table) | Database + file. STORE-15 |
| `jobs/pins.json` | `tui/hub.json` (pins and order of the agent hub) | File |
| `daemon/`, `daemon.lock`, `daemon.status.json` | `sxh.db.lock`, the pid file and socket of the runtime directory, `runtime.status` | sxh's own |
| `daemon.log` | `daemon.log` | File (was `sxh-daemon.log`) |
| `debug/<session>.txt` | `debug/` (crash logs of the terminal client), `daemon.log` | File |
| `backups/.claude.json.backup.<ms>` | `backups/.sxh.json.backup.<ms>` | File, five kept. STORE-04 |
| `settings.json`, `keybindings.json`, `themes/`, `agents/`, `commands/`, `skills/`, `output-styles/`, `rules/`, `plugins/` | Same names under `~/.sxh` | File. STORE-01 |
| `CLAUDE.md` (user) | `AGENTS.md` | File |
| `teams/` | `teams/session-<id8>/` of an agent team: `config.json` and `inboxes/` (internal/teams). Nothing for plain subagents, as in Claude Code (since 2026-12-24) | File. STORE-15 |
| `ide/` | `ide/`, empty: editor extensions write the lock files Claude Code reads there, and sxh has none | Directory. STORE-15 |
| `cache/` | `cache/changelog.md` is sxh's built-in changelog; `cache/model-catalog/` is empty (sxh asks each provider for its models at need and keeps the answer in memory) | File. STORE-15 |
| `stats-cache.json`, `usage-data/` | `stats-cache.json` (version 5, whole days) and `usage-data/session-meta/<session>.json`, from `conversation_items`, `usage_records`, `usage_line_changes`; `usage-data/facets/` is empty (it holds what `/insights` asks a model, and sxh has no `/insights`) | Database + file. STORE-15 |
| `scheduled_tasks.json` | `scheduled_tasks.json`: every live schedule of the `schedules` table | Database + file. STORE-15 |
| `mcp-needs-auth-cache.json` | `mcp-needs-auth-cache.json`: the servers in state `needs_auth` (`mcp.list`); tokens stay in `mcp-oauth.json` | File. STORE-15 |
| `.last-cleanup`, `cleanupPeriodDays` | Same | File + setting. STORE-11 |
| Hook input `transcript_path`, `agent_transcript_path` | Same | STORE-12 |
| `numStartups`, `firstStartTime`, `firstStartVersion`, `hasCompletedOnboarding`, `lastOnboardingVersion`, `lastReleaseNotesSeen` | Same keys in `~/.sxh.json` | File. STORE-04 |
| `tipsHistory`, `tipLifetimeShownCounts`, `promptQueueUseCount`, hint counters | Same keys, kept when present | File: sxh shows no tips and no counted hints, so it never writes them |
| `projects.<path>.hasTrustDialogAccepted` | `workspace_trust` table, mirrored into `~/.sxh.json` | Database + file. STORE-09 |
| `projects.<path>.last*` | Same keys in `~/.sxh.json`, from `usage_records` | Database + file. STORE-09 |
| `projects.<path>.allowedTools` | `<project>/.sxh/settings.local.json` `permissions.allow`, `permission_grants` table | File + database (Claude Code itself no longer writes `allowedTools`) |
| `projects.<path>.mcpServers`, `enabledMcpjsonServers`, `disabledMcpjsonServers` | `mcp_approvals` and settings | Database + file |
| `<project>/.claude/` | `<project>/.sxh/` (and `.claude/` is read for settings, agents, rules) | File |
| `.credentials.json` | `~/.sxh/.credentials.json` | Stored, unwired. STORE-13 |
| `userID`, `machineID`, `oauthAccount`, `customApiKeyResponses`, billing and plan caches, feature-flag caches | Same keys in `~/.sxh.json` | Stored, unwired. STORE-13 |
| `telemetry/`, `statsig/`, `remote-settings.json`, `policy-limits.json` | Same names under `~/.sxh` | Stored, unwired. STORE-13 |

## 5. What was implemented

Package `internal/sxhhome` (paths, the global file, the history codec,
the unwired account storage) and daemon module
`internal/homestore` (the files written from the database, retention).

| Requirement | What | Where |
|---|---|---|
| STORE-01 | `~/.sxh`, `~/.sxh.json`, `SXH_CONFIG_DIR`; every resolver of a user path uses it (configuration, settings, TUI files, agents, commands, skills, plugins, output styles, rules, profiles, token file, daemon data directory) | `internal/sxhhome/home.go`; `internal/config`, `internal/settings/paths.go`, `cmd/sxh` |
| STORE-02 | `history.jsonl` lines `{display, pastedContents, timestamp, project, sessionId}`; a paste over 1024 bytes goes to `paste-cache/<hash>.txt` (0600) | `internal/sxhhome/history.go`, `internal/tui/composer/history.go` |
| STORE-03 | No migration in code: sxh reads and writes only `~/.sxh`, `~/.sxh.json` and `<project>/.sxh`; the directories of versions up to 0.1.27 are left alone and moved by hand (§7) | `internal/sxhhome/home.go`; `cmd/sxh` `TestOldDirectoriesAreLeftAlone` |
| STORE-04 | `~/.sxh.json`: startups, first start, onboarding, release notes seen; keys sxh does not know are kept; lock file, atomic write, mode 0600, five backups | `internal/sxhhome/global.go`, `cmd/sxh/config.go` |
| STORE-05 | Transcript files, subagent files with `.meta.json`, `custom-title.json`; written after each event of a session, completed at daemon start | `internal/homestore/transcript.go`, `module.go` |
| STORE-06 | `todos/` and `tasks/` on `todo.updated` | `internal/homestore/sidefiles.go` |
| STORE-07 | `file-history/<session>/<hash16>@v<n>`: one file per version of a file kept for rewind | `internal/homestore/sidefiles.go`, migration 0040 |
| STORE-08 | `jobs/<short>/state.json` | `internal/homestore/sidefiles.go` |
| STORE-09 | `projects.<path>` of `~/.sxh.json`: the last session's figures and the trust decision | `internal/homestore/sidefiles.go` |
| STORE-10 | Deleting a session (`session.delete`, retention) removes its transcript, side folder, todo and task files, plan, file versions, hook environment and job state | `internal/application/session_delete.go` (observer), `internal/homestore/sidefiles.go` |
| STORE-11 | `cleanupPeriodDays`: daily sweep, `.last-cleanup`, `storage.cleanup`, `storage.status` | `internal/homestore/cleanup.go`, `routes.go` |
| STORE-12 | Hook input `transcript_path` and `agent_transcript_path`; `SessionStart` hooks get `SXH_ENV_FILE`/`CLAUDE_ENV_FILE`, and what the file exports reaches the session's shell commands | `internal/hooks/hooks.go`, `internal/homestore/sessionenv.go` |
| STORE-13 | Account, billing, telemetry and feature-flag storage, unwired (§6) | `internal/sxhhome/account.go` |
| STORE-14 | Memory under `projects/<slug>/memory` and `agent-memory/`; `shell-snapshots/`; `tool-results/` | `internal/memory/store.go`, `internal/application/shell.go` |
| STORE-15 | The files Claude Code keeps for what sxh has in its database: `jobs/<short>/timeline.jsonl`, `scheduled_tasks.json`, `stats-cache.json`, `usage-data/session-meta/`, `teams/session-<id8>/config.json`, `image-cache/<session>/`, `mcp-needs-auth-cache.json`, Claude Code's keys in `sessions/<short>.json`, `ide/`, `cache/` | `internal/homestore/mirror.go`; `internal/server/sessionsock.go`; `internal/extensions/module/mcp.go` (`MCPAuthStates`) |

Transcript rows. One row per conversation item, in order; `uuid` is the
item's id and `parentUuid` the item before it that is still part of the
conversation (after a rewind, the item rewound to, so the file branches
there as Claude Code's does).

| sxh item | Row |
|---|---|
| `user_message` | `user`, `message.content` the text |
| `assistant_message` | `assistant`, a `text` block |
| `reasoning` | `assistant`, a `thinking` block |
| `tool_call` | `assistant`, a `tool_use` block (`id`, `name`, `input`) |
| `tool_result` | `user`, a `tool_result` block (`tool_use_id`, `content`, `is_error`), and `toolUseResult` |
| `system` | `system`, subtype `informational` |
| `user_shell` | `user`, `<bash-input>` and `<bash-stdout>` |
| `compaction` | `user`, `isCompactSummary: true` |
| others (`question`, `plan`, `todo_list`, `steer`, `context`, ...) | `attachment`, `attachment.type` the item type |

Retention. `cleanupPeriodDays` is read from the user and managed
settings and defaults to 30 days, as in Claude Code. A session is
deleted when it had no activity for that many days, unless it is
working, a client is attached, it has a live schedule, a goal or a
running background process, or it holds an agent hub. Files that belong
to no session and are older than the period go too, with the aged
entries of `paste-cache/`, `image-cache/`, `debug/` and
`feedback-bundles/`. Memory is never touched. As in Claude Code the
value must be at least 1 (use a large number to keep sessions for
years), and the sweep is paused while a settings file has errors: the
value cannot be read reliably then, and the file may hold a longer
period than the default. A paused sweep is not recorded, so it runs
within the hour after the file is repaired; `storage.status` and
`/doctor`-style clients can show why it is paused. Claude Code reads the
value from the merged settings of the project it runs in; the daemon
serves every project, so it reads the user and managed settings only.

Protocol. `storage.status` and `storage.cleanup`
(`docs/protocol/storage.md`); features `home_store`,
`session_transcript_file`, `retention`.

Database. Migration `0040_home_store.sql`: `home_transcripts` (where a
session's transcript is and how far it is written) and
`home_file_versions` (which file of `file-history/` a snapshot has).
Numbers 0035 to 0039 are left free for branches in flight.

## 6. Stored, unwired: account, billing, telemetry

Owner decision (2026-12-07): sxh keeps a place and a type for what
Claude Code stores about an Anthropic account, and uses none of it yet.

"Unwired" means: nothing in sxh reads or writes these items, nothing is
sent to Anthropic or to any telemetry endpoint, and no value of a
user's `~/.claude` is copied. `internal/sxhhome/account.go` imports no
network code; `TestAccountStorageIsUnwired` fails when a package
outside `internal/sxhhome` starts to use the storage, so wiring it is a
decision and not an accident.

| Item | Place | Type | State |
|---|---|---|---|
| OAuth tokens of the sign-in (`claudeAiOauth`: `accessToken`, `refreshToken`, `expiresAt`, `scopes`, `subscriptionType`, `rateLimitTier`) and of MCP servers (`mcpOAuth`) | `~/.sxh/.credentials.json` | `Credentials`, `OAuthTokens`, `MCPOAuthEntry` | stored, unwired |
| Account and organization (`oauthAccount`), installation and computer ids (`userID`, `machineID`), answers about API keys (`customApiKeyResponses`) | keys of `~/.sxh.json` | `AccountState`, `OAuthAccount`, `APIKeyResponses` | stored, unwired |
| Billing and plan caches (`hasAvailableSubscription`, `subscriptionNoticeCount`, `claudeCodeFirstTokenDate`, `cachedExtraUsageDisabledReason`, `cachedUsageUtilization`, `overageCreditGrantCache`, `passesEligibilityCache`, `apiCreditLinkStatusCache`, `additionalModelCostsCache`, `modelAccessCache`, `orgModelDefaultCache`, `additionalModelOptionsCache`) | keys of `~/.sxh.json` | `AccountState` | stored, unwired |
| Feature flags and experiments (`cachedFeatureFlags`, `cachedGrowthBookFeatures`, `cachedStatsigGates`, `cachedDynamicConfigs`, `cachedExperimentData`, `cachedExperimentFeatures`, `metricsStatusCacheByPrincipal`) | keys of `~/.sxh.json` | `AccountState` | stored, unwired |
| Privacy settings of the account (`privacyCheckupCache`, `groveConfigCache`) | keys of `~/.sxh.json` | `AccountState` | stored, unwired |
| Telemetry events that could not be sent | `~/.sxh/telemetry/1p_failed_events.<session>.<batch>.json` | `TelemetryEvent` | stored, unwired; there is no sender |
| Feature-gate evaluations of older versions | `~/.sxh/statsig/statsig.*` | raw bytes | stored, unwired |
| Settings and limits an organization serves | `~/.sxh/remote-settings.json`, `~/.sxh/policy-limits.json` | `RemoteSettings`, `PolicyLimits` | stored, unwired |

Secrets:

- A token is a `sxhhome.Secret`. It prints, logs (`slog`) and marshals
  to JSON as `[redacted]` under every format verb. Its value is reached
  only through `Reveal()`.
- The value is written only by `WriteCredentials`, into
  `.credentials.json`: a temporary file in the same directory renamed
  over it, mode 0600, in a directory of mode 0700.
- `ReadCredentials` refuses a file that group or others can read, and
  its errors never quote the file.
- The file is among the paths the model's tools may not write
  (`runtimedir.ProtectedPaths`), with `~/.sxh.json`; a sandboxed command
  cannot see either (they are hidden with the rest of the daemon's
  state).
- No export or feedback bundle includes it.
- `oauthAccount` names a person; it is written only to `~/.sxh.json`
  (mode 0600).

sxh's own credentials are elsewhere and unchanged: provider API keys
come from the environment, and the tokens of sxh's MCP servers are in
`~/.sxh/mcp-oauth.json` (mode 0600).

## 7. Moving from the XDG directories by hand

sxh reads and writes only `~/.sxh` (`$SXH_CONFIG_DIR`), `~/.sxh.json`
and `<project>/.sxh`. Since 0.1.28 it does not read, move or link the
directories of versions up to 0.1.27, and it has no command for it: sxh
is not at 1.0, and the new places are simply enforced (owner decision,
2026-12-07). A user who wants the old files moves them by hand, once.
A new version started without doing so begins empty; the old files stay
where they are and can still be moved later.

| Up to 0.1.27 | Since 0.1.28 |
|---|---|
| `~/.config/sxh/` (`$XDG_CONFIG_HOME/sxh`): `config.json`, `settings.json`, `tui.json`, `keybindings.json`, `themes/`, `profiles/`, `agents/`, `commands/`, `skills/`, `plugins/`, `output-styles/`, `rules/`, `AGENTS.md`, `instructions.md` | `~/.sxh/`, same names |
| `~/.local/share/sxh/` (the default `data_dir`): `sxh.db` (with `sxh.db-wal`, `sxh.db-shm`), `artifacts/`, `plans/`, `procs/`, `sessions/`, `worktrees/`, `http.token`, `mcp-oauth.json` | `~/.sxh/`, same names |
| `~/.local/share/sxh/memory/user/` | `~/.sxh/memory/user/` |
| `~/.local/share/sxh/memory/<hash>/` | `~/.sxh/projects/<slug>/memory/` |
| `~/.local/share/sxh/memory/agents/<agent>/user/` | `~/.sxh/agent-memory/<agent>/` |
| `~/.local/share/sxh/memory/agents/<agent>/<hash>/` | `~/.sxh/projects/<slug>/agent-memory/<agent>/` |
| `~/.local/share/sxh/sxh-daemon.log` | `~/.sxh/daemon.log` (a new file; the old one is not needed) |
| `~/.local/share/sxh/shell/` | `~/.sxh/shell-snapshots/` and `~/.sxh/projects/<slug>/<session>/tool-results/` (written again; not needed) |
| `~/.local/share/sxh/sxh.db.lock`, `sxh.sock`, `sxh.pid`, `run/` | of the stopped daemon; never move them |
| `~/.local/state/sxh/history.jsonl` (`$XDG_STATE_HOME/sxh`), lines `{ts, workspace, session_id, text}` | `~/.sxh/history.jsonl`, lines `{display, pastedContents, timestamp, project, sessionId}`: the lines must be rewritten |
| `~/.local/state/sxh/tui/` | `~/.sxh/tui/` |
| `~/.local/state/sxh/crash-*.log` | `~/.sxh/debug/` |
| `~/.local/state/sxh/feedback-*.json` | `~/.sxh/feedback-bundles/` |
| `<project>/.sxh/` | unchanged |
| sockets and pid files of the runtime directory | unchanged |

`<hash>` is the first 16 hexadecimal digits of the SHA-256 of the
repository's path (the main checkout); `<slug>` is that path with every
character that is not a letter or a digit replaced by `-`
(`/home/me/my_app` gives `-home-me-my-app`).

A `data_dir` set in `config.json` or `SXH_DATA_DIR` is still used as it
is: only the default changed. The layout inside it is the right column
of the table.

Stop the daemon with the old version first (`sxh daemon stop`), install
the new version, and before starting it run:

```sh
old_cfg="${XDG_CONFIG_HOME:-$HOME/.config}/sxh"
old_state="${XDG_STATE_HOME:-$HOME/.local/state}/sxh"
old_data="$HOME/.local/share/sxh"
new="$HOME/.sxh"
mkdir -p "$new"

# Configuration and what you installed: same names.
[ -d "$old_cfg" ] && cp -a "$old_cfg/." "$new/"

# The daemon's data: same names, without the files of the stopped daemon.
if [ -d "$old_data" ]; then
  cp -a "$old_data/." "$new/"
  rm -rf "$new/sxh.db.lock" "$new/sxh.sock" "$new/sxh.pid" "$new/run" "$new/shell" "$new/sxh-daemon.log"
fi

# The terminal client's state.
if [ -d "$old_state" ]; then
  [ -d "$old_state/tui" ] && cp -a "$old_state/tui" "$new/"
  mkdir -p "$new/debug" "$new/feedback-bundles"
  for f in "$old_state"/crash-*.log; do [ -e "$f" ] && cp -a "$f" "$new/debug/"; done
  for f in "$old_state"/feedback-*.json; do [ -e "$f" ] && cp -a "$f" "$new/feedback-bundles/"; done
  # The prompt history has another line shape.
  [ -f "$old_state/history.jsonl" ] && python3 -c '
import json, re, sys
from datetime import datetime
for line in open(sys.argv[1], encoding="utf-8"):
    try:
        o = json.loads(line)
        day, frac, zone = re.match(r"(.*?)(\.\d+)?(Z|[+-]\d\d:\d\d)$", o["ts"]).groups()
        at = datetime.fromisoformat(day + ("+00:00" if zone == "Z" else zone))
        ms = int(at.timestamp()) * 1000 + int(float(frac or 0) * 1000)
        print(json.dumps({"display": o["text"], "pastedContents": {}, "timestamp": ms,
                          "project": o.get("workspace", ""), "sessionId": o.get("session_id", "")}, ensure_ascii=False))
    except Exception:
        pass
' "$old_state/history.jsonl" >> "$new/history.jsonl"
fi

# Memory of agent types that remember the user.
for a in "$new"/memory/agents/*/; do
  [ -d "${a}user" ] || continue
  mkdir -p "$new/agent-memory" && mv "${a}user" "$new/agent-memory/$(basename "$a")"
done

chmod 700 "$new"
[ -f "$new/history.jsonl" ] && chmod 600 "$new/history.jsonl"
```

Then, once for each repository whose memory should follow:

```sh
repo=/path/to/repository   # the main checkout, as `git rev-parse --show-toplevel` prints it there
new="$HOME/.sxh"
hash=$(printf %s "$repo" | sha256sum | cut -c1-16)
slug=$(printf %s "$repo" | sed 's/[^A-Za-z0-9]/-/g')
mkdir -p "$new/projects/$slug"
[ -d "$new/memory/$hash" ] && mv "$new/memory/$hash" "$new/projects/$slug/memory"
for a in "$new"/memory/agents/*/; do
  [ -d "$a$hash" ] || continue
  mkdir -p "$new/projects/$slug/agent-memory" && mv "$a$hash" "$new/projects/$slug/agent-memory/$(basename "$a")"
done
```

Notes:

- The commands copy. The old directories stay until you remove them
  (`rm -rf "$old_cfg" "$old_state" "$old_data"`), after checking that
  the new version shows your sessions and settings.
- The database stores absolute paths. If a session worked in a git
  worktree that sxh made (`~/.local/share/sxh/worktrees/...`), that path
  must keep resolving: after removing the old data directory, put a link
  in its place (`ln -s "$HOME/.sxh" "$HOME/.local/share/sxh"`), or
  remove such worktrees before the move.
- A path in `config.json` or in a script that named an old directory
  (a token file, a plugin directory) must be edited.
- Transcript files (`projects/<slug>/<session>.jsonl`) and the other
  files of §5 are written for the moved sessions at the first start, in
  the background.
- Retention applies to the moved sessions at once: see below.

`SXH_CONFIG_DIR` changed meaning. Up to 0.1.27 it was an alias of
`CLAUDE_CONFIG_DIR` and named Claude Code's directory, whose
`settings.json` `env` sxh reads. It now names sxh's own directory, and
only `CLAUDE_CONFIG_DIR` names Claude Code's. A user who had set
`SXH_CONFIG_DIR` for the old purpose must rename the variable.

Retention after an upgrade. `cleanupPeriodDays` defaults to 30 days, as
in Claude Code. The first start of a version that applies it deletes
every session that had no activity for 30 days, with its files. To keep
older sessions, set a longer period in `~/.sxh/settings.json` before
that start, for example `{"cleanupPeriodDays": 3650}`.

## 8. Decisions of the owner

1. Retention default (2026-12-07): as Claude Code, 30 days when
   `cleanupPeriodDays` is not set
   (`homestore.DefaultCleanupPeriodDays`).
2. No migration in code (2026-12-07): the new places are enforced and
   the old files are moved by hand (§7). An automatic move existed for a
   few hours on a branch and was removed; on 2026-12-07 a test had run a
   built `sxh -h` with the developer's environment and it moved the
   developer's real directories.
3. `SXH_CONFIG_DIR` (above): the name was taken from its old meaning.
4. Project agent memory lives in `<project>/.sxh/agent-memory[-local]/`
   where Claude Code uses `<project>/.claude/` (owner decision
   2026-12-09, question 19; before 0.1.51 it stayed under
   `~/.sxh/projects/<slug>/`).
5. The items of §4 that sxh keeps in its database are also written as
   files in Claude Code's places and shapes (2026-12-07); see §5.
