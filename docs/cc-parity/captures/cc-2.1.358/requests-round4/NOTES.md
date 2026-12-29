# Requests, fourth round (OWN-122)

Claude Code 2.1.358, run isolated: its own HOME and CLAUDE_CONFIG_DIR, a
dummy ANTHROPIC_API_KEY, ANTHROPIC_BASE_URL and the proxies on a dead
local port. The private directory is written `<t>`.

- `skipped-rules.txt`: `-p hi` with malformed permission rules in the
  user, project and local settings files and in `--settings`; the
  terminal (tmux, 110 columns) at start and `/status`.
- `model-auto-mode.txt`: the terminal (tmux, 120 columns) 14 s after
  `--model <id>` (header, warning and footer rows), Shift+Tab four
  times on claude-haiku-4-5, `--permission-mode auto` with it, and the
  init line of `-p` with `--permission-mode auto`.
