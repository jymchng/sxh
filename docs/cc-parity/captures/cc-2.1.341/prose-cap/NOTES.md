# maxProseWidth on thinking: Claude Code 2.1.341 (OWN-014 P6)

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

Settings `{"maxProseWidth": 60}`, 100 columns; the stub sends a thinking
block and a long answer.

- `collapsed.txt/.ansi`: `  Thought for 10s` (dim 246, the time bold); the
  answer wraps at 60 cells.
- `expanded.txt/.ansi` (ctrl+o): the thinking is `∴ ` (246) and the text
  in faint (SGR 2, not italic), **also 60 cells wide**, continuation lines
  at indent 2, with no `Thought for` header above it.

The recap row (`※ recap: …`) has the same cap in the 2.1.337 code (a box
with maxWidth = maxProseWidth beside the glyph); it was not produced live.

sxh: `internal/tui/transcript/items.go` (thinkingRows, recapLine); test
TestMaxProseWidthCapsRecapAndThinking.
