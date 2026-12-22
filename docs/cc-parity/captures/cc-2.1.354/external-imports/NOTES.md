# External CLAUDE.md imports (D354-96, OWN-112)

Claude Code 2.1.354, offline (new HOME, dummy key, the parity stub). `B`
is the test folder, `B/w` the project, `B/out` a folder beside it.

- `question-answers.txt`: the terminal (tmux, 110x40). `CLAUDE.md` holds
  `@in/i.md @lnk/x.md @../out/y.md @v.md @../out/none.md`, `lnk` is a link
  to `B/out`, `v.md` a link to `B/out/v.md`, `y.md` imports `z.md`, and
  `.claude/rules/a.md` imports `r.md`. Yes and No (Enter, Esc), then a
  second start each time: it is asked once. `RECORD` is the project's
  entry in `.claude.json`, `SENT` the marker texts found in the requests.
- `config-row.txt`: the same project answered No, then /config's
  "External CLAUDE.md includes" row, which opens the question again. The
  Yes there reaches the next session: this session keeps the instructions
  it started with.
- `print-mode.txt`: `claude -p`, each line one run: where it ran and what
  `.claude.json` said, and which files reached the request. Nothing is
  asked and nothing is said. External is everything outside the working
  directory: a repository's other folders when started in a subfolder,
  and `--add-dir` folders. The answer is read from the repository's root
  (for a linked worktree the main one), outside git from the folder
  itself. The user's own CLAUDE.md imports from anywhere. A `CLAUDE.md`
  that is itself a link to an outside file loads unasked; a rule file
  that is one does not.
