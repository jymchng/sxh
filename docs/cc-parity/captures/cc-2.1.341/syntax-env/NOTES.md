# Theme picker syntax row and CLAUDE_CODE_SYNTAX_HIGHLIGHT: Claude Code 2.1.341 (OWN-014 P6)

## How the captures were made

2026-12-12, Claude Code 2.1.341 (the linux-x64 binary) in tmux on a private
socket (`tmux -S`), with HOME and CLAUDE_CONFIG_DIR set to a fresh copy of an
onboarded parity home under `/tmp/salvtui/c/<case>/home`, the workspace
`/tmp/salvtui/c/<case>/ws` trusted, `ANTHROPIC_BASE_URL` pointing at a local
scripted stub of the Messages API (it answers a prompt `cap-<name> go` with a
fixed script of text, thinking and tool calls), a dummy key, never logged in.
`*.txt` is `capture-pane -p`, `*.ansi` is `capture-pane -e -p` (colours).
The code read beside the captures is the 2.1.337 bundle (2.1.341 ships
bytecode; its strings were checked to be the same).

`/theme` at 100x40.

- `picker.txt`: `Syntax theme: Monokai Extended (ctrl+t to disable)`.
- `after-ctrl-t.txt`: Ctrl+T gives `Syntax highlighting disabled (ctrl+t
  to enable)` and writes `"syntaxHighlightingDisabled": true` to the user
  settings.
- `env-picker.txt`: started with `CLAUDE_CODE_SYNTAX_HIGHLIGHT=0`:
  `Syntax highlighting disabled (via CLAUDE_CODE_SYNTAX_HIGHLIGHT=0)`.
- `env-after-ctrl-t.txt`: Ctrl+T changes nothing there, and the settings
  file stays `{}`: the environment decides.

sxh: `cmd/sxh/terminal.go` (the variable and its `SXH_SYNTAX_HIGHLIGHT`
twin), `internal/tui/dialogs/themepick`, `internal/tui/app/cmd_theme.go`.
