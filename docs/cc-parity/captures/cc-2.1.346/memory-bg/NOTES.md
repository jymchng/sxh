# /memory Auto-memory in a background session: Claude Code 2.1.346 (knowledge 02, "/memory dialog")

Captured live on 2026-12-13 with Claude Code 2.1.346 (linux-x64 binary) in tmux
on a private socket (`tmux -S`), under `env -i` with HOME and
CLAUDE_CONFIG_DIR set to a copy of the onboarded parity home, the scratch
workspace `/tmp/gwp6a/ws` trusted, `ANTHROPIC_BASE_URL` pointing at a local
scripted stub of the Messages API and a dummy key. `*.txt` is
`capture-pane -p`, `*.ansi` is `capture-pane -e -p`. 2.1.346 starts in
fullscreen (alternate screen) by default; `CLAUDE_CODE_NO_FLICKER=0` gives
the classic renderer.

User settings `{"autoMemoryEnabled": false}`. Background session:
`claude --bg 'cap-hello go'`, then `claude attach <id>` (`bg-*`). Foreground
session in the same workspace (`fg-*`). 110x34, fullscreen.

## Files and facts

- `bg-memory`: `/memory` in the attached background session with the setting
  off. Under the row `Auto-memory  off` there is a grey (246) line, indent 4:
  `off · can't be turned on here; use a session started outside Claude Code`.
- `bg-memory-up`: the Auto-memory row focused. The footer is `↑/↓ to navigate ·
  esc to close`: no `space to toggle`. Space and Enter do nothing; settings.json
  is unchanged; no notice and no transcript line.
- `fg-memory`, `fg-memory-up`, `fg-memory-enter`: the foreground session has no
  such line, the footer on the row is `↑/↓ to navigate · space to toggle · esc
  to close`, and Enter (or Space) turns it on and writes
  `"autoMemoryEnabled": true`.
- `bg-after-fg-on`, `bg-memory-setting-on`: after the foreground session turned
  the setting on, the open dialog of the background session did not change;
  reopened, it shows `Auto-memory  on`, the row `Open auto-memory folder` and
  no refusal line.
- `bg-memory-on-up`, `bg-memory-on-space`: with it on, the background session
  offers `space to toggle`; Space turns it off (writes `false`), and the
  refusal line and the footer without `space to toggle` are back at once.
- `bg-final`: closing records `❯ /memory` / `⎿  Closed memory`.
- The string `Auto-memory is still off for this session` (2.1.346 string table,
  next to `Memory is still paused from`) did not show in any of these steps.
