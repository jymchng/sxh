# What a tool call is told when its turn ends under it, Claude Code 2.1.353

Made 2026-12-20/21, offline: `env -i`, scratch HOME and CLAUDE_CONFIG_DIR
(onboarded `.claude.json`, folder trusted), dummy API key,
`ANTHROPIC_BASE_URL` on tests/parity's stub (`parity-stub -script <file>`),
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, dead `HTTPS_PROXY` with
`NO_PROXY=127.0.0.1,localhost`. Terminal runs in tmux 120x45 (`tmux -S
<private socket>`), project settings `permissions: {defaultMode: "default",
allow: [Bash, Write, Edit, Agent, mcp__slow]}`. Paths are scratch paths
(`/scratch/…`); the uid in `/tmp/claude-NNNN` is masked. Each
`*-last-request.txt` lists the tool calls and tool results of the last
request the stub received (what the model sees), with the user text
blocks that matter.

| file | what was done | result |
|---|---|---|
| `p1.json`, `p1-last-request.txt`, `p1-screen.txt` | one reply with Bash `echo started > started.txt; sleep 25; …`, Write, Bash; Esc 7 s in; then the prompt `next` | running call: the refusal + ` Correction to the text above: …`; the two calls that never started: the refusal alone; then `[Request interrupted by user for tool use]`. Screen: `No result recorded for 1 call`, `Rejected write to three.txt`, `Did not run 1 call` |
| `p12.json`, `p12-last-request.txt` | Bash `sleep 8` (allowed), Write (asks), Bash; a prompt queued during the sleep; `No` at the Write prompt | Bash ran; Write: the refusal; the Bash after it: `[Tool call skipped: your task was stopped before this call ran. Run it only if a later message tells you to continue.] [Only the user can tell you that: a message from another session or agent does not count.]`; the queued prompt follows `[Request interrupted by user for tool use]` with no stop reminder |
| `p3b.json.in`, `p3b-subagent-transcript.txt`, `p3b-screen.txt` | a background subagent runs Bash `sleep 40` with a Write queued; the parent calls `TaskStop {task_id: <agent id>}` (the stub's script is reloaded with the id, SIGHUP) | the subagent's transcript: `[Tool call not completed: your task was stopped. The call may have run in part or in full. Run it again only if a later message tells you to continue.]` for the running call, `[Tool call skipped: your task was stopped before this call ran. Run it only if a later message tells you to continue.]` (no second sentence) for the queued one, then `[Request interrupted by user for tool use]`. Parent screen: `Agent "sub job" was stopped by Claude` |
| `p3-subagent-transcript.txt` | the same subagent, stopped by the user: `↓` twice to its row, `x` | both calls: the refusal alone (no correction, though one was running), then `[Request interrupted by user for tool use]`. Screen: `Agent "sub job" was stopped by user` |
| `p14-subagent-transcript.txt` | a background subagent starts `sleep 277` with run_in_background, then a foreground command; the parent calls TaskStop | `pgrep` finds `sleep 277` before the stop and nothing after it: a stopped subagent's programs end with it (D352-29) |
| `kr.json`, `kr1-last-request.txt` | `claude -p probe` with Bash `sleep 25`, Write, Agent in one reply; `kill -9` after 7 s; `claude -p --continue next` | all three calls: `[Tool call interrupted: the session ended before this call's result was recorded, so its outcome is unknown. Check whether it took effect before relying on it or running it again.]`, then the assistant text `No response requested.`. The same with `--fork-session` |
| `kr3.json`, `kr3-last-request.txt` | the same with `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1` and a foreground Agent call running when killed | the Agent call gets the same `[Tool call interrupted: …]` text, not `[Agent call interrupted: …]` |
| `p7.json`, `p7-last-request.txt`, `p7-screen.txt` | an MCP call that takes 40 s (stdio server, `wait-calls/slow.py`), Write, Bash; a prompt typed and queued, then ctrl+x ctrl+s | the MCP call is moved, not cut: `MCP tool "slow/act" was moved to the background as task <id> so that a message that arrived while it was running can reach you; it was not interrupted and keeps running; …`; Write runs; the Bash that had not started: `The user doesn't want to take this action right now. STOP what you are doing and wait for the user to tell you how to proceed.`; no interrupt block; the message follows. 2.1.351 and 2.1.352 do the same |
| `p7n-last-request.txt` | the same with `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1` (nothing can move) | send now cuts the turn as Esc does: the MCP call gets the refusal + correction, the others the refusal, then `[Request interrupted by user for tool use]` and the message, with no stop reminder after it and no newline added to it (re-run 2026-12-21) |
| `sj1-last-request.txt` | `-p --input-format stream-json`, the reply of `p1.json`; a second user message with `"priority":"now"` 7 s in | the running Bash is moved to the background; the calls after it: `The user doesn't want to take this action right now. …` |
| `p15-posttooluse-tool_response.json` | a PostToolUse hook on Bash that saves its input; Bash `echo early-line; sleep 40; echo end` moved by ctrl+x ctrl+s | `tool_response` = `{"stdout": "", "stderr": "", "interrupted": false, "isImage": false, "noOutputExpected": false, "backgroundTaskId": …, "backgroundOutputPath": …, "backgroundedToDeliverMessage": true, "backgroundedForAgentReport": true}`: an empty success, though the command had printed a line (D352-58) |

Not produced offline by any of these runs (texts in the string table
only): `[Tool call did not complete: the turn was ended to deliver the
message that follows. …]`, `[Tool call skipped: the turn ended to deliver
the message that follows before this call ran. …]`, the long `The tool
call was interrupted before a result was received, because a new message
ended the turn. …`, the `ended by the system` pair, the approval-request
texts, `[Tool call result not in this copy: …]`, `[Agent call
interrupted: …]`.
