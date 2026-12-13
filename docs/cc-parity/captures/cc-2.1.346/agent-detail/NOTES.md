# Agent detail view and a finished agent: Claude Code 2.1.346 (knowledge 14, "Agent detail view")

Captured live on 2026-12-13 with Claude Code 2.1.346 (linux-x64 binary) in tmux
on a private socket (`tmux -S`), under `env -i` with HOME and
CLAUDE_CONFIG_DIR set to a copy of the onboarded parity home, the scratch
workspace `/tmp/gwp6a/ws` trusted, `ANTHROPIC_BASE_URL` pointing at a local
scripted stub of the Messages API and a dummy key. `*.txt` is
`capture-pane -p`, `*.ansi` is `capture-pane -e -p`. 2.1.346 starts in
fullscreen (alternate screen) by default; `CLAUDE_CODE_NO_FLICKER=0` gives
the classic renderer.

110x34, `--permission-mode default --allowedTools Bash`. The stub calls the
Agent tool (general-purpose, description "Count the files"); the subagent runs
two Bash calls of 30 s and 25 s and ends with a text. `-g` files are
fullscreen, `-h` files the classic renderer.

## Files

- `agent-run-tasks-*`: `/tasks` while the agent runs (its only task): the detail view.
- `agent-run-detail-*`: after Enter (the view closed).
- `agent-done-tasks-*`: `/tasks` after the agent finished: the list.
- `agent-done-detail-*`: after Enter on the finished agent.

## Facts

- The Agent call goes to the background at once: `⎿  Backgrounded agent (↓ to
  manage · ctrl+o to expand)`, then `✻ Waiting for 1 background agent to
  finish` and, at the end, `● Agent "Count the files" finished · 1m 7s`.
- Running, `/tasks` with one task opens the detail view directly:
  `Count the files` / `general-purpose · 11s · 150 tokens · 1 tool · Opus 5.5`
  / `Progress` / `› Bash(python3 -c "import time; time.sleep(30)"; ls)` /
  `Prompt` / the prompt / footer `← to go back · x to stop · f to foreground ·
  enter/space to close · esc to close`. There is no `Status` row.
- Finished, `/tasks` shows the list: `Background` / `  Completed` /
  `❯ ✔ Count the files   done · Opus 5.5` / `Earlier in this session (0)` /
  footer `↑/↓ to navigate · enter to view · esc to close`. Enter does not open
  a detail view: it opens the agent's own transcript (`› From main`, the
  prompt, its tool rows and its last text, the composer `Message
  @general-purpose…` under a rule that ends in the description). So a finished
  agent has no detail view, and nothing like a `Result` block.
- Not probed: an agent waiting for a permission answer.
