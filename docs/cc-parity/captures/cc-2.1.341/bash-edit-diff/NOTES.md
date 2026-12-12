# The files a Bash call changed (bashEditDiff): Claude Code 2.1.341 (OWN-014 P10)

## How the captures were made

2026-12-12, Claude Code 2.1.341 (the linux-x64 binary) in tmux on a private
socket (`tmux -S`), with HOME and CLAUDE_CONFIG_DIR set to a fresh copy of an
onboarded parity home under `/tmp/salvtui/c/<case>/home`, the workspace
`/tmp/salvtui/c/<case>/ws` trusted, `ANTHROPIC_BASE_URL` pointing at a local
scripted stub of the Messages API (it answers a prompt `cap-<name> go` with a
fixed script of text, thinking and tool calls), a dummy key, never logged in.
`*.txt` is `capture-pane -p`, `*.ansi` is `capture-pane -e -p` (colours).
The code read beside the captures is the 2.1.337 bundle (2.1.341 ships
bytecode; its strings were checked to be the same).

Settings `{"bashEditDiffEnabled": true}` (the view is otherwise on only in
auto mode), a git workspace with `tracked.txt` and `gone.txt` committed,
100 columns, `--allowedTools Bash`.

## Files and what they show

- `edit.txt/.ansi`: one command changes, creates and deletes a file. Under
  the command's output, one `⎿` block per file: `Created created.txt +1`,
  `Deleted gone.txt -1`, `Updated tracked.txt +1 -1` (the path bold and
  relative to the working directory; `+N` in the added colour, `-N` in
  the removed colour), each followed by its numbered diff lines; then dim
  `⎿  (files that changed while this command ran, by the command or by
  another process; a convenience view, not a review or audit of the
  command)`. The call keeps its own `● Bash(…)` row: it is not folded into
  "Ran 1 shell command".
- `edit-verbose.txt` (ctrl+o): absolute paths.
- `git.txt/.ansi`: the command has a `git checkout -b` step: only the
  header (`Updated tracked.txt +1`) and dim `⎿  (a git step in this command
  can move the working tree, so these may be its changes, not edits)`; the
  hunks show in `git-verbose.txt`. No "(ctrl+o to expand)" after the note
  in 2.1.341 (a 2.1.336 session transcript had it). The explanation row
  shows under the first view of a session and, with ctrl+o, under each.
- `many.txt`: eight created files: five with their diffs, then
  `⎿  … +3 files changed` and the paths. `many-verbose.txt`: all paths.

## From the 2.1.337 code (strings present in 2.1.341)

- At most 40 diff lines **per file** before `… +N lines` (ctrl+o shows
  all); the view is laid out in columns−12 cells.
- Without ctrl+o at most 3 of the remaining paths are named, then
  `+N more`; a deleted one has a dim ` (deleted)`.
- No file with a diff: `N files changed (binary, mode only, too large, or
  hidden by a Read rule)`, plus ` (part of the diff is unavailable)`.
- `(file diff skipped for this git command)`; `(file diff unavailable for
  this command)`, `(file diff unavailable for this command; N files
  changed)`, and with another command running `… changed in this
  repository while it ran, by it or by other commands)`;
  `(another command ran in this repository at the same time; a change
  made by either may show under either result)`.
- A "git step that can move the tree" is a simple command of the line
  whose git subcommand is checkout, switch, stash, pull, merge, rebase,
  reset, restore, clean, cherry-pick or revert.

sxh: `internal/tui/transcript/tool_basheditdiff.go`; tests
TestBashEditDiffRows, TestBashEditDiffMoreFilesAndGitStep, TestGitMovesTree.
