# AskUserQuestion in small windows: Claude Code 2.1.346 (diff row D345-24)

Captured live on 2026-12-13 with Claude Code 2.1.346 (linux-x64 binary) in tmux
on a private socket (`tmux -S`), under `env -i` with HOME and
CLAUDE_CONFIG_DIR set to a copy of the onboarded parity home, the scratch
workspace `/tmp/gwp6a/ws` trusted, `ANTHROPIC_BASE_URL` pointing at a local
scripted stub of the Messages API and a dummy key. `*.txt` is
`capture-pane -p`, `*.ansi` is `capture-pane -e -p`. 2.1.346 starts in
fullscreen (alternate screen) by default; `CLAUDE_CODE_NO_FLICKER=0` gives
the classic renderer.

One question (header Approach) with four options, each with a description
that wraps to three lines at 80 columns. `ask4-<session>-<k>` is the screen
after k presses of Down. Sessions: `s10` 80x10, `s8` 80x8, `s40` 40x12 (all
fullscreen), `n10` 80x10 classic renderer, `80x16` 80x16 fullscreen.

## Facts

- The selected option always stays on screen, with its whole description.
  The list shows a window of options around the selection; in the three small
  sizes that window is one option.
- 80x16: `❯ 1. Option one` + description, then `↓ 4 more` (grey, indent 4),
  two blank rows, footer.
- 80x10 and 80x8: only the selected option shows; the row under it reads
  `+4 more options` (grey 246, indent 2) and stays the same for every
  selection (1 to 4). When the top of the dialog is cut, that row becomes
  ` ↑ 2 more lines · +4 more options` (yellow 220, indent 1): at 80x8 the rule
  and the `Ask · Approach` row are cut and the first screen row is blank.
- 40x12: the question is drawn behind a dim `│` bar and only its last line
  shows; the list has `↑ N more` above and `↓ N more` below the selected
  option (grey 246, indent 4); ` ↑ 4 more lines` (220) above the footer; the
  footer drops `↑/↓ to navigate`: `enter to select · esc to cancel`.
- On `5. Type something else` (the input row) the description is gone, so
  the whole dialog fits again; footer `↑/↓ to navigate · enter to submit ·
  ctrl+g to edit in Vim · esc to cancel`. Down does not wrap past it.
- Classic renderer 80x10: the same, with ` ↑ 1 more line · +4 more options`.
