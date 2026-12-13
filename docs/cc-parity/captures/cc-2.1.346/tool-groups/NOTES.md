# Tool groups: git operations and hook rows, Claude Code 2.1.346 (REND-24)

Captured live on 2026-12-13 with tmux (`tmux -S`), under `env -i` with a
copy of the onboarded template home, a recording stub on 127.0.0.1 and
the dummy key. One scripted turn runs a commit, `ls`, a Read and a
`git merge --no-ff side` in a fresh repository. Paths are shown as
`/tmp/probe/c/<case>/ws`.

| File | What |
|---|---|
| done.txt, done.ansi | The finished turn, 100x40: one group row, `Committed 1abb2b9, merged side, read 1 file, listed 1 directory`. |
| verbose.txt | The same turn with ctrl+o: each call with its output. |
| verbose-posthooks.txt | A second run with two PostToolUse hooks configured, ctrl+o: every call carries `⎿  2 PostToolUse hooks ran`. |

## Facts

- A Bash command that committed, pushed, merged or opened a pull request
  is named in the group's label by what it did, with the short commit id
  or the branch, and is not counted in `ran N shell commands`.
- The first part of the label starts with a capital letter; the parts
  are joined with `, `.
- Hooks that ran without output do not end a group: with PreToolUse and
  PostToolUse hooks the collapsed turn still reads one group row. The
  detailed view shows `N PostToolUse hooks ran` under each call and no
  row for the PreToolUse hooks of a call.
- sxh: `internal/tui/transcript/group_git.go`, `group.go`,
  `hook_rows.go`; tests `group_git_test.go`.
