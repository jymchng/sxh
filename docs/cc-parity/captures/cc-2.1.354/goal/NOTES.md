# /goal in 2.1.354

Claude Code 2.1.354, offline (2026-12-22, OWN-106): `env -i`, a new `HOME`
and `CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port. Scripted
answers. The files list, per request, what was new in its messages; the
user name in paths is replaced by a placeholder.

- `requests.txt`: a goal that ends by its own limit, and the re-prompt
  after a turn the API failed. The evaluator's system prompt and schema
  are in `../goal-evaluator/`.
- 8,001 characters: `Goal condition is limited to 8000 characters (got
  8001)`.
- Esc, timed in a terminal: one Esc on an idle session cancels neither a
  pending re-prompt nor the idle check-in. Esc that interrupts a running
  turn drops the check-in: none came in the next 2 minutes (2.1.353: one
  about a minute later).
- Bundle only: `<system-reminder>\nIf only the user can remove what
  blocks you, pause the goal with `. No probe showed where it is sent.
