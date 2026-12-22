# The feedback of a blocking Stop or SubagentStop hook

Claude Code 2.1.354, offline (2026-12-22, OWN-106): `env -i`, a new `HOME`
and `CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port. Scripted
answers. The files list, per request, what was new in its messages; the
user name in paths is replaced by a placeholder.

- `feedback.txt`: both events say "Stop hook feedback:", in the
  `<system-reminder>` for hook output. A command hook is named by its
  command, a prompt hook by its prompt, a goal by its condition. The text
  is not escaped.
