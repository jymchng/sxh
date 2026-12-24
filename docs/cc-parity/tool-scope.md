# Tool path scope: sxh against Claude Code 2.1.336

Owner question (2026-12-06): "Many sxh tools are restrictive because they are
workspace bounded. Are Claude Code tools similar? If not, align sxh tools to
Claude Code tools."

Answer: no. Claude Code's file tools take any absolute path. A path outside
the working directories is not refused: the permission system decides it. It
asks in default, acceptEdits and plan mode and allows in bypassPermissions.
Deny rules, ask rules and protected paths still apply. Before this change,
sxh's file tools refused any path outside the workspace roots with `path …
escapes workspace root …`, whatever the mode. sxh now does what Claude Code
does (branch `worktree-agent-toolscope`, requirement PERM-22).

Sources:

- The 2.1.336 bundle (`/root/.local/share/claude/versions/2.1.336`, text
  from `strings -n 8`, searched with Python). Function names are the
  minified ones in that build.
- Live tmux checks on 2026-12-06 against Claude Code (Haiku, project
  `/tmp/ccproj`, two model calls) and against sxh (gpt-6-luna on the local
  gateway).

## 1. Claude Code

### 1.1 Working directories

The working directories are the start directory plus
`additionalDirectories` (settings), `--add-dir` and `/add-dir`. In the
bundle, `kf(path, ctx, spellings)` tests "inside a working directory" and
`additionalWorkingDirectories` holds the added ones. Every check covers each
spelling of the path. `ei(path).spellings` lists the path as written and
where its symbolic links land (`landing`), so a link that leaves the working
directories counts as outside (`B1e`, `dxt`: "…, which is outside the allowed
working directories").

### 1.2 Read, Glob, Grep (read permission, `iP`)

The Read description says: "Reads a file from the local filesystem. You can
access any file directly by using this tool. Assume this tool is able to read
all files on the machine." `file_path` must be absolute. Glob's `path` is
"The directory to search in. If not specified, the current working directory
will be used"; Grep's is "File or directory to search in (rg PATH)". Both are
checked with the same read permission on that path, and `Read(path)` rules
cover them. The validator warns that `Glob(x)` rules never match.

Order in `iP`:

1. Read deny rules, on every spelling: `Permission to read <p> has been
   denied.`
2. Files Claude Code never reads (saved transcripts, and others).
3. `blockReadsOutsideWorkingDirectories` (setting, off by default): this
   refuses reads outside the working directories in every mode.
4. Network-path checks (UNC, `/net`, `/Network`, `/.vol`): these ask.
5. Read ask rules: `Claude requested permissions to read from <p>, but you
   haven't granted it yet.`
6. If the edit permission (`m0`) would allow the path, the read is allowed.
7. **Inside a working directory: allow.**
8. Claude Code's own files (tool results, task output files) are allowed.
9. Read allow rules (`dln`) allow, and must cover every spelling.
10. Otherwise **ask**, with the message `Claude requested permissions to read
    from <p>, but you haven't granted it yet.` (`$l`) and the reason type
    `workingDir`.

Live (manual mode, `/tmp/ccproj`, Read `/tmp/ccout.txt`):

```
 Read file
 Read(/tmp/ccout.txt)
 Do you want to proceed?
 ❯ 1. Yes
   2. Yes, allow reading from /tmp during this session
   3. No
```

### 1.3 Write, Edit, NotebookEdit (edit permission, `m0`)

1. Session allow rules for the path.
2. Edit ask rules: `Claude requested permissions to write to <p>, but you
   haven't granted it yet.`
3. Safety checks (`hme`): protected files and directories (`.git`,
   `.claude`, `.vscode`, shell rc files, …) ask with reason type
   `safetyCheck`, even in bypassPermissions.
4. Plan mode: `Cannot write to <p> while in plan mode.`
5. **acceptEdits and inside a working directory: allow.**
6. Edit allow rules: allow.
7. Inside a working directory: ask. **Outside: ask** (`$l("write to", …)`;
   for a link that lands outside, the message adds where it lands).

The pipeline after `checkPermissions`: content ask rules and `safetyCheck`
asks survive bypassPermissions, and a `workingDir` ask does not. The bundle
shows this in `zZe`: `case "path-mode-ask": return
o.mode==="bypassPermissions"`. bypassPermissions therefore allows reads and
writes outside, and a bare tool allow rule (`Read`, `Edit`) allows them in
the other modes too.

Live (acceptEdits, Write `/tmp/ccnew.txt`):

```
 Create file
 ../ccnew.txt
 Do you want to create ccnew.txt?
 ❯ 1. Yes
   2. Yes, and always allow access to /tmp for this session (shift+tab)
   3. No
```

Option 2 adds `/tmp` as a working directory for the session and switches to
acceptEdits.

### 1.4 Bash

Commands may touch any path. The OS sandbox confines them only when the
sandbox is on. Two parts of Claude Code depend on the working directories:

