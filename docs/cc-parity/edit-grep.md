# edit_file, write_file and search_text as Claude Code's Edit, Write and Grep

Owner request (2026-12-06): align the behaviour of `edit_file`/`write_file`
and `search_text` with Claude Code. Reference: Claude Code 2.1.336 (its
`validateInput` of Edit and Write, its `readFileState`, and its Grep tool
over ripgrep). Requirements: TOOL-01, TOOL-02
(`docs/tui/research/requirements.md` §1.9a).

## Read before edit and write (TOOL-01)

Claude Code keeps, per conversation, the files the model has read (an LRU of
5000 entries). Edit and Write check it **before** the permission prompt.
2.1.336 refused a file the session had never read; **2.1.341 no longer does**
(checked live 2026-12-11 against the stub, every case below in a fresh
session; captures and the request log in
[captures/cc-2.1.341/read-state](captures/cc-2.1.341/read-state/)):

| Case | Claude Code 2.1.341 (live) | sxh |
|---|---|---|
| Existing file, never read: Edit | asks, then edits: `The file <path> has been updated successfully.` (no note) | same |
| Existing file, never read: Write | asks, then writes: `… has been updated successfully. (file state is current in your context — no need to Read it back)` | same |
| Edit again after an Edit of a file never read | no note; with the note once the file changed on disk meanwhile (even a touch) | same (`unseen` entry) |
| A line range read (`limit`, `offset`), then Edit | asks, edits, no note | same |
| A line range read, then Write | asks, writes, with the note | same |
| A Read cut at the token cap (`[Truncated: PARTIAL view …]`), then Write | `File has not been read yet. Read it first before writing to it.`, no prompt | same |
| A Read cut at the token cap, then Edit | asks, edits, no note | same |
| Whole read, then Edit | with the note | same |
| Whole read, file touched (same text) | Edit and Write go on, with the note | same (content compared) |
| Whole read, file changed, Edit still applies | asks, applies: `(note: the file had been modified on disk since you last read it — the edit applied cleanly, …)` | same |
| Whole read, file changed, old_string gone | `File has been modified since read, either by the user or by a linter. Read it again before attempting to write it.`, no prompt | same |
| Whole read, file changed, Write | `File has been modified since read, …`, no prompt | same |
| Range read, file touched or changed, Edit applies | applied with the stale note | same |
| Range read, file changed, old_string gone / Write | `File has been modified since read, …` | same |
| New file: Write | `File created successfully at: <path>` with the note | same |
| New file: Edit with an empty old_string | `The file <path> has been updated successfully.` with the note | same (was "File created successfully") |
| Missing file, old_string not empty | `File does not exist. Note: your current working directory is <cwd>.` | same |
| Existing file, empty old_string | `Cannot create new file - file already exists.`, no prompt | same |
| Bash command matching WRITE_COMMAND_MARKERS after a read file changed | the result ends with `[This command modified 2 files you've previously read: sub/q.txt, s1.txt. Call Read before editing.]` (after the output, or alone); other commands (`echo x >> f`, `python3 -c …`) add nothing | same (TOOL-118) |
| `cat <file>` through Bash, then Edit | the Edit's result has the note, also after a later change on disk | same for `cat` and one file operand (the form checked live; `cat -n`, several files and pipelines are not counted) |
| `head`, `grep`, `sed -n` through Bash, then Edit | no note | same |
| Compaction | read state emptied | same (`builtin.ForgetFileReads`, called by `history` after the compaction commit) |
| Subagent | its own empty state | same (a child session has its own id) |
| MultiEdit | not a tool in 2.1.341 (the request's tool list has none) | none |

Found on the way (Read, TOOL-20, not changed here): on a Read cut at the token
cap, Claude Code 2.1.341 counts the tokens with the API's count_tokens. It then
sends the `[Truncated: PARTIAL view — <absolute path>: …]` banner as a separate
mid-conversation system message after the tool result. sxh estimates the count
locally and appends the banner to the result (see the note at the end of
[matrix.txt](captures/cc-2.1.341/read-state/matrix.txt)).

WRITE_COMMAND_MARKERS (bundle 2.1.341): `--write|--fix|--in-place|--auto-correct|\bg?sed\b.*\s-[a-zA-Z]*i|\brun\s+format\b|\brun\s+fix\b|\b(yarn|pnpm)\s+format\b|\blint:file\b|\blint:fix\b|\bblack\b|\bisort\b|\bruff\s+format\b|\bcargo\s+(fmt|fix)\b|\brustfmt\b|\bgo\s+fmt\b|\bterraform\s+fmt\b|\bdprint\s+fmt\b|\bswiftformat\b|\bphpcbf\b`.
The note lists every read file whose modification time is past its read,
not only those this command changed (live: a `--fix` command that touched
another file listed `s1.txt`, changed by an earlier `>>`).

Edit's other refusals, word for word: `No changes to make: old_string and
new_string are exactly the same.`, `String to replace not found in file.`,
`Found N matches of the string to replace, but replace_all is false. …`,
`Cannot create new file - file already exists.`, `File does not exist. Note:
your current working directory is <root>.`

Implementation: `internal/tools/builtin/filestate.go` (read state),
`fs.go` (`read_file` records reads, `writeFile.refusal`, `editFile.plan`),
`internal/tools/context.go` (`Validator`), `internal/tools/executor.go`
(validation before the gate).

## search_text as Grep (TOOL-02)

`search_text` takes Grep's input: `pattern`, `path`, `glob`, `type`,
`output_mode` (`files_with_matches` default, `content`, `count`), `-A`,
`-B`, `-C`/`context`, `-n` (default true), `-i`, `-o`, `multiline`,
`head_limit` (default 250, 0 for unlimited), `offset`. Numbers and booleans
are also taken as strings, as Claude Code's schema coerces them.

Output, as Claude Code formats rg's:

- files_with_matches: `Found N files` (with ` limit: N, offset: N` when
  paginated), then the paths, newest modification time first; `No files
  found`.
- content: `path:N:line` for a match, `path-N-line` for context, `--`
  between groups; no path when the search is one file; lines longer than
  500 columns become `[Omitted long matching line]`; `[Showing results with
  pagination = limit: N]` when cut.
- count: `path:N` per file, then `Found N total occurrences across M files.`

File selection is ripgrep's with Claude Code's flags (`--hidden
--no-follow`, VCS folders excluded): `.rgignore`, `.ignore`, `.gitignore`
(inside a git work tree), `.git/info/exclude`, the global excludes file,
glob overrides and rg's default type table (`grep_ignore.go`,
`grep_types.go`). Binary files (a NUL byte) are skipped unless given by
name.

Compatibility: the parameters of earlier versions (`query`, `regex`,
`max_hits`) still work; `query` alone is a literal whose default output is
`content`. The TUI shows `Grep(<pattern>)`, falling back to `query`.

## Remaining differences

- sxh searches in Go (RE2 syntax) instead of running ripgrep (Rust regex):
  look-around and backreferences are refused in both; small syntax
  differences remain (for example `\Z`).
- Claude Code's time limit on rg is replaced by the call's context; a cut
  search starts with the same "stopped before it finished" note.
- Claude Code's Edit also matches curly quotes in `old_string` against
  straight ones in the file; sxh matches bytes exactly.
- The tool names stay sxh's (`edit_file`, `write_file`, `search_text`); the
  permission rule aliases `Edit`, `Write` and `Grep` map to them.
