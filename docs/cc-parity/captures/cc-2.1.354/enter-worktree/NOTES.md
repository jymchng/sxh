# EnterWorktree: when it asks (D354-80, OWN-112, 2026-12-22)

Made as in [../edit-write-rules](../edit-write-rules/NOTES.md).

- `wt1`: outside a git repository; `wt4`, `wt5` in plan and acceptEdits mode.
- `wt2`, `wt3`, `wt6`: in a repository, and from a worktree.
- `wt7` to `wtc`: a worktree elsewhere (`far`) and a link to it below the
  managed folder, in acceptEdits, bypassPermissions, with an allow rule, in
  plan mode, dontAsk and with an ask rule. The allow rule does not lift the
  question.
- `xw-*.txt`, `xa.txt` to `xe.txt`: ExitWorktree with `discard_changes`.
  It asks only when work would be lost, naming it; an allow rule for the
  tool (`xa`) and bypassPermissions (`xb`) run it, dontAsk refuses.
- `wt8`, `wtd`, `wte`, `wtf` (bypassPermissions): a link below the managed
  folder that leads out of it is refused, and so is a worktree elsewhere for
  a session that is in a worktree; after ExitWorktree it is entered again.