- **Working directory reset.** In `r1o`, after a command whose final cwd is
  outside the working directories, the shell goes back to the original cwd
  and appends `Shell cwd was reset to <dir>`. Live: `! cd /etc && pwd`
  printed `/etc`, then `Shell cwd was reset to /tmp/ccproj`. The next `!
  pwd` printed `/tmp/ccproj`.
- **Path validation.** For path commands (`NFr`: cd, ls, find, mkdir,
  touch, rm, rmdir, mv, cp, cat, head, tail, sort, uniq, wc, cut, paste,
  column, tr, file, stat, diff, awk, …), an argument outside the working
  directories asks:
  - Read commands say `<cmd> in '<p>' was blocked. For security, Claude Code
    may only <verb> the allowed working directories for this session:
    <dirs>.`
  - Other commands say `<cmd> in '<p>' needs approval. The path is outside
    the working directories for this session (<dirs>). Allowing runs the
    command as written.` (`fRn`).

  A content allow rule (`Bash(cat:*)`) does not cover such a command
  (`bashAllowRuleOverridable` holds only inside). A bare `Bash` allow rule
  and bypassPermissions do cover it.

### 1.5 Settings that change this

- `permissions.additionalDirectories`, `--add-dir` and `/add-dir` add
  working directories.
- `blockReadsOutsideWorkingDirectories` (opt-in) refuses outside reads in
  every mode.
- `Read(//abs/**)`, `Edit(//abs/**)` and `Read(~/x/**)` rules allow, ask or
  deny outside paths.

## 2. Comparison

"WD" means the working directories: the workspace root plus the added
roots.

| sxh tool | Claude Code tool | sxh before | sxh now | Claude Code |
|---|---|---|---|---|
| `read_file` (alias `Read`) | Read | WD only (+ the session's own command logs) | any path; outside WD: ask (default/acceptEdits/plan), deny (dontAsk), allow (bypass); session logs read without asking | any absolute path; outside WD asks, bypass allows; own task outputs allowed |
| `write_file` | Write | WD only | any path; outside WD asks in every mode but bypass (plan denies) | same; plan: "Cannot write to … while in plan mode" (asks) |
| `edit_file` | Edit, MultiEdit | WD only | as `write_file` | as Write |
| (none) | NotebookEdit | — | — | as Write |
| `list_directory` | (no LS tool in 2.1.336; Bash `ls`) | WD only | any path; outside WD asks as a read | `ls` outside WD asks (path validation) |
| `search_files` | Glob | primary root only, no path parameter | `path` parameter (default: the workspace root), any directory; outside WD asks as a read; `Read(path)` rules cover it | `path` parameter, read permission on it |
| `search_text` | Grep | primary root only, no path parameter | `path` parameter (directory or file); outside WD asks as a read | `path` parameter (rg PATH), read permission |
| `execute_shell` | Bash | any path; the cwd is reset to the workspace root when it leaves the roots; asks by default | the same, and a command grant (`cat *`) no longer covers a command naming an absolute or `~` path outside WD (it asks) | any path; cwd reset (`Shell cwd was reset to …`); path validation asks outside WD |
| `process_*`, `monitor` | TaskStop, Monitor | the workspace root as cwd | unchanged | — |
| `git_*`, `create_worktree`, `remove_worktree` | (Bash git) | primary root | unchanged (repository tools) | — |
| client file APIs (`workspace.*`, `@` completion) | — | roots only | unchanged (these are not model tools) | — |

What is kept in every mode, on both spellings of a path:

| Safety property | Claude Code | sxh now |
|---|---|---|
| Deny rules win, bypass included | yes | yes (`Read(//etc/**)` also denies a search below `/etc` and a link that lands there) |
| Ask rules ask in every mode | yes | yes (settings ask rules) |
| Protected paths ask even in bypass | `.git`, `.claude`, `.vscode`, `.idea`, `.husky`, shell rc files, … | `.git`, `.sxh`, `.claude`, `.vscode`, `.idea`, `.husky`, `.ssh`, rc files, … Inside WD the components below the root are checked; outside WD every component is checked |
| Symlinks resolved before the check | yes (`spellings`, `landing`) | yes (`Locate`: as written and with the links of the longest existing prefix resolved); an allow rule must cover both spellings |
| The tool's own state never written | daemon, jobs, shell-snapshots folders | the daemon's state (PERM-20), checked on both spellings |

## 3. What changed in sxh

- `tools.PathScoper` and `tools.PathInfo` (`internal/tools/scope.go`). The
  executor asks the tool, before the gate, which path the call touches: as
  written, absolute, with its links resolved, read or write, outside or not,
  or a session-internal file. It also asks for the working directories. Both
  go to the gate in `CheckRequest.Path` and `CheckRequest.WorkingDirs`.
  `CallContext.Gated` tells the tool that a gate decided. A tool that runs
  without a gate (direct calls in tests) still keeps to the workspace.
- `workspace.Locate`, `RealPath`, `WorkingDirs`, `ReadFileAt`,
  `WriteFileAt`, `ListDirAt`, `SearchFilesIn` and `SearchTextIn`.
  `Resolve`, the boundary-checked path, is unchanged for the client APIs and
  the git and worktree tools.
- The file tools use these functions. `write_file` and `edit_file` write the
  target of a symbolic link (before, they replaced the link with a file) and
  keep the mode of a file they overwrite. The search tools take `path`, and
  hits outside the workspace root are named by absolute path. The tool
  descriptions say that relative and absolute paths are fine and that
  outside paths ask.
- `internal/permissions/outside.go`, `Evaluate`:
  - acceptEdits allows edits only inside WD.
  - A call outside asks unless one of these allowed it: a rule whose
    resource pattern covers the path, or a settings or configuration rule
    on the tool. The default effect and tool-wide grants do not count. The
    verdict source is `working_dirs`.
  - Rule matching covers every spelling.
  - Grant options for the directory use Claude Code's labels.
  - An outside write has medium risk and no "switch to acceptEdits" option.
  - Shell commands are checked with `ShellOutsidePath`.
- The `Read(path)` settings rule now covers `search_files` and `search_text`
  through their `path`.
- Capability `tool_paths_outside`. Documentation: `docs/protocol/permissions.md`
  ("Paths outside the working directories"), `docs/tools.md`.

sxh already had additional working directories (`session.add_dir`,
`--add-dir`, `/add-dir`, `permissions.additionalDirectories`), and they are
the working directories the gate uses.

Live check of sxh (default mode, workspace `/tmp/ts/ws`):

```
 Read file
 /tmp/ts/out/secret.txt
 sxh requested permissions to read from /tmp/ts/out/secret.txt, but you haven't granted it yet. It is outside the working directories
 (/tmp/ts/ws).
 Do you want to proceed?
 ❯ 1. Yes
   2. Yes, allow reading from /tmp/ts/out during this session
   3. Yes, and always allow reading from /tmp/ts/out in this workspace
   4. No, and tell sxh what to do differently (esc)
```

After option 2, a read of another file in `/tmp/ts/out` ran without a
prompt. In acceptEdits, `write_file /tmp/ts/out/new.txt` asked with `sxh
requested permissions to write to …` and `Yes, and always allow access to
/tmp/ts/out for this session`. The file was written after approval. `! cd
/tmp && pwd` followed by `! pwd` printed `/tmp/ts/ws`, so the reset works.

## 4. Remaining differences

Note (2026-12-24): this study is of 2026-12-06 with marks up to wave 3A.
The tools have had Claude Code's names since 2026-12-07 (`Read`, `Write`,
`Edit`, `Glob`, `Grep`, `Bash`; [tool-audit.md](tool-audit.md)), so the
snake_case names above are the old ones. Three points of the list below
no longer hold, and the current status of each permission fact is in
[knowledge/04-permissions-and-modes.md](knowledge/04-permissions-and-modes.md):

