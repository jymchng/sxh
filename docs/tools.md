# Tool development guide

Tools are the agent's hands: named capabilities with typed JSON inputs,
executed under permission gating, timeouts and audit events.

## Interface

```go
type Tool interface {
    Definition() Definition
    Execute(ctx context.Context, input json.RawMessage) (Result, error)
}

type Definition struct {
    Name, Description string
    InputSchema       json.RawMessage // JSON Schema object
}

type Result struct {
    Output   string         // model-facing text
    Data     map[string]any // structured metadata for events/UI
    IsError  bool           // surfaced as an error result to the model
    Duration time.Duration
}
```

Rules: honour `ctx` cancellation; return quickly; never trust input
(paths go through `workspace.Resolve`, names through `safeName`); report
failure as `Result{IsError:true}` so the model can adapt — return a Go
error only for aborting the turn (the executor converts errors into
error results anyway).

## Executor guarantees (`internal/tools/executor.go`)

1. Unknown tools become error results (the turn continues).
2. Optional `Gate` authorises before execution — allow/deny decide
   immediately, `ask` blocks on the durable approval workflow until a
   decision, timeout or cancellation.
3. Every execution emits `tool.execution.started` / `completed` /
   `failed` durable events (the `Audit` hook, wired to the event service).
4. Timeouts cancel the tool context and produce a timed-out error result.
5. Latency and counters land in the metrics registry.

## Built-in tools

The model-facing tools are Claude Code 2.1.337's default interactive set,
with its names, input schemas and descriptions (owner decision
2026-12-07). The captured definitions live in
`internal/tools/ccdefs/tools.json`; each sxh tool takes its description and
schema from there, with the edits listed next to it in the code (things
sxh does not have, such as Claude Code's cloud sessions). A test compares
every definition with Claude Code's (`TestDefinitionsAreClaudeCodes` in
`internal/tools/builtin`).

