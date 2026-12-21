# EnterWorktree / ExitWorktree result texts: curly quotes (OWN-098)

How made (2026-12-21): the parity runner (`tests/parity`, scripted
Messages API stand-in, fresh home, offline, no log-in), Claude Code 2.1.353,
`scenario.json`, `-p --output-format stream-json
--dangerously-skip-permissions`, scratch folder /var/tmp/cc353left:

1. an earlier `-p` run makes the repository (`git init`, one empty commit);
2. `EnterWorktree {name: "wt"}` (new), `ExitWorktree {action: "keep"}`,
   `EnterWorktree {path: ".claude/worktrees/wt"}` (existing, by path),
   `ExitWorktree {action: "keep"}`, `EnterWorktree {name: "wt"}` (the name
   exists: resumed), `ExitWorktree {action: "remove", discard_changes: true}`.

`tool-results-353.txt`: the six tool results as the last request carried
them (`is_error`, then the text).

Every path and the branch are in curly quotes (“…”):

- `Created|Entered|Resumed worktree at “<path>” on branch “<branch>”.`
  (Resumed: then ` A worktree with this name already existed …`), then
  ` The session is now working in the worktree. Use ExitWorktree to leave
  mid-session, or exit the session to be prompted.`
- `Exited worktree. Your work is preserved at “<path>” on branch
  “<branch>”. Session is now back in “<folder>”.`
- `Exited and removed worktree at “<path>”. Session is now back in
  “<folder>”.`

The bundle holds the sentences without the quotes (`Entered worktree at `,
`Your work is preserved at`, `Session is now back in`): the quotes are added
around the values at run time.

sxh: internal/application/worktree_session.go (`curlyQuote`,
`onBranchText`); tests internal/agents TestEnterExitWorktreeMovesSession,
TestEnterExistingWorktreeByPath, TestExitWorktreeAndTmuxSession,
TestEnterNestedWorktreeAsksForTrust. The TUI
shows the result text as it is (no parsing): internal/tui/transcript
TestWorktreeToolLines renders both the quoted and the older unquoted text.
