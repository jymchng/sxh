# Protocol: workspace, user shell, instructions, tasks and todos, output styles

This page documents the workspace area of the sxh protocol: file listing,
git status and diff, additional workspace roots, session worktrees, the
user `!` shell command, instruction files, the todo list and output styles.
Memory is in [memory.md](memory.md). Envelope, errors, roles and event
classes are in [../protocol.md](../protocol.md).

Conventions used below:

- **Role** is the minimum attachment role on the target session. `observer`
  methods are reads and need no attachment. `controller` methods need an
  attachment with at least that role; without one the call fails with
  `-32000 unauthorized`, with a lower role with `-32004 denied`.
- Paths in results are relative to the session's primary workspace root and
  slash-separated. Paths inside an additional root are absolute. Either form
  can be passed back to the file tools.
- Every capability has a feature string in `runtime.capabilities.features`.
  A client must check it before it offers the function.

## Capability strings

| Feature | Covers |
|---|---|
| `session_background` | session config key `background` and the `worktree.bgIsolation` guard |
| `session_bg_isolation` | session config key `bg_isolation` (`worktree` \| `none`): `none` turns the `worktree.bgIsolation` guard off for one background session (an agents view dispatch into the shared workspace) |
| `workspace_files` | `workspace.files` |
| `workspace_files_ignored` | `workspace.files` accepts `respect_gitignore` |
| `workspace_files_mention` | `workspace.files` accepts `mode` (`mention`, `path`): Claude Code's `@` listings |
| `workspace_git` | `workspace.git_status`, `workspace.git_diff` |
| `workspace_git_base` | `workspace.git_diff` accepts `base: "branch"` |
| `workspace_git_repos` | `workspace.git_status` and `workspace.git_diff` accept `repo` and `repos` (the session's repositories) |
| `workspace_roots` | `workspace.roots`, `session.add_dir`, `session.remove_dir`, event `workspace.roots_changed` |
| `add_dir_check` | `session.add_dir {check: true}` |
| `add_dir_extensions` | `session.add_dir` of a folder inside the working directory loads its skills, commands and agents (`inside`, `loads`, `included`; session config key `extension_dirs`); the skills, commands and agents of additional directories load too; events `agents.announced` and `skills.announced` count the new entries |
| `announced_rows` | `agents.announced` and `skills.announced` are durable events: a client reads them back (`events.replay` with `types`) to draw `⎿  N agent types available` / `⎿  N skills available` under their prompt after a resume |
| `worktree_sessions` | `session.create_worktree` |
| `worktree_reuse` | `session.create_worktree` with a `worktree.name` and neither `worktree.branch` nor `worktree.path` makes a session in the worktree of that name when the daemon made it earlier |
| `worktree_pull_request` | `session.create_worktree` takes `#<n>` or a pull request URL as `worktree.name` |
| `worktree_tools` | tools `EnterWorktree` and `ExitWorktree` (the session moves), event `workspace.moved`, session config key `worktree.session`, tool `Agent` with `isolation: "worktree"` |
| `user_shell` | `session.shell`, item type `user_shell`, event `process.output` with `shell_id`, event `user_shell.deferred` |
| `shell_respond` | `session.shell {respond}` and `reply_turn_id`, `session.shell_cancel`, `interrupted`, one output stream, Claude Code's model mapping (below) |
| `shell_background` | `session.shell_background`; a `!` command runs under the process manager and moves to the background at its timeout; Claude Code's model mapping, caveat and large-output file for `user_shell` items (below) |
| `shell_async` | `session.shell {async}`: the call returns once the command runs (a shell job); table `shell_jobs`; `session.overview` reports it (features `overview_shell`, `overview_stopped`, `agents.md` §3.5) |
| `shell_terminal` | a shell job runs on a pseudo terminal: `session.shell_output`, `session.shell_input`, `session.shell {job}`, a job ended by Ctrl+C is `stopped` (below, "The terminal of a shell job"); `session.overview` marks shell job sessions (`shell_job`, `agents.md` §3.5) |
| `overview_shell_waiting` | `session.overview`: a running shell job that stopped at an unfinished line for 2 s has `shell.waiting` and status `needs_input` (`agents.md` §3.5) |
| `local_commands` | `session.record_local_command`, item type `local_command`, event `local_command.deferred` |
| `local_command_display` | `session.record_local_command {display: "system"}` |
| `local_command_display_only` | `session.record_local_command {display: "displayOnly", meta}`: shown only, the model reads `meta` (`/context`) |
| `local_command_meta` | `session.record_local_command {meta}`: the outcome's meta messages for the model |
| `session_generate_name` | `session.generate_name` |
| `session_name_unique` | `session.update {unique}` (see `docs/protocol.md`) |
| `session_merge_metadata` | `session.update {merge_metadata}` (see `docs/protocol.md`) |
| `todos` | tool `TodoWrite` (Claude Code's `CLAUDE_CODE_ENABLE_TASKS=false` mode), `session.todos`, item type `todo_list`, event `todo.updated` |
| `tasks` | tools `TaskCreate`, `TaskGet`, `TaskList`, `TaskUpdate`, `session.tasks`, event `tasks.updated`, the task reminder, hooks `TaskCreated` and `TaskCompleted` |
| `instructions` | `instructions.list`, `instructions.init_prompt`, event `instructions.loaded` |
| `instructions_sources` | the managed file, user rules, `.claude/CLAUDE.md`, `.sxh/instructions(.local).md`, `.claude/rules`, recursive rule folders; scopes `managed` and `user_rule`; config `instructions.exclude` and diagnostic `excluded` |
| `instructions_budget` | `budget_bytes` and `budget_source` in `instructions.list`; there is no bundle cap unless `instructions.max_total_bytes` sets one; on-demand files cut at 40,000 characters |
| `output_styles` | `output_style.list`, `session.configure` key `output_style` |

## Methods and authorization

| Method | Transport | Attachment on the session |
|---|---|---|
| `workspace.files`, `workspace.git_status`, `workspace.git_diff`, `workspace.roots` | — | — (reads) |
| `session.todos`, `session.tasks`, `instructions.list`, `instructions.init_prompt`, `output_style.list` | — | — (reads) |
| `session.add_dir`, `session.remove_dir`, `session.shell`, `session.shell_cancel`, `session.shell_background`, `session.shell_input`, `session.record_local_command`, `session.generate_name` | — | controller (`session_id`) |
| `session.shell_output` | — | — (read) |
| `session.create_worktree` | controller | — (like `session.create`) |
| `session.configure` key `output_style` | — | controller (core rule) |

Every method that takes `session_id` answers `-32602` when it is missing
and `-32001` (not found) for an unknown session.

## Events

| Event | Class | Payload |
|---|---|---|
| `workspace.roots_changed` | durable | `{session_id, roots, added?, removed?, loaded?, by}` |
| `workspace.moved` | durable | `{session_id, action, workspace_path, previous, cwd, worktree_path, worktree_branch?, by}` |
| `process.output` | ephemeral | `{shell_id, command, started: true}` once, then `{shell_id, stream, chunk}`; `{shell_id, ended: true, interrupted: true}` when `session.shell_cancel` stopped it |
| `user_shell.deferred` | durable | `{shell_id, item_id, turn_id, command, exit_code}` |
| `local_command.deferred` | durable | `{item_id, turn_id, command, args}` |
| `message.created` | durable (core) | `{item_id, turn_id, type}`; `type` is `user_shell` or `local_command` (no turn), or `todo_list` |
| `instructions.loaded` | durable | `{turn_id, trigger, files: [{path, scope, bytes, imported_by?, globs?}], touched?, call_id?}` |
| `todo.updated` | durable | `{turn_id, item_id, todos}` |
| `tasks.updated` | durable | `{task_list_id, tasks}`, to every session working on the list |

`by` is the client id of the caller.

## Files

### `workspace.files`

Lists the files under the session's workspace roots, for `@` completion and
file pickers. Role: observer.

Params:

| Field | Type | Meaning |
|---|---|---|
| `session_id` | string | required |
| `query` | string | fuzzy filter, at most 256 bytes; empty lists everything by path |
| `limit` | int | page size, default 200, at most 1000 |
| `include_dirs` | bool | also return the directories that contain listed files |
| `cursor` | string | `next_cursor` of the previous page |
| `respect_gitignore` | bool | default true; false also lists the untracked files `.gitignore` excludes (Claude Code's `respectGitignore`; feature `workspace_files_ignored`) |
| `mode` | string | `""` (the listing below), `"mention"` or `"path"`: Claude Code's `@` listings (feature `workspace_files_mention`, below) |

Result:

```json
{
  "files": [{"path": "internal/server/routes.go", "kind": "file", "size": 6120, "score": 311}],
  "next_cursor": "200",
  "truncated": false,
  "total": 1432,
  "roots": ["/home/u/project"]
}
```

- `kind` is `file` or `dir`. `size` is present for files that still exist.
  `score` is present when a query was given.
- `next_cursor` is present when more matches follow. Paging is stateless: the
  listing is computed again for every page, so a file created between two
  pages can shift entries. Treat the cursor as opaque.
- `truncated` means the listing itself was cut (see below), so matches can be
  missing regardless of paging.
- `total` is the number of matches over all pages.

Source of the listing, per root:

- Inside a git work tree: `git ls-files -co --exclude-standard`, that is
  tracked files plus untracked files that are not ignored. `.gitignore` is
  honoured. Tracked files deleted from the work tree are left out. The cap
  is 200,000 entries.
- Elsewhere (or when git cannot be used): a directory walk that skips
  `.git`, `node_modules`, `.venv`, `__pycache__` and similar directories and
  does not follow symbolic links. It stops after 5,000 files or 2 seconds
  and then sets `truncated`.

Ranking: the query is matched as a subsequence anywhere in the path.
Whitespace in the query is ignored. Matching is case-insensitive unless the
query contains an upper-case letter. Consecutive runs, matches at the start
of a path segment or word, matches in the base name and exact or prefix
base-name hits score higher; gaps and long paths score lower. Ties order by
path length, then path.

Modes (feature `workspace_files_mention`), as Claude Code 2.1.339 lists
the rows of its `@` typeahead; `limit` is at most 15 (`mention`) or 10
(`path`), there is no paging, and `score` is absent:

- `mention` with an empty query (or `.`, `./`): the entries of the
  primary root in directory order (unsorted), hidden and ignored ones
  included.
- `mention` with a query (a leading `./` is dropped, `~` is the home
  directory): Claude Code's file index searched with its scorer. The
  index holds the tracked files (`git ls-files --recurse-submodules`
  from the top level), their directories, the untracked files that are
  not ignored (all of them with `respect_gitignore: false`) and their
  directories, in that order; outside git, the walked files and their
  directories. The match is smart-case and greedy from the left (with a
  second try inside the base name); matched characters, consecutive
  runs, matches at the start, after `/ \ - _ .` or a space, and on a
  lower-to-upper case change score higher; gaps and long paths lower.
  Ties keep the index order.
- `path`: the completion of a query that starts like a path (`./`,
  `../`, `/`, `~/`, or is `.`, `..`, `~`): the entries of the directory
  it names whose name starts with its last segment (any case), hidden
  ones left out, directories first, then by name. Each `path` is the
  query's directory part (without a leading `./`) and the name.

Confinement: only the session's roots are listed (mode `path` lists the
directory the query names, as Claude Code does). Symbolic links are never
followed out of a root.

Errors: `-32602` for an invalid cursor or an oversized query; `-32001` (not found) for an
unknown session.

## Git

Git runs with a scrubbed environment: global and system git configuration
are ignored. A repository owned by a different user than the daemon is
therefore reported as not usable (`is_repo: false` with a `reason`) instead
of trusting a `safe.directory` setting. When the workspace is a subdirectory
of a repository, status and diff cover that subdirectory only and paths are
relative to it.

### The session's repositories (`repo`, `repos`)

Feature `workspace_git_repos`. Claude Code 2.1.352's `/diff` has a tab for
each git repository of the session. Both git methods take two more params:

| Field | Type | Meaning |
|---|---|---|
| `repos` | bool | add `repos` to the result: the session's repositories, in tab order |
| `repo` | string | read this repository in place of the start folder's: the `path` (or the `root`) of an entry of `repos`. The result then carries `repo` (that entry's `path`) |

```json
"repos": [
  {"path": "/work/main", "root": "/work/main", "name": "main"},
  {"path": "/work/other/pkg", "root": "/work/other", "name": "other"}
]
```

- The repositories are: the start folder's (`workspace_path`); when the
  start folder is not in a repository, each repository directly inside it
  (a folder with a `.git` entry), by name, at most 50; then each additional
  root's (`/add-dir`). A repository is listed once, under the first of
  these folders that is in it.
- `path` is the session's folder in the repository; git runs there, so
  status and diff cover that folder as they do for the start folder.
  `root` is the repository's top folder and `name` that folder's name (the
  tab's label).
- Without `repo` both methods read the start folder as before, also when
  it is not in a repository but holds some: the result is then
  `is_repo: false` with `repos`, and a client reads one of them with `repo`.
- A `repo` that is not one of the session's repositories is refused with
  `-32602` (`repo is not a git repository of this session`).
- Without either param the results have neither field.

### `workspace.git_status`

Role: observer. Params: `{session_id, repo?, repos?}`.

```json
{
  "is_repo": true,
  "branch": "main",
  "head": "9f11bbb0c1…",
  "upstream": "origin/main",
  "ahead": 1,
  "behind": 0,
  "entries": [
    {"path": "a.txt", "index": ".", "worktree": "M"},
    {"path": "new name.txt", "orig_path": "old name.txt", "index": "R", "worktree": "."},
    {"path": "notes/todo.md", "index": "?", "worktree": "?", "untracked": true}
  ],
  "truncated": false
}
```

- `is_repo: false` comes with `reason` (for example "the workspace is not a
  git repository") and an empty `entries`. It is a normal result, not an
  error.
- `branch` is absent and `detached: true` is set when HEAD is detached.
  `head` is absent before the first commit.
- `upstream`, `ahead` and `behind` are present only when the branch has an
  upstream. They are never reported as 0 without one.
- `index` and `worktree` are the porcelain status letters of the staged and
  unstaged side: `.` unchanged, `M` modified, `A` added, `D` deleted, `R`
  renamed, `C` copied, `T` type changed, `U` unmerged. Untracked files have
  `?` on both sides and `untracked: true`. Conflicted files have
  `unmerged: true`. Ignored files are not listed.

### `workspace.git_diff`

Role: observer.

| Field | Type | Meaning |
|---|---|---|
| `session_id` | string | required |
| `staged` | bool | diff the index against HEAD (`git diff --cached`). Default: the work tree against HEAD, staged and unstaged changes together, **plus untracked files** |
| `path` | string | limit to one file or directory (relative to the root, or absolute inside it) |
| `stat_only` | bool | return `files` without the patch text |
| `max_bytes` | int | cap of the patch text, default 1 MiB, at most 8 MiB |
| `base` | string | `"branch"`: diff the work tree against the merge base of HEAD and the remote's default branch (`origin/HEAD`, else `origin/main`, else `origin/master`), so the result holds the branch's changes, committed or not; the result's `base` is then that branch (`origin/main`). Without such a branch the diff is against HEAD and `base` stays `HEAD`. Feature `workspace_git_base` |
| `repo`, `repos` | string, bool | one of the session's repositories and their list (see above). Feature `workspace_git_repos` |

```json
{
  "is_repo": true,
  "base": "HEAD",
  "diff": "diff --git a/a.txt b/a.txt\n…",
  "files": [
    {"path": "a.txt", "added": 2, "removed": 1},
    {"path": "new.txt", "added": 12, "removed": 0, "untracked": true},
    {"path": "logo.png", "added": 0, "removed": 0, "binary": true, "untracked": true}
  ],
  "truncated": false
}
```

- Untracked files are shown as additions: each gets a synthesised
  `new file` patch of its whole content and `untracked: true` in `files`.
  With `staged: true` untracked files are not included.
- A binary file has `binary: true`, zero counts and a
  `Binary files … differ` line instead of a textual patch.
- `truncated: true` means `diff` was cut at `max_bytes` (always at a line
  boundary) or the untracked list was cut at 200 files. `files` stays
  complete for tracked changes even when the text is cut. An untracked file
  larger than 256 KiB is cut by itself and marked `truncated: true` in its
  `files` entry; its counts then cover the shown part.
- `base` is `HEAD`, or `empty tree` in a repository without commits.
- Outside a repository the result is `{"is_repo": false, "reason": "…",
  "files": [], "diff": ""}`.

Errors: `-32602` when `path` leaves the workspace.

## Workspace roots (`/add-dir`)

A session has one primary root (`workspace_path`: relative paths resolve
there and processes run there) and any number of additional roots. The file
tools (`Read`, `Write`, `Edit`, `NotebookEdit`) accept an
absolute path inside an additional root exactly like a path under the
primary root, including the symbolic-link escape check. `workspace.files`
lists additional roots, and instruction files may import from them. The
search tools cover the primary root only; the git methods read the primary
root unless `repo` names the repository of an additional root (feature
`workspace_git_repos`). A change
applies from the next turn of a running session.

### `workspace.roots`

Role: observer. Params: `{session_id}`.
Result: `{"primary": "/home/u/project", "roots": ["/home/u/shared-lib"]}`
(`roots` are the additional roots only).

### `session.add_dir`

Role: controller. Params: `{session_id, path}`. `path` must be an absolute
path of an existing directory. It is stored in canonical form (symbolic
links resolved). Adding the primary root, a directory inside a root, or a
directory that is already a root is a no-op that returns the current list.
At most 16 additional roots.

Result: `{"primary": "…", "roots": ["…"], "added": "/home/u/shared-lib"}`
(`added` is absent for a no-op).

Errors: `-32602` for a relative, missing or non-directory path or when the
limit is reached; `-32002` (conflict) when the session is archived or deleted.

`check: true` (feature `add_dir_check`) runs the same checks and changes
nothing: `added` names the directory that would be added and is absent when
the path is already covered. The TUI uses it for Claude Code's `/add-dir
<path>`, which refuses a bad path at once and otherwise asks first.

A folder inside the primary root (feature `add_dir_extensions`, Claude
Code 2.1.341) is not a new root, but its skills, commands and agents load
for the session: the result carries `inside` (the folder, absolute but not
resolved through links), `loads` (`["skills", "agents"]`: skills with
their commands, then agents; `["skills"]` in bare mode; empty in safe
mode, when `setting_sources` leaves out `project`, or for what the
managed `strictPluginOnlyCustomization` names) and `included: true` when
the folder was already loaded. The folder joins the session config key
`extension_dirs` (a JSON array) and `workspace.roots_changed` is emitted
with `loaded` instead of `added` (no `DirectoryAdded` hook runs, as in
Claude Code). With `check: true` nothing is loaded.

The skills and commands (`<dir>/.claude/skills`, `.claude/commands`, and
the `.sxh` ones) and the agents (`.claude/agents`, `.sxh/agents`) of the
additional roots and of the `extension_dirs` folders join the session's;
a name the session already has keeps its entry. The model's next request
lists only what joined: `# Environment update` with `Additional working
directories added:` (or `removed:`) when only the roots changed, `New
agent types are now available for the Agent tool:` and `The following
skills are available for use with the Skill tool:` with the new entries
alone; the events `agents.announced` and `skills.announced`
(`{count, turn_id}`, durable with feature `announced_rows`) give the
counts the TUI shows under the prompt, on resume too.

### `session.remove_dir`

Role: controller. Params: `{session_id, path}`. Removes an additional root.
The primary root cannot be removed.

Result: `{"primary": "…", "roots": [], "removed": "/home/u/shared-lib"}`.
Errors: `-32001` (not found) when `path` is not an additional root.

### Event `workspace.roots_changed` (durable)

`{session_id, roots: [string], added?: string, removed?: string, loaded?: string, by}`
(`loaded`: a folder inside the primary root whose skills, commands and
agents now load).

## Session worktrees (`--worktree`)

### `session.create_worktree`

Creates a linked git worktree and a session whose workspace is that
worktree. Transport role: controller (same as `session.create`).

| Field | Type | Meaning |
|---|---|---|
| `name` | string | session name, required |
| `workspace_path` | string | a directory inside the source repository, required |
| `worktree.name` | string | label of the worktree; default is generated (three words, `jolly-dancing-shore`). With feature `worktree_pull_request`: `#<n>` or a pull request URL (`https://<host>/<owner>/<repo>/pull/<n>`) fetches `pull/<n>/head` from `origin` and creates the worktree `pr-<n>` at that commit (-32602 when the fetch fails). That fetch alone runs with the daemon's own environment, the user's: their git config, credential helper and SSH agent reach a private repository; it never prompts (`GIT_TERMINAL_PROMPT=0`), and every other git command of the daemon keeps its clean environment |
| `worktree.branch` | string | branch to check out; an existing local branch is reused, otherwise it is created from HEAD. Default `sxh/<name>` |
| `worktree.path` | string | absolute target directory; must not exist or be empty. Default `<data_dir>/worktrees/<repo>-<id>/<name>` |
| `idempotency_key` | string | optional; a repeated call with the same key returns the same session and creates no second worktree |
| `untrusted` | string | optional `"allow"`, as in `session.create` (feature `session_create_untrusted`, [permissions.md](permissions.md#enforcement)) |

Result: the session object of `session.create` plus

```json
{"worktree": {"path": "/var/lib/sxh/worktrees/project-1a2b3c4d5e6f/jolly-dancing-shore",
              "name": "jolly-dancing-shore", "branch": "sxh/jolly-dancing-shore",
              "repo_root": "/home/u/project", "created_branch": true}}
```

The same values are stored in the session `metadata` (`worktree_path`,
`worktree_branch`, `worktree_repo`, `worktree_name`), so `session.get` shows that a session
runs in a worktree. Project memory is shared with the source repository.
The daemon never removes a worktree by itself: archiving or deleting the
session leaves the directory and the branch in place.

**A worktree that exists** (feature `worktree_reuse`). A call with
`worktree.name` and neither `worktree.branch` nor `worktree.path` whose
default path already holds a worktree makes a new session in it, as a
second `claude --worktree <name>` runs in the worktree of the first
(Claude Code 2.1.358): `created_branch` is false and `worktree_base` is
the commit the worktree shares with the repository's HEAD, so the
commits of earlier sessions count as its work. The worktree is used
only when git lists that directory as a worktree of this repository
with the branch `sxh/<name>` checked out. Otherwise the call fails with
-32602 and nothing is changed: a directory that is not a worktree of
this repository, a worktree on another branch or with a detached HEAD,
an explicit `worktree.path` or `worktree.branch`, and a pull request
worktree.

With `workspace.require_trust`, the folder `workspace_path` names must be
trusted (`-32006` otherwise, before any worktree is created); the worktree
itself needs no decision of its own.

Errors: `-32602` when `workspace_path` is not inside a usable git
repository, for an invalid name or branch, when the branch is checked out
elsewhere, or when the target path exists and is not empty.

## Worktrees the session moves into (`worktree_tools`)

The model tools `EnterWorktree` and `ExitWorktree` are Claude Code's
EnterWorktree and ExitWorktree. Unlike `session.create_worktree`, they
move the **session**:

- `EnterWorktree {name?}` creates `<repo>/.sxh-worktrees/<name>` on a new
  branch `worktree-<name>` from HEAD (a name is generated when none is
  given; a worktree of that name that already exists is resumed). `<repo>`
  is the repository's main folder, also for a session that runs in a
  linked worktree (the branch then starts at that worktree's HEAD); a
  worktree of that name which an earlier version made inside the linked
  worktree is resumed there. And
  `EnterWorktree {path}` enters a worktree that `git worktree list`
  shows. The session's primary workspace root becomes the worktree, its
  shell working directory the worktree's root, and its file-read state is
  cleared. The tools of the running turn follow at once; instruction
  files, settings and the system prompt are read from the worktree from the
  next turn on. `/.sxh-worktrees/` is added to the repository's
  `.git/info/exclude`.
- `ExitWorktree {action: "keep" | "remove", discard_changes?}` moves the
  session back to the root and working directory it had before the first
  `EnterWorktree`. `remove` deletes the worktree and its branch; it is
  refused while the worktree has uncommitted files or commits after the
  commit it was entered at, unless `discard_changes` is true, and always
  for a worktree entered with `path`. Outside a worktree session the tool
  is a no-op. Result data: `{action, original_cwd, restored_cwd,
  worktree_path, worktree_branch, tmux_session_name?}`, and after a
  `remove` `discarded_files`, `discarded_commits` and `branch_kept: true`
  when git could not delete the branch.

Both results carry `tool_use_result` ([turns.md](turns.md), "Results as
objects"): `{worktreePath, worktreeBranch?, message}`, and `{action,
originalCwd, originalCwdMissing, restoredCwd, worktreePath,
worktreeBranch?, message}` with `removed`, `discardedFiles` and
`discardedCommits` after a removal.

Approvals (Claude Code 2.1.358): outside a git repository `EnterWorktree` is
refused before anybody is asked. Creating a worktree, or entering one below
`.sxh-worktrees/` of the main folder (or of the linked worktree the session
runs in), asks in no mode; a `path` elsewhere, or one that does not exist,
asks whatever the allow rules say, except in `bypassPermissions`. The
approval's reason is `permission-root relocation to "<path>" …`; where nobody
can be asked the model reads the question instead (`Enter the worktree at
"<path>"? This moves the session's working directory and write access there,
…`). A worktree of a repository nobody trusted says so first. A link below
`.sxh-worktrees/` that leads elsewhere, and a worktree elsewhere for a
session that is in a worktree already (one that `session.create_worktree`
made included), are refused in every mode. `ExitWorktree` asks only when
`discard_changes` would throw work away, unless a rule allows the tool.

**Write limit** (Claude Code 2.1.358). `Write`, `Edit` and `NotebookEdit`
of a session that works in a worktree (`session.create_worktree`,
`EnterWorktree`), of a subagent with `isolation: "worktree"`, and of the
subagents below them, may not write in the repository's main folder, in
another worktree there, in the folder the session or subagent was started
from, or in the daemon's launch worktrees of the repository. The call is
refused before the permission check, in every mode and whatever the rules
say, with a `<tool_use_error>` result that names the worktree to write in;
no approval is made. Links are resolved first; a path that cannot be
resolved is refused. Reads, shell commands and files elsewhere are not
limited, nor is a session that was merely created in a folder that is a
worktree.

**Git limit** (Claude Code 2.1.358). Shell commands of the same sessions and
subagents (`Bash`, in the background too, and `Monitor`) that run git in one
of those places are refused with an error result, after the permission
check and in every mode; so is an isolated subagent's `git update-ref` on a
branch. The command's text is read, not the processes it starts: git inside
`bash -c`, a script or `xargs` is not seen.

**Reach of an isolated subagent.** The folder of its session is one of its
working directories, beside its own worktree: it reads there, and in
`acceptEdits` its file commands write there, without an approval.

**Locks.** A worktree is locked (`git worktree lock`) while sxh works in it:
`sxh session <name> (pid <n> start <n>)` by `EnterWorktree` and
`session.create_worktree`, `sxh agent agent-<id> (…)` by an isolated subagent
until it ends. sxh releases its own locks before it removes a worktree.

**Worktree settings** (Claude Code 2.1.337's `worktree` object, read from
the session's merged settings; for `session.create_worktree` from the
source folder's):

- `worktree.baseRef` (`fresh` | `head`) is where the new branch of
  `EnterWorktree`, agent isolation (`Agent {isolation: "worktree"}`) and
  `session.create_worktree` starts; it overrides the daemon config
  `worktree.base_ref`. `fresh` (the default) is `origin/<default branch>`,
  fetched when older than a day, falling back to HEAD without an origin.
- `worktree.sparsePaths` checks out only those directories (git
  sparse-checkout, cone mode, `extensions.worktreeConfig` set on the
  repository); a failure removes the new worktree and reports "Failed to
  configure sparse-checkout: ..." or "Failed to checkout sparse worktree:
  ...".
- `worktree.symlinkDirectories` links each named directory of the main
  repository into the new worktree (for example `node_modules`). A name
  that is absolute or climbs out, a source missing from the repository, or
  a destination that already exists or sits under a link is skipped.
- `worktree.bgIsolation` (`worktree` | `none`): in a background session
  (session config key `background: "true"`, which `sxh --bg` sets with
  `session.configure`) and in its subagents, a file tool that writes (Write,
  Edit) is refused while its path is in the repository's shared checkout,
  with Claude Code's text ("This background session hasn't isolated its
  changes yet. Call EnterWorktree first ..."; for a subagent "This
  subagent's parent bg session hasn't isolated yet ..."). A path in a linked
  worktree or outside the repository is accepted. `none` turns the guard
  off; `worktree` is the default. The session config key `bg_isolation:
  "none"` (feature `session_bg_isolation`) turns it off for one session
  and its subagents: an agents view marks every model session it
  dispatches background (Claude Code's agents view dispatches background
  jobs only), and one it starts in the shared workspace (`/isolate
  shared`) also gets `bg_isolation: "none"`. The session an agents view
  is opened from (with a conversation) is marked `background: "true"`
  and `bg_isolation: "none"` too, as Claude Code 2.1.351 makes the REPL
  it leaves a background job with `bgIsolation: "none"`: its later turns
  are classified at their end (`session.job_state`).
- `worktree.location` is read only by Claude Code Desktop for SSH sessions;
  the CLI does not read it, and neither does sxh.

The active worktree session is kept in the session config key
`worktree.session` (`{original_path, original_cwd?, worktree_path, branch,
base_commit, repo_root, entered_existing?}`); `session.configure` rejects
it. Each move commits `workspace.moved` and then `shell.cwd_changed`.

### Event `workspace.moved` (durable)

`{session_id, action: "enter" | "exit", workspace_path, previous, cwd,
worktree_path, worktree_branch?, by: "model"}`. `workspace_path` is the
session's new primary root; clients update the session's workspace from it.

### Isolated subagents

A `Agent` call with `isolation: "worktree"` runs the child session in a new
worktree `<repo>/.sxh-worktrees/agent-<8 hex>` on branch
`worktree-agent-<8 hex>` (session metadata `worktree_isolation: "agent"`,
`worktree_path`, `worktree_branch`, `worktree_repo`, `worktree_name`,
`worktree_base`). When the child's run ends, the worktree and its branch
are removed if the child left no uncommitted file and no commit; otherwise
they stay, and the task result (foreground) or the task notification
(background) ends with Claude Code's lines `worktreePath: <path>` and
`worktreeBranch: <branch>`. A removed worktree is made again when the child
is sent more work. `isolation: "remote"` runs the agent on a remote sxh daemon ([agents.md §2.5](agents.md#25-remote-agents-isolation-remote)). See
[agents.md](agents.md#2-tool-task).

## User shell (`!`)

### `session.shell`

Runs a shell command on behalf of the user in the session's shell
working directory ([shell](shell.md#working-directory); it starts at the
primary workspace root, and a `cd` carries over to the model's commands). Role: controller. There is no approval: the command is
user-initiated, the permission rules apply to tool calls of the model only.

| Field | Type | Meaning |
|---|---|---|
| `session_id` | string | required |
| `command` | string | required, at most 64 KiB; run in the user's shell with the shell snapshot, as the model's commands ([shell](shell.md); `/bin/sh -c` in a daemon without the shell module) |
| `timeout_ms` | int | default: the daemon's shell timeout (`tools.shell_timeout`, 2 minutes); at most 10 minutes |
| `idempotency_key` | string | a repeated call with the same key returns the first result and does not run the command again |
| `respond` | bool | feature `shell_respond`: once the command is recorded, start the model turn that answers it (below) |
| `async` | bool | feature `shell_async`: return as soon as the command runs (below, "Shell jobs") |
| `job` | bool | feature `shell_terminal`, with `async` only: the session was created for this command (a hub's `!` job). It sets the session metadata key `shell_job`, which `session.update` keeps; `session.overview` reports `shell_job: true` |

The command gets the environment of the model's commands (the daemon's,
the snapshot's, the session's launch environment). The call returns when the
command has ended, or has been moved to the background (feature
`shell_background`, below):

```json
{
  "shell_id": "shl_01J…",
  "item_id": "itm_01J…",
  "exit_code": 0,
  "stdout": "…",
  "stderr": "",
  "truncated": false,
  "timed_out": false,
  "duration_ms": 412,
  "deferred": false,
  "interrupted": false,
  "reply_turn_id": "trn_01J…",
  "background": "",
  "process_id": "",
  "output_file": "",
  "output_size": 0
}
```

- While it runs, every attached client receives ephemeral
  `process.output {shell_id, stream: "stdout"|"stderr", chunk}` events. The
  first event of a command is `process.output {shell_id, command, started:
  true}` with no chunk, so other clients can show the command at once.
- With `shell_respond`, the command runs with its stderr folded into
  stdout (`{ command\n} 2>&1`), so the output is one stream in write
  order, as Claude Code's Bash tool reads it: `stdout` holds it and
  `stderr` is empty. (Items recorded earlier keep the two apart.)
- `stdout` and `stderr` are each capped at the daemon's
  `execution.max_output_bytes`; `truncated` reports a cut. The live events
  are not capped.
- With `shell_background` the command runs under the process manager
  ([processes](processes.md)), as the model's `Bash` calls do,
  and a command still running at its timeout is **moved to the
  background** instead of being killed (Claude Code 2.1.336:
  `background: "timeout"`, below). Without the process manager (or
  before `shell_background`) `timed_out: true` means the process group
  was killed at the timeout; `exit_code` is then `-1`.
- The outcome is persisted as a conversation item of type `user_shell` with
  content `{shell_id, command, stdout, stderr, exit_code, truncated,
  timed_out, duration_ms}`, plus with `shell_background` `no_reply`,
  `background`, `process_id`, `log_path`, `output_file`, `output_size`,
  `output_cut`, `preview_more`, `max_chars` (the session's
  `bashOutputMaxChars`, when a settings source sets it) when they apply, and announced with the
  durable `message.created {item_id, type: "user_shell"}`. The item has
  no turn.
- The next model call sees the item as a user message of two text
  blocks, as Claude Code 2.1.336 sends a `!` command:
  `<bash-input>command</bash-input>`, then
  `<bash-stdout>…</bash-stdout><bash-stderr>…</bash-stderr>`. A command
  that exited 0 has its output (trailing newlines trimmed) in
  `bash-stdout`, or `(Bash completed with no output)`, and an empty
  `bash-stderr`; a command that failed has an empty `bash-stdout` and its
  output, untrimmed, in `bash-stderr`. No exit code is sent, and no note
  on a timeout or a cut (feature `shell_background`; sxh added a
  `<bash-note>` before).
- When no model turn answers the command (no `respond`, or the command
  was moved to the background), Claude Code's caveat comes first, as a
  third text block before `<bash-input>`:
  `<local-command-caveat>The command below was run directly in Claude
  Code, not sent to you as a request, and its output goes straight to
  the user. It's recorded here as context for later
  messages.</local-command-caveat>` (feature `shell_background`).
- **Large output** (feature `shell_background`, Claude Code's
  `bashOutputMaxChars`, default 30000): sizes are counted in UTF-16
  code units, as Claude Code counts them.
  - A command that succeeded with more than 30000 characters of output
    (trailing newlines trimmed) has its whole output saved to
    `<shell dir>/output/<session_id>/<shell_id>.txt` (the shell area's
    saved-output directory, pruned with it; at most 1 GiB is saved). The
    result and the item carry `output_file` and `output_size`; `stdout`
    holds the preview: the first 2000 characters, cut at the last line
    end when that keeps more than half (`preview_more` when the output
    goes on). The model gets
    `<bash-stdout><persisted-output>\nOutput too large (106.3KB). Full
    output saved to: <path>\n\nPreview (first 2KB):\n<preview>\n...\n</persisted-output></bash-stdout><bash-stderr></bash-stderr>`,
    sizes in Claude Code's format (`1023 bytes`, `45.8KB`, `1.2MB`);
    inside the block a backslash follows each opening angle bracket and
    precedes each closing one, and then the line `The backslash after
    each opening angle bracket and before each closing one in this
    preview was added by Claude Code; it is not in the output or the
    saved file.` follows the preview. Past the 1 GiB cap the first line
    reads `Output exceeded the 1GB persist limit; only the first 1GB
    were saved to: <path>`. When the file cannot be written the output
    stays inline.
  - A command that failed has only the first 30000 characters of its
    output sent, with no note.
- `respond: true` (Claude Code's `respondToBashCommands`, on by
  default there) starts a model turn once the item is recorded:
  `reply_turn_id` in the result. The turn has `source: "shell"`,
  metadata `shell_reply: <shell_id>` and input `! command` (for turn
  listings); it writes no `user_message` and runs no prompt hooks; the
  model answers the command's item. On an idle session it starts at
  once; behind an active turn it is queued and starts when that turn has
  ended, after the held item has been appended. Without `respond` the
  daemon starts no turn. A command stopped by `session.shell_cancel`
  starts none either.
- `session.shell` runs concurrently with the connection's other
  requests, so `session.shell_cancel` (Esc) and
  `session.shell_background` (Ctrl+B) can reach a running command on the
  same connection.
- **Moved to the background** (feature `shell_background`): by
  `session.shell_background` (`background: "user"`) or at the timeout
  (`background: "timeout"`), the command keeps running as managed process
  `process_id` (`started_by: "user"`, `promoted: true`, name = the
  command; `process.*` methods and events apply). The call returns at
  once with `exit_code: 0`, `stderr` empty and `stdout` holding Claude
  Code's report, which is also what the model gets in `bash-stdout`:
  - Ctrl+B: `Command was manually backgrounded by user with ID: <id>.
    Output is being written to: <log path>.`
  - timeout: the output read so far, a newline, then `Command did not
    complete within its <N>s timeout and was moved to the background (ID:
    <id>). Output is being written to: <log path>. You will be notified
    when it completes. It is running now: do not start a second copy
    while it runs. If it is no longer needed, stop it with TaskStop.
    To check interim output, use Read on that file path.` (with no
    output so far, `No output had been read from it when it was moved. A
    program that buffers its output, or a pipe into one such as tail, can
    keep the output file empty until the command finishes.` comes before
    the last sentence).

  No turn answers the command (`reply_turn_id` is empty, even with
  `respond`), its item carries the caveat, and its working directory is
  not carried over. When the process ends, the process manager's exit
  notice starts the turn that tells the model (`Background command
  "<command>" completed (exit code N)`, [processes](processes.md)), as
  Claude Code's task notification does.

### Shell jobs: `session.shell {async: true}`

Feature `shell_async` (HUB-25). The agent hub starts a `!` command as a
job of its own session and must not wait for the command to end (a call
that outlives the client's deadline would read as a failed dispatch). With
`async: true`:

- The call returns `{shell_id, async: true}` once the command has been
  started and recorded as the session's shell job. Errors that happen
  before that (unknown session, no controller role, an untrusted
  workspace, a paused or ended session) are returned as for the
  synchronous call. A repeated call with the same `idempotency_key` while
  the command runs returns the same `shell_id` and does not start it
  again.
- The command then runs detached from the call and from the connection:
  the client may disconnect. It is never moved to the background
  automatically (there is no foreground to free), and the daemon's
  shell timeout does not apply: without `timeout_ms` the job is bounded
  at 30 days (`timeout_ms`, when given, is honoured, at most 10 minutes
  as for the synchronous call).
- Everything else is as for the synchronous call: `process.output`
  events while it runs, the `user_shell` item and the durable events when
  it ends, `session.shell_cancel {session_id, shell_id}` to stop it,
  `respond` to start the answering turn when it ends.
- Its outcome is not returned to the caller. It is in `session.overview`
  (`OverviewEntry.shell`, feature `overview_shell`, `agents.md` §3.5) and
  in the session's `user_shell` item.

The latest user command of a session (synchronous or async) is kept in the
table `shell_jobs` (one row per session: `shell_id`, `command`, `state`
`running|done|failed|stopped`, `exit_code`, `signal`, `last_line`,
`started_at`, `output_at`, `ended_at`). While the command runs, the last
non-empty output line is kept in memory and read from there, with
whether the output ends in an unfinished line (`shell.waiting` of
`session.overview`, feature `overview_shell_waiting`). A command
that was running when the daemon stopped is `stopped` after the restart.
Archiving or terminating the session stops its running command.

### The terminal of a shell job: `session.shell_output`, `session.shell_input`

Feature `shell_terminal` (HUB-30). Claude Code's agents view runs a `!`
job on a pseudo terminal: Enter on its row opens the raw output, what is
typed there goes to the job, Ctrl+C interrupts it, and a reply from the
peek is written to it. With the feature an async command runs the same
way:

- The command runs on a pseudo terminal in its own session (process
  group): a program sees a terminal (`test -t 1`), stdout and stderr are
  one stream, the size is 200x50 until a client sets it. If no pseudo
  terminal can be opened the command runs on pipes as before and has no
  terminal (`session.shell_input` then answers a conflict).
- The recorded `user_shell` item, `process.output` and the overview's
  `last_line` carry plain lines (`\r\n` is `\n`).
- A command ended by SIGINT or SIGQUIT from its terminal (Ctrl+C,
  Ctrl+\ typed into it) is `stopped`, as one stopped by
  `session.shell_cancel`: no `user_shell` item, `process.output {ended,
  interrupted}`.
- The raw output is kept in memory: the last 256 KiB while the command
  runs and for five minutes after it ended (Claude Code's ring and its
  retention). The output of a stopped job is dropped at once. It does not
  survive a daemon restart.

`session.shell_output {session_id, shell_id?, offset?, wait_ms?}` reads
the raw terminal output (escape sequences included) of the session's
latest async command from byte `offset` (default 0). `shell_id`, when
given, must be that command's.

```json
{ "shell_id": "shl_…", "state": "running|done|failed|stopped",
  "exit_code": 0, "signal": "",
  "data": "<base64>", "offset": 0, "next_offset": 1234 }
```

- `data` is everything from `offset` on; `next_offset` is the offset to
  ask for next. When `offset` is older than the kept output, `offset` in
  the answer is the first kept byte: the reader starts its screen again
  from `data`.
- `wait_ms` (at most 10,000): when nothing follows `offset` and the
  command runs, the call waits that long for output or for the end, then
  answers (possibly with empty `data`). Without it the call answers at
  once. A client follows a job by calling again with `next_offset`.
- `state` other than `running` means no more output will come;
  `exit_code` and `signal` are then set.
- Errors: not found (`-32001`) when the session has no kept output (it
  never ran an async command, the job was stopped, it ended more than
  five minutes ago, or the daemon restarted): Claude Code's "Output no
  longer available — this shell command has exited".
- No attachment is needed (a read, as `session.overview`).

`session.shell_input {session_id, shell_id?, input?, cols?, rows?}`
(controller) writes `input` to the terminal of the session's running job
as typed: a reply ends with `"\r"`, `"\u0003"` interrupts the job as
Ctrl+C does. `cols` and `rows` (1 to 1000, both), when given, size the
terminal first (the job gets SIGWINCH). At least one of `input` and
`cols`/`rows` is required; `input` is at most 64 KiB. Returns `{ok:
true}`.

- Conflict (`-32002`): the session has no job running on a terminal (it
  ended and its output is still kept, or the session never ran one).
  Claude Code answers such a reply "That session isn't running — restart
  it first".
- Not found (`-32001`): a shell job session (`job`) whose output is no
  longer kept (stopped, or ended more than five minutes ago): Claude
  Code's "Output no longer available — this shell command has exited".

SDK: `Client.SessionShellOutput`, `Client.SessionShellInput`,
`ShellOptions.Job`. Tests: `internal/server/shell_terminal_l3_test.go`,
`internal/execution/pty_test.go`.

### `session.shell_background`

Feature `shell_background`. Moves a running user command of the session
to the background (Claude Code: Ctrl+B while a `!` command runs). Role:
controller.

| Field | Type | Meaning |
|---|---|---|
| `session_id` | string | required |
| `shell_id` | string | the command's `shell_id` (from `process.output`) |
| `idempotency_key` | string | or the `idempotency_key` of its `session.shell` call |

Result `{moved: bool, process?: Process}`: `moved: false` when no running
command was found (it may just have ended). The pending `session.shell`
call returns with `background: "user"` (above). `-32602` without
`shell_id` or `idempotency_key`; a conflict error when the session has
reached its background-process limit (`processes.max_per_session`).

### `session.shell_cancel`

Feature `shell_respond`. Stops a running user command of the session
(Claude Code: Esc while a `!` command runs). Role: controller.

| Field | Type | Meaning |
|---|---|---|
| `session_id` | string | required |
| `shell_id` | string | the command's `shell_id` (from `process.output`) |
| `idempotency_key` | string | or the `idempotency_key` of its `session.shell` call |

Result `{cancelled: bool}`: whether a running command was found. The
process group is killed; the pending `session.shell` call returns
`{shell_id, interrupted: true, …}` with no `item_id`; nothing is recorded
in the conversation and no turn follows. Every attached client gets
`process.output {shell_id, ended: true, interrupted: true}`. `-32602`
when neither `shell_id` nor `idempotency_key` is given.

**While a turn is active** the command still runs at once and streams its
output, but the item is not appended in the middle of the turn (that would
separate a tool call from its result in the history). Instead:

1. The outcome is stored durably in a pending table (migration 0009), in
   one transaction with the durable event `user_shell.deferred {shell_id,
   item_id, turn_id, command, exit_code}`. The result has `deferred: true`.
2. When the active turn ends (completed, failed, cancelled or
   interrupted), the daemon appends the held items in the order the
   commands ended, each with its `message.created`, in one transaction that
   also removes them from the pending table. So the item lands after the
   turn's own items and before the next turn's user message.
3. The same flush also runs when the next turn starts (before its user
   message is stored) and during startup recovery, so a held item survives
   a daemon stop or crash and is appended exactly once.

A command that ends while no turn is active is appended at once (after any
items still held, so the history keeps the run order).

Errors: `-32602` for an empty or oversized command, a NUL byte or an
invalid timeout; `-32002` (conflict) when the session is archived, deleted
or paused; `-32000` without an attachment, `-32004` with an attachment
below controller (an observer cannot run commands); `-32005` when the
daemon is shutting down while the command runs.

### Event `user_shell.deferred` (durable)

`{shell_id, item_id, turn_id, command, exit_code}`: a user command ended
while turn `turn_id` was active; its `user_shell` item (`item_id`) follows
with `message.created` when that turn is over.

## Local command records

Claude Code keeps a slash command that runs in the client, and its output,
in the conversation: the transcript shows `❯ /export notes` and
`⎿  Conversation exported to …`, the record stays after a resume, and the
model sees it with its next request. Feature `local_commands`.

### `session.record_local_command`

Records a command that ran in the client. Role: controller.

Params: `{session_id, command, args?, stdout? | stderr?, display?, meta?, notice?, plain?, idempotency_key?}`.
`plain: true` marks the record of a run without a terminal (print mode):
the model reads its output without terminal styling (`/compact`'s
`Compacted (ctrl+o to see full summary)` is dim in a terminal session's
record and plain in a print run's, as in Claude Code 2.1.358).
`command` is the name, with or without the leading `/` (no spaces or angle
brackets, at most 256 bytes); `args` at most 64 KiB; exactly one of
`stdout` and `stderr` (at most 256 KiB). A repeated `idempotency_key`
returns the first result. `display` (feature `local_command_display`) is
`"user"` (the default) or `"system"`: Claude Code's `onDone(…, {display:
"system"})`, which keeps the command and its output as system
`local_command` messages (cancellations, dismissals and some errors, such
as `Kept model as …` or `Resume cancelled`); the model sees such a record
without the caveat. Both are drawn the same way. `meta` (feature
`local_command_meta`, at most 8 strings of at most 16 KiB) are
Claude Code's `metaMessages` of the outcome, such as /rename's `The user
named this session "X". This may indicate the session's focus or intent.`
or /cd's move notice: not shown, sent to the model after the record's
blocks, each one wrapped in `<system-reminder>\n…\n</system-reminder>`.
`display: "displayOnly"` (feature `local_command_display_only`) is Claude
Code's `onDone(…, {display: "displayOnly", metaMessages})` (`/context`):
the command and its output are shown in the transcript only (the output
may carry SGR colour escapes, which the TUI keeps), and the model reads
`meta` (with `displayOnly`, each message at most 256 KiB) as user text in
their place, or nothing when `meta` is empty (`/help <command>`: drawn,
never sent to the model). `meta` is an array of strings (one string is
read as one message).
`notice` (feature `bundled_skills`, at most 64 KiB) is shown under the
command line, above the output, and never sent to the model: the notice
of a forked `/code-review` that reuses the level typed last
(`commands.render` `notice`).

Result: `{item_id, deferred}`. The record is a `local_command` item
`{command, args, stdout | stderr, display?, meta?, notice?}` (`display` only when
`"system"` or `"displayOnly"`, `meta` only with `"displayOnly"`) appended with `message.created` (no
turn). While a turn is active it waits (`deferred: true`, event
`local_command.deferred`) and is appended, in order with deferred `!`
outcomes, when the turn is over, so it never lands between a tool call and
its result.

The model receives the record as one user message of three text blocks, as
Claude Code sends it, with sxh named in the caveat:

```
<local-command-caveat>The command below was run directly in sxh, …</local-command-caveat>
<command-name>/export</command-name>
            <command-message>export</command-message>
            <command-args>notes</command-args>
<local-command-stdout>Conversation exported to /…/notes.txt</local-command-stdout>
```

A `"system"` record is sent as the last two blocks only (Claude Code's
API normalizer turns its system `local_command` messages into user text
with no caveat). An empty output is sent as `(no content)`; `<` opening a harness tag in the
args or the output is escaped as `&lt;`. `session.export` includes the
record: `> /export notes` then `  ⎿  <output>` in text, a `## Command`
section in markdown.

Errors: `-32602` for a missing or invalid command, oversized fields, a NUL
byte, not exactly one of `stdout`/`stderr`, another `display`, or a `meta`
whose messages are all blank (a blank one among others is dropped); `-32002` (conflict) for an
archived or deleted session; `-32004` below controller.

### `session.generate_name`

Names a session from its conversation, as Claude Code 2.1.337's `/rename`
without a name (query source `rename_generate_name`). Role: controller.
Feature `session_generate_name`.

Params: `{session_id}`. Result: `{name}`. The daemon joins the text of the
session's user and assistant messages with newlines, keeps the last 1000
characters, and asks the session's small, fast model for a short kebab-case
name (Claude Code's prompt and JSON schema `{name}`, the conversation inside
`<conversation>` tags). `name` is `""` when the session has no conversation
yet or the request gives no name. The session is not renamed: the client
calls `session.update {name}`.

### Event `local_command.deferred` (durable)

`{item_id, turn_id, command, args}`: a record was made while turn
`turn_id` was active; its `local_command` item follows with
`message.created` when that turn is over.

## Instruction files

The daemon loads instruction files and adds them to the system prompt of
every model call. They are read from disk each time and never become part
of the conversation history, so an edit applies to the next model call and
compaction cannot lose them. They are context only: they cannot grant a
permission.

Sources, in prompt order. The order is Claude Code 2.1.335's, pass by pass
([claude-code-memory.md §7](../cc-parity/research/claude-code-memory.md));
sxh's own files take the slots Claude Code keeps for extra names:

1. The managed file `/etc/sxh/instructions.md` (config
   `instructions.managed_file`), written by the administrator of the
   machine; then the managed settings' `claudeMd` text (settings key
   honoured only from managed settings), listed with the pseudo-path
   `<managed-settings>` and the source "organization-managed policy
   instructions", as in Claude Code 2.1.337; then the rules in `rules/`
   next to the managed file (`/etc/sxh/rules`) that have no `paths:`
   frontmatter. They cannot be excluded.
2. User files in `~/.sxh` (`$SXH_CONFIG_DIR` when that is set):
   `CLAUDE.md` (Claude Code's `~/.claude/CLAUDE.md`), `instructions.md`,
   `AGENTS.md`, then the rules in `rules/` that have no `paths:`
   frontmatter. When the daemon config sets
   `instructions.read_claude_user`: `~/.claude/CLAUDE.md`, then the rules in
   `~/.claude/rules/`.
3. For every directory from the top of the filesystem (`/` itself
   excluded) down to the workspace root, in this order:
   1. `CLAUDE.md`, `.claude/CLAUDE.md`, then `.sxh/instructions.md`,
      `.sxh/AGENTS.md`;
   2. the rules in `.claude/rules/`, then in `.sxh/rules/`, that have no
      `paths:` frontmatter;
   3. the local files `CLAUDE.local.md` and `.sxh/instructions.local.md`.

   The walk does not stop at the repository root (a `CLAUDE.md` in a parent
   of the repository is read, as Claude Code does). When the workspace is a
   git worktree nested inside its main repository (for example
   `<repo>/.claude/worktrees/<name>`), the main repository's directories
   above the worktree contribute their local files only, not their project
   files and rules. All files that exist are loaded.

   `AGENTS.md` and `.claude/AGENTS.md` load as Claude Code 2.1.337's
   built-in plugin `cc-plugin-agents-md` loads them. Its option
   `instructionFiles` (settings `pluginConfigs["cc-plugin-agents-md@builtin"].options`;
   the legacy `projectInstructions` `none`, `claude`, `agents-fallback`,
   `both` is read when it is unset) chooses:
   `claude-md-or-agents-md` (default) loads them only in a project with no
   `CLAUDE.md`, `.claude/CLAUDE.md` or `CLAUDE.local.md` in the workspace
   root or any directory above it; `claude-md-and-agents-md` loads them
   beside the CLAUDE files; `claude-md` leaves them out (also when
   `enabledPlugins` disables the plugin); `managed-only` drops every
   project and user file (only the managed files and the memory load). A
   directory's AGENTS files go before the first project or local file of a
   deeper directory, else after the last project or local file; a file
   whose content repeats a loaded file is skipped.
4. On-demand files activated for the session, in activation order (see
   below).

A rules folder is read in the directory's own order (Claude Code does not
sort it); a subfolder is read at its place in the listing. A rule file is a
file whose name ends in `.md` (case-sensitive); symbolic links are
followed. Each file is followed by the files it imports. A file already
loaded is not loaded again: the first place wins. The memory index follows
the instruction files (see [memory.md](memory.md)). `instructions.list`
returns the files in exactly this order.

**Imports.** `@path` in a file imports another file. The token must start a
line or follow whitespace; it is ignored inside code spans and fenced code
blocks; `\ ` is a literal space. A relative path resolves against the
importing file. Imports nest up to 4 levels below the file that was found
(Claude Code: files at depth 1 to 4); a deeper one is reported as
`depth_exceeded`. A file is loaded once; a cycle is reported. In a project
file an import must resolve, after symbolic links, inside the workspace
root: anything else, other folders of the repository and `~/…` included, is
not loaded and reported as `external_import_untrusted` until the user allows
external imports for the project (Claude Code 2.1.354's question; see
`workspace.imports.get`). The user's own files may import any readable file.
An instruction file that is itself a symbolic link leading outside is
treated the same way.

`workspace.imports.get {path}` (feature `external_imports`) returns `{path,
files, approved, asked}`: the files outside `path` that its instruction
files import, directly or through each other, whether they load, and whether
the question was answered. A client asks when `files` is not empty and
neither `approved` nor `asked` is true; one that cannot ask leaves them out.
`workspace.imports.set {path, approved}` records the answer and returns the
same object; its transport role is **admin**, like `workspace.trust.set`.
The answer is kept in the global state file (`~/.sxh.json`, `projects`, keys
`hasClaudeMdExternalIncludesApproved` and
`hasClaudeMdExternalIncludesWarningShown`) for the repository's root, which
covers its folders and linked worktrees, or outside a repository for the
folder itself. A state file inside the project is not read.

**On-demand files** load when a tool call of the session touches a path
(`Read`, `Write`, `Edit`). One touch
activates, in this order:

1. managed rules, then user rules, with a `paths:` frontmatter matching the
   path relative to the workspace root;
2. for each directory between the workspace root (excluded) and the touched
   file, shallowest first: its `CLAUDE.md`, `.claude/CLAUDE.md`,
   `.sxh/instructions.md`, `.sxh/AGENTS.md`, `CLAUDE.local.md`
   and `.sxh/instructions.local.md`; then the rules of its `.claude/rules/`
   and `.sxh/rules/` without `paths:`; then those whose `paths:` match the
   path relative to that directory; then its `AGENTS.md` and
   `.claude/AGENTS.md` when the mode allows them (not in a CLAUDE.md
   project under the default mode);
3. for each directory of the walk in point 3 above, top down: the rules of
   its rule folders whose `paths:` match the path relative to that
   directory.

`paths:` is a glob, a comma separated list or a YAML list; `**` and `{a,b}`
are supported; a trailing `/**` is dropped; a pattern without `/` matches
the base name at any depth; a pattern that matches a parent directory of
the path matches the path (gitignore semantics). A rule whose patterns are
all `**` has no condition and loads at start.

An activation is durable for the session (it survives compaction and daemon
restart) and is announced with `instructions.loaded`.

**Limits.** HTML comments are removed. A file over 64 KiB is cut
(`truncated`), over 4 MiB skipped (`too_large`). An on-demand file is also
cut at 40,000 characters. A cut file ends with the note `[truncated: read
the rest of <path> with the file tools]`. The whole bundle is limited to
20% of the model's context window (counted at 4 bytes per token: 160,000
bytes for a 200,000-token window); files beyond it are skipped
(`budget_exceeded`). Config keys `instructions.max_file_bytes` and
`instructions.max_total_bytes` change the two caps; a configured
`max_total_bytes` replaces the window share.

**Exclusions.** `instructions.exclude` lists globs (same syntax as `paths:`)
matched against the absolute path of every file, imports included. A
matching file is not loaded and is reported as `excluded`. The managed file
cannot be excluded.

The settings key `claudeMdExcludes` (Claude Code's) does the same with
Claude Code's syntax: picomatch globs with dotfiles matched, or absolute
paths, matched against the whole absolute path (`*` stays in one segment,
`**` spans segments, `{a,b}` alternates, a leading `!` negates; a bare
`CLAUDE.md` matches nothing). An absolute pattern also matches through a
symbolic link in its literal prefix. It applies to user, project, local,
rule and nested files; an excluded file's imports are not loaded either.
Managed files and the managed `claudeMd` text are never excluded.

### `instructions.list`

Role: observer. Params: `{session_id}`.

```json
{
  "files": [
    {"path": "/home/u/.sxh/AGENTS.md", "scope": "user", "bytes": 412, "loaded": true},
    {"path": "/home/u/project/AGENTS.md", "scope": "project", "bytes": 2210, "loaded": true},
    {"path": "/home/u/project/docs/style.md", "scope": "project", "bytes": 800, "loaded": true,
     "imported_by": "/home/u/project/AGENTS.md"},
    {"path": "/home/u/project/.sxh/rules/go.md", "scope": "rule", "bytes": 0, "loaded": false,
     "on_demand": true, "globs": ["**/*.go"]}
  ],
  "diagnostics": [
    {"path": "/home/u/secret.md", "code": "external_import_untrusted",
     "message": "…", "imported_by": "/home/u/project/AGENTS.md"}
  ],
  "total_bytes": 3422,
  "budget_bytes": 0,
  "budget_source": "none"
}
```

`scope` is `managed`, `user`, `user_rule`, `project` (workspace root),
`ancestor` (between the repository root and the workspace root), `local`
(`CLAUDE.local.md`, `.sxh/instructions.local.md`), `rule` or `nested`
(on-demand file of a subdirectory). `loaded: false` entries are on-demand
rules that are not activated. `budget_bytes` is the cap on `total_bytes`
and `budget_source` where it comes from: `config`
(`instructions.max_total_bytes`) or `none` (`budget_bytes` 0: no cap, the
default). Diagnostic codes:
`too_large`, `truncated`, `budget_exceeded`, `import_cycle`,
`depth_exceeded`, `external_import_untrusted`, `import_not_found`,
`unreadable`, `excluded`.

### `instructions.init_prompt`

Role: observer. Params: `{session_id}`. Returns the `/init` prompt so every
client uses the same text. The client submits it as a normal turn.

Result: `{"prompt": "Please analyze this codebase and …", "target":
"AGENTS.md", "exists": false}`. `target` is `AGENTS.md` or `CLAUDE.md` in
the workspace root when one exists (`exists: true`), else a new `AGENTS.md`.

### Event `instructions.loaded` (durable)

Emitted at the start of every turn that has instruction files, and when an
on-demand file activates:

```json
{"turn_id": "trn_…", "trigger": "turn_start",
 "files": [{"path": "/home/u/project/AGENTS.md", "scope": "project", "bytes": 2210}]}
```

`trigger` is `turn_start` (the whole loaded bundle) or `path` (only the
newly activated files, with `touched` naming the path that matched and
`call_id` the tool call that touched it). A turn with no instruction files
emits no event. `imported_by` names the instruction file whose `@path`
import brought a file in (the InstructionsLoaded hook then reports
`load_reason: "include"` with `parent_file_path`). `globs` are the
`paths:` of a rule.

Clients show each file of a `path` event under its tool call, as Claude
Code shows its nested_memory attachment: `⎿  Loaded <path>`, the path
relative to the session's working directory and in bold (MEM-04).

## Task list

As in Claude Code 2.1.337 the model keeps its task list with the tools
`TaskCreate`, `TaskGet`, `TaskList` and `TaskUpdate` (Claude Code's
definitions, results and errors, `internal/tools/ccdefs/tools.json`).

**When they are offered** (Claude Code's gates): not in the default
set. A session gets them when `tools.opt_in` names one of them (or
`TodoWrite`), when it runs in the background (`sxh --bg`), when its model
is a Claude model Claude Code offers them to by default (before
`claude-opus-4-8`, or an application inference profile), or with
`CLAUDE_CODE_ENABLE_TODO_TOOLS=1` (`SXH_ENABLE_TODO_TOOLS`).
`CLAUDE_CODE_ENABLE_TASKS=false` (`SXH_ENABLE_TASKS`) offers `TodoWrite`
in their place (below). The settings key `todoFeatureEnabled` does not
change the tools: set to `false` it hides the terminal client's task
panel only. They are deferred tools (`ToolSearch`). An agent
started in the background does not get them (Claude Code's async agent
allowlist); a foreground agent works on its main session's list, and a
teammate of an agent team keeps them, on its team's list.

**Storage.** The tasks are files, as Claude Code keeps them under
`~/.claude/tasks/`: `~/.sxh/tasks/<list id>/<id>.json` (pretty-printed
with two spaces: `id`, `subject`, `description`, `activeForm`?, `owner`?,
`status`, `blocks`, `blockedBy`, `metadata`?), an empty `.lock` and a
`.highwatermark` holding the highest id handed out, so a deleted task's
id never comes back. The list id is `CLAUDE_CODE_TASK_LIST_ID`
(`SXH_TASK_LIST_ID`) when set, else the team's name for a session of an
agent team (`session-<id8>`, [agents.md §7](agents.md#7-agent-teams)), else the main
session's id. Deleting a
session removes its list; `cleanupPeriodDays` sweeps lists of sessions
that are gone.

**Events.** Every change emits **`tasks.updated`**
`{task_list_id, tasks: [{id, subject, description, active_form?, owner?,
status, blocks, blocked_by, metadata?}]}` to the sessions working on the
list. When a client has asked `session.tasks` for a list (it shows it,
like Claude Code's task panel) and every task is completed, the daemon
empties the list 5 s later if it still is; the high-water mark stays.

**Hooks.** `TaskCreated` runs after `TaskCreate` writes a task and
`TaskCompleted` before `TaskUpdate` sets `completed`; the payload carries
`task_id`, `task_subject` and `task_description`. A hook that blocks
(exit code 2) undoes the creation (error result `TaskCreated hook
feedback:\n<stderr>`) or keeps the task open (result `TaskCompleted hook
feedback:\n<stderr>`).

**Reminder.** When the model has not called `TaskCreate` or `TaskUpdate`
for 10 of its messages and 10 have passed since the last reminder, the
next model call carries Claude Code's reminder ("The task tools haven't
been used recently. …") with the open list (`#1. [pending] …`).
`CLAUDE_CODE_TODO_REMINDER_MODE=off` (`SXH_TODO_REMINDER_MODE`) turns it
off. In the `TodoWrite` mode the reminder is Claude Code's TodoWrite one.

### `session.tasks`

Role: observer. Params: `{session_id}`. Returns
`{"task_list_id": "…", "tasks": […]}` (`[]` for an empty list).

## Todo list (`TodoWrite`)

With `CLAUDE_CODE_ENABLE_TASKS=false` the model keeps the session's task
list with Claude Code's `TodoWrite` tool instead. Every call replaces
the whole list.

Tool input, as Claude Code 2.1.337 checks it:
`{"todos": [{"content", "status", "activeForm"}]}`. The top level takes
no other key; `content` and `activeForm` are non-empty strings, `status`
one of `pending`, `in_progress`, `completed`; other keys of an item are
dropped, as Claude Code's validator strips them. Items get the ids `"1"`,
`"2"`, … by position. Several items may be in progress. A list that fails
the check is rejected as a whole with Claude Code's error text and the
stored list does not change:

```text
InputValidationError: TodoWrite failed due to the following issue:
The required parameter `todos[0].activeForm` is missing
```

When only values are wrong (an empty `content`, an unknown `status`) the
text is the validator's issue list as JSON, as in Claude Code:

```text
InputValidationError: [
  {
    "origin": "string",
    "code": "too_small",
    "minimum": 1,
    "inclusive": true,
    "path": [
      "todos",
      0,
      "content"
    ],
    "message": "Content cannot be empty"
  }
]
```

The tool needs no approval and is available in plan mode: it changes
session state only.

The settings key `todoFeatureEnabled` (Claude Code's "Enable the todo / task
tracking panel") set to `false` hides the panel in the terminal client;
the model keeps `TodoWrite` and the task tools (owner decision
2026-12-08).

Each accepted call persists an item of type `todo_list` with content
`{todos: […]}` and, in the same transaction, the durable events
`message.created {item_id, turn_id, type: "todo_list"}` and

```json
{"turn_id": "trn_…", "item_id": "itm_…",
 "todos": [{"id": "1", "content": "Run the tests", "active_form": "Running the tests", "status": "in_progress"}]}
```

as **`todo.updated`**. The list is not sent back to the model as history; the
tool result already tells the model the stored state.

### `session.todos`

Role: observer. Params: `{session_id}`. Returns the latest list:
`{"todos": […], "item_id": "itm_…", "turn_id": "trn_…", "updated_at":
"2026-12-02T10:00:00Z"}`. A session that never wrote a list returns
`{"todos": []}` without the other fields.

As in Claude Code, a list whose items are all completed is cleared: the
`todo_list` item keeps the list as written (the transcript shows it), but
`todo.updated` carries `todos: []` and `session.todos` returns `[]`, so
clients stop showing finished tasks.

## Output styles

An output style is a named system-prompt section (`# Output Style: <name>`)
that changes how the assistant communicates. Built-ins, as in Claude Code:
`default` (adds nothing), `Proactive`, `Concise`, `Explanatory`,
`Learning`. Custom styles are markdown files with a frontmatter (`name`,
`description`, `keep-coding-instructions`) and the prompt as body, in
`~/.sxh/output-styles/*.md` (source `user`), in `.claude/output-styles/*.md`
and `.sxh/output-styles/*.md` of the session's working directory (or its
project configuration root) and every folder above it up to the git root
(outside a repository up to, not including, the home folder) plus, in a
linked git worktree without its own folder and without a configuration
root, the main checkout's (source `project`), and in the managed folder's
`.claude/output-styles/*.md` (source `managed`), as Claude Code 2.1.346.
Without a `name` the file name is the name. Names compare
case-insensitively with spaces as dashes. A nearer project folder wins over
a farther one (`.sxh` over `.claude` in one folder), a project style over a
user style, the managed folder over all, and each over a built-in of the
same name; `default` cannot be replaced. The list keeps Claude Code's
order: the built-ins, then plugin, user, project (farthest folder first)
and managed styles, a style that replaces another keeping its place. A
prompt is limited to 32 KiB.

Each folder is read once and then held, as Claude Code keeps its output
styles for the life of its process: an edited or new style file is not
seen through `extensions.reload` or a watched change, only once the
workspace's last session has ended (while the extensions module's skill
watcher follows the workspace; without it the files are read at each
lookup).

The output-style files of an **enabled plugin** (its `output-styles/`
directory or the manifest's `outputStyles` paths) are styles named
`<plugin>:<name>` with source `plugin`. They are namespaced, so they never
shadow another style, and they disappear when the plugin is disabled or
its content changes.

`keep-coding-instructions` (`true`/`false`, default `false` for custom and
plugin styles; every built-in keeps them) decides the opening line of the
system prompt while the style is active. With `true` the prompt keeps
`You are sxh, an autonomous coding agent.`; with `false` that line becomes
`You are sxh, an interactive agent that helps users according to your
"Output Style", which describes how you should respond to user queries.`
Any other value makes the file a reported problem.

The style of a session is the session configuration key `output_style`:

```json
{"method": "session.configure", "params": {"session_id": "ses_…", "output_style": "Explanatory"}}
```

An unknown name is rejected with `-32602`. An empty value or `default`
clears the key. The change is announced by `session.config_changed` and
applies from the next model call. Style files are read on every model call.
If the configured style's file has been removed, no style section is added
and `output_style.list` reports `current_missing: true`. `current_asked` is
the current style's name as the session or the settings file wrote it
(`terse` for the style `Terse`); it is absent when neither names a style.

### `output_style.list`

Role: observer. Params: `{session_id}`.

```json
{
  "styles": [
    {"name": "default", "description": "…", "source": "builtin", "keep_coding_instructions": true},
    {"name": "Proactive", "description": "…", "source": "builtin", "keep_coding_instructions": true},
    {"name": "Concise", "description": "…", "source": "builtin", "keep_coding_instructions": true},
    {"name": "Explanatory", "description": "…", "source": "builtin", "keep_coding_instructions": true},
    {"name": "Learning", "description": "…", "source": "builtin", "keep_coding_instructions": true},
    {"name": "poet:Haiku", "description": "…", "source": "plugin", "plugin": "poet",
     "keep_coding_instructions": false, "path": "/home/u/.sxh/plugins/poet/output-styles/haiku.md"},
    {"name": "Terse", "description": "Short answers", "source": "user", "keep_coding_instructions": false,
     "path": "/home/u/.sxh/output-styles/terse.md"}
  ],
  "current": "default",
  "problems": [{"path": "/home/u/project/.sxh/output-styles/bad.md", "message": "…"}]
}
```

`problems` lists style files that were skipped and why.

## Daemon configuration

| Key | Default | Meaning |
|---|---|---|
| `instructions.disabled` | `false` | load no instruction files |
| `instructions.read_claude_user` | `false` | also read `~/.claude/CLAUDE.md` |
| `instructions.user_dir` | `~/.sxh` (`$SXH_CONFIG_DIR` when that is set) | directory of the user's `AGENTS.md` and `output-styles/`. Older versions used the XDG configuration directory, which is moved into `~/.sxh` automatically ([storage layout](../cc-parity/claude-storage.md)) |
| `instructions.claude_user_dir` | `~/.claude` | directory of the user's `CLAUDE.md` |
| `instructions.max_file_bytes` | `0` | a file is cut there; `0` = sent whole (a file over 4 MiB is always left out) |
| `instructions.max_total_bytes` | `0` | bundle cap; `0` = none |
| `instructions.managed_file` | `/etc/sxh/instructions.md` | the administrator's file, loaded first |
| `instructions.exclude` | `[]` | globs on absolute paths of instruction files that are not loaded |
