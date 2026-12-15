# Bash prompt of a skill's script, Claude Code 2.1.346 (OWN-066, 2026-12-15)

Live, tmux 120x40 (60 and 80 where stated), throw-away HOME and
CLAUDE_CONFIG_DIR, ANTHROPIC_BASE_URL on the recording stub of
`../../cc-2.1.346/hooks-p1/stub.py` (it plays `[[tool Bash {...}]]`), dummy
key, manual (default) mode. Skill `page-check` in `~/.claude/skills` with a
bundled `scripts/start.mjs`. `/var/tmp/skp/cc` is the scratch folder.

`skill-script-default.txt`: `SK=<skill dir> && node $SK/scripts/start.mjs css
--page software` asks with the ordinary Bash prompt: no reason line, no risk
line, the command behind the `│` gutter (it is over 80 columns), options
Yes / Yes, and switch to auto mode / No.

## Reason line by command

| Command | Reason line |
|---|---|
| `SK=/x && node $SK/a.mjs` | none |
| `SK=/x; node $SK/a.mjs` | none |
| `export SK=/x && node $SK/a.mjs` | none |
| `SK=/x && node $SK/a.mjs $HOME` | none |
| `SK=$HOME/x && node $SK/a.mjs` | none |
| `SK=/x && cd /tmp && node $SK/a.mjs` | none |
| `SK=/x && node "$SK/a.mjs"` | none |
| `node $HOME/a.mjs`, `cd /tmp && node $HOME/a.mjs`, `cd /tmp && node a.mjs` | none |
| `SK=~/x && node $SK/a.mjs` | Tilde in assignment value — bash may expand at assignment time |
| `SK=/x && node ${SK}/a.mjs`, `node ${HOME}/a.mjs` | A variable in braces in this command can't be checked before it runs |
| `node $SK/a.mjs`, `SK=/x node $SK/a.mjs`, `SK=$(pwd) && node $SK/a.mjs` | A variable in this command can't be checked before it runs |
| `cd /tmp && SK=/x && node $SK/a.mjs css`, `node a.mjs && SK=/x && node $SK/a.mjs` | A variable in this command can't be checked before it runs |
| `node $HOME/a.mjs $1`; `node $X/a.mjs` for PWD, USER, TMPDIR, PATH, SHELL, CLAUDE_PROJECT_DIR, LANG, FOO | A variable in this command can't be checked before it runs |

## Command box

| Width | Command | Box |
|---|---|---|
| 120 | `node a…` of 40-80 columns | no gutter |
| 120 | 81-112 columns | `│ ` gutter, one row |
| 120 | `node a` newline `node b` | gutter, two rows |
| 80 | 79 columns (`node` + 74 a) | no gutter, `node` / `  aaa…` (word break) |
| 80 | `node` + 80 a | gutter, rows of 76 (`node ` + 71 a / 9 a) |
| 80 | `node aaaa … qqqq` (89) | gutter, `node aaaa … nnnn` / ` oooo pppp qqqq` (the break's space starts the row) |
| 60 | 58 columns | one row; 59: `node` / `  aaa…` |
| 60 | `node` + 60 a | no gutter, `node ` + 53 a / 7 a (rows of 58) |

sxh: internal/tui/dialogs/permission.go shellGutter, shellWrap
(TestShellBoxAsClaudeCode); internal/permissions/check.go variableReason
(TestVariableReasonAsClaudeCode).
