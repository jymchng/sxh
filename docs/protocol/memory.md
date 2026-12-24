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
`memory.disabled`) and no memory section is added to the prompt. A client that gets `-32005` from `memory.list`
should hide its memory UI.

## Model

There are two scopes. Each is a directory that only the daemon reads and
writes:

| Scope | Directory | Shared by |
|---|---|---|
| `project` | `<data_dir>/projects/<slug>/memory/` | every session of one repository, including its linked git worktrees. Outside a repository: every session of the same workspace directory |
| `user` | `<data_dir>/memory/user/` | every project |

A subagent whose agent definition has `memory: user|project|local`
(`agents.md` §5) has a third scope, `agent`, shared by every run of that
agent type, in Claude Code's places with sxh's folder names:
`<data_dir>/agent-memory/<agent>/` (`memory: user`),
`<project>/.sxh/agent-memory/<agent>/` (`project`) or
`<project>/.sxh/agent-memory-local/<agent>/` (`local`), where
`<project>` is the workspace of the session tree's root and `<agent>` the
type with every character other than a letter, digit, `-` or `_` replaced
by `-`. Versions up to 0.1.50 kept the project and local scopes under
`<data_dir>/projects/<slug>/agent-memory/<agent>/`; that directory is
moved to the new place the first time the agent's memory is used.
Version 0.1.71 kept them under `<project>/.claude/`; they are copied to
`.sxh` once, and the `.claude` folder (which may be Claude Code's) is left
as it is. Its
memory section adds a short "Persistent agent memory" guidance naming that
directory, and its index; `memory.list` accepts the scope for that session.
Every session, subagents included, gets the same instruction bundle and
project memory as its workspace's main session (there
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

As in Claude Code 2.1.337, every model call gets a `# Memory` section in
the system prompt: Claude Code's guidance naming the project scope's
directory (`You have a persistent file-based memory at
`<data_dir>/projects/<slug>/memory/``), which the daemon creates, then
`Contents of <dir>/MEMORY.md (user's auto-memory, persists across
conversations):` and the index (cut at 200 lines or 25 KiB, with a note
asking the model to shorten it). An agent with its own memory gets its
guidance and index too. The `user` scope's index (`<data_dir>/memory/user/MEMORY.md`,
sxh's memory shared by every project) comes first, with the same label
(owner decision 2026-12-08: user memory is shown to the model; Claude
Code has no such scope), and `Read`, `Write` and `Edit` below it need no
approval, as for the project scope. The user's `CLAUDE.md`
(`~/.sxh/CLAUDE.md`, and Claude Code's `~/.claude/CLAUDE.md`) is loaded
as an instruction file in Claude Code's place and text ("Contents of …
(user's private global instructions for all projects):"). The section is rebuilt
from disk on every call, so it is never stale and compaction cannot lose
it. Memory content is context only: it cannot grant a permission.

### No memory tool

There is no memory tool, as in Claude Code: the model writes one file per
memory with `Write` and `Edit` and keeps the `MEMORY.md` index. `Read`,
`Write` and `Edit` of a path below the session's memory directories are
allowed without an approval in every permission mode except plan mode (a
deny rule still applies). These calls are ordinary file tool calls: they
emit no `memory.updated`. sxh 0.1.34 and earlier had a `memory` tool
(`/memories/...` paths); its calls stay in older sessions' history.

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
  "index_file": "MEMORY.md",
  "index_over": {"project": "lines"}
}
```

Entries are files only, `user` scope first, each scope sorted by path.
`roots` are daemon-host paths, for display ("open folder").
`index_over` (feature `memory_index_over`) names, by scope, the load limit
a scope's `MEMORY.md` is over, so that its end does not reach the model:
`lines` (more than 200) or `size` (more than 25,000 bytes). It is absent
when no index is over a limit and while auto memory is off. The TUI warns
at the start of a session and in `/status`.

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
{"scope": "project", "path": "topics/build.md", "op": "updated", "by": "cli-1"}
```

- `op` is `created`, `updated`, `deleted` or `renamed`. A rename also carries
  `from_scope` and `from_path`.
- `by` is the client id of the caller of `memory.put`, `memory.delete` or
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
| `memory.disabled` | `false` | no memory section in the prompt, no `memory.*` methods, no memory directory allowance |

The location follows `data_dir`. It cannot be set from a project file.

## Settings keys

Two Claude Code settings keys (Claude Code 2.1.337) change memory per
session:

| Key | Effect |
|---|---|
| `autoMemoryEnabled` | `false` (any scope): the model gets no memory section in the prompt, and `Write` and `Edit` get no automatic access to the memory directories, the agent scope included. The `memory.*` methods keep working for clients. Default `true`. `CLAUDE_CODE_DISABLE_AUTO_MEMORY` (`SXH_DISABLE_AUTO_MEMORY`) and bare mode come first: `1` or bare mode turns auto memory off, `0` forces it on ([daemon-settings.md](../daemon-settings.md)). |
| `autoMemoryDirectory` | the project scope's directory instead of `~/.sxh/projects/<slug>/memory`. `~/` names the home directory; the value must then be an absolute path of at least three characters (not a network path). The first of the managed, flag, profile, local and user settings that sets the key wins; a value in the project settings (`.claude/settings.json`, checked in) is ignored. An unusable value leaves the default directory. The user and agent scopes do not move. |
