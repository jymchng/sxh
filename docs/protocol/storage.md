# Home store: `storage.status`, `storage.cleanup`

The daemon keeps part of the `~/.sxh` directory in Claude Code's layout:
a transcript file per session, todo and task files, the file versions
kept for rewind, a state file per session, and per-project state in
`~/.sxh.json`. The database stays the source of truth; the files are
written from it after each event of a session and completed at start.
What Claude Code stores, the mapping and how to move the files of
versions up to 0.1.27 by hand are in
[claude-storage](../cc-parity/claude-storage.md).

Features (`runtime.capabilities.features`):

| Feature | Meaning |
|---|---|
| `home_store` | `storage.status` and `storage.cleanup` exist; the daemon writes the files below |
| `session_transcript_file` | every session has `projects/<slug>/<session>.jsonl`; hooks receive it as `transcript_path` |
| `transcript_health` | the ephemeral event `session.transcript_health` says when a session's transcript file cannot be written (below) |
| `retention` | `cleanupPeriodDays` is applied |
| `transcript_request_records` | the transcript carries Claude Code's fact rows and request records (below) |

`<dir>` below is the data directory (default `~/.sxh`; `data_dir`,
`SXH_DATA_DIR`). `<slug>` is the session's workspace path with every
character that is not a letter or a digit replaced by `-`; a slug over
200 characters is cut and ends with 12 hex digits of the path's SHA-256.

## Files

