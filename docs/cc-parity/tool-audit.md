# sxh model-facing tools against Claude Code 2.1.336 and 2.1.337

## Update 2026-12-07: Claude Code's names and tool set (supersedes the rules below)

Owner decision (2026-12-07): "I want the tools to be renamed to Claude Code
names." Every model-facing tool now has Claude Code 2.1.337's name, input
schema and description, and the tool set is Claude Code's default
interactive set (TOOL-88 to TOOL-93; branch `worktree-agent-toolset`). The
rules below that keep snake_case names, call aliases and sxh-only tools no
longer hold; the sections after this one are the 2026-12-06 audit, kept as
history.

**Source.** The `tools` array of the first request of a live Claude Code
2.1.337 interactive session with default settings, captured through a
logging proxy (isolated `CLAUDE_CONFIG_DIR`, dummy key), with Glob and Grep
from a session that opted into them. It is embedded as
`internal/tools/ccdefs/tools.json`; each sxh tool reads its description and
schema from it (`ccdefs.Description`, `ccdefs.Schema`) and applies a list of
text edits kept next to the tool. A replacement whose old text is missing
panics, so a new capture forces a review of every edit.

**The set** (`TestToolsListIsClaudeCodes` checks names, parameters,
required fields and the first line of every description). The table was
written on 2026-12-07; the rows for ListAgents, SendMessage, the worktree
tools, Workflow and the task tools were corrected on 2026-12-24 and say
so. The current status of every tool fact is in
[knowledge/03-tools.md](knowledge/03-tools.md):

