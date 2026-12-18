# hubfollow: respawn, stop, classification and needs (Claude Code 2.1.351)

Probe of 2026-12-18 (owner rule "follow what Claude Code does"). Claude
Code 2.1.351 ran offline: scratch HOME and CLAUDE_CONFIG_DIR, dummy
ANTHROPIC_API_KEY, the parity stub as ANTHROPIC_BASE_URL, HTTPS_PROXY to
a dead local port, `env -i`, interactive in tmux (`tmux -S`), screens
taken with `capture-pane -e`. Home paths and the host name are replaced
with same-length placeholders. The bundle rules were read in
bundle-2.1.337.js (plain JavaScript) and their strings checked in
bundle-2.1.351.js.

## Captures

| File | What |
|---|---|
| `cc-stop-armed.ansi` | Ctrl+X on a working session whose background agent (Agent, `run_in_background`) runs: `stopped · ctrl+x again to remove` |
| `cc-stopped.ansi` | the same, a moment later: Completed `∙ … stopped`; the worker process and its agent are gone (state.json: `stopped`, tempo idle) |
| `cc-daemon-stopped.ansi` | `claude daemon stop` while a session was at work: after the daemon is back, Completed `∙ … stopped` |
| `../hubstate/cc-04-killed.ansi` | the worker process killed (previous probe): `exit -1; respawning`, then `> Continue from where you left off. Note: …` |

sxh after the change (pty checkpoints of tests/tui
`TestHubRespawnsACrashedTurnLikeClaudeCode`,
`TestHubDaemonStopReadsStoppedLikeClaudeCode` and
`TestHubStopEndsBackgroundAgentsLikeClaudeCode`, 80x24):

| File | What |
|---|---|
| `sxh-after-respawning.*` | the daemon killed mid-turn and started again: Working `✻ … exit -1; respawning` |
| `sxh-after-respawned.*` | after the respawn delay the turn went on and finished: Completed with its answer |
| `sxh-after-daemon-stopped.*` | the daemon stopped (SIGTERM) mid-turn: Completed `∙ … stopped` (was `interrupted`) |
| `sxh-after-agents-working.*` | a session whose two background agents run: Working |
| `sxh-after-agents-stopped.*` | Ctrl+X on it: Completed `∙ … stopped`, the agents' turns ended |

## Bundle evidence

- Respawn (worker class: `onExit`, `scheduleRespawn`,
  `doSpawnUnlessSettledOnDisk`): `kt=1e4` respawn delay, `nt=20` starts,
  `ct=5000` with a streak of 3 fast crashes, `si=300000` uptime that
  resets the count, roster patch `{state:"crashed", detail:"exit N;
  respawning"}`, env `CLAUDE_CODE_RESUME_INTERRUPTED_TURN=1` and
  `CLAUDE_CODE_RESUME_PROMPT` = `ti` ("Continue from where you left off.
  Note: this session was automatically restarted after its process exited
  unexpectedly; the user has not sent a new message since the restart.
  Re-verify anything time-sensitive (branch state, running processes,
  prior partial work) before continuing."), pushed as a meta user message
  (rowSource harness) after the interrupted turn; an unanswered prompt is
  sent again instead.
- Classification: `lf()`/`Ott()` = `CLAUDE_CODE_SESSION_KIND === "bg"`
  or a background takeover. The agents view dispatches bg jobs only, and
  the REPL it is opened from is started as a bg job (`bn(…, "repl")`,
  `bgIsolation: "none"`, `kHn`).
- Needs (`wKe`/`pKe`): sandbox request `allow network: ${host}`,
  elicitation `MCP input: ${serverName}`, worker request `approve
  ${toolName}: ${description}`. The sandbox network prompt was not
  probed live (it needs a working sandbox in the scratch home); the text
  is the bundle's.

## Cases

| Case | Claude Code 2.1.351 | sxh before | sxh after |
|---|---|---|---|
| 1. Worker / daemon killed mid-turn | row Working `exit -1; respawning`; respawn after 10 s; the turn goes on after the resume prompt (meta row); 20 starts at most, 3 fast crashes in a row give up | the turn resumed at once on the next start (ARCH-18, 2 resumes at most); a daemon stop or a third crash read `interrupted` | the turn waits `daemon.workers.respawnDelay` (10 s, `SXH_RESPAWN_DELAY`), its row is Working `exit -1; respawning`, then it goes on; with progress it gets the resume prompt (context source `resume`, hidden; homestore meta user row); 19 resumes (20 starts), 3 crashes within 5 s in a row give up (Completed red, the error), 5 min of uptime resets the count; a daemon stop reads `stopped` |
| 2. Every dispatch background | every agents-view dispatch is a bg job | only a worktree dispatch was marked `background` | every model dispatch is `background: "true"`; a shared one also `bg_isolation: "none"` (feature `session_bg_isolation`) so the isolation guard leaves it in the workspace |
| 3. Which sessions are classified | bg jobs and the REPL moved to the background | background sessions only (the hub's origin session never) | background sessions, now every dispatch and the session the hub was opened from (`background` + `bg_isolation: "none"` when it has a conversation); the hub list is unchanged (owner decisions on its scope) |
| 4. Stop with background agents | Ctrl+X ends the worker: its agents die, the row reads `stopped` under Completed | the turn stopped, the agents ran on, the row stayed Working (busy) | `turn.cancel {stop}` also stops the background agents (notice held for the next message, no row), agent-started shells and monitors, and wake-ups (feature `overview_stop_work`); Completed `∙ stopped` |
| 5. Sandbox network needs | `allow network: <host>` | `approve SandboxNetworkAccess` | `allow network: <host>`; elicitation `MCP input: <server>` |