| Tool | Loaded | Notes |
|---|---|---|
| `Agent` | yes | subagents, always in the background (`agents.disable_background_tasks` runs them in the foreground); `subagent_type: "fork"` copies the caller's conversation into the child; the agent types are listed in a system message (`Available agent types for the Agent tool:`). With [agent teams](getting-started.md#agent-teams) on, the tool also takes `name`, `team_name` and `mode`, and a call with `name` starts a teammate ([agents](protocol/agents.md#7-agent-teams)) |
| `AskUserQuestion` | yes | the user's answers come back in Claude Code's text |
| `Bash` | yes | the user's shell with its snapshot ([shell](protocol/shell.md)); `run_in_background` when a process runner is set, `dangerouslyDisableSandbox` unless the sandbox forbids leaving it |
| `Edit` / `Read` / `Write` | yes | `file_path` ([read-glob-notebook](cc-parity/read-glob-notebook.md), [edit-grep](cc-parity/edit-grep.md)) |
| `ListAgents` | yes | the sessions this session can message |
| `ScheduleWakeup` | yes | `delaySeconds` clamped to [60, 3600], `stop`, `noop` |
| `Skill` | yes | the skills are listed in a system message |
| `ToolSearch` | yes | loads deferred tools (extension module) |
| `CronCreate` / `CronDelete` / `CronList` | deferred | session-scoped scheduled prompts |
| `SetGoal` / `GetGoal` / `PauseGoal` | interactive sessions | model-proposed goals (`modelProposedGoals`) |
| `Workflow` | when workflows are on | dynamic multi-agent workflows ([workflows](protocol/workflows.md)) |
| `ReportFindings` | review agents | findings of a code review |
| `SendUserMessage` | with `--brief` | the model messages the user |
| `PushNotification` | with `pushNotifications` set | an ntfy or webhook push |
| `Artifact` / `DesignSync` | when configured | publish pages; the local design store ([cloudtools](protocol/cloudtools.md)) |
| `ListMcpResourcesTool` / `ReadMcpResourceTool` / `ReadMcpResourceDirTool` | with MCP servers that have resources | MCP resources; `mcp__<server>__authenticate` and `complete_authentication` appear for a server that needs a sign-in |
| `EnterPlanMode` / `ExitPlanMode` | deferred | the plan is the plan file (`~/.sxh/plans/<slug>.md`), written with Write/Edit; `ExitPlanMode` reads it |
| `EnterWorktree` / `ExitWorktree` | deferred | move the session into a worktree under `<repo>/.sxh-worktrees/` and back ([workspace](protocol/workspace.md#worktrees-the-session-moves-into-worktree_tools)) |
| `Monitor` | deferred | streams a background command's output lines |
| `NotebookEdit` | deferred | one cell of a `.ipynb` |
| `SendMessage` | deferred | to another session of the daemon, or to a member of the session's agent team (its mailbox); always loaded for a teammate |
| `SubagentHandback` | subagents of an interactive session | a subagent's final report to its caller ([agents](protocol/agents.md#26-subagenthandback-feature-subagent_handback)) |
| `StructuredOutput` | with `--json-schema` | the answer as an object of that schema |
| `Advisor` | with `--advisor <model>` | asks that model about the transcript |
| `TaskStop` | deferred | stops a background shell, monitor, subagent or MCP task |
| `WebFetch` / `WebSearch` | deferred | ([web-tools](cc-parity/web-tools.md)); WebSearch is absent without a search backend |
| `Glob` / `Grep` | opt-in | Claude Code's search tools, off by default as in Claude Code (search goes through `Bash`); `daemon.tools.optIn: ["Glob", "Grep"]` (either name turns on both) or `SXH_TOOLS_OPT_IN=Glob,Grep` |
| `TaskCreate` / `TaskGet` / `TaskList` / `TaskUpdate` | gated, deferred | Claude Code's task list, kept in `~/.sxh/tasks/<list id>/`; offered to a session by Claude Code's gates: `daemon.tools.optIn` naming one of them (or `TodoWrite`), a background session, a Claude model before `claude-opus-4-8`, or `CLAUDE_CODE_ENABLE_TODO_TOOLS=1` ([workspace](protocol/workspace.md#task-list)). The members of an agent team share one list, and a teammate keeps the four tools |
| `TodoWrite` | gated, deferred | in place of the task tools when `CLAUDE_CODE_ENABLE_TASKS=false` |

Memory has no tool: as in Claude Code, the model writes files in the
memory directory (`~/.sxh/projects/<slug>/memory/`, index `MEMORY.md`)
with Write and Edit, which are allowed there without asking.

### Names before the Claude Code names

Up to 0.1.34 sxh's tools had snake_case names. Stored data keeps them: a
session's history, transcripts and events of an older version still say
`execute_shell`. They are mapped to today's names (and inputs) when a
request is built and when a session is shown
(`internal/toolnames`). Settings rules, hook matchers, agent `tools`
lists and skills' `allowed-tools` are not migrated: a name the daemon does
not know matches nothing, as in Claude Code.

| Up to 0.1.34 | Now |
|---|---|
| `execute_shell` | `Bash` |
| `read_file` (`path`) | `Read` (`file_path`) |
| `write_file` (`path`) | `Write` (`file_path`) |
| `edit_file` (`path`) | `Edit` (`file_path`) |
| `notebook_edit` (`path`) | `NotebookEdit` (`notebook_path`) |
| `search_files` | `Glob` (opt-in) |
| `search_text` | `Grep` (opt-in) |
| `web_fetch` / `web_search` | `WebFetch` / `WebSearch` |
| `todo_write` | `TaskCreate`/`TaskUpdate` (gated), or `TodoWrite` with `CLAUDE_CODE_ENABLE_TASKS=false` |
| `ask_user_question` | `AskUserQuestion` |
| `enter_plan_mode` / `exit_plan_mode` (`plan`) | `EnterPlanMode` / `ExitPlanMode` (the plan file) |
| `cron_create` / `cron_list` / `cron_delete` | `CronCreate` / `CronList` / `CronDelete` |
| `schedule_wakeup` (`delay_seconds`) | `ScheduleWakeup` (`delaySeconds`) |
| `skill` (`name`, `arguments`) | `Skill` (`skill`, `args`) |
| `task` | `Agent` |
| `send_message` (`text`) / `list_agents` | `SendMessage` (`message`) / `ListAgents` |
| `process_stop` (`process_id`) / `monitor_stop` / `mcp_task_stop` | `TaskStop` (`task_id`) |
| `monitor` | `Monitor` |
| `enter_worktree` / `exit_worktree` | `EnterWorktree` / `ExitWorktree` |
| `list_directory` | removed: `Bash` (`ls`) or `Read` of a directory |
| `process_output` | removed: `Read` of the task's output file |
| `git_status` / `git_diff` / `git_commit` | removed: `Bash` |
| `create_worktree` / `remove_worktree` | removed: `EnterWorktree` / `ExitWorktree`, Agent `isolation: "worktree"` |
| `memory` | removed: Write/Edit in the memory directory |

The file tools take any path, as Claude Code's do: relative to the
workspace root, absolute, or `~/…`. A path inside the working directories
(the workspace root and its additional roots) is used as is; a path outside
them, or one whose symbolic links lead outside them, goes through the
permission gate, which asks, allows or denies it by mode and rules
([Paths outside the working directories](protocol/permissions.md#paths-outside-the-working-directories)).
The tool reports the path it would touch (`tools.PathScoper`: the path as
written, absolute, with links resolved, and whether it is outside) before the
gate decides, so the decision covers where links land. A tool run without a
gate keeps to the workspace (`..`, absolute paths outside and symlink exits
are rejected before any I/O). The client file APIs (`workspace.*`) stay
inside the workspace.

## Adding a tool

1. Implement `tools.Tool` (usually in `internal/tools/builtin`).
2. Register in `builtin.RegisterAll` — definitions for `tools.list`
   derive from the registry, so docs stay in sync automatically.
3. Add tests: happy path, invalid input, a path outside the working
   directories (implement `tools.PathScoper` for a tool that takes a
   path), timeout.
4. Add a permissions rule if the tool mutates the workspace — default
   baseline ships `Bash` as `ask`.

Oversized outputs: the agent loop spills outputs beyond
`max_output_bytes` into the artifact store and shows the model a
truncated excerpt plus the artifact reference; event payloads carry the
reference, never the bytes.