| Claude Code 2.1.337 | Loaded | sxh | Edits to Claude Code's text |
|---|---|---|---|
| Agent | yes | `Agent` | no SDK agents; Claude Code's schema unedited: the model enum maps onto the session's provider (AGENT-30..33), `isolation: "remote"` runs on a configured remote sxh daemon (REMOTE-01..14); foreground sentences with `agents.disable_background_tasks`. Agent types in a system message. `fork` implemented |
| AskUserQuestion | yes | `AskUserQuestion` | none (the preview variant and the extended questions keep sxh's additions behind their settings) |
| Bash | yes | `Bash` | `run_in_background` only with a process runner; `dangerouslyDisableSandbox` dropped when the sandbox forbids leaving it |
| Edit / Read / Write | yes | same | none |
| ListAgents | yes | `ListAgents` | none: Claude Code's text word for word, and the result is paged by a cursor (checked 2026-12-24: `internal/tools/builtin/list_agents.go`; on 2026-12-07 the text was edited and there was no paging) |
| ScheduleWakeup | yes | `ScheduleWakeup` | none (`/loop` and Monitor names are Claude Code's) |
| Skill | yes | `Skill` | none |
| ToolSearch | yes | `ToolSearch` | none |
| CronCreate / CronDelete / CronList | deferred | same | the expiry follows `schedules` configuration |
| EnterPlanMode / ExitPlanMode | deferred | same | none |
| EnterWorktree / ExitWorktree | deferred | same | `.sxh-worktrees/` for `.claude/worktrees/`, and no sentence about the question at session exit (`enterWorktreeEdits`, `internal/tools/builtin/worktree_session.go`; checked 2026-12-24). WorktreeCreate and WorktreeRemove hooks run (`internal/application/worktree_hooks.go`); on 2026-12-07 they did not |
| Monitor | deferred | `Monitor` | none |
| NotebookEdit | deferred | `NotebookEdit` | none |
| SendMessage | deferred | `SendMessage` | sessions of one daemon (no cloud, Remote Control or Claude Desktop); `<agent_message from_session>` wrapper; idle notices need a message. The text still leaves out the "Teammate by name" row and "a teammate name" (`sendMessageEdits`, `sendMessageSchemaEdits` in `internal/tools/builtin/send_message.go`), although agent teams exist since v0.1.72 and the tool takes a teammate's name and the teams' protocol messages (checked 2026-12-24; [knowledge/06](knowledge/06-agents-and-background.md), "Agent teams") |
| TaskStop | deferred | `TaskStop` | none |
| WebFetch / WebSearch | deferred | same | WebFetch's cache time follows `web.fetch.cache_ttl` |
| Glob / Grep | opt-in | same | none; `tools.opt_in` |
| TodoWrite | with todoToolsOptIn and `CLAUDE_CODE_ENABLE_TASKS=false` | `TodoWrite` | none (Claude Code's gates, `internal/application/tasklist.go`) |
| ReportFindings | yes | `ReportFindings` (main sessions and foreground subagents, forks included, since 2.1.354's measurement; not background ones) | none ([code-review.md](code-review.md); owner decision 2026-12-08) |
| Workflow | yes | `Workflow`, offered to a session unless workflows are turned off (not in `tools.list`) | the saved-workflow folder `.sxh/workflows/` and the session's size guideline (`internal/application/workflows.go` provider, workflowsOff, workflowSchema; checked 2026-12-24; on 2026-12-07 it was not offered). Differences: [differences](../differences-from-cc.md), "Dynamic workflows" |
| DesignSync, Artifact, PushNotification | product/flag-gated | same, deferred DesignSync and PushNotification | self-hosted backends: settings `designSync`, `artifacts` (or the daemon HTTP server), `pushNotifications` ([differences](../differences-from-cc.md)) |
| TaskCreate / TaskGet / TaskList / TaskUpdate | with todoToolsOptIn | same, deferred | none (owner decision 2026-12-08). In an agent team TaskCreate and TaskList carry Claude Code's teammate sentences (`TaskEnv.Teams`, taskDescription in `internal/tools/builtin/tasklist.go`; agent teams exist since v0.1.72; corrected 2026-12-24) |

**Removed sxh tools** (no Claude Code counterpart): `list_directory`,
`process_output`, `git_status`, `git_diff`, `git_commit`, `create_worktree`,
`remove_worktree`, `monitor_stop`, `mcp_task_stop` (TaskStop stops MCP tasks
and monitors) and `memory` (Claude Code's file-based memory: Write/Edit in
the memory directory, allowed without a prompt; TOOL-92).

**Old names.** Stored history keeps the snake_case names;
`internal/toolnames` maps them (and their input fields) to today's when a
request is rebuilt and when a session is shown, exported or mirrored. There
is no configuration migration (owner decision): rules and matchers that
name an old tool match nothing, as Claude Code treats an unknown name.
The table is in [tools.md](../tools.md#names-before-the-claude-code-names)
and the CHANGELOG.

**Behaviour that followed the texts.** Plan mode writes the plan file with
Write/Edit and ExitPlanMode reads it (TOOL-91); ScheduleWakeup clamps to
[60, 3600] s, takes `stop`/`noop` and replaces a pending wakeup; the agent
types and the skills are listed in system messages, as Claude Code does.

Owner request (2026-12-06): "Align sxh tools with Claude Code tools, 100%
alignment." This note audits every model-facing sxh tool that the other
alignment branches do not own. Those branches own `read_file`,
`list_directory`, `search_files`, `notebook_edit`, `web_fetch` and
`web_search`. `edit_file`, `write_file` and `search_text` were aligned in
v0.1.7 ([edit-grep](edit-grep.md)). The note also says which tools were
aligned on branch `worktree-agent-toolaudit`. Requirements: TOOL-30 to
TOOL-41 (`docs/tui/research/requirements.md` §1.9a; tests listed in
`docs/tui/traceability.json`).

Rules this work follows (owner decisions):

- sxh keeps its snake_case tool names. Model-facing texts name sxh tools
  (`read_file`, `process_stop`), not Claude Code's.
- Claude Code's tool names work in two places:
  - **permission rules** (`Bash(npm test:*)`, `TaskStop`, `CronCreate` in
    settings files; `internal/permissions/rulesyntax.go`);
  - **call aliases**: a model that calls `Bash`, `TodoWrite` or another
    Claude Code name reaches the sxh tool, with its input mapped
    (`internal/tools/builtin/aliases.go`). Aliases are never listed to the
    model.
- Parameter names follow Claude Code where the parameter means the same
  thing (`command`, `timeout`, `run_in_background`, `multiSelect`,
  `timeout_ms`, `task_id`, `skill`/`args`, `message`). The older sxh
  spellings are still accepted.

## Sources

- The 2.1.336 bundle (`/root/.local/share/claude/versions/2.1.336`, its
  strings searched with Python). Each tool is an `On({registryToolId, name,
  whenToUse, shouldDefer, isEnabled, maxResultSizeChars, inputSchema,
  mapToolResultToToolResultBlockParam, ...})` object. Minified names are the
  ones in that build.
- The tool schemas that a live Claude Code session of this build gives the
  model: Bash, Agent, Monitor, TaskStop, SendMessage, Skill, ToolSearch,
  EnterWorktree and ExitWorktree. They were read from this agent's own tool
  list and checked against the bundle.
- `tools.list` of an sxh daemon on this branch (test daemon, every provider
  registered).

## 1. Claude Code's tool set in 2.1.336

The bundle names these tools. Many are gated by flags, products or
contexts. `defer` means `shouldDefer: true`: the tool is not in the first
request and the model loads it with ToolSearch.

| Claude Code tool | Deferred | sxh tool |
|---|---|---|
| Bash | no | `execute_shell` |
| Read / Write / Edit / Glob / Grep / NotebookEdit | no / no / no / no / no / yes | `read_file`, `write_file`, `edit_file`, `search_files`, `search_text`, `notebook_edit` (other branches) |
| WebFetch / WebSearch | yes | `web_fetch` / `web_search` (other branch) |
| Agent (the old name `Task` also works) | no | `task` |
| SendMessage | yes | `send_message` |
| ListAgents | no | `list_agents` |
| TaskStop | yes | `process_stop` (and `monitor_stop`, `mcp_task_stop`) |
| Monitor | no | `monitor` |
| TodoWrite | yes (off when the TaskCreate set is on) | `todo_write` |
| TaskCreate / TaskGet / TaskUpdate / TaskList | yes (gated, `EVe()`) | same names (TOOL-94..99) |
| AskUserQuestion | no | `ask_user_question` |
| EnterPlanMode / ExitPlanMode | yes / yes | `enter_plan_mode` (**new**) / `exit_plan_mode` |
| CronCreate / CronList / CronDelete | yes | `cron_create` / `cron_list` / `cron_delete` |
| ScheduleWakeup | no | `schedule_wakeup` |
| Skill | no | `skill` |
| ToolSearch | no | `ToolSearch` (extension module, MCP and deferred tools) |
| EnterWorktree / ExitWorktree | yes | `enter_worktree` / `exit_worktree` (§2.13); `create_worktree` / `remove_worktree` kept |
| Memory (memory stores of a managed agent) | — | `memory` (a different tool, §2.12) |
| TaskOutput / BashOutput / KillShell | **removed** ("the TaskOutput tool was removed. Read a background task's output file with the Read tool instead") | `process_output` kept as an sxh extra |
| LSP, PowerShell, REPL, Workflow, SendUserMessage, PushNotification, RemoteTrigger, StructuredOutput, SubagentHandback and product tools (Projects, Design, onboarding) | various | none: see §3 |

## 2. Tool by tool

Status column: **aligned** (done before or on this branch), **kept**
(a documented difference that stays), **future** (recommended, not done
here).

### 2.1 execute_shell = Bash

| Aspect | Claude Code | sxh before | Status |
|---|---|---|---|
| Schema | `command`, `timeout` (ms), `description`, `run_in_background`, `dangerouslyDisableSandbox` | same, sandbox flag spelled `dangerously_disable_sandbox` (the camelCase spelling is accepted) | aligned |
| Timeouts | default 120000 ms, max 600000 ms (`BASH_DEFAULT_TIMEOUT_MS`, `BASH_MAX_TIMEOUT_MS`) | same (2m, 10m; config `tools.shell_timeout`) | aligned |
| Working directory | `cd` carries over while inside the working directories | same | aligned |
| Large output | over 30000 chars (`BASH_MAX_OUTPUT_LENGTH`): the whole output is saved to a file and the model gets `<persisted-output>` with `Output too large (N KB). Full output saved to: <path>`, a blank line, then `Preview (first 2KB):`, 2000 chars cut at a line end, `...` (2.1.339; 2.1.336 showed 500 chars of the start and 1500 of the end) | head of 20000 and tail of 10000 bytes inline, with a note naming the file | **aligned on this branch** (TOOL-30) |
| run_in_background result | `Command running in background with ID: <id>. Output is being written to: <path>. You will be notified when it completes. To check interim output, use Read on that file path.` | `Started background process … read it with process_output …` | **aligned** (TOOL-31), naming `read_file` |
| Moved to background at the auto-background limit | `Command did not complete within its Ns timeout and was moved to the background (ID: …). Output is being written to: …` + `It is running now: do not start a second copy while it runs. If it is no longer needed, stop it with TaskStop.` | `The command ran too long and was moved to the background as process …` | **aligned** (TOOL-31), naming `process_stop` |
| Moved by the user (Ctrl+B) | `Command was manually backgrounded by user with ID: <id>. Output is being written to: <path>.` | `The command was moved to the background as process …` | **aligned** (TOOL-31) |
| Background timeout | `timeout` also limits a background command, behind a server flag (`tengu_rustling_gizmo`; `BASH_DEFAULT_BACKGROUND_TIMEOUT_MS`) | background runs have no limit | kept (flagged off by default in the build) |
| Description text | long prompt: prefer dedicated tools, git and PR workflows, sandbox | short sxh text with the same rules | kept: the texts name sxh tools; the git and PR guidance lives in the sxh system prompt |
| Permission | `Bash(prefix:*)` rules, read-only auto-allow, sandbox | same rule syntax (`Bash` alias), `ask` by default | aligned |
| TUI | `Bash(cmd)` row, `Ran N shell commands` group | same (REND-09, REND-24) | aligned |

### 2.2 process_output = BashOutput / TaskOutput (removed)

Claude Code 2.1.336 no longer has an output tool. A background command
gives the path of its output file, and the model reads that file with Read.
sxh now does the same: every background text names the log file. Without
any prompt, `read_file` reads that file because it is one of the session's
own files (`Services.sessionFile`). `process_output` stays: it is an sxh
extra (tail and byte offsets over the process log), useful for very large
logs, and removing it would break scripts and rules that name it.
Status: **kept**, documented. Permission alias: `TaskOutput`, `BashOutput`.

### 2.3 process_stop / monitor_stop = TaskStop

| Aspect | Claude Code | sxh before | Status |
|---|---|---|---|
| Schema | `task_id` (`shell_id` deprecated) | `process_id` | **aligned**: `task_id` is advertised; `shell_id` and `process_id` are accepted (TOOL-32) |
| Scope | any background task: shell, monitor, agent | processes only; `monitor_stop` for monitors | **aligned**: `process_stop` also stops a monitor by its id (TOOL-32). Agents stay with the agents panel and `send_message`. |
| Description | `Stops a running background task by its ID …` | sxh text | aligned (sxh wording of the same points) |
| Result | `Successfully stopped task: <id> (<command>)`; unknown id: `No task found with ID: <id>` | `Stopped process …` / `no process … in this session` | **aligned** (TOOL-32) |
| Call alias | `TaskStop` | existed | aligned |

`monitor_stop` stays for compatibility.

### 2.4 monitor = Monitor

| Aspect | Claude Code | sxh before | Status |
|---|---|---|---|
| Schema | `description` (required), `command` or `ws` {url, protocols}, `timeout_ms` (default 300000, min 1000, capped at 1800000) | `description`, `command`, `ws`, `deadline_seconds`, plus `process_id` and `pattern` | **aligned**: `timeout_ms` advertised with Claude Code's text and limits; `deadline_seconds` still accepted; `process_id` and `pattern` kept as sxh extras (TOOL-33) |
| Result | `Monitor started (task <id>, timeout <ms>ms). You will be notified on each event. Keep working — do not poll or sleep. Events may arrive while you are waiting for the user — an event is not their reply.` | `Monitor <id> started on process …` | **aligned** (TOOL-33) |
| Cancel | TaskStop | `monitor_stop` (and now `process_stop`) | aligned |
| Description text | long guide (when to use Bash `run_in_background` instead, line buffering, coverage) | short | kept: the sxh text states the same rules more briefly; the `ws` paragraph is already Claude Code's |

### 2.5 todo_write = TodoWrite

| Aspect | Claude Code | sxh before | Status |
|---|---|---|---|
| Schema | `todos[{content, status, activeForm}]`, activeForm required | `todos[{content, status, active_form, id}]`; `activeForm` accepted | kept (snake_case parameter; `activeForm` is accepted, and `id` is an sxh extra) |
| Result | `Todos have been modified successfully. Ensure that you continue to use the todo list to track your progress. Please proceed with the current tasks if applicable` | an sxh summary of the list | **aligned** (TOOL-34): Claude Code's sentence, then the list with ids so that the model can keep them |
| All completed | the list is cleared | same (`CurrentTodos`) | aligned |
| Deferral | deferred (ToolSearch) | always listed | **aligned**: deferred behind `ToolSearch` (TOOL-55..59) |

### 2.6 ask_user_question = AskUserQuestion

| Aspect | Claude Code | sxh before | Status |
|---|---|---|---|
| Questions | 1-4, unique texts | same | aligned |
| Options | 2-4, unique labels; no "Other" option (the UI adds it) | 2-6 | **aligned**: 2-4 (TOOL-35) |
| Multi-select | `multiSelect` | `multi_select` | **aligned**: `multiSelect` advertised, `multi_select` accepted (TOOL-35) |
| Field texts | Claude Code's `question`, `header` (max 12 chars), `label` (1-5 words), `description` texts | short sxh texts | **aligned** (TOOL-35) |
| Result | `Your questions have been answered: "Q"="A", … You can now continue with these answers in mind.`; a free-text answer gives `The user answered: … Read the answers carefully — they may request clarification, changes, or that you not proceed — and follow what they actually say.` | `The user answered:\n- Q\n  Answer: A` | **aligned** (TOOL-35) |
| preview, annotations | option `preview` (Markdown in a monospace box; side-by-side layout, single-select only) and the "Preview feature" description text; answers carry `annotations` {`preview`, `notes`}; the result adds ` selected preview:\n…` and ` notes: …` | none | **aligned** (TOOL-60..62): same schema, description text and result text; the TUI shows the options in a 30-column list with the focused option's preview boxed beside them (stacked when narrow), `n` adds notes |
| kind text/number, unanswered | text and number questions, `title`, `unanswered` annotations (gated host features) | same schema, texts and result, behind `tools.ask_user_question.extended`; the TUI renders text and number fields and skips questions left unanswered | **aligned** (TOOL-78) |
| HTML previews | `previewFormat: "html"`: HTML description text and fragment checks | same, behind `tools.ask_user_question.preview_format: html`; the TUI shows the converted text | **aligned** (TOOL-79) |

### 2.7 exit_plan_mode = ExitPlanMode; enter_plan_mode = EnterPlanMode

ExitPlanMode in Claude Code reads the plan from the plan file by default.
In the variant for sessions without a plan file, the plan is passed as
`plan`, and sxh follows that variant. Outside plan mode, Claude Code
refuses with `You are not in plan mode. To enter plan mode, call the
EnterPlanMode tool first. If your plan was already approved, continue with
implementation.` sxh hides the tool outside plan mode and now gives the
same text if a call arrives anyway, whether the agent loop refuses the
hidden tool (`agent.Hooks.UnavailableTexts`) or the tool runs (TOOL-36).

EnterPlanMode was missing. It is added as **`enter_plan_mode`** (TOOL-37):

- No parameters. It works only in a main session: in a subagent it gives
  `Only the main session can enter plan mode.`
- It asks the user `Enter plan mode?` in every mode except plan mode. No
  allow rule or grant answers this prompt (Claude Code: `personOnly`).
  dontAsk turns the prompt into a denial. A deny rule blocks the tool.
- If the user approves, the session switches to plan mode. The switch
  goes through `session.config_changed` and is recorded as made by the
  model. The result is Claude Code's text: `Entered plan mode. You should
  now focus on exploring the codebase and designing an implementation
  approach.` It is followed by the six steps, with `ask_user_question` and
  `exit_plan_mode` named.
- The tool is hidden while the session is in plan mode, because
  `exit_plan_mode` is offered then. Its description is Claude Code's
  "when to use" guide, with sxh tool names.
- TUI: `● EnterPlanMode` with `⎿  Entered plan mode`, or the denial.

### 2.8 task = Agent

| Aspect | Claude Code | sxh | Status |
|---|---|---|---|
| Schema | `description`, `prompt`, `subagent_type`, `model`, `effort`, `run_in_background`, `name`, `isolation` (worktree/remote), `cwd` | `description`, `prompt`, `subagent_type`, `model`, `effort`, `run_in_background`, `name`, `isolation` | aligned for the shared fields. `name` titles the child (send_message reaches it by title; sxh's generated handles stay). `isolation: "worktree"`: **aligned** (TOOL-53, §2.13b); `remote`: **aligned** on a remote sxh daemon instead of Anthropic's cloud (REMOTE-01..14, docs/protocol/agents.md "Remote agents"). `model`: Claude Code's enum, mapped onto the session's provider (AGENT-30..33). `cwd`: not applicable |
| Background by default | yes, same sentence | same | aligned |
| Call aliases | `Agent`, `Task` | **added** (TOOL-38) | aligned |

### 2.9 send_message = SendMessage; list_agents = ListAgents

| Aspect | Claude Code | sxh before | Status |
|---|---|---|---|
| Message field | `message` | `text` | **aligned**: `message` advertised, `text` accepted (TOOL-39) |
| `to`, `summary`, `notify_when_idle` | yes | yes | aligned |
| `kind`, `in_reply_to`, `wake`, `"parent"`/`"children"`/`"@reply"` | none (`"main"` for the parent) | sxh extras | kept |
| ListAgents | rows `name [ref]` | same row shape | aligned |
| Call aliases | `SendMessage`, `ListAgents` | **added** | aligned |

### 2.10 cron_create / cron_list / cron_delete = CronCreate / CronList / CronDelete

The descriptions, the field texts and the results (`Cancelled job <id>.`,
`No scheduled jobs.`, `<id> — <schedule> (recurring)`, the invalid-cron
texts) were already Claude Code's. Difference: Claude Code's `durable`
flag. sxh jobs are always kept by the daemon, so sxh has no session-only
jobs. Status: kept. Permission and call aliases are **added** (TOOL-40).

### 2.11 schedule_wakeup = ScheduleWakeup

Claude Code's ScheduleWakeup paces the dynamic `/loop`. Its fields are
`delaySeconds` (clamped to 60-3600), `prompt`, `reason`, `noop` and
`stop`. sxh's tool is a general self-wake-up with `delay_seconds` (1-86400)
and `prompt`. Status: kept, documented. The call alias maps `delaySeconds`
and `prompt` (TOOL-40). Making `noop` and `stop` work would also need the
dynamic `/loop` mode: **future**.

### 2.12 memory, skill, ToolSearch

- `skill` = Skill. Claude Code's fields are `skill` and `args`. sxh had
  `name` and `arguments`. **Aligned**: `skill` and `args` are advertised,
  and the old names are accepted (TOOL-39).
- `memory`: sxh's tool is the Anthropic memory tool (`/memories`
  commands). Claude Code's `Memory` tool lists the memory stores of a
  managed agent, so it is a different tool. Claude Code itself keeps
  memory as files under `~/.claude/projects/…/memory` and edits them with
  Read, Write and Edit. Status: kept. The permission alias `Memory` is not
  added because the two tools do not match.
- `ToolSearch`: already Claude Code's name and schema (`query`,
  `max_results`) for MCP tools. Claude Code also defers its own rarely used
  built-ins (TodoWrite, the cron tools, plan mode, NotebookEdit, WebFetch,
  WebSearch, SendMessage, TaskStop, Monitor, EnterWorktree/ExitWorktree).
  **Aligned** (TOOL-55..59): sxh defers `todo_write`, `cron_*`,
  `enter_plan_mode`/`exit_plan_mode`, `notebook_edit`, `web_fetch`,
  `web_search`, `send_message`, `process_stop`/`monitor_stop`, `monitor` and
  the worktree tools. They are left out of the model request and announced
  with Claude Code's deferred-tools text; `ToolSearch` loads them; a call
  before loading gets Claude Code's "Load the tool first" hint.
  `select:` and keyword queries also take Claude Code's names
  (`select:TodoWrite`, `+taskstop`; TOOL-70).
  `tools.defer_builtins: false` turns it off; `tools.list` still lists every
  tool. Remaining differences: Claude Code announces the names in a system
  reminder message, sxh in a system-prompt section (as for MCP tools); and
  Claude Code still runs a not-loaded call whose input passes validation,
  while sxh (which has no schema validation) always refuses it with the
  hint and the schema.

### 2.13 git_status, git_diff, git_commit, create_worktree, remove_worktree

Claude Code has no git tools: the model runs `git` through Bash, and the
Bash prompt holds the commit and PR workflow. Claude Code's
EnterWorktree/ExitWorktree **move the session** into a new worktree (cwd,
caches, plans), and ExitWorktree `keep`/`remove` moves it back. sxh's
`create_worktree`/`remove_worktree` only create and delete a worktree
under `.sxh-worktrees/` without moving the session.

Decision: keep all five. They are cheap read or commit wrappers that
clients and tests use. Deleting them would break existing rules and
transcripts, and `execute_shell` already covers every git need. Their
descriptions now say that `execute_shell` with `git` is the general path,
so that a model trained on Claude Code is not misled (TOOL-41).

### 2.13a enter_worktree = EnterWorktree, exit_worktree = ExitWorktree

Built on this branch (TOOL-50..TOOL-54). The texts were read from the
2.1.336 bundle (EnterWorktree `a19cc5df-…`, ExitWorktree `97f24bfb-…`) and
from this agent's own tool list.

| Aspect | Claude Code | sxh | Status |
|---|---|---|---|
| Schema | EnterWorktree `name?`, `path?` (mutually exclusive: `Provide at most one of \`name\` or \`path\`, not both.`); ExitWorktree `action` keep\|remove (required), `discard_changes?` | same | **aligned** |
| Name rules | each "/"-separated segment `^[a-zA-Z0-9._-]+$`, max 64, no `.`/`..` segment, not `.git`; `Invalid worktree name …` texts | same texts (the protected-config-folder rule is not applied) | **aligned** (TOOL-50) |
| Where | `.claude/worktrees/<name>` of the repository, branch `worktree-<name>`, base `worktree.baseRef` (`fresh` = origin default branch, `head`) | `<repo>/.sxh-worktrees/<name>`, branch `worktree-<name>`, from `worktree.base_ref` (`fresh` default = origin default branch, fetched when older than a day, HEAD when there is no origin or the fetch fails; `head`); `/.sxh-worktrees/` added to `.git/info/exclude` | **aligned** (sxh's directory; TOOL-73; subagent isolation still starts from HEAD) |
| Existing name | resumed as-is, ` A worktree with this name already existed and was resumed as-is — …` | same text, `Resumed worktree at …` | **aligned** |
| Move | cwd, permission root, sandbox, caches (system prompt sections, memory files, plans) | primary workspace root (the running turn's tools follow at once through `Workspace.Rebase`), shell cwd, file-read state; instructions, settings and system prompt from the next turn; event `workspace.moved` | **aligned** (TOOL-50) |
| Results | `Created worktree at <p> on branch <b>. The session is now working in the worktree. Use ExitWorktree to leave mid-session, or exit the session to be prompted.`; `Entered worktree at …` | same with `exit_worktree`; no exit-time prompt (sxh sessions outlive clients), so the sentence ends at "mid-session." | aligned |
| Already in a worktree | `Already in a worktree session. Pass \`path\` …` | same | **aligned** |
| `path` | must be in `git worktree list`: `Cannot enter worktree: <p> is not a registered worktree of <repo>. Run 'git -C <repo> worktree list' …`; permission prompt outside `.claude/worktrees/` | same refusal; the permission gate asks for `enter_worktree` (write effect) unless rules allow it | aligned |
| Exit refusals | no-op text outside a worktree session; `Worktree has N uncommitted files and M commits … Removing will discard this work permanently. Confirm with the user, then re-invoke with discard_changes: true — or use action: "keep" …`; `Could not verify worktree state …`; not the owner for a `path` entry | same texts | **aligned** (TOOL-52) |
| Exit results | `Exited worktree. Your work is preserved at <p> on branch <b>. Session is now back in <o>.`; `Exited and removed worktree at <p>. Discarded … Session is now back in <o>.` | same | **aligned** |
| Running tasks | refuses `remove` while a task is running in the worktree: `Nothing was removed: task … is still running and may be working in this worktree …` | same (background processes and subagents of the session; monitors do not count) | **aligned** (TOOL-72) |
| Other live sessions, tmux | refuses while another Claude Code session may work there; kills an attached tmux session | not checked | future |
| Subagents | EnterWorktree from a subagent with a pinned cwd only switches with `path`; ExitWorktree is refused there | an sxh subagent is its own session: it may enter and exit worktrees; its parent does not move | kept |
| Aliases | — | call aliases and permission rule names `EnterWorktree`/`ExitWorktree` now point at these tools (they pointed at `create_worktree`/`remove_worktree`) | **aligned** |
| TUI | `Creating worktree` / `Exiting worktree` rows | `● EnterWorktree(<name or path>)`, `● ExitWorktree(<action>)` with the result text (TOOL-54) | aligned |

### 2.13b task isolation = Agent `isolation`

Claude Code's Agent takes `isolation: "worktree"` (a temporary worktree,
removed when the agent made no change; its result then omits the
`worktreePath:`/`worktreeBranch:` lines) and `isolation: "remote"` (cloud).
sxh's `task` now takes `isolation: "worktree"`: the child session runs in
`<repo>/.sxh-worktrees/agent-<id>` on `worktree-agent-<id>`; the worktree and
branch are removed when the run ends with no uncommitted file and no new
commit, otherwise the result (or task notification) ends with
`worktreePath: …` and `worktreeBranch: …`. A removed worktree is made again
when the child gets more work. `remote` is refused (sxh has no cloud agents).
`name` titles the child so that `send_message` reaches it by name.
Status: **aligned** (TOOL-53). Still future: `isolation` in agent-definition
frontmatter (reported as unsupported) and `cwd`.

## 3. Claude Code tools sxh lacks

Note (2026-12-24): this table is the 2026-12-06 audit with later marks.
Since then sxh also has `SubagentHandback` (`internal/tools/builtin/handback.go`),
`SendUserMessage` (`internal/application/brief_advisor.go`), `PushNotification`
(`internal/push/tool.go`), `StructuredOutput` (`internal/application/structured.go`),
`REPL` (Code Mode, `internal/codemode`), `Workflow` (`internal/application/workflows.go`),
`DesignSync` and `Artifact` (`internal/design`, `internal/pages`). Still absent:
`LSP` (owner decision 2026-12-12, [differences](../differences-from-cc.md)),
`PowerShell` and `RemoteTrigger`.

| Tool | Recommendation |
|---|---|
| EnterPlanMode | **implemented** (`enter_plan_mode`) |
| EnterWorktree / ExitWorktree | **implemented** (`enter_worktree`, `exit_worktree`, §2.13a) |
| TaskCreate / TaskGet / TaskUpdate / TaskList | **implemented** (owner decision 2026-12-08): Claude Code's texts, gates, files under `~/.sxh/tasks/`, reminder, hooks and task panel (TOOL-94..99) |
| LSP | out of scope: it needs language servers |
| PowerShell | not applicable (sxh runs the user's POSIX shell) |
| SubagentHandback | not needed: an sxh subagent's last message is its result |
| SendUserMessage / Brief, PushNotification, RemoteTrigger, StructuredOutput, REPL, Workflow, product tools | product features of Claude Code (brief mode, mobile push, cloud triggers, SDK output schema, workflow scripts, claude.ai integrations): not applicable |

## 4. Aliases

Permission rule names now cover every Claude Code tool with an sxh
counterpart. These were added: `TaskStop`, `TaskOutput`, `CronCreate`,
`CronList`, `CronDelete`, `ScheduleWakeup`, `ListAgents`, `EnterPlanMode`,
`EnterWorktree` and `ExitWorktree`.

Call aliases (a call by the Claude Code name runs the sxh tool) now cover
`Bash`, `TodoWrite`, `AskUserQuestion`, `ExitPlanMode`, `EnterPlanMode`,
`Agent`, `Task`, `SendMessage`, `ListAgents`, `Skill`, `Monitor`,
`CronCreate`, `CronList`, `CronDelete`, `ScheduleWakeup`, `TaskStop`, `Read`,
`EnterWorktree` and `ExitWorktree`. The permission names `EnterWorktree`
and `ExitWorktree` now stand for `enter_worktree` and `exit_worktree`.
