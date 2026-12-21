# TaskStop with an id that names nothing (OWN-098)

How made (2026-12-21): the parity runner (`tests/parity`, scripted Messages
API stand-in, fresh home, offline, no log-in), Claude Code 2.1.353, scratch
folder /var/tmp/cc353left (the paths in the files are those scratch
folders). Subagents and workflow agents run `sleep 40`/`sleep 60` so they
are still running when the lead calls `TaskStop {task_id: "nosuch"}`.

- `ts.scenario.json`, `-p --output-format stream-json`, `enableWorkflows`,
  variants `plain` and `teams` (CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1):
  two unnamed background agents, a workflow of two agents (labels `one`,
  `two`). `ts-plain.tool-results.txt`, `ts-teams.tool-results.txt`:
  `No task found with ID: nosuch. Background agents running or waiting:
  <id> (bg first), <id> (bg second). Workflow agents running: <id> (one),
  <id> (two)`.
- `ts2.scenario.json` (-p, teams env): an unnamed background agent, agents
  named `helper`, `mate` (with a `team_name` but no team), `helper2`, a
  workflow. `ts2.tool-results.txt`: `No task found with ID: nosuch. Named
  agents running or waiting: helper, mate, helper2. Background agents
  running or waiting: <id> (bg first). Workflow agents running: <id> (one)`;
  an id shaped like an agent id (`a0000000000000000`) gets the same text.
- `ts3.scenario.json`: TeamCreate is not offered under -p (`No matching
  deferred tools found`, `No such tool available: TeamCreate`), so a name
  only names a background agent there (`ts3.tool-results.txt`).
- `ts4.scenario.json`: interactive (tmux), teams env: the Agent calls with
  `name` spawn teammates of team `session-<id8>`. `ts4.screen-end.txt`:
  `Error: No task found with ID: nosuch. Running teammates:
  mate@session-…, mate2@session-…. Background agents running or waiting:
  <id> (bg first). Workflow agents running: <id> (one)`.

Rules: each list is a sentence `<heading><items joined by ", ">`, joined
to `No task found with ID: <id>` and to each other by `. `, no final
period; empty lists are left out. Order seen: Running teammates or Named
agents first (they never came together: a name makes a teammate when a
team exists and a named background agent when not), then Background
agents, then Workflow agents. Items are in launch order: teammates as
`<name>@<team>`, named agents by name only (and not among the background
agents), background agents `<agent id> (<description>)`, workflow agents
`<agent id> (<label>)`. The bundle's string table holds the four headings
(`Background agents running or waiting: `, `Workflow agents running: `,
`Named agents running or waiting: `, `Running teammates: `) in another
order; the code is compiled.

sxh: internal/application/taskstop_running.go (teammates, then named, then
background, then workflow agents), internal/tools/builtin/process.go
`noTaskFound`. Tests: internal/agents TestTaskStopUnknownIDListsRunningAgents,
TestTaskStopUnknownIDListsTeammates; internal/workflow
TestTaskStopUnknownIDListsWorkflowAgents.
