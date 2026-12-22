# What a parent reads of its subagents

Claude Code 2.1.354, offline (2026-12-22, OWN-106): `env -i`, a new `HOME`
and `CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port. Scripted
answers. The files list, per request, what was new in its messages; the
user name in paths is replaced by a placeholder.

- `foreground.txt`, `background.txt`: results and notifications.
  `subagent_tokens` is the last request's input, output and cache.
- `limit.txt`: the third agent with a limit of two.
- `max-turns.txt`: the result of an agent stopped at its `maxTurns`
  before it wrote anything (run t3).
- `declined.txt`: a declined call of a subagent. The bundle's longer
  text (" Carry on with the rest of your task, and say in your report
  that the user declined this.") did not appear in eight probes.
- `usage-limit.txt`: the notice of an agent the plan's limit stopped,
  and the resumed run. A plain 429 and a 500 do not lead to "You were
  paused".
- `list-agents.txt`: ListAgents alone, and with two subagents and a
  second session.
