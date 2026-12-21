# TaskUpdate "still blocked" warning: the edges (D353-82)

Claude Code 2.1.353, offline as in `../taskupdate-blocked/`, with
`CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1` and `--model claude-opus-4-7`;
the parity stub scripts the tool calls one per step. `calls.txt` lists
each TaskUpdate/TaskCreate call with the result the next request
carried.

What it shows:

- The warning comes only when the call changes the status to
  `in_progress` or sets an owner that differs: the same call again
  ("Updated task #3", nothing changed) carries no warning.
- The blockers are those from before the call: `addBlockedBy` in the
  same call is not counted.
- Completed and deleted blockers are left out; with none left there is
  no warning.
- Order of the text: `Updated task #N <fields>`, the missing dependency
  note, then `Warning: task #N is still blocked by #1, #2.`
- The session transcript's `toolUseResult` names the list
  `openBlockers` (`{"success":true,"taskId":"3","updatedFields":["status"],"openBlockers":["1","2"],"statusChange":{...}}`).
