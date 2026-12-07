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
| `retention` | `cleanupPeriodDays` is applied |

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
| `<dir>/tasks/<session>/<n>.json` | `{id, subject, description, activeForm, status, blocks, blockedBy}`, one per todo | `todo.updated` |
| `<dir>/file-history/<session>/<hash16>@v<n>` | The bytes of a file before an edit. `<hash16>` is 16 hex digits of the SHA-256 of the workspace-relative path; `n` grows when the content differs from the version before | With the session's transcript |
| `<dir>/jobs/<short>/state.json` | `{state, detail, tempo, name, nameSource, intent, sessionId, resumeSessionId, daemonShort, cwd, createdAt, updatedAt, backend: "daemon", kind}`. `state` is `working`, `idle`, `stopped` or `failed`; `<short>` is the session's short name (first 8 hex digits of its id) | Session and turn state changes |
| `<dir>/session-env/<session>/<event>-hook-<n>.sh` | The file a `SessionStart` hook is given in `SXH_ENV_FILE` and `CLAUDE_ENV_FILE` ([extensions](extensions.md)) | By the hook |
| `<dir>/.last-cleanup` | When the retention sweep last ran (RFC 3339) | By the sweep |
| `~/.sxh.json` (`<dir>/.sxh.json` for a data directory of its own) | `projects.<workspace>`: `hasTrustDialogAccepted` and the last session's figures (`lastSessionId`, `lastCost`, `lastAPIDuration`, `lastDuration`, `lastStartTime`, `lastLinesAdded`, `lastLinesRemoved`, `lastTotalInputTokens`, `lastTotalOutputTokens`, `lastTotalCacheCreationInputTokens`, `lastTotalCacheReadInputTokens`, `lastModelUsage`, `lastGracefulShutdown`, `lastVersionBase`, `lastSessionFirstPrompt`) | When a turn or the session ends |

The files are for reading. Editing one changes nothing in the daemon,
and a file that is removed is written again from the database.
Deleting a session (`session.delete`, or the retention sweep) removes
its transcript, its folder, its todo and task files, its plan, its file
versions, its hook environment and its state file.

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
| `system` | `type: "system"`, `subtype: "informational"`, `level: "info"`, `content` |
| `user_shell` | `type: "user"`, content `<bash-input>…</bash-input>` and `<bash-stdout>…</bash-stdout>` |
| `compaction` | `type: "user"`, `isCompactSummary: true`, content the summary |
| any other | `type: "attachment"`, `attachment: {type: <item type>, …the item's content}` |

`sxh.extra` holds the keys of the item's content the row has no field
for. Rows without a `uuid` are session facts: `{"type": "last-prompt",
"lastPrompt", "leafUuid", "sessionId"}`, `{"type": "custom-title",
"customTitle", "sessionId"}`, `{"type": "permission-mode",
"permissionMode", "sessionId"}`; each is appended when its value
changes.

## `storage.status`

Role: observer. Params: `{session_id?: string}`.

```
{
  "dir": string,                 // the data directory
  "global_file": string,         // ~/.sxh.json
  "paths": {                     // entries the daemon and its clients write
    "projects", "history", "paste_cache", "todos", "tasks", "plans", "file_history",
    "shell_snapshots", "session_env", "sessions", "jobs", "backups", "debug", "last_cleanup": string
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
    "exists": {"transcript_path", "session_dir", "todos", "tasks", "plan", "file_history", "session_env", "job_state": bool}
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
   `session-env/` and `jobs/` that belong to no session of the database
   and are older than the period are removed. Memory directories are
   never touched.
3. Entries of `paste-cache/`, `image-cache/`, `debug/` and
   `feedback-bundles/` older than the period are removed.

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
