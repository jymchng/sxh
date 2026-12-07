# Protocol: memory

Memory is a set of plain text files, managed by the daemon, that the model
and the user write to keep facts across sessions. Envelope, errors, roles
and event classes are in [../protocol.md](../protocol.md). Instruction files
(`AGENTS.md`, `CLAUDE.md`) are a different mechanism; see
[workspace.md](workspace.md).

Feature string in `runtime.capabilities.features`: **`memory`**. Feature
strings describe what the daemon build supports, so `memory` is advertised
even when the daemon config sets `memory.disabled`. In that case every
`memory.*` method answers `-32005` (unavailable, `data` names
`memory.disabled`), the `memory` tool is not offered and no memory section
is added to the prompt. A client that gets `-32005` from `memory.list`
should hide its memory UI.

## Model

There are two scopes. Each is a directory that only the daemon reads and
writes:

| Scope | Directory | Shared by |
|---|---|---|
| `project` | `<data_dir>/projects/<slug>/memory/` | every session of one repository, including its linked git worktrees. Outside a repository: every session of the same workspace directory |
| `user` | `<data_dir>/memory/user/` | every project |

A subagent whose agent definition has `memory: user|project|local`
(`agents.md` §6) has a third scope, `agent`, shared by every run of that
agent type: `<data_dir>/agent-memory/<agent>/` (`memory: user`) or
`<data_dir>/projects/<slug>/agent-memory/<agent>/` (`project`, `local`;
daemon-managed files are never committed, so the two are the same here). Its
memory section adds a short "Persistent agent memory" guidance and the
`/memories/agent/` index; `memory.list` and the tool accept the scope for
that session. Every session, subagents included, gets the same instruction
bundle and user/project memory index as its workspace's main session (there
is no `omitClaudeMd`-style skip).

`<slug>` is the canonical repository location with every character that is
not a letter or a digit replaced by `-` (`/home/u/my_app` gives
`-home-u-my-app`). Files are created with mode `0600` in directories with
mode `0700`. Older versions kept the project scope in
`<data_dir>/memory/<hash>/` and the agent scope in
`<data_dir>/memory/agents/<agent>/`; such a directory moves to its new
place the first time it is used (see
[storage layout](../cc-parity/claude-storage.md)).

A path is relative to its scope root and slash-separated, for example
`topics/build.md`. The daemon rejects, before touching the filesystem: an
absolute path, `..` or empty segments, a backslash, control characters,
hidden segments (leading dot), segments with leading or trailing spaces,
more than 8 levels, more than 240 bytes, and any path that passes through or
ends at a symbolic link. A scope holds at most 1000 files; a file holds at
most 256 KiB of UTF-8 text.

`MEMORY.md` in a scope root is the index. The model is told to keep one
line per file in it.

### What the model sees

Every model call gets a memory section in the system prompt: fixed guidance,
then for each scope the content of its `MEMORY.md` (cut at 200 lines or
25 KiB, with a note asking the model to shorten it), or, when the scope has
files but no index, a listing of file paths and sizes. File bodies other
than the index are not injected; the model reads them with the tool. The
section is rebuilt from disk on every call, so it is never stale and
compaction cannot lose it. Memory content is context only: it cannot grant
a permission.

### Tool `memory`

The model-facing tool follows the command set of Anthropic's memory tool.
Paths are virtual: `/memories/project/<path>` and `/memories/user/<path>`.

| `command` | Other fields | Result text |
|---|---|---|
| `view` | `path`, `view_range?: [start, end]` (`end` -1 = to the end) | a directory listing two levels deep, or the file with line numbers |
| `create` | `path`, `file_text` | `File created successfully at: <path>`; error when the file exists |
| `str_replace` | `path`, `old_str`, `new_str` | `The memory file has been edited.`; error when `old_str` occurs zero or several times |
| `insert` | `path`, `insert_line` (0 = top), `insert_text` | `The file <path> has been edited.` |
| `delete` | `path` (file or directory) | `Successfully deleted <path>` |
| `rename` | `old_path`, `new_path` (may cross scopes) | `Successfully renamed <old> to <new>`; error when the destination exists |

A rejected command returns an error result that starts with `Error:`. The
scope directories themselves cannot be deleted or renamed.

Permissions: the tool is confined to the two memory directories and cannot
reach the workspace, so it runs without an approval prompt in every
permission mode, including plan mode. It declares the effect `read` for
that reason (the effect classes describe the workspace). An administrator
can still deny or gate it with a permission rule on the tool name `memory`.
Every call is recorded like any tool call (`tool_call` and `tool_result`
items, `tool.execution.*` events).

## Methods

| Method | Attachment on the session |
|---|---|
| `memory.list`, `memory.get` | — (reads) |
| `memory.put`, `memory.delete`, `memory.remember` | controller (`session_id`) |

