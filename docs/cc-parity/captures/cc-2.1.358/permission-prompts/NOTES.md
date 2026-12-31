# Permission prompts and the reasons of shell commands (Claude Code 2.1.358, OWN-139)

Made 2026-12-31 with the parity harness (recording stub, no network, a new
home a run), `--permission-mode default`, tmux at 120x50 and 60x24. The runs'
folders are written `<ws>` and `<run>`.

- `prompts.txt`: whole prompts: gutter, long and two-line descriptions, a
  command of 300 letters, Write of 30 and 100 lines and of nothing, hidden
  characters, the comment's keys (`cmdwords-<key>`).
- `prompt-reasons.txt`: for some 220 commands, what stands between the
  rules, the reason, the answers.
- `print-reasons.txt`: some 500 commands under `-p`, the command as JSON
  and what the model reads (cut at 400 characters). A command that ran
  shows its output.

To record again: `python3 scripts/parity/gen-oddscreen.py <folder>`, then
`parity-run … -run 'scrperm|prnreason|prnsecond|prnthird'`.

What was learned: `docs/cc-parity/knowledge/04-permissions-and-modes.md`
("Shell commands that cannot be checked") and `14-tui.md` ("Permission
prompts"). Tests: `TestUncheckedCommand`, `TestReadOnlyCompound358`,
`TestUncheckedAnswers`, `TestPermissionLayout358`,
`TestPermissionCommentKeys358`.
