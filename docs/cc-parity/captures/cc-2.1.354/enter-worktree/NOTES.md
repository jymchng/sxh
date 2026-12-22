# EnterWorktree: when it asks (D354-80, OWN-112, 2026-12-22)

Made as in [../edit-write-rules](../edit-write-rules/NOTES.md).

- `wt1`: outside a git repository; `wt4`, `wt5` in plan and acceptEdits mode.
- `wt2`, `wt3`, `wt6`: in a repository, and from a worktree.
- `wt7` to `wtc`: a worktree elsewhere (`far`) and a link to it below the
  managed folder, in acceptEdits, bypassPermissions, with an allow rule, in
  plan mode, dontAsk and with an ask rule. The allow rule does not lift the
  question.