All methods take `session_id`: the session selects the project scope and is
the stream on which `memory.updated` is published.

### `memory.list`

Role: observer. Params: `{session_id}`.

```json
{
  "entries": [
    {"scope": "user", "path": "MEMORY.md", "bytes": 120, "modified_at": "2026-12-02T10:00:00Z"},
    {"scope": "project", "path": "topics/build.md", "bytes": 2048, "modified_at": "2026-12-01T09:30:00Z"}
  ],
  "roots": {"project": "/var/lib/sxh/projects/-home-u-my-app/memory", "user": "/var/lib/sxh/memory/user"},
  "index_file": "MEMORY.md"
}
```

Entries are files only, `user` scope first, each scope sorted by path.
`roots` are daemon-host paths, for display ("open folder").

### `memory.get`

Role: observer. Params: `{session_id, scope, path}`.
Result: `{"scope", "path", "content", "bytes", "modified_at"}`.

### `memory.put`

Role: controller. Params:

| Field | Type | Meaning |
|---|---|---|
| `session_id`, `scope`, `path` | string | required |
| `content` | string | the whole new file content |
| `create_only` | bool | fail with `-32002` (conflict) when the file exists |

Result: `{"entry": {scope, path, bytes, modified_at}, "created": true}`.
The write is atomic (temporary file plus rename).

### `memory.delete`

Role: controller. Params: `{session_id, scope, path}`. Deletes a file, or a
directory with everything in it. Result: `{"deleted": ["topics/build.md"]}`
(the files removed).

### `memory.remember`

Role: controller. Params: `{session_id, text, scope?, type?, check?}`;
`scope` defaults to `project`. Appends the note as one line to the scope's
`MEMORY.md`, creating the file when needed: `- 2026-12-02: <text>`, or with
`type` (`user`, `feedback`, `project`, `reference`; another value is invalid
params) `- 2026-12-02 (feedback): <text>` (the date is the daemon's current
UTC date; whitespace in the text is collapsed to single spaces; at most 4000
bytes). Before saving, the daemon looks for near-duplicates in that
`MEMORY.md`: list items whose words overlap the note's (Jaccard similarity of
lowercase words, the date and type tag left out, at least 0.5), at most 3,
most similar first. `check: true` only reports them and saves nothing
(`saved: false`).

Result: `{"scope": "project", "path": "MEMORY.md", "line": "- 2026-12-02:
prefer tabs", "entry": {…}, "saved": true, "near_duplicates": ["- 2026-11-30: prefer tabs over spaces"]}`.
`/remember [--user] [type] <text>` shows the near-duplicates first, then
`Saved memory: <path> (<scope>)` and the line.

### Errors

| Code | When |
|---|---|
| `-32602` invalid params | unknown scope, invalid path, content too large or not text, empty note, file limit reached |
| `-32001` not found | the file or the session does not exist |
| `-32002` conflict | `create_only` and the file exists; the path is a directory |
| `-32000` unauthorized / `-32004` denied | missing attachment / insufficient role for `put`, `delete`, `remember` |
| `-32005` unavailable | `memory.disabled` is set |

## Event `memory.updated` (durable)

Published on the session that made the change, one event per changed file:

```json
{"scope": "project", "path": "topics/build.md", "op": "updated", "by": "model", "turn_id": "trn_…"}
```

- `op` is `created`, `updated`, `deleted` or `renamed`. A rename also carries
  `from_scope` and `from_path`.
- `by` is `model` for the `memory` tool (with `turn_id`), otherwise the
  client id of the caller of `memory.put`, `memory.delete` or
  `memory.remember`.
- The event never carries file content. Other sessions of the same project
  are not notified; they see the new state on their next model call or
  `memory.list`.

The files are the durable state; the event is written after the file
operation succeeded. If the daemon stops between the two, the file change
stands and the event is missing. Clients that show memory should reload
with `memory.list` when they attach.

## Daemon configuration

| Key | Default | Meaning |
|---|---|---|
| `memory.disabled` | `false` | no `memory` tool, no memory section in the prompt, no `memory.*` methods |

The location follows `data_dir`. It cannot be set from a project file.

## Settings keys

Two Claude Code settings keys (Claude Code 2.1.337) change memory per
session:

| Key | Effect |
|---|---|
| `autoMemoryEnabled` | `false` (any scope): the model gets no `memory` tool and no memory section in the prompt, so it neither reads nor writes the memory directories, the agent scope included. The `memory.*` methods keep working for clients. Default `true`. |
| `autoMemoryDirectory` | the project scope's directory instead of `~/.sxh/projects/<slug>/memory`. `~/` names the home directory; the value must then be an absolute path of at least three characters (not a network path). The first of the managed, flag, profile, local and user settings that sets the key wins; a value in the project settings (`.claude/settings.json`, checked in) is ignored. An unusable value leaves the default directory. The user and agent scopes do not move. |
