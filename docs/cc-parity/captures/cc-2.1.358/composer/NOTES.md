# Input box and conversation, Claude Code 2.1.358 beside sxh (OWN-122)

Made 2026-12-28, offline: `env -i`, a new `HOME` and `CLAUDE_CONFIG_DIR`
per run, a dummy key, `ANTHROPIC_BASE_URL` on the parity stub
(`tests/parity/stub`), `HTTPS_PROXY` on a dead port,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `DISABLE_AUTOUPDATER=1`, no
login. Both programs ran in tmux (`tmux -S`, 100x50 or 100x40,
`TERM=xterm-256color`), the same keys sent to both, the stub answering a
keyword in the prompt with a scripted tool call or text. The home path is
replaced by one of the same length.

- `*.cc.ans`, `*.sx.ans`: `tmux capture-pane -e` of Claude Code and of sxh
  (dev 8e7e787e, before the fixes) on the same screen.
- `diff-edgo`: an Edit of a Go file (keywords, numbers, strings, a
  comment, a changed word). `diff-edpy`: an Edit of a Python file, a
  Write of a new Go file, a one-character Edit. `diff-t3`: an Edit of a
  line wider than the screen, a Write over an existing file.

## Second batch (2026-12-28): prompts, markdown, themes, narrow screens

Made the same way (tmux, both programs on the parity stub, `capture-pane
-p` for `.txt` and `-p -e` for `.ans`; home path replaced by a
same-length placeholder). `cc` is Claude Code 2.1.358, `sx` is sxh.
Captures named before a fix show sxh as it was; the ones marked "after"
show it with the fix.

| File | What |
| --- | --- |
| `pp_kedsm`, `pp_kwritenew` | Edit and Create file prompts, 100x40 (before) |
| `pp_kpcomp2` | `cp a.txt b.txt; touch c.txt`: the answer about its commands (before) |
| `pp_kpout` | Read outside the working directories (before) |
| `pp_knb` | a NotebookEdit that failed (before) |
| `code` | code blocks: Go, Python, shell, no language, JSON, diff, a wide line (before) |
| `w_over` | Write over an existing file in manual mode: the prompt `Overwrite file`, the diff, `Do you want to overwrite a.txt?` (before) |
| `w_pipe` | `touch p.txt \| tee log.txt`: a pipeline keeps the folder answer |
| `w_pedgo` | the Edit prompt of a Go file (after: equal rows and colours) |
| `n_edw`, `n_edw2` | a wide Edit at 60x24: the prompt, then the conversation (after: equal) |
| `v_unk` | an unknown fence language, a tab in prose, nested ordered lists, links (before the label row and bare URL fixes) |
| `y_n2`, `y_n3` | the auto mode default question after Space, then after `j`, `x` (Claude Code keeps the space: `❯  jx`) |
| `y_edpy` | light theme, an Edit of a Python file (after, except `self` and the padding's colour) |
| `s_at`, `s_int` | the `@` menu after `/clear`; a shell interrupted with Esc |
| `x_tbl`, `x_code` | `CLAUDE_CODE_NO_FLICKER=1` at 60x30: a wide table and a wide code line. Claude Code draws the table as records and wraps the code: no sideways scrolling in this setup (tmux, gateway base URL) |
| `theme-<theme>.<256\|true>.<kedgo\|kedpy>.cc.ans` | Claude Code only: the Edit diffs in the six themes, 256 colours and truecolor (`COLORTERM=truecolor`), from which the palettes of `internal/tui/transcript/diffcolor.go` and the theme's diff tokens were read |
