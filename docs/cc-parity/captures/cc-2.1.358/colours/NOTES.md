# Colours, Claude Code 2.1.358 (OWN-122, second round)

Made 2026-12-28, offline: each program under `env -i` with a new `HOME`
and `CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port and
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, in tmux (`tmux -S`, a
private socket, `terminal-features` with `RGB` so the pane keeps 24-bit
colour, `TERM=xterm-256color`). `TMUX` is not in the program's
environment. The captures are `tmux capture-pane -p -e`. The lab's home
path is replaced by one of the same length (`/HOME/.cache/…`). Only
Claude Code's side is kept here; sxh was captured on the same screens and
compared cell by cell.

- `levels.txt`: the colour level by environment. The trust dialog was
  started with each set of variables and its first colour read from the
  capture (`38;2;255;193;7` = rgb, `38;5;220` = 256, `93` = 16, no SGR =
  none). The same file is the table of
  `internal/tui/term` `TestColorLevelAsClaudeCode`.
- `screens/<theme>.<depth>/`: a tour of the screens in every theme
  (`dark`, `light`, both daltonized, `dark-ansi`, `light-ansi`) at 256
  colours and with `COLORTERM=truecolor` (`true`), 100x46. `start`;
  `tools`, `tools-detail` (Bash, a failed Read, a Read; ctrl+o);
  `edit-prompt`, `edit-done`, `write-prompt`, `write-done` (a Go file);
  `bash-prompt`, `bash-rejected`, `fetch-prompt`; `markdown`; `think`;
  `ask`; `apierr`; `cmd-<name>` after `/status`, `/config`, `/model`,
  `/theme`, `/help`, `/context`, `/permissions`, `/memory`, `/mcp`,
  `/agents`, `/hooks`, `/doctor`, `/cost`, `/usage`; `mode-1`…`mode-4`
  (shift+tab); `bang`, `bang-ls`, `bang-done` (`!ls`); `at`,
  `help-panel`, `draft`; `spin-1`…`spin-4` (a reply held open, at 1, 4,
  12 and 24 s) and `interrupted`.
- `syntax/<theme>.<depth>/`: per language (`js ts py go rs java c cpp cs
  rb php sh sql html css json yaml`) `fence-<lang>` (the snippet as a
  fenced block of an answer), `write-<lang>` (written with Write, the
  detailed transcript open) and `edit-<lang>` (an Edit replacing one
  line by the whole snippet), 110x60, in `dark` at both depths and in
  `light` at 256 colours. The fixtures of
  `internal/tui/transcript/testdata/cc-2.1.358-syntax` are read from
  `fence-*` and `write-*` of `dark.256` and from `write-*` of
  `light.256`.
- `spinner/`: the spinner row sampled about every 40 ms (seconds since
  the first sample, a tab, the row with its SGR). `sp1`, `sp2`: a held
  reply with the built-in verbs; `sv1`, `sv2`: with `spinnerVerbs` set to
  one verb of 3 and of 30 letters (the shimmer's cycle by width); `ss1`,
  `ss2`: a reply that streams slowly, and 22 s of silence in the dark
  theme (the stall); `q1`, `q2`: a Bash tool sleeping 25 s at 256
  colours (the verb swells); `q3`, `q4`: `prefersReducedMotion`;
  `st-<theme>`, `st6-<theme>`: 22 s of silence in the other themes at
  24-bit and at 256 colours.

Third round (terminal, 2026-12-28), in `dark` and `light` at both depths
only: `cmd-config-list` (`/config`, Down twice: the cursor in the list),
`slash` (`/co` typed: the command menu) and `slash-2` (Down once more).
In these runs the `Auto-update channel` value is the long `disabled (set
by env: CLAUDE_CODE_DISABLE_NONESSENTIAL_T…`, and the name column of
`/config` is 34 cells where the earlier `cmd-config` has 44. sxh was
captured beside each and compared row by row: `/config`, `/status` (the
selected tab), the command menu, AskUserQuestion and the detailed
transcript have the same colours in all four.
