# Claude Code 2.1.354 captures (OWN-104, 2026-12-22)

Made offline: `env -i`, a new `HOME` and `CLAUDE_CONFIG_DIR`, a dummy API
key, `ANTHROPIC_BASE_URL` on the local parity stub (`tests/parity/stub`),
`HTTPS_PROXY` on a dead port, no login. Home paths are scrubbed.

- `models/<model>.txt`: request options and system prompt of
  `claude -p "say hi" --model <model>`. A terminal session (tmux) of Opus
  and Sonnet differs from 2.1.353 in the same lines.
- `goal-evaluator/system-and-schema.txt`: the evaluator's request of
  `claude -p "/goal say hi, or stop after 2 turns"`: system prompt and
  output schema.
- `slow-command-reminder/reminder.txt`: the reminder of S353-11, seen in
  a live signed-in terminal session on Opus 5.6 (2.1.354 installed) while
  this study ran. It arrived as a system message after the tool results
  of turns with a long foreground command, and several times in one
  session. The trigger was measured later: 15 seconds of wall time
  (`told/*slow*.txt`).
- `print/`: print mode, its refusals, structured output, workflows, hooks
  and errors ([notes](print/NOTES.md), OWN-106).
- `goal/`, `stop-hooks/`, `prompt-hook-models/`, `subagent-results/`,
  `stop-all-agents/`: each with its own notes (OWN-106).
- `told/`: every text the models are told, about 400 runs
  ([notes](told/NOTES.md), OWN-112).
