# /config in narrow windows: Claude Code 2.1.346 (diff row D345-24)

Captured live on 2026-12-13 with Claude Code 2.1.346 (linux-x64 binary) in tmux
on a private socket (`tmux -S`), under `env -i` with HOME and
CLAUDE_CONFIG_DIR set to a copy of the onboarded parity home, the scratch
workspace `/tmp/gwp6a/ws` trusted, `ANTHROPIC_BASE_URL` pointing at a local
scripted stub of the Messages API and a dummy key. `*.txt` is
`capture-pane -p`, `*.ansi` is `capture-pane -e -p`. 2.1.346 starts in
fullscreen (alternate screen) by default; `CLAUDE_CODE_NO_FLICKER=0` gives
the classic renderer.

Fullscreen; `config-w<columns>` is `/config` at that width (30 or 20 rows).
`config-w40-down4`: 40 columns after four presses of Down.

## Facts

- 54 columns and wider: two columns. The name field is 34 cells up to 68
  columns, 36 at 74, 42 at 80 and 44 at 120 (modal width minus 34, between 34
  and 44). A longer name wraps inside the name field and its continuation
  line is indented 2 more (`Continue automatically at usage` / `  limit`);
  the value stays on the first line and is cut with `…` when it does not fit
  (`Switch automatica…` at 60, whole at 68).
- 52 columns and narrower: stacked. Each setting is its name on one line
  (wrapped at the modal width, continuation at the same indent 4) and its
  value on the next line, indented 6 (`      on`, `      auto (400k tokens) ›`).
  Nothing is cut. The selected setting has `❯` on its first line and its name
  lines and value in the selection colour 153.
- 40 columns: the tab row wraps (`Stats` on a second line under the tabs).