- The reason no longer adds "It is outside the working directories (…)":
  it is Claude Code's sentence, with the target of a link that leaves the
  working directories when there is one (`internal/permissions/outside.go`
  outsideReason).
- The TUI shows `Shell cwd was reset to <dir>` as a row under the result
  (`internal/tui/transcript/tool.go` shellNotes).
- `permissions.blockReadsOutsideWorkingDirectories` exists: the file tools
  then refuse reads outside the working directories in every mode
  (`internal/permissions/outside_reads.go`; TestEvaluateOutsideReads,
  TestCheckOutsideReadsChoice).

- The prompt names sxh, not Claude. sxh adds the working directories to the
  reason ("It is outside the working directories (…)"), and Claude Code's
  dialog does not.
- Claude Code's write option (`Yes, and always allow access to <dir> for
  this session`) adds the directory as a working directory and switches
  to acceptEdits; so does sxh since wave 3A
  ([permission-prompts](permission-prompts.md)). The read option is a
  session rule on the directory.
- A search outside WD, or a path whose links lead elsewhere, is approved
  once only. Its resource is the query, so no glob grant can name the
  directory.
- Shell path validation follows Claude Code 2.1.339 since wave 3A:
  relative arguments of path commands are resolved against the shell's
  directory (a `cd` at the start of the command moves it), read commands
  use the read wording ("was blocked. For security, sxh may only …") and
  write commands the `needs approval` wording. A command whose directory
  is not known (no recorded shell directory) is not checked for relative
  arguments.
- The edit diff is shown in the prompt for a file outside WD, as in
  Claude Code, since wave 3A: the preview is computed through the path
  scoper before the decision.
- The sxh TUI does not show the shell's cwd reset note for `!` commands
  (Claude Code shows `Shell cwd was reset to <dir>`). The model-facing note
  is `[cwd reset to <dir>: …]`. Its wording belongs to the shell and TUI
  owners.
- `blockReadsOutsideWorkingDirectories` has no sxh equivalent. Use a deny
  rule (`Read(//**)` with allow rules) or dontAsk.
- The network-path checks (UNC, `/net`, `/Network`, `/.vol`) are not
  implemented. They concern macOS and Windows automounts.
- `read_file` reads the daemon's own files outside the session's internal
  set (the database, the HTTP token) if the user approves or the session is
  in bypassPermissions. Claude Code also has files it never reads (saved
  transcripts). The shell could read them anyway, so sxh adds no separate
  read denial.
