# Slash commands m–z, Claude Code 2.1.341 and sxh (2026-12-11)

Live captures of the slash commands whose names start with m–z, taken
side by side in tmux (160×50): `cc-*` is Claude Code 2.1.341, `sx-*` is
sxh before the fixes of branch `worktree-agent-slashmz`. Both ran
isolated (fresh HOME and config directory, `env -i`, the parity stub on
127.0.0.1 as the API, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, a
blocking HTTPS proxy, a dummy key, model `gpt-6-luna`). Nothing reached
Anthropic.

- `<tool>-<command>.txt` / `.raw`: the screen with the dialog open (plain,
  and with SGR colours); `-esc.txt`: after Esc.
- `<tool>-argN.txt`: commands with arguments (`/model xyz-unknown`,
  `/rename my-name`, `/output-style Concise`, `/output-style nope`,
  `/model default`, `/sandbox status`).
- `menu.txt`, `sxmenu.txt`, `*-hints*.txt`: the `/` menu and the argument
  hints.

The home directory and the host name are replaced by same-length
placeholders.
