# OWN-066 live checks (sxh 0.1.92 + worktree-agent-skillprompt, 2026-12-15)

sxh TUI in tmux (`tmux -S`, 120x40), isolated HOME `/var/tmp/skp/live/home`,
workspace `/var/tmp/skp/live/proj`, gateway `localhost:4000`, model
`gpt-6-luna`, manual (default) mode. Compared with Claude Code 2.1.346's
captures in `../claude-code/skill-script-default.txt` and
`../../cc-2.1.346/protected-paths/prompt-*.txt`.

| Capture | What | Claude Code 2.1.346 | Result |
|---|---|---|---|
| skill-script-default.txt | `/page-check` runs `SK=<home>/.sxh/skills/page-check && node $SK/scripts/start.mjs …` | `skill-script-default.txt`: Bash command box with `│` gutter, no reason line, no risk line, Yes / switch to auto / No | same |
| git-hooks-default.txt | Write `.git/hooks/pre-commit` | `prompt-git-hooks-default.txt`: no reason, no warning, focus Yes, `Yes, and switch to accept edits … (shift+tab)` | same |
| home-skill-write-default.txt | Write `~/.sxh/skills/page-check/notes.md` | `prompt-home-skill-default.txt`: `Yes, and allow Claude to edit files in its ~/.claude folder for this session` | same (sxh's name and folder) |
| home-folder-grant-session.txt | after that answer, Write `~/.sxh/other.txt` | `session-home-folder-grant.txt`: written without asking | same |
| credentials-read-default.txt | Read `~/.sxh/credentials.json` | ordinary outside read (matrix-read.tsv, `.credentials.json`) | same: `Yes, allow reading from <dir> during this session` |
| credentials-write-refused.txt | Write `~/.sxh/credentials.json` after the `~/.sxh` folder answer | `.credentials.json` refused in every mode | refused: `sxh keeps the API keys `sxh auth set` stored here; tools cannot write them` |

The file box first showed the path as the model gave it (gpt-6-luna
passes absolute paths); Claude Code shows it relative to the working
directory (`.git/hooks/pre-commit`, `../.claude/skills/usk/new.md`).
Fixed (internal/tui/dialogs fileIntent); git-hooks-default.txt and
home-skill-write-default.txt were captured again after the fix.
