# Settings dialog height (/config, /usage): Claude Code 2.1.346 (knowledge 14, "Settings dialog")

Captured live on 2026-12-13 with Claude Code 2.1.346 (linux-x64 binary) in tmux
on a private socket (`tmux -S`), under `env -i` with HOME and
CLAUDE_CONFIG_DIR set to a copy of the onboarded parity home, the scratch
workspace `/tmp/gwp6a/ws` trusted, `ANTHROPIC_BASE_URL` pointing at a local
scripted stub of the Messages API and a dummy key. `*.txt` is
`capture-pane -p`, `*.ansi` is `capture-pane -e -p`. 2.1.346 starts in
fullscreen (alternate screen) by default; `CLAUDE_CODE_NO_FLICKER=0` gives
the classic renderer.

## Files

- `config-c80x24`, `config-120x40`, `config-120x60`, `config-80x14`: `/config` in
  fullscreen (the default) at 80x24, 120x40, 120x60, 80x14. `usage-80x24`: `/usage`.
- `config-n80x24`, `config-n120x40`, `config-n120x60`, `config-n80x14`,
  `usage-n80x24`: the same with `CLAUDE_CODE_NO_FLICKER=0` (classic renderer).

## Facts

- Code (2.1.337 `xlt`): `contentHeight = inModal ? modalRows+1 : max(15, min(floor(rows*0.8), 30))`.
  In fullscreen every dialog sits in the modal slot: at most rows-2 screen
  rows (`lSe=2`), the first one a `▔` rule, so modalRows = rows-3 and the
  Settings content height is rows-2.
- Fullscreen, live: the dialog starts on screen row 3 (two transcript rows stay
  above it) and may reach the last row. Config list rows shown = rows-10:
  14 at 24 rows, 30 at 40, 4 at 14; at 60 rows all 45 settings show and the
  dialog ends at row 54 (natural height, top-aligned, blank rows below).
  Layout: rule, tab row, blank, search, blank, list, `↓ N more`, blank, footer.
  A short tab (Usage) keeps its natural height; the rest of the slot is blank.
- Classic renderer, live: the dialog (its `─` rule to the footer) takes exactly
  max(15, min(floor(rows*0.8), 30)) rows: 19 at 24 rows (11 settings), 30 at 40
  and at 60 (22 settings), 15 at 14 rows (7 settings; the top of the dialog
  scrolls off a 14-row screen). List rows = height-8. A short tab is padded to
  the same height. The `❯ /config` echo row and a blank row stay above it.
- Fullscreen modal width is columns-4, so the value column sits 2 cells further
  left than in the classic renderer at the same width.