| File | Content | Written |
|---|---|---|
| `<dir>/projects/<slug>/<session>.jsonl` | The conversation, one JSON object per line, in Claude Code's row shape (below). Mode 0600 | After each durable event of the session |
| `<dir>/projects/<slug>/<parent>/subagents/agent-<child>.jsonl` | A subagent's conversation (`isSidechain: true`, `agentId`), in the folder of the session a user owns | As above, for the child session |
| `<dir>/projects/<slug>/<parent>/subagents/agent-<child>.meta.json` | `{agentType, description, toolUseId, spawnDepth, model, finished, status, sessionId, name, requestShape}` | With the child's transcript and when its run ends |
| `<dir>/projects/<slug>/<session>/custom-title.json` | `{customTitle, by: "user", at}` | `session.update` sets a name; removed when the name is derived again |
| `<dir>/projects/<slug>/<session>/tool-results/` | Output of commands too long for the conversation ([shell](shell.md)) | By the shell tool |
| `<dir>/todos/<session>-agent-<session>.json` | `[{content, status, activeForm}]` | `todo.updated`; removed when the list is empty |
| `<dir>/tasks/<list id>/<n>.json`, `.lock`, `.highwatermark` | The task tools' store, as Claude Code's: `{id, subject, description, activeForm?, owner?, status, blocks, blockedBy, metadata?}`, one per task ([workspace](workspace.md) Task list) | `tasks.updated` |
| `<dir>/file-history/<session>/<hash16>@v<n>` | The bytes of a file before an edit. `<hash16>` is 16 hex digits of the SHA-256 of the workspace-relative path; `n` grows when the content differs from the version before | With the session's transcript |
| `<dir>/jobs/<short>/state.json` | `{state, detail, tempo, needs?, name, nameSource, intent, sessionId, resumeSessionId, daemonShort, cwd, createdAt, updatedAt, backend: "daemon", kind, tokens, inFlight?, children: null, output?, template?}`, as Claude Code writes it for a background session. `state` is `working`, `blocked`, `done`, `failed` or `stopped`; `tempo` is `active` (computing), `idle` (waiting on something external) or `blocked` (waiting on the user, with `needs` saying for what); `nameSource` is `user`, `auto` (the model named the session) or `derived`. `detail` is one line: while a turn runs, what the session last said or the tool it called; when a turn ends, the classification of the tail of what it said. Explicit markers (`result: …`, `blocked: …`, a closing question) decide without a model; otherwise a background session asks the small, fast model with Claude Code's classifier prompt (at most 1,024 output tokens, two attempts at valid JSON, the last 2,000 characters of the tail), and during a long turn asks for the detail alone, first after a minute, then at twice the interval up to four minutes. Other sessions cost no request: they are `done` with their last line as the detail. The daemon configuration key `agents.job_state_detail` (default `true`) set to `false` makes no request: a background session then gets the heuristic detail too (tests run with it off, as with `agents.auto_name`). A session with no prompt yet, a pending permission prompt or a pending question is `blocked`. There is no `spare` key: sxh keeps no pre-warmed sessions. `<short>` is the session's short name (first 8 hex digits of its id) | Session and turn state changes |
| `<dir>/jobs/<short>/timeline.jsonl` | One line per change of the job's state: `{at, state, detail, text}` (`at` RFC 3339 with milliseconds; `state` and `detail` as in `state.json`; `text` is what the session last said when it stopped working, else `""`) | With `state.json` |
| `<dir>/scheduled_tasks.json` | `{"tasks": [{id, cron, prompt, createdAt, lastFiredAt?, recurring?, createdBySessionId, createdByPid, createdInProject, intervalMs?, nextRunAt?}]}`: every live schedule ([schedules](schedules.md)); times in milliseconds; `cron` is `""` and `intervalMs` set for a schedule that repeats by interval | `schedule.*` events, daemon start, after a sweep |
| `<dir>/stats-cache.json` | `{version: 5, lastComputedDate, dailyActivity: [{date, messageCount, sessionCount, toolCallCount}], dailyModelTokens: [{date, tokensByModel}], dailyModelTokensVersion, modelUsage: {<model>: {inputTokens, outputTokens, cacheReadInputTokens, cacheCreationInputTokens, webSearchRequests, costUSD, contextWindow, maxOutputTokens}}, totalSessions, totalMessages, longestSession: {sessionId, duration, messageCount, timestamp}, firstSessionDate, hourCounts}`. Whole days only: everything before today (local time) | Daemon start, once a day, after a sweep |
| `<dir>/usage-data/session-meta/<session>.json` | `{session_id, project_path, start_time, duration_minutes, user_message_count, assistant_message_count, tool_counts, languages, git_commits, git_pushes, input_tokens, output_tokens, first_prompt, user_interruptions, tool_errors, uses_task_agent, uses_mcp, uses_web_search, uses_web_fetch, lines_added, lines_removed, files_modified, message_hours, user_message_timestamps, permission_mode}` | When a turn or the session ends |
| `<dir>/usage-data/facets/<session>.json` | What `/insights` asked a model about the session, kept so the next report does not ask again ([extensions](extensions.md#insights)). The directory is made empty at daemon start. `/insights` also reads and writes `session-meta/` and writes its report as `<dir>/usage-data/report-<stamp>.html` and `report.html` | By `/insights` |
| `<dir>/teams/session-<id8>/config.json` | `{name, description, createdAt, leadAgentId, leadSessionId, members: [{agentId, name, agentType, model, prompt, joinedAt, cwd, sessionId, isActive, backendType: "in-process"}]}` for a session that started subagents: the lead (`team-lead`) and one member per subagent. `<id8>` is the first 8 characters of the session id without dashes (with its `ses_` prefix, so `session-ses_…`). An agent team ([agents](agents.md) §7) is another folder, written by the team tools and read back by them: `<dir>/teams/session-<first 8 characters after ses_>/config.json` and `inboxes/<name>.json` | `subagent.started`, `subagent.completed`, when a turn ends |
| `<dir>/image-cache/<session>/<n>.<ext>` | The images stored for the session (artifacts with an `image/*` type), numbered from 1 in the order they were stored: a hard link to the artifact's content (a copy when linking fails). A pasted image is not an artifact (it is saved under the temporary directory, [turns](turns.md#81-image-blocks)), so today no session has one; the file appears for any image artifact | When a turn or the session ends |
| `<dir>/mcp-needs-auth-cache.json` | `{"<server>": {"timestamp": <ms>}}`: the MCP servers that answered 401 and wait for a sign-in ([extensions](extensions.md)), with the time it was first seen; a server that connects is removed | When a turn or the session ends |
| `<dir>/sessions/<short>.json` | The registry file of a session socket ([transport](transport.md)); beside its own keys it has Claude Code's for `sessions/<pid>.json`: `pid`, `sessionId`, `cwd`, `startedAt`, `version`, `kind`, `name`, `nameSource`, `status`, `updatedAt`, `statusUpdatedAt`, `messagingSocketPath`, `entrypoint: "daemon"`. Named by the session, not by a pid: all sessions run in the daemon's process | By the session socket |
| `<dir>/cache/changelog.md` | sxh's changelog as built into the binary (Claude Code downloads its own there) | Daemon start |
| `<dir>/cache/model-catalog/`, `<dir>/ide/` | Made empty: Claude Code keeps there the model catalog its service publishes and the lock files editor extensions write; sxh asks each provider for its models at need and has no editor extension of its own. `/ide` reads the lock files (`<port>.lock`) an editor extension writes in `<dir>/ide/` and in Claude Code's `ide/` folder | Daemon start |
| `<dir>/session-env/<session>/<event>-hook-<n>.sh` | The file a `SessionStart` hook is given in `SXH_ENV_FILE` and `CLAUDE_ENV_FILE` ([extensions](extensions.md)) | By the hook |
| `<dir>/.last-cleanup` | When the retention sweep last ran (RFC 3339) | By the sweep |
| `~/.sxh.json` (`<dir>/.sxh.json` for a data directory of its own) | `projects.<workspace>`: `hasTrustDialogAccepted` and the last session's figures (`lastSessionId`, `lastCost`, `lastAPIDuration`, `lastDuration`, `lastStartTime`, `lastLinesAdded`, `lastLinesRemoved`, `lastTotalInputTokens`, `lastTotalOutputTokens`, `lastTotalCacheCreationInputTokens`, `lastTotalCacheReadInputTokens`, `lastModelUsage`, `lastGracefulShutdown`, `lastVersionBase`, `lastSessionFirstPrompt`) | When a turn or the session ends |

**A transcript that cannot be written** (feature `transcript_health`;
Claude Code 2.1.354, D354-32). `session.transcript_health` (ephemeral) is
sent when writing the session's file begins to fail or works again, and in
each turn and at its end while it fails: `{state, dir, root, reason, code}`.
`state` is `blocked` (a file or a broken link is in the way of `dir`, the
project's folder with `~` for the home directory), `failing` (`reason`,
such as `permission denied`, and `code`, such as `EACCES`; `root` is the
data directory) or `ok`. The conversation is in the database and is not
lost; the file gets the missing rows once it can be written.

**Project folder name** (feature `project_dir_name`, owner decision
OWN-039). The folder of a session's project under `projects/`
(transcripts, side files, tool results, memory) is named after the
project's path. `CLAUDE_CODE_PROJECT_DIR_NAME` (alias
`SXH_PROJECT_DIR_NAME`) in the session's environment replaces that name
when `SXH_CONFIG_DIR` or `CLAUDE_CONFIG_DIR` is set there too, as in
Claude Code: 1 to 64 letters, digits, `_` or `-`, and no Windows device
name; any other value is ignored. The session's environment is the
daemon's plus the `env` of its user, profile, flag and managed settings;
project and local settings files cannot set the name. A subagent uses
the name of the session it works for.

The files are for reading. Editing one changes nothing in the daemon,
and a file that is removed is written again from the database.
Deleting a session (`session.delete`, or the retention sweep) removes
its transcript, its folder, its todo and task files, its plan, its file
versions, its hook environment, its job folder (state and timeline), its
images, its figures and its team; its schedules leave
`scheduled_tasks.json`. The daemon does not read the conversation, job
and figure files back. What is read: the task files (the task tools'
store), an agent team's folder, `/insights`' own records under
`usage-data/`, the editors' lock files in `ide/`, and `~/.sxh.json`.

### Transcript rows

One row per conversation item, in sequence order. Every row made from an
item has:

```
{
  "parentUuid": string|null,   // the item before it that is still part of the conversation
  "isSidechain": bool,         // true in a subagent's file
  "type": "user"|"assistant"|"system"|"attachment",
  "uuid": string,              // the item id
  "timestamp": string,         // RFC 3339, milliseconds, UTC
  "sessionId": string,         // in a subagent's file: the session a user owns
  "agentId": string,           // subagent files only: the child session
  "cwd": string, "version": string, "gitBranch": string,
  "userType": "external", "entrypoint": "sxh-daemon",
  "sxh": {"seq": int, "turnId": string, "itemType": string, "extra": object}
}
```

| Item type | Row |
|---|---|
| `user_message` | `type: "user"`, `message: {role: "user", content: <text>}` |
| `assistant_message` | `type: "assistant"`, `message.content: [{type: "text", text}]`, `message.model` |
| `reasoning` | `type: "assistant"`, `message.content: [{type: "thinking", thinking}]` |
| `tool_call` | `type: "assistant"`, `message.content: [{type: "tool_use", id, name, input}]` |
| `tool_result` | `type: "user"`, `message.content: [{type: "tool_result", tool_use_id, content, is_error}]`, `toolUseResult` |
| `context` with `source: "interrupt"` | `type: "user"`, `rowSource: "harness"`, content `[{type: "text", text}]`: "[Request interrupted by user for tool use]" (the row Claude Code writes after a rejected call or a stop while a tool ran) or "[Request interrupted by user]" (after a stop while the model answered) |
| `context` with `source: "approval_note"` | `type: "user"`, content `[{type: "text", text: <the note>}]` (the note given with a "Yes"; Claude Code keeps it as a text block of the tool_result row) |
| `system` | `type: "system"`, `subtype: "informational"`, `level: "info"`, `content` |
| `user_shell` | `type: "user"`, content `<bash-input>…</bash-input>` and `<bash-stdout>…</bash-stdout>` |
| `compaction` | a `type: "system"`, `subtype: "compact_boundary"` row (`parentUuid: null`, `logicalParentUuid` the row before, `content: "Conversation compacted"`, `compactMetadata: {trigger: "manual" \| "auto", preTokens, postTokens, preservedSegment?: {headUuid, anchorUuid, tailUuid}}`), then under it `type: "user"`, `isCompactSummary: true`, `isVisibleInTranscriptOnly: true`, content the summary |
| any other | `type: "attachment"`, `attachment: {type: <item type>, …the item's content}` |

A `tool_result` row also says how its call was decided, with Claude Code
2.1.339's fields: `permissionDecision` is `{decision: "accept", source:
"config", reasonType?: "mode" | "rule", ruleSource?}` for a call the
policy allowed, `{decision: "accept", source: "user_temporary",
grantScope: "once" | "session", reasonCode}` for an approval and
`{decision: "accept", source: "user_permanent", reasonCode}` for one
written to a settings file; a call the user refused has `toolUseResult:
"User rejected tool use"`, `toolDenialKind: "user-rejected"` and
`toolDenialBeforeRun: true`.

`sxh.extra` holds the keys of the item's content the row has no field
for. An `assistant` row has `requestRef`, the id of the `api-request`
record of the model call that produced it.

Rows the daemon makes for the file (no conversation item; `sxh.seq` 0)
are at the end of the parent chain: `{type: "system", subtype:
"turn_duration", durationMs, messageCount}` after a turn that ran to
its end, and the attachments `{type: "instructions",
files: [{path, type: "User" | "Project" | "Local" | "Managed" |
"AutoMem", content}]}` when the session's instruction files (and its
memory index, `AutoMem`) change, `{type: "nested_memory", path, content:
{path, type, content, globs?, isRule?}}` for an instruction file a
touched path loaded, and `{type: "prompt_snapshot",
systemPrompt: [text], reminderFold, echoWireToolInputs,
contextRendering}` for the recorded system prompt
(`system_prompt_snapshot`).

Rows without a `uuid` are session facts, as Claude Code 2.1.339 writes
them (all carry `sessionId`):

| Row | When |
|---|---|
| `{type: "mode", mode: "normal"}`, `{type: "permission-mode", permissionMode}` | at the head of the file, after a turn that leaves the session idle, and when the permission mode changes |
| `{type: "last-prompt", lastPrompt, leafUuid}` | after a turn that leaves the session idle; `leafUuid` is the last row of the parent chain |
| `{type: "custom-title", customTitle}` and `{type: "agent-name", agentName}` | when the session is renamed, and after each turn |
| `{type: "ai-title", aiTitle}` | when the daemon generated the session's title, and after each turn |
| `{type: "queue-operation", operation: "enqueue" \| "dequeue" \| "remove", timestamp, content?}` | a prompt queued behind a turn, taken by a turn, or taken back |
| `{type: "file-history-snapshot", messageId, snapshot: {messageId, trackedFileBackups: {<path>: {backupFileName, version, backupTime, realParentDir}}, timestamp}, isSnapshotUpdate: false}` | before each prompt (file checkpointing on) |
| `{type: "file-history-delta", messageId, snapshotMessageId, trackingPath, backup: {backupFileName \| null, version, backupTime, realParentDir}, timestamp}` | a file kept before a tool call changed it (`null`: the file did not exist) |
| `{type: "tools-used", tools: [name]}` | a call of a tool the session had not called yet |
| `{type: "cost-state", totalCostUSD, totalAPIDuration, totalAPIDurationWithoutRetries, totalLinesAdded, totalLinesRemoved, totalDuration, startTime, modelUsage, hasUnknownModelCost}` | after a turn that added to the figures (Claude Code writes it when it exits; a session of sxh does not exit) |

Request records, written as each model call is made (a subagent's go to
its own file with `agentId`):

| Row | Content |
|---|---|
| `api-request-route` | `{provider: "firstParty" \| "customEndpoint", credential: "key"}`, when it changes |
| `api-request-shape` | `{shapeHash, timestamp, version, shape: {system: [{type: "text", text}], tools: [{name, description, input_schema}]}}`, once per shape |
| `api-request-blob` | `{hash, message: {role, content}}`: one message in the Messages API shape, once per content |
| `api-request` | `{id, timestamp, version, querySource, shapeHash, params: {model, max_tokens, …}, thread: {type: "none"}, base?, keep, tail: [hash], cacheControl: [{path, value}], requestDigest}`: the request's messages are the first `keep` messages of request `base`, then the blobs of `tail` |

Hashes are the SHA-256 of the JSON with sorted keys. The records are
written by the running daemon only: a transcript file written again
from the database (after it was removed) has the conversation rows and
fact rows without them, and after a daemon restart a session's next
request is written in full (`keep: 0`).

Claude Code's `continued-in` row (its hand-over of a session to a
background process) and its `atis-latch` row have no counterpart in sxh
and are not written.

## `storage.status`

Role: observer. Params: `{session_id?: string}`.

```
{
  "dir": string,                 // the data directory
  "global_file": string,         // ~/.sxh.json
  "paths": {                     // entries the daemon and its clients write
    "projects", "history", "paste_cache", "todos", "tasks", "plans", "file_history",
    "shell_snapshots", "session_env", "sessions", "jobs", "backups", "debug", "last_cleanup",
    "scheduled_tasks", "stats_cache", "usage_data", "teams", "image_cache", "mcp_needs_auth", "ide", "cache": string
  },
  "retention": {
    "period_days": int,          // the cleanupPeriodDays that applies (default_days when unset); 0 while paused
    "configured": bool,          // the setting is set
    "default_days": int,         // 30
    "paused": string,            // why the sweep does not run; absent when it does
    "last_cleanup": string       // RFC 3339, "" when the sweep never ran
  },
  "session": {                   // with session_id
    "session_id", "transcript_path", "project": string,
    "item_seq": int,             // the last conversation sequence in the file
    "session_dir", "todos", "tasks", "plan", "file_history", "session_env", "job_state": string,
    "exists": {"transcript_path", "session_dir", "todos", "tasks", "plan", "file_history", "session_env", "job_state": bool},
    "transcript_health": {...}   // while the transcript cannot be written: the event's payload (feature transcript_health)
  }
}
```

With `session_id` the session's transcript is brought up to date before
the answer, so a client may read `transcript_path` at once. An unknown
session is `not_found`.

## `storage.cleanup`

Transport role: admin. Params: `{}`. Runs the retention sweep now and
writes `.last-cleanup`.

```
{"period_days": int, "configured": bool, "paused": string, "sessions": int, "files": int, "at": string}
```

`sessions` counts deleted sessions (their subagents included), `files`
the other entries removed. `configured` false means the default period
applied. With `paused` set (and `period_days` 0) nothing was removed and
`.last-cleanup` was not written.

## Retention

`cleanupPeriodDays` (user or managed [settings](settings.md); an integer
from 1 to 36500) is the number of days a session is kept after its last
activity. Unset, it is 30 days, as in Claude Code. The sweep runs at
daemon start and then once a day:

1. Sessions whose last activity (the session's update, its newest
   conversation item and its newest turn) is older than the period are
   archived and deleted, with their subagents. A session is kept when it
   is active, when a client is attached to it, when it has a live
   schedule, a goal or a running background process, or when it holds an
   agent hub.
2. Entries of `projects/`, `todos/`, `tasks/`, `plans/`, `file-history/`,
   `session-env/`, `jobs/`, `image-cache/`, `teams/` and
   `usage-data/` that belong to no session of the database and are older
   than the period are removed. Memory directories are never touched.
3. Entries of `paste-cache/`, `debug/` and `feedback-bundles/` older than
   the period are removed.
4. `scheduled_tasks.json` and `stats-cache.json` are written again.

The sweep is paused while a settings file has errors: the value cannot
be read reliably then, and the file may hold a longer period than the
default. A paused sweep is not recorded in `.last-cleanup`; it runs
within the hour after the file is repaired.

## Hooks

Every hook input carries `transcript_path`; `SubagentStart` and
`SubagentStop` also `agent_transcript_path` (the child's file). The
transcript is brought up to date before the hook runs.

## Errors

| Error | When |
|---|---|
| `unavailable` | the home store module is not loaded |
| `not_found` | `storage.status` names a session that does not exist |
| `denied` | `storage.cleanup` from a connection below the admin transport role |
