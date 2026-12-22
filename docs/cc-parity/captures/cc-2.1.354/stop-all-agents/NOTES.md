# Background agents the user stops

Claude Code 2.1.354, offline (2026-12-22, OWN-106): `env -i`, a new `HOME`
and `CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port. Scripted
answers. The files list, per request, what was new in its messages; the
user name in paths is replaced by a placeholder.

- `requests.txt`: ctrl+x ctrl+k twice; Ctrl+C on the idle session, then
  a prompt; `x` on one agent in the agents panel.
- Rows: `∷ Background agents stopped`, then per agent `● Task "kid1" was
  stopped by the user` (at once for the shortcut, under the next prompt
  for Ctrl+C); for `x`: `● Agent "kid1" was stopped by user`.
