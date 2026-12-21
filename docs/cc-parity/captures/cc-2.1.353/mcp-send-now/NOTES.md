# A message sent now while an MCP call runs, Claude Code 2.1.353

Made 2026-12-21, offline, as `../tool-call-markers` (tmux 120x45, scratch
HOME and config folder, dummy key, tests/parity's stub, dead proxy).
`slow.py` is the stdio MCP server (`act` and `fail` sleep `s` seconds;
`fail` then answers `isError` with "it broke badly"); the project allows
`mcp__slow`. Paths are scratch paths (`/scratch/…`). Each
`*-messages.txt` lists, from the last request the stub received, the tool
calls and results and the texts that matter; `*.steps` are the keys sent
(`C-x` `C-s` is send now).

| files | what was done | result |
|---|---|---|
| `p16.json`, `p16.steps`, `p16-messages.txt`, `p16-screen-*.txt` | `mcp__slow__act {s: 22}`; 7 s in, `hello now` typed and queued, then ctrl+x ctrl+s; the call ends 15 s later | the call's result at once: `MCP tool "slow/act" was moved to the background as task <id> so that a message that arrived while it was running can reach you; it was not interrupted and keeps running; you'll receive a notification with the result when it completes. You can keep working in the meantime. To stop it, use TaskStop with task_id "<id>". Note: it does not survive exiting this session.`; the message follows in the same turn ("The user sent a new message while you were working: …"); the footer reads `1 MCP task · ↓ to manage`. When the call ends a turn starts with, in the system-notification frame, `<task-notification>\n<task-id><id></task-id>\n<status>completed</status>\n<summary>MCP task <id> (slow/act) completed.</summary>\n<result>\n<the tool's text>\n</result>\n</task-notification>`; the screen shows `● MCP task <id> (slow/act) completed.` |
| `p17.json`, `p17-messages.txt`, `p17-screen-failed.txt` | the same with `mcp__slow__fail` | `<status>failed</status>`, `<summary>MCP task <id> (slow/fail) failed.</summary>`, `<result>\nTask failed: it broke badly\n</result>` |
| `p18.json.in`, `p18.steps`, `p18-messages.txt`, `p18-screen-taskstop.txt` | the call moved, then the model calls `TaskStop {task_id: <id>}` (the stub's script reloaded with the id) | TaskStop's result: `{"message":"Task <id> (“slow/act”) is stopped. Cancellations are fire and forget, so there is no confirmation from the MCP server, and it may already have done some of the work. Only check on it if the user asks.","task_id":"<id>","task_type":"mcp_task","command":"slow/act"}`; the screen: `Stop Task ⎿ slow/act · stopped`; no notification follows |
| `p19.steps`, `p19-messages.txt`, `p19-screen-*.txt` | the call moved, then the user stops it: `↓`, Enter (the task's view: `slow/act`, `MCP task`, `Status: working`, `Runtime`, `Task: <id>`, `x to stop`), `x` | no turn starts. With the user's next message the model gets, in the frame for a notification that comes with a user's message, `<task-notification>\n<task-id><id></task-id>\n<tool-use-id><the call's id></tool-use-id>\n<status>killed</status>\n<summary>Task "slow/act" was stopped by the user. No result will follow. The MCP server may already have done some of the work, or may still finish it.</summary>\n<note>When told to continue, leave this one off, even if no other work is left. Start it again for a new request that needs it.</note>\n</task-notification>`; the screen shows the summary as a `●` row |
| `p21.json`, `p21.steps`, `p21-351-messages.txt`, `p21-353-messages.txt` | no send now: `mcp__slow__act {s: 14}` with `CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS=3000`, in 2.1.351 and 2.1.353 | both versions, the same text: `MCP tool "slow/act" is still running after 3s. It was moved to the background as task <id> and keeps running; you'll receive a notification with the result when it completes. You can keep working in the meantime. To stop it, use TaskStop with task_id "<id>". Note: it does not survive exiting this session.` (`4s` in the 2.1.353 run), and the same `<task-notification>` as after send now when the call ends. The other "still running after" texts of 2.1.353's string table were not sent |
| `p22.json`, `p22.steps`, `p22-messages.txt`, `p22-subagent-transcript.txt`, `p22-screen-after-send-now.txt` | an `Agent` call with `run_in_background: false` whose subagent runs `mcp__slow__act {s: 30}` and then a Bash call; `hello now` and ctrl+x ctrl+s 9 s in | 2.1.353 starts the agent in the background all the same (`Async agent launched successfully. …`), so the parent's turn has ended (`Waiting for 1 background agent to finish`) and the message starts a turn of its own. The subagent's MCP call is not moved: it returns its own result after 30 s and the Bash call after it runs |

What the calls after the moved one get, and send now with
`CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1` (the turn is cut as by Esc, and
the message follows with no stop reminder: re-run 2026-12-21, the last
user message ends with `[Request interrupted by user for tool use]\n` and
`hello now`): `../tool-call-markers/NOTES.md`, rows p7, p7n and sj1.
