# Slash commands and their dialogs, Claude Code 2.1.358 (OWN-122)

Made on 2026-12-28 for the side-by-side comparison of every slash
command's screen in Claude Code 2.1.358 and sxh 0.1.123.

## How the captures were made

- Claude Code 2.1.358 ran isolated and offline: `env -i`, a new `HOME`
  and `CLAUDE_CONFIG_DIR`, a dummy `ANTHROPIC_API_KEY`,
  `ANTHROPIC_BASE_URL` on the parity stub (`tests/parity/cmd/parity-stub`),
  `HTTPS_PROXY` on a dead port, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`,
  `DISABLE_AUTOUPDATER=1`, `TERM=xterm-256color`, `TZ=UTC`.
- It ran in tmux (`tmux -S <private socket>`), in an empty folder
  `ws/proj` that is not a git repository, with the trust question
  answered. The model was the default (Opus 5.6), the mode auto.
- Each file is `tmux capture-pane -p` of the whole screen.
- The home path is replaced by `/home/xxxxxxxxx` and the host name by
  `hhhhhhhhhh` (same length). There are no keys or addresses.

## Files

- `120x40/<name>.txt`: the screen after typing the command and Enter in
  a 120x40 terminal. `120x40/<name>.esc.txt`: the screen after Esc.
  - `menu.txt`: the menu after typing `/`.
  - `<command>.txt` (`config`, `status`, `permissions`, `hooks`, `mcp`,
    `plugin`, `agents`, `model`, `effort`, `memory`, `context`, `usage`,
    `help`, `skills`, `theme`, `output-style`, `sandbox`): the command
    with no argument, each after `/clear`.
  - `b-<command>[_<argument>].txt`: the other commands and the bad
    arguments (`b-theme_nonsense` is `/theme nonsense`,
    `b-export__nonexistent_dir_x.txt` is `/export /nonexistent/dir/x.txt`).
  - `perm-tab1.txt` to `perm-tab6.txt`: `/permissions`, then Right once
    per file (Allow, Ask, Deny, Auto mode, Workspace, Recently blocked).
    These were taken after `/model sonnet` and `/effort high`.
- `80x24/<name>.txt`: the same in an 80x24 terminal, for the sixteen
  commands with no argument (not `mcp`).
- `clear-after.txt`: the screen after `/clear` (no `❯ /clear` row; the
  session's file still holds the command).

## What they showed

The facts are in `docs/cc-parity/knowledge/14-tui.md`, section "Changed
in / checked on 2.1.358 (OWN-122): slash commands and dialogs", and in
`docs/cc-parity/commands-audit.md` §16.

Not in files (read from the live screen at other sizes): the three
columns of the shortcuts (`?`) at 40 to 110 columns; `/permissions`
focus and hints while moving between the header and the list; the
settings each command wrote (`settings.json`, `settings.local.json`).
