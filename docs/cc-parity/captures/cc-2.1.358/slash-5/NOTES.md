# Slash commands, fifth round (Claude Code 2.1.358)

Made on 2026-12-29 with Claude Code 2.1.358 in tmux at 120x40, dark
theme, under `env -i` with a private HOME (shown as `/HOME`), a dummy
API key and a local stub for the model that answers `ok done` to
everything. `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`,
`--permission-mode default`. One session, the commands typed one after
the other after a first prompt `say hi`; each file is the screen after
the command (Esc closes a dialog before the next one).

| File | Screen |
|---|---|
| `branch.txt` | `/branch`, then `/branch side` |
| `btw.txt` | `/btw what is two plus two` |
| `bug-feedback.txt` | `/bug`, `/feedback` |
| `changelog.txt` | `/changelog` |
| `keybindings-editor.txt` | `/keybindings`: the template in vim |
| `keybindings-list-agents.txt` | after `:q`, and `/list-agents` |
| `plan.txt` | `/plan` twice |
| `plan-shift-tab-3.txt` | then shift+tab three times |
| `resume.txt`, `rewind.txt` | `/resume`, `/rewind` |
| `sandbox-exclude-bogus.txt` | `/sandbox exclude "npm run"`, `/sandbox bogus` |
| `subtask.txt` | `/subtask`, `/subtask count the lines` |
| `statusline-fork.txt` | `/statusline`, `/fork` |
| `compact.txt` | `/compact` |
| `background-exit.txt` | `/background` in a session that never opened the agents view |
| `plan-fresh.txt` | another session: `/plan` before any prompt |
| `plan-description.txt` | that session: `/plan`, `/plan open`, `/plan make a list`, shift+tab once |

Not in files, seen in the same lab: after ← (the agents view) and Esc,
`/background` opens the agents view with `Your session moved to the
background · enter to open · esc to return · ctrl+c twice to exit and
keep it running`. `/exit` after launches with one flag each prints
`claude <the flag> --resume <id>` for `--model sonnet --verbose`,
`--debug`, `--permission-mode default`, `--allowedTools Bash`,
`--disallowedTools Bash`, `--tools Bash`, `--append-system-prompt hello`,
`--fallback-model sonnet`, `--agent general-purpose`, and
`claude --resume <id>` for `--effort high --settings {}` and
`--name zed`.
