# A long MCP call moved to the background in `-p` (r3m, 2026-12-21)

Re-probe of the auto-background text of an MCP call against Claude Code
2.1.353 (left open by a1 in round 2).

## How it was made

Offline, with the parity runner (`tests/parity`, scripted Messages API
stand-in, fresh home under /var/tmp, no log-in):
`parity-run -cc ~/.local/share/claude/versions/2.1.353 -sxh <sxh build>
-scenarios <dir with scenario-mcpbgp.json> -run '^mcpbgp'`, run from the
worktree root. The scenario is `-p` (text output) with
`CLAUDE_AUTO_BACKGROUND_TASKS=1`, `CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS=1500`
and a stdio MCP server (`slow-mcp.py`, in the scenario) whose `ping`
answers after 6 s. The model calls `mcp__slow__ping`, then says `done`.
`requests-<program>.txt` hold, per request to the stand-in, the tool
result or task notification it carried (extracted from the runner's
`result.json`).

## What it shows

- The text is unchanged from 2.1.346 (and the bundle strings around it
  are byte-identical in 2.1.351, 2.1.352 and 2.1.353): `MCP tool
  "slow/ping" is still running after 2s. It was moved to the background
  as task <id> and keeps running; you'll receive a notification with the
  result when it completes. You can keep working in the meantime. To stop
  it, use TaskStop with task_id "<id>". Note: it does not survive exiting
  this session.` sxh sends the same text with `Note: it does not survive
  a restart of sxh-daemon.` (recorded in knowledge/08-mcp.md).
- The variant `… after your reply, the call is likely cut off here and
  its result lost …` was not shown in this run (print mode with
  `CLAUDE_AUTO_BACKGROUND_TASKS`): `-p` waits for the task.
- Claude Code `-p` waits for the background MCP task after the reply and
  runs one more turn with its `<task-notification>` (`MCP task <id>
  (slow/ping) completed.`, `<result>pong</result>`); stdout `done\n\ndone`.
  sxh `-p` ended after the first reply (stdout `done`): its wait for
  background work (cmd/sxh/headless.go `bgWait.bgWork`) does not count MCP
  tasks.
