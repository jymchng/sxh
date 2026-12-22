# Wildcards, git options and variables in shell commands (OWN-112, 2026-12-22)

Claude Code 2.1.354, made as in [../edit-write-rules](../edit-write-rules/NOTES.md):
`claude -p` offline, one Bash call per step; `ASK` is a question to the SDK
host (`--permission-prompt-tool stdio`), except in `pg7`, a plain `-p`, where
a refused command is `ERR`.

- `pg1`, `pg3`, `pg5`: rules on commands. touch, mkdir, rm, rmdir, mv, cp,
  `sed -i` and tee with a wildcard in what they write ask all the same, even
  where the rule has that wildcard (`Bash(touch s/a?)`); chmod does not.
- `pg2`, `pg6`: `Bash` or `Bash(*)` runs them.
- `pg4`, `pg7`: no rules. git with an option before its subcommand (`-C`,
  `--no-pager`, `--no-optional-locks`, `-P`, `--version`) asks; `git -C .
  status` runs with `Bash(git -C:*)`.
- `echo $HOME` runs in `pg7` and in the terminal (seen live in manual mode,
  no file kept), but is asked about in `pg4`: only an SDK host is asked, and
  not with a rule on echo (`pg3`). `echo $#` and `echo $!` ask in `pg1` and
  `pg3`.
