# Auto mode rules reminder: where its lists come from, when it is sent (D353-97)

Claude Code 2.1.353, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy API key, `ANTHROPIC_BASE_URL` on the local
parity stub (`tests/parity/stub`), no login. Interactive sessions in
tmux (`--permission-mode auto`, model `claude-opus-5-5`), one `-p` run,
and one run with a subagent (`amag`). Rules were put in user, project
and local settings and in `--settings`, a different entry in each, to
see which are shown. `../auto-mode-rules/` holds the triage's first
capture of the block.

`requests.txt`: for every request of the runs `am1` to `am8` and
`amag`, how many blocks hold the rules, the first blocks of the request,
and the last such block as a JSON string.

What it shows:

- The block is the first block of the prompt's user message, before the
  instructions reminder and the attribution reminder.
- Sent with the first auto mode prompt (also `-p`; a subagent's first
  message has it after the coordinator's words). Sent again, whole, with
  the next prompt after the lists change, and after a compaction. Not
  sent again after leaving and entering auto mode with the same lists.
  Not sent in other modes, nor when all lists are empty.
- The block ends with a line end only when the prompt's text follows it
  directly.
- `autoMode.hard_deny` and `autoMode.soft_deny`: user settings and
  `--settings` only (project and local entries are not shown), user
  first. `$defaults` is not listed.
- Deny rules: user, project, local, `--settings`, in that order, each
  once. `Bash(*)` reads `Bash`, `Write(*)` reads `Write`, `Task(Plan)`
  reads `Agent(Plan)`. Whole `WebFetch` and `WebSearch` rules are left
  out, as are whole-tool rules from `--settings` (`Edit`, `Glob(*)`,
  `Bash`) and a rule written with spaces around it.
- After leaving auto mode on this model the notice reads `## Exited
  Auto Mode` / `You have exited auto mode. Resume using the dedicated
  tools for file reads, searches, and edits.`
