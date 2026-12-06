# edit_file, write_file and search_text as Claude Code's Edit, Write and Grep

Owner request (2026-12-06): align the behaviour of `edit_file`/`write_file`
and `search_text` with Claude Code. Reference: Claude Code 2.1.336 (its
`validateInput` of Edit and Write, its `readFileState`, and its Grep tool
over ripgrep). Requirements: TOOL-01, TOOL-02
(`docs/tui/research/requirements.md` §1.9a).

## Read before edit and write (TOOL-01)

Claude Code keeps, per conversation, the files the model has read (an LRU of
5000 entries). Edit and Write check it **before** the permission prompt:

| Case | Claude Code | sxh |
|---|---|---|
| Existing file, never read | `File has not been read yet. Read it first before writing to it.` | same text, refused before the gate (`tools.Validator`) |
| Read only in part (output cut) | refused as not read | same (`partial`: read_file cut at `max_bytes`) |
| A line range read (`offset`/`limit`) | counts as a read | same |
| Changed on disk since read | `File has been modified since read, either by the user or by a linter. Read it again before attempting to write it.` | same text; modification time in whole ms, then content compare when the whole file was read (an unchanged text passes) |
| Edit on a changed file that still applies | applied, with a note to re-read | same note appended to the result (files inside the working directories only) |
| New file | no read needed | same (`write_file`, or `edit_file` with an empty `old_string`) |
| After a write or an edit | the new text counts as read | same |
| Compaction | read state emptied | same (`builtin.ForgetFileReads`, called by `history` after the compaction commit) |
| Subagent | its own empty state | same (a child session has its own id) |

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
