# A background session in a repository with no commits (D353-61)

Changelog 2.1.353: "Fixed background sessions being unable to edit files
in a git repository with no commits; they now edit the folder directly
until the first commit".

## How it was made

Offline, with the parity runner (`tests/parity`, scripted Messages API
stand-in, fresh home, no log-in) and `scenario.json`, `-p --output-format
stream-json`, user settings `permissions.allow` = Bash, Write, Edit,
EnterWorktree, ExitWorktree. An earlier `-p` run in the same folder runs
`git init` (no commit). The session is made a background one with
`CLAUDE_CODE_SESSION_KIND=bg` in its environment (what `claude --bg` sets
for the session it starts; `--dangerously-skip-permissions` is not
honoured there, hence the allow rules). The scripted model then calls, in
turn: Write `one.txt`; EnterWorktree `wt`; Write `two.txt`; Bash
(`git add -A . && git commit -m first`); Write `three.txt`; EnterWorktree
`wt2`; Bash (`pwd; git worktree list`).

- `tool-results-bg-352.txt`, `tool-results-bg-353.txt`: the tool results
  as the next request carried them, 2.1.352 and 2.1.353.
- `tool-results-not-bg-353.txt`: the same script without the variable
  (an ordinary session), 2.1.353.

## What they show

| step | 2.1.352 (bg) | 2.1.353 (bg) | 2.1.353 (not bg) |
|---|---|---|---|
| Write before EnterWorktree | refused: `This background session hasn't isolated its changes yet. …` | the same | written |
| EnterWorktree, no commits | error `Failed to resolve base branch "HEAD": git rev-parse returned no commit for HEAD (for example in a new repository, or on a branch without a commit yet), so Claude Code has nothing to base a worktree on. It may also be that the git that Claude Code runs (which may not be the one in your shell) is not working. Running git status in this repository may show more.` | error `No worktree was made because this repository has no commits yet. Until its first commit, you can edit files in place, so retry any edit that was refused for lack of a worktree. If an edit is refused that way later, call EnterWorktree again. If it is still refused, the file is probably in a nested git repository: cd there, then call it.` | the 2.1.352 text |
| Write after it | refused | written in the folder itself | written |
| Write after the first commit | refused | refused again (the guard's text) | written |
| EnterWorktree after the first commit | (no commit was made: nothing to add) | `Created worktree at “…/.claude/worktrees/wt2” on branch “worktree-wt2”. …` | the same |

So in 2.1.353 the edit in place is opened by the EnterWorktree call that
finds no commit, not by the missing commit alone, and it ends with the
first commit.
