# Changelog

## v0.1.135 — 2026-12-31 — answers laid out as in Claude Code 2.1.358

- **Markdown in answers is read and laid out as Claude Code does it**, checked against 480 recorded samples: blank rows only where the text has them, lists without extra gaps, code and tables in list items at the left edge, tables in quotes as aligned text.
- `~~text~~`, reference links, footnotes and entities such as `&amp;` are shown as written. Images show their text and address.
- Links are no longer underlined. A link whose text is its own address is shown once.
- Control characters in an answer are dropped instead of shown as `^G`.
- The output of local commands uses the same layout.

## v0.1.134 — 2026-12-30 — clearer refusals of dangerous removals

- When sxh stops an `rm` of the project, your home folder or a top-level folder, it names the folder and says why, in Claude Code 2.1.358's words.
- SDK hosts and `-p --output-format stream-json` get that reason too (`decision_reason` and the fields beside it), which was missing.
- Read and Edit of a missing file suggest a similar file by its full path; Edit made no suggestion before.
- Edit of an empty file that was just written or read says that its state is current, and Write over an empty file says "created".

## v0.1.133 — 2026-12-30 — removals and folders in Bash as in Claude Code 2.1.358

- **sxh now asks before removals it used to miss in bypass mode.** Removing your home folder, the project or a top-level folder asks also inside `( … )`, `{ …; }`, `if … then`, `$(…)` and `<(…)`, after `A=1`, and behind `env`, `bash -c` and `/bin/rm`.
- In bypass mode, a `../` path behind a relative `cd`, a wildcard, braces or a variable runs without asking, as in Claude Code: `cd sub && rm -rf ../../home` and `rm -rf ../w?` are no longer stopped.
- Bash: a `cd` counts for the next command only when the whole command succeeded, as in Claude Code. After `cd sub && make` with a failing `make`, the next command starts where this one did.
- Bash: `set -e` at the start of a command no longer ends it at the first failure, as in Claude Code.

## v0.1.132 — 2026-12-30 — `rm -rf ../folder` in bypass mode as in Claude Code

- **Bypass mode: `rm -rf ../some-folder` runs without asking, as in Claude Code.** sxh works out where a path with `../` leads. It still asks when that is the project, a folder the project is in, your home folder or a top-level folder, for everything in a folder (`../x/*`), and when it can't tell. In other modes such a command follows your permission rules.

## v0.1.131 — 2026-12-30 — worktrees and bypass mode as in Claude Code 2.1.358

- **An agent isolated in a worktree reaches your main checkout as the session does.** It reads files there without asking, and in accept-edits mode its shell commands (`touch`, `rm`, `echo … >`) can change files there without asking. Its Write, Edit and NotebookEdit stay limited to its own worktree.
- Git commands of an isolated agent, or of a session working in a worktree, are refused when they work in the shared checkout or another worktree, in every permission mode. An isolated agent's `git update-ref` on a branch is refused too.
- `sxh -w` in accept-edits mode edits files in its own worktree without asking.
- EnterWorktree takes a link to one of sxh's own worktrees without asking.
- Bypass mode: `sxh -p` enters a worktree of an untrusted nested repository (which stays untrusted), and a workflow's agents run in bypass mode instead of auto mode.
- stream-json: a subagent's shell command without output has a result object, and refusals in a worktree name their reason.
- SDK mode: a session whose host brings its own MCP servers started 10 seconds late (since v0.1.126). It starts at once.

## v0.1.130 — 2026-12-30 — the last known differences from Claude Code 2.1.358

- An agent isolated in a worktree, and a session working in one (`-w`, EnterWorktree), can no longer Write, Edit or NotebookEdit in the shared checkout or another worktree of the repository, in any permission mode.
- Worktrees made from inside a worktree go to the repository's main folder; earlier nested ones are still resumed and cleaned up.
- Worktrees of `-w` sessions and isolated agents are locked (`git worktree lock`) while in use.
- EnterWorktree asks about a path that does not exist; print mode refuses with the question and its reason.
- stream-json: the results of EnterWorktree and ExitWorktree are objects.
- Workflow agents start in the order of their calls, and one agent of each prompt prefix goes first so that the others can use the prompt cache (`SXH_WORKFLOW_PREFIX_STAGGER_MS`, default 5000; 0 turns the wait off).
- stream-json shows a queued workflow agent at once and gathers changes of one moment into one line; the first and last progress rows are no longer lost on a busy machine.
- SDK mode writes `keep_alive` lines once the host has closed its input and background work goes on.
- `result` has the first request's figures only for messages with a uuid.
- An MCP task's start time is when it moved to the background.
- Subagents can neither make nor leave worktrees, and are told so in Claude Code's words.
- Monitor and Bash descriptions are kept exactly as given.
- Untitled sessions ask for a title again after the 1st, 2nd, 5th, 10th, 20th and 40th prompt, from the last six prompts.
- Spinner tips start with the second turn; /btw is suggested only in turns over 30 seconds, until it has been used.

## v0.1.129 — 2026-12-30 — very long conversations, and the end of print mode

### Fixed

- A command that read a named pipe could hang the session forever.
- A prompt the API refused as too long, with only one answer before it, ended the turn with an error. The conversation is now summarized and the turn goes on.
- stream-json: a message sent just as a background notification's turn began could be lost.
- stream-json: the closing lines of a subagent's monitor could be missing on a slow machine.
- stream-json: a background MCP call from an earlier message could end the run with `submit: conflict`.

### Print mode and the SDK

- `sxh -p` ends as soon as background work is finished and reported, instead of about 2 seconds later.
- Monitors write task lines. The fields of workflow, MCP, Skill, cron and refused calls follow Claude Code 2.1.358.
- An agent's progress lines describe notebook edits, web searches and monitors.
- A refused prompt's compaction is reported, and the error says why one failed.
- `initialize` lists the session's own model when it is an older or a custom one, and `/effort`'s hint names `ultracode` only for models that have it.
- Agents of a workflow in a print-mode run count as print mode too.

### Long conversations

- Automatic summaries over several turns work as in Claude Code: failures count per turn, and a context that fills up again at once is summarized whole.
- ctrl+o shows the full summary, before the messages it kept.
- The tokens-left countdown goes on over a summary.

### Terminal

- The slow-command reminder counts all commands of one response together.
- No hint to move a command to the background when background tasks are off.
- Prompts under 10 characters are left out of session titles.
- Protocol: feature `monitor_end_summary`.

## v0.1.128 — 2026-12-30 — background agents in print mode, and compaction

### Print mode and the SDK

- `--input-format stream-json`: after a turn's result the run follows the session's background agents and commands. It writes their lines, `task_notification`, and the turn that answers it with a result of its own. When the input closes, the run ends only once that work is done.
- stream-json: a subagent's lines are written as it works, and each of its calls has a `task_progress` line that says what the call does.
- stream-json: the notification and result of an agent in the foreground have Claude Code's fields (output file, `toolsUsed`, the usage keys, `parts`). `toolStats` counts TodoWrite.
- A result lists only the calls refused since its turn began.
- `compact_boundary` has Claude Code's token counts and names the messages that were kept (`preserved_segment`, `preserved_messages`).

### Long conversations

- No summary is prepared in the background before the limit is reached, as in Claude Code. `precomputeCompactionEnabled: true` brings it back.
- A summary request that is itself too long is made again without the newer half of the conversation's rounds.
- The terminal shows one line, "Could not compact" and why, when automatic summaries failed three times in a row, and one when the window was raised. One or two failures show nothing.
- How far the window is raised for a large system prompt is Claude Code's figure.
- In auto mode the summary request carries the safeguards of the conversation's other requests.
- Protocol: features `compacted_coarse_tokens` and `subagent_output_file`; `session.compaction_failed` has `failures`.

## v0.1.127 — 2026-12-29 — long conversations and refused calls

### Long conversations

- Fixed: when the automatic summary of a long conversation failed, the turn ended with "Prompt is too long". The request is now sent all the same. The turn ends only when the conversation is at the model's limit (`terminal_reason: "blocking_limit"`).
- How full a conversation is, and when it is summarized, is measured as in Claude Code, from the usage the API reports.
- With 1M-context models and no window of your own, a conversation whose system prompt, tools and instruction files already take much of the 400000 tokens is summarized later. sxh says so once, and `/context` shows why. This holds in the terminal too, not only in print mode. Requests can be larger; `autoCompactWindow` sets a fixed window.
- `sxh -p` writes the compaction's lines (`compacting`, its result, `compact_boundary`), and leaves the summary's own requests out of the result's `usage`.

### Refused calls

- The terminal shows a command that was refused without asking as "Did not run 1 call" and "Not run · permission denied", not as a failed command. Other tools show the whole refusal.
- Where nobody can be asked, the model is told so in Claude Code's words. The same calls are refused as before.
- `sxh -p`: calls refused to a background agent are in `permission_denials`, with `decision_reason_type: "asyncAgent"`.

### Agents view

- Fixed: a session that finished just as the daemon stopped could show "answer question" under Needs input after the restart.

### Print mode

- An MCP server that does not answer is waited for once. It no longer delays every later turn or leaves the lists of the `init` line empty.
- Protocol: features `compacting_error_code`, `context_window_raised`, `tool_result_refused`, `deny_prompts_setting`, `compaction_failed_event`; the item field `refused`.

## v0.1.126 — 2026-12-29 — tool results, print mode and the agents view

### Permissions

- A recursive `rm` whose target is a command's output (`rm -rf $(…)`), and a command that ends inside `$(`, `${` or `$((`, always ask, whatever rule or mode is set. Their prompt offers Yes and No only.
- A command that cannot be parsed (an open quote, a backslash at the end) asks with "Parse error" unless a rule allows the whole tool.
- `find` with `-delete`, `-exec`, `-ok` or `-fprint` is allowed only by a rule on the whole tool. `Bash(find:*)` no longer covers it. The prompt says why, and no longer offers "don't ask again".
- `xargs -I{}` asks.

### Agents view and sessions

- The header and the line above the prompt name the agent a session runs as: `@rev · <folder>` under `--agent rev`, `@sxh` for a task of the agents view.
- `sxh --agent <unknown name>` in the terminal is refused, as under `-p`, and leaves no session behind.
- `@name task` in the agents view starts the session as that agent, with exactly what `sxh --agent name` gets. In an untrusted folder, or for an unknown name, the mention stays text.
- Fixed: the `@` menu of the agents view could open without your agents for up to 10 seconds.
- Sessions nothing was typed in are no longer listed, unless something waits in them (a draft, a name you gave, a queued message, an attached client). `sxh --resume` still finds them.
- The row of a session started with `--agent` has the agent's name until the session has one. In a background session `← for agents` stands right after the mode.
- A job opened within 10 seconds of its start shows the effort notice. A job whose turn ends while the terminal is out of focus shows its recap at once.

### Tools

- Read with `allow_large` lifts its limits to 70% of the room left before the conversation is compacted, instead of a fixed 100000 tokens.
- MCP results keep their images, structured content, resource links and saved audio or binary files. Failures name their source.
- Fixed: a job a command left running with `&` could be stopped at random when the command returned.
- A Bash result ends when its shell exits. A background job of the command adds nothing to it and is no longer cut off by a closed pipe.
- Glob lists files changed at the same moment in their folder's order. `/context` counts the tools with the texts the requests had.
- SendMessage refuses a broadcast (`to: "*"`). A tool called by another spelling gets Claude Code's hint.

### Hooks

- A command hook that prints `{"async": true}` first goes on in the background, and what it says later reaches the model. Every other hook is waited for as before.

### Print mode and SDK (`sxh -p`)

- Output lines come in Claude Code's order: results that need no work before the next call, hook lines of the start before `init`.
- `--max-turns` stops exactly at the limit. One more request could still be made before.
- A foreground command that runs for 3 seconds or more gets `task_started` and `task_notification` lines.
- `--include-partial-messages` also covers responses that are tool calls.
- `--permission-prompt-tool` with a name no tool has is refused at the first call that needs it.
- Tool results carry Claude Code's fields, for refused inputs, notebooks, MCP, ToolSearch, SendMessage, CronCreate and AskUserQuestion too. An SDK host may answer only some of the questions.
- Fixed: on a busy machine the result of a scheduled turn could lack its stop reason and times, and a request that took a queued message did not name every message.
- Protocol: features `tool_input_issues`, `tool_allowed_rule`, `tool_use_result`, `tool_input_changed`, `tool_result_mcp`, `question_partial_answer`, `mcp_tool_annotation_title`, `usage_tool_calls`, `tool_output_process_id`, `hook_background`, `model_requesting_took`, `turn_max_turns`, `permission_prompt_tool_at_call`, `overview_background_job`.
- SDK sessions: a `PreToolUse` callback hook could be asked about a tool
  call before the call's own line was written; it is now always asked
  after it, as in Claude Code.
- Fixed: a model named in `--settings` was not looked at when a new session's
  start mode was chosen; a model without auto mode now starts in manual mode.
  Opening a session reads the database less.

## v0.1.125 — 2026-12-29 — a full comparison with Claude Code 2.1.358

- Every scenario of the comparison with Claude Code 2.1.358 was run again. The differences that remain are listed in `docs/differences-from-cc.md` and `tests/parity/known.json`.

### Permissions

- Fixed: the agents view could take over the permission mode of a session opened from it, and start later sessions in that mode.
- Fixed: in auto mode, `CronCreate`, `ScheduleWakeup` and a skill that runs in a subagent were not reviewed. They are now.
- A deny or ask rule in your settings that cannot be read is named on stderr under `-p`, with every output format. Managed settings with a rule list that cannot be read say so too.
- A deny rule on `Read` as a whole also stops `Write` and `Edit`.
- A typing error in the frontmatter of a skill, plugin agent or instruction rule no longer lifts the restrictions written in it. An agent whose restrictions cannot be read is not loaded.
- Auto mode is not offered for Claude models older than Opus 4.6.

### Terminal

- A workflow has one row with a progress bar below the prompt, `/tasks` is grouped as in Claude Code, and scheduled jobs show their next run.
- Esc while prompts are queued keeps the interrupted prompt in the conversation and goes on with the queue.
- `/background` leaves sxh and frees the terminal, unless the agents view was opened in that session.
- The line printed on exit repeats your launch flags. System prompts, inline JSON and values that need quoting are never printed.
- A session started from the agents view has `@sxh · <folder>` in its header.
- `/resume` lists each branch as a row of its own. The agents view shows folders under your home as `~/…`.
- Fixed: the key hints of the keyboard cursor could disappear after a copy.

### Instructions

- `CLAUDE.md` and the other instruction files are sent whole, up to 4 MiB each. They were cut at 64 KiB, and together held to 20% of the context window. A large file now uses that much more context in every request; `daemon.instructions.maxFileBytes` and `maxTotalBytes` still set limits.

### Agents and automation

- An agent or teammate in plan mode is told so after its first tool results, as in Claude Code. Plan mode holds from the start.
- Scheduled jobs that are due together start one turn.

### MCP, skills and commands

- A remote MCP server that failed to connect is tried again when the model calls one of its tools or searches for it by name. Servers that are disabled, denied or not approved are never tried.
- Tools an MCP server adds during a turn can be used in that turn. `MCP_TIMEOUT`, `MCP_TOOL_TIMEOUT` and `ENABLE_TOOL_SEARCH` are read for each session.
- The model is told which command is closest to an unknown one. Changed skills are loaded again during a session.

### Print mode and SDK (`sxh -p`)

- With `--input-format stream-json`, the answer of a queued message is always written before its result. On a busy machine the assistant line could be missing.
- `stream-json` results of Read, Edit, Write, Grep, Glob and Bash carry Claude Code's fields, and refusals use its sentences.
- Protocol: `tool_result` items may carry `search`, `file_change`, `data`, `skill_command`, `size_guideline` and `size_default` (features `tool_result_search`, `tool_result_file_change`).

## v0.1.124 — 2026-12-29 — closer to Claude Code 2.1.358

- sxh was run side by side with Claude Code 2.1.358, and most of the differences found are fixed in this version.

### Permissions

- Fixed: a session started from the agents view ran in the default mode (auto, unless you changed it) whatever mode the view showed. It now starts in the view's mode: manual stays manual.
- A compound Bash command (`make test && make install`) runs without asking when each of its commands only reads or has its own allow rule. A deny or ask rule on any one part, a variable, a redirection to a file or a `cd` still makes it ask.
- The second answer of a Bash prompt names what it saves, for example "Yes, and allow access to /etc and make test * commands".
- A command that starts a background job always asks, also when it only reads.
- A skill is named by its folder; the `name` in its file is a display name and also works. Deny and ask rules and `skillOverrides` on either name cover the skill.
- A subagent whose `tools` list cannot be read gets no tools, instead of all of them.

### Terminal

- 24-bit colours in terminals that have them, Claude Code's own colours in all themes, and code highlighted as Claude Code does in 17 languages. `FORCE_COLOR` and `NO_COLOR` follow its rules.
- The spinner, diffs, permission prompts, rewind and resume screens, `/context`, `/usage`, `/status`, `/permissions` and the detailed transcript are drawn as in Claude Code.
- `/export` writes the conversation as it is drawn. An MCP tool's image is shown as an `[Image]` row with the file it was saved to.
- A model that is retired, will be soon, or is not recognized is named under the header. Claude Opus 4 and 4.1 run as the latest Opus; `CLAUDE_CODE_DISABLE_LEGACY_MODEL_REMAP=1` keeps them.

### Agents and sessions

- The agents view names each session's state, filters with `a:`, `n:` and `s:`, and keeps a slash command sent to a session until it can run.
- `sxh attach` starts the daemon when none runs, and `sxh agents --json` lists stored sessions after a reboot.
- `sxh -w <name>` used again returns to the worktree made for that name.
- Long results of subagents are saved to a file and the model is given its beginning.
- Compaction keeps your last exchange after the summary.

### Print mode and SDK (`sxh -p`)

- Hooks, limits, launch warnings, the `init` message and the result's counts match Claude Code. `--max-budget-usd` says when it cannot be enforced because the model has no configured price.
- An interrupt from an SDK is answered before the turn's last lines.
- A `--disallowedTools` rule that cannot be read is told on stderr with every output format.
- `CLAUDE_CODE_RETRY_GROUP_HEADER=1` gives a request and its retries one id; `CLAUDE_CODE_ENABLE_CHAPTERS=1` offers the `MarkChapter` tool.

### MCP, plugins and commands

- An MCP server that ends during a session is started again, a call that runs past its time limit says so, binary resources are saved to a file, and the model is told which servers failed to connect.
- `sxh mcp` and `sxh plugin` print Claude Code's messages and JSON; a plugin's manifest is checked before it is installed. Output styles may be in subfolders.
- Protocol: the `tool_call` item of a Bash call says whether it only reads (`only_reads`, feature `tool_call_only_reads`).
- `sxh purge` lists projects and items and tells what it will delete. With `--all` it keeps shared files when a project's folder cannot be read. `sxh doctor` shows the install method and update channel.

### Fixed

- `sxh -p` no longer ends with "sxh-daemon connection lost" when an MCP server never answers: the run waits for the server's start limit and then answers.
- Keys in an MCP server's URL are removed from its error messages.
- An API key from `apiKeyHelper` is also sent as a bearer token, and its failures are shown.
- A `model` setting of the wrong type no longer stops the daemon.

## v0.1.123 — 2026-12-25 — keys show at once at the start

- A key typed as soon as sxh appears now shows at once: about 25 ms instead of 110 ms in `sxh` and 230 ms or more in `sxh agents` (300 sessions). What the daemon answers at the start is applied together, behind any waiting key, and drawn in one frame.
- `sxh agents` shows its first screen sooner. An organization's version policy still refuses a version before anything is shown.
- sxh uses about half the CPU at the start: the settings are read fewer times, and no helper process runs for the auto-updater when updates are off.
- The pull request badge is looked up one second after the start, and only inside a git repository. The first check for updates also waits one second.

## v0.1.122 — 2026-12-25 — a faster agents view, edits in your editor, personal-configuration policy

- With an editor connected through /ide, a proposed file edit opens as a diff in the editor: saving it there (also after changing it) approves it, rejecting it there refuses it. /config has a "Diff tool" row (auto or terminal).
- After an edit, new problems the editor reports are told to the model and shown as "Found N new diagnostic issues".
- The model is offered only the editor's getDiagnostics and executeCode tools; /mcp no longer lists the editor's server.
- When you change a proposed edit before approving it, the model is told.
- `--proactivity ask|default|proactive` works: the model is told how much initiative to take, and the level chooses the start mode. At `ask`, file edits ask for approval even in auto mode. `CLAUDE_CODE_DISABLE_PROACTIVITY=1` keeps levels off.
- Plugins you enabled in your own settings but have not installed are downloaded in the background at start (never for a project's settings; not with `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`).
- A goal's waiting state (deferred evaluation, check-ins, who paused it) survives a daemon restart.
- A teammate's `/list-agents` and ListAgents show its team lead.
- `CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION=1` keeps the client certificate first read.
- An MCP server asking for sampling gets "Method not found", as in Claude Code.
- SDK: the control request `set_proactivity_level` changes a running session's proactivity level, and the permission mode with it. `proactivity: true` on `initialize` turns levels on.
- A session set to ask before file edits that was stored in auto mode resumes in manual mode, with a note, when proactivity levels are off in this start.
- After a daemon restart, a goal keeps its count of re-prompts after failed checks and the time of the next one.
- The start-up download of enabled plugins runs in one process at a time, and is held when the folder's settings set environment variables that could redirect it.
- Fixed: an MCP tool call that went on after you answered the server's form could be ended early by the idle limit.
- `/status` shows a "Permission rules" row when your organization restricts permission rules to managed settings, naming the commands and skills whose allowed-tools were ignored. It no longer counts the connected editor among the MCP servers.
- Under `allowManagedPermissionRulesOnly`, a `--plugin-dir` plugin keeps its allowed-tools when a person started sxh with it at a terminal. Plugin directories from environment variables, settings, scripts, SDK hosts or remote clients do not.
- `CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG` (also `SXH_RESTRICT_PERSONAL_CONFIG`) is supported. In such a session:
  - your own commands and skills cannot pre-approve tools, your own agents cannot define MCP servers or widen the permission mode, and cloud agents are refused;
  - plugin directories and `processWrapper` from your user settings are ignored, and plugin folders in your skills directory load as skills only;
  - hooks in your user settings can block or ask, but cannot allow a tool call, change its input or answer a permission request; one that fails or times out before a tool call, a prompt or a permission request blocks it;
  - errors in the hooks or the deny/ask rules of your user settings stop every prompt and tool call, with a message naming the problem and the fix;
  - a plugin you install by typing `/plugin install <name>` counts as your own: its commands and skills cannot pre-approve tools and its mod does not load, unless your organization turns it on. The mods of your dev-mods folder do not load.
- `CLAUDE_CODE_PERSONAL_CONFIG_FIX` and `CLAUDE_CODE_PERSONAL_HOOKS_OFF` are read: the program that starts sxh can say how to fix your files and that it kept your hooks out.
- The agents view opens with its sessions already listed: `sxh agents` no longer shows `Loading sessions…` first when the daemon is running, and ← inside a session shows the list at once.
- The agents view stays fast with many sessions: the daemon no longer reads every session's history each time the list is refreshed.
- Protocol: `session.overview` accepts `session_ids` (feature `overview_session_ids`).

## v0.1.121 — 2026-12-25 — agent teams, and a managed-permissions fix

- **Agent teams: a teammate follows the lead's permission mode** when you switch the lead to accept edits, auto or bypass permissions later. A teammate in plan mode, or one you gave a stricter mode yourself, keeps its own. Shift+Tab in a teammate's view skips modes that would not hold.
- **Agent teams: idle teammates take less room.** More than three fold into one `N idle agents` row (Enter opens it, Esc closes it), and idle rows leave the panel after 30 seconds. A teammate that waits for plan approval says `awaiting approval` and stays.
- **Agent teams: `x` on an idle teammate stops it** and takes it off the team. Before, it only hid the row.
- **`/list-agents`** and the ListAgents tool list teammates in a section of their own, `Teammates (N):`.
- **Agent teams: hooks.** `TaskCompleted` hooks run when a teammate ends its turn with tasks in progress, and task hooks are told `teammate_name` and `team_name`.
- **Security: `allowManagedPermissionRulesOnly` now also covers `allowed-tools`.** Since v0.1.51 (commands) and v0.1.62 (skills), the `allowed-tools` of any command or skill, a project's included, still gave permission under this managed setting. Now only those from the managed folder, sxh itself, and official or managed plugins do.
- **Fixed:** the clean-up of old files could delete the folder and task list of an agent team whose session still exists.
- **`@agent-<plugin>:<name>`** starts an agent of a plugin. Before, the mention was ignored.
- **`/fast`** names the price, such as `$8/$40 per Mtok`.
- **`sxh plugin list --json --data-size`** gives the size of each plugin's data.
- **A model name that several providers list** goes to the same provider everywhere: the default one, then the first in your settings file.
- **Mods: `forceHotReloadPrompt`** (managed settings) asks before mods that Claude writes turn on.
- **Fixed:** `/claude-api`, `/artifacts` and `/plugin-authoring` were called unavailable; a monitor deadline between 10 and 30 minutes was refused in the settings; `--help` named an instruction file that sxh does not read.
- **Documentation** checked against the code from end to end, with a new guide to agent teams in `docs/getting-started.md`.

## v0.1.120 — 2026-12-23 — messages to remote agents

- **Messages to a running remote agent arrive.** Before, sxh said "Delivered" and the message was lost. When the agent has ended or its machine cannot be reached, sxh now says that the message was not delivered, and why.
- **sxh works on a machine whose daemon has access tokens** (`auth.tokens`): set `SXH_AUTH_TOKEN` to an admin token there. Before, it failed with `unauthorized`. The setup guide for remote agents explains it.

## v0.1.119 — 2026-12-23 — what the model is told

- **What sxh tells the model** (system prompt, reminders, tool texts and results, notices) follows Claude Code 2.1.354, in print mode, in the terminal and for subagents.
- **Security: a regular expression that never finishes** in a mod, a workflow or a Code Mode script no longer runs on after the script's time limit and keeps a processor busy. One match may take 5 seconds.
- **Grep and Glob** read patterns as ripgrep does and explain a rejected pattern.
- **Tool arguments of the wrong type** (`"5"` for 5) are converted. Other errors name what is wrong.
- **In auto mode, subagents are given what you typed**, and messages between agents say clearly who sent them.
- **A skill that brings its own allowed tools or hooks** asks before Claude runs it. An allow rule `Skill(name)` lets it run without asking.
- **`/code-review --fix`** takes a second look after its fixes.
- **WorktreeCreate and WorktreeRemove hooks** work outside git repositories.
- **`sxh -p "/command"`** answers for built-in commands, or says that they need the terminal.
- **Transcripts** name the permission mode on each prompt that starts a turn, as Claude Code's do.
- **Fixed:** a short Bash timeout was reported as a background start.
- **Fixed:** TaskStop names what it stopped, and a stopped workflow no longer sends a second notice.

## v0.1.118 — 2026-12-23 — terminal and setup

- **`module`, `ml` and `spack`** and other functions from `/etc/profile.d` are found in Bash commands on every account, also one without `~/.bashrc` or `~/.zshrc`.
- **`/rewind`** keeps the current permission mode. Going back to a prompt you sent in plan mode turns plan mode on. The list now ends in `(current)`.
- **`MEMORY.md` over its load limit**: a warning at start-up and in `/status`, because its end is not loaded.
- **Background sessions** (`sxh --bg`) get a short name from the model once they have started, unless you named them with `-n`.
- **Behind a base URL**, session titles, status summaries and the names of background sessions use the session's model unless a small model is set. Status summaries and names send `inference_geo` from `CLAUDE_CODE_EXTRA_BODY`.
- **`/model`**: Enter on the row in use keeps the alias you saved.
- **Linux: copied text** is always offered as plain text with `wl-copy`, and also fills the primary selection (the middle mouse button).
- **Linux: animations** hold still when GNOME is set to reduce motion. "Reduce motion" in `/config` wins.
- **Fullscreen, on the Anthropic API**: wide tables and code scroll sideways with the mouse instead of wrapping (`SXH_HORIZONTAL_SCROLL=0` wraps them), and images show as thumbnails in iTerm2 3.7.9 and later (`SXH_IMAGE_THUMBNAILS=0` turns them off). Neither could be compared with Claude Code on screen, and the thumbnails have not been tried in a real iTerm2.

## v0.1.117 — 2026-12-23 — permissions and sandbox

- **Security: `Edit` rules now cover NotebookEdit.** Before, not even a deny rule on `Edit` stopped a change to a notebook.
- **Security: `sandbox.network.deny` is applied.** A host it named stayed reachable from sandboxed commands.
- **`sandbox.filesystem.allow` and `sandbox.filesystem.deny`** are supported. A denied path can be neither read nor written, whatever the allow lists say. When an entry of `deny` cannot be read, the allow lists of that file open nothing.
- **CLAUDE.md imports from outside the project** are no longer read unasked: sxh asks once per project, also about files elsewhere in the repository and in added folders. Change the answer in `/config`. With `-p` they are left out until you have allowed them.
- **Allow rules `Edit` and `Write` are for that tool only.** Use `Edit(path)` to cover both, and redirections to that path. Deny and ask rules still cover every editing tool.
- **More commands ask**: a wildcard in what `touch`, `rm`, `mv`, `cp` and similar commands change (unless `Bash` as a whole is allowed), `git -C` and other options before the git subcommand, and writes through a link that leads out of the project.
- **Fewer needless questions**: `echo` with a `$` in single quotes runs, and entering a worktree of the session's own no longer asks. Entering one elsewhere asks, and ExitWorktree asks before it throws work away.
- **Rules that cannot work** are named to Claude when it writes them to a settings file.
- **Fixed sandboxed commands that sometimes did not start** when several sessions ran at once. On macOS they now end with the daemon.

## v0.1.116 — 2026-12-22 — conversations that broke or lost text

- **Damaged images** no longer make every later request of a conversation fail. The model is told what is wrong with the image, and the good images beside it are still sent.
- **Models that take no images.** A conversation with images goes on with such a model, `/compact` included: the images are left out and you see one notice. Another model gets the images of your prompts again.
- **Images from MCP tools** and from `-p --input-format stream-json` now reach the model.
- **NUL bytes in command output** (`find -print0`) reach the model as spaces. Some endpoints refused every later request after one.
- **A transcript file that cannot be written** is now told below the input box, and on stderr with `-p`. The conversation itself is safe in the database.
- **Queued messages.** Up takes back the message and leaves a slash command queued before it. A queued prompt keeps the editor selection it was typed with.
- **Agents view.** A reply you are typing no longer goes to another session when its row disappears.
- **Grep and Glob** say when your message or the time limit cut them short, and keep what they had found. The time limit now also applies to Glob.
- **MCP sign-in.** `sxh mcp login` without a terminal no longer forgets the stored sign-in, and a web page returned in place of an answer is explained in words.
- **With background tasks off**, SendMessage to a finished agent waits for its report.
- **Fixed: `!` jobs in the agents view that never ended.** When a command left a process on its terminal, such as a server that ignores the hang-up, the job stayed "running" for as long as that process lived, and Ctrl+C did nothing.

## v0.1.115 — 2026-12-22 — sandbox questions about paths; /goal

- **Paths the sandbox asks about.** `sandbox.filesystem.ask` lists paths that sandboxed commands cannot open until you allow them on a prompt, for the session or always. A deny rule still wins, and a project's settings cannot open anything new.
- Sandboxed commands can no longer rename a folder above a path closed by `denyRead`.
- **Sandbox questions.** In fullscreen mode you can click a choice. A site or path that a subagent's command was refused is asked about in the main session. The "Sandbox blocked" line above the input is gone: the notice of a finished background command says how many sites were blocked.
- **`/goal`** takes up to 8,000 characters. It stops sooner once the goal is met, pauses at a usage limit, and says when only its own limit ended it. Esc in a running turn drops the next check-in.
- **Stopping all agents** no longer leads the model to start the next batch: it is told to leave the stopped agents off.
- **Usage limits in subagents** are not retried. You see when the limit resets, and an agent resumed later is told that files may have changed.
- **Prompt hooks** step down to an older model when the endpoint does not serve the newest one.
- Subagent results, the ListAgents listing and the feedback of Stop hooks reach the model as in Claude Code 2.1.354. The token total of an agent is that of its last request.
- **Fixed: the daemon could freeze.** When one session started a turn at the moment another looked up its agents, every session could stop answering until the daemon was restarted. This was in the releases since 17 December.

## v0.1.114 — 2026-12-22 — Opus 5.6 and Sonnet 5.6; print mode

- **New models, as in Claude Code 2.1.354.** `opus` and the default model are now Opus 5.6, `sonnet` is Sonnet 5.6. Both start at medium effort and have a 1M context window. To stay on the previous model, name it: `/model claude-opus-5-5`.
- **When an endpoint refuses the newest model**, a session on `opus`, `sonnet` or the default steps down through the two models before it (5.6, 5.5, 5), not one.
- **Fast mode.** Opus 5.6 has no fast output: a new session with fast mode saved starts on Opus 5.5 unless you chose 5.6, and `/fast` on 5.6 switches to 5.5. `/model` and the start of a session say which speed you get. Fable 5.2 is fast only after `/fast` in that session. `sxh -p` ignores the `fastMode` of the user and project settings.
- **Saved effort.** The `effortLevel` of your user settings no longer applies to models that start at medium (Opus, Sonnet and Haiku 5.5, Opus and Sonnet 5.6, Fable 5.2, Mythos 5.2); save it for the model with `modelSettings`, or use `--effort`. `maxEffortLevel` now caps a model's default effort too.
- **Subagents.** Explore runs on Opus when the session is on a Fable or Mythos model.
- **Prompt caching switches.** `DISABLE_PROMPT_CACHING_OPUS`, `_SONNET` and `_HAIKU` name the current model of each family.
- **MCP sign-ins.** A sign-in the model starts finishes from your browser again, without a second question in sxh. A redirect URL that the model submits instead now needs your approval each time, in every permission mode and whatever rule allows the tool; before, sxh accepted it without asking, and a URL from someone else could have connected the server to their account. The feature `mcp_sign_in_confirm` is gone; approvals have a new field `about.default_no`.
- **MCP permission prompts** are titled "Tool use", show `&` in URLs as itself and draw no empty box for a call without arguments.
- **`sxh -p` waits for workflows.** It left after the first reply while a dynamic workflow still ran; now it waits and prints the follow-up. The wait limit does not cut off a pending wakeup.
- **Refused replies.** When a model's safeguards stop a reply, sxh asks it once to go on; a second refusal ends the turn with an error. `sxh -p` then exits 1; before, it printed the partial text and exited 0.
- **`--json-schema`.** A valid answer ends the turn. A model that never gives one is reminded once, and the run then ends with success and no `structured_output`; five answers that do not match end it with an error (`MAX_STRUCTURED_OUTPUT_RETRIES` changes the number). An agent with a `tools` list can now give one too.
- **Hooks that stop a prompt.** `sxh -p` prints the hook's text and exits 0; in the terminal, a blocked prompt goes back to the input box. A SubagentStop hook that continues a workflow's agent now changes what the agent returns.
- **Sessions that are not saved.** `CLAUDE_CODE_SKIP_PROMPT_HISTORY` is read in the terminal and in `-p`. Deleting a session deletes the output files of its background commands.
- **Subagents** get the same tools as in Claude Code 2.1.354, in the foreground and in the background. Fixed: starting a subagent could block all later ones when no model was large enough.
- `sxh -p` reports the real `fast_mode_state`; `/fast on` there needs `fastMode` in `--settings`. Wakeups fire at whole minutes.
- **Fixed a crash in linear (screen-reader) mode.** A slash command that changed the session, such as `/model default`, could end sxh with "concurrent map read and map write".
- **Fixed session options that were briefly ignored.** For up to 0.2 seconds after a session's options changed, sxh could still use the old ones: trust, setting sources, managed settings or print mode. A permission request could then lack "don't ask again".
- The `claude-api` skill and `/doctor prompt-audit` are those of 2.1.354.

## v0.1.113 — 2026-12-22 — security and permission fixes; please update

This release fixes five problems in how sxh applies permissions and policy. They are in v0.1.112 and may be in earlier versions. Updating is advised for everyone, above all if you open repositories you did not write, use `Read(...)` deny rules, guard hooks or model allowlists. Each now behaves as in Claude Code 2.1.354.

- **Writes through symbolic links.** In auto and accept-edits mode, a file command (`cp`, `touch`, `mkdir`, `sed -i`, a redirection) or an edit through a link in the project could change a file outside it without asking. sxh now follows links: such a command asks first, and Write and Edit refuse a path that is itself a link and name its target.
- **`Read` and `Edit` deny rules now bind shell commands.** A file under a `Read(...)` deny rule could still be printed by an allowed command such as `cat`. The common file commands, redirections, `git diff` and `git grep` are now refused in every mode, also behind `cd`, pipes, wrappers and links; `Edit(...)` deny rules bind the commands that write. Programs sxh does not look into (`python3`, `tar`) are not covered: use the sandbox for those. Write and Edit also respect `Read` deny rules.
- **@-mentions of links to secrets.** Mentioning a link in the project that leads to a key, a token or another secret outside it attached the secret to your message. It is now left out and the model is told why; a `Read` rule on the target allows it.
- **MCP guard hooks.** A PreToolUse `mcp_tool` hook stopped checking commands once its server had forgotten the session. sxh now reconnects at once and repeats the check. A hook that cannot run still lets the action go on unless it sets `onFailure: "block"`. MCP tool calls of the model recover from a lost session too.
- **Model allowlists.** `availableModels`, `enforceAvailableModels` and `deniedModels` were not applied to the default model, to the `model:` of skills and commands, to subagents and workflow agents, or fully to plan mode and fallback models. They are now. A session whose settings leave no model to run says so and stops.

What you may notice:

- Accept-edits mode asks for file commands with wildcards, for `cp` and `touch` with options, and for paths with `..` behind a folder.
- A hook whose `model` is a full model id runs on that model; before, it ran on the provider's default.
- The line about a model restricted by your organization goes to stderr, not stdout.
- `sxh -p --output-format stream-json` reports a PreToolUse hook that gave no usable answer (`hook_no_verdict`).
- New features advertised: `model_notice`, `hook_no_verdict`.

## v0.1.112 — 2026-12-21 — key prompt shows what you type as *

- `sxh auth set <provider>` shows one `*` for each character of the key instead of hiding the input, as Claude Code's key prompts do; Backspace and Ctrl+U edit, Ctrl+C cancels.

## v0.1.111 — 2026-12-21 — settings and keys change without restarts; auto-update

- A session uses the API keys (and the provider base-URL variable) of the shell that starts or resumes it, as a new `claude` does: change a key, start `sxh` again, no daemon restart. The keys stay in the daemon's memory for that session and provider only, never reach other sessions, the model's commands, hooks or MCP servers, and are carried across daemon restarts. The "Use this terminal's API keys?" offer is gone. Route `session.keys.set` (feature `session_keys`).
- sxh-daemon restarts itself, keeping sessions and clients, once no turn runs when its own settings change (`providers`, `daemon.*`, top-level `apiKeyHelper`/`customHeadersHelper`/`proxyAuthHelper`) or a first provider key appears; an edit that does not load is not applied. Event `runtime.restarting`, feature `daemon_auto_restart`; `SXH_DAEMON_AUTO_RESTART=0` turns it off.
- Auto-update as Claude Code: release builds check at start and every 30 minutes, install in the background and show `Update installed · Restart to update` (`DISABLE_AUTOUPDATER`, `DISABLE_UPDATES`). The daemon moves to a replaced binary once idle, and every `sxh`, `sxh -p` and `sxh daemon start` restarts a daemon built from another binary (never an older one); `runtime.health` reports `build_id`. Release builds now carry their commit, so updates start from this release on.
- Every settings change clears the cached `apiKeyHelper`, `customHeadersHelper` and stored keys. A 401 on a key from a variable tries the stored key and helper once, then reads `Invalid API key · Fix external API key`; a key or header value with a line break or other bad character is refused before sending with Claude Code's messages.
- Claude Code 2.1.353 leftovers: EnterWorktree and ExitWorktree quote paths and branches in curly quotes; TaskStop with an unknown id lists the running teammates and agents; the workflow journal records `inputSha256`.
- Docs: `docs/cc-parity/settings-reload.md` compares how Claude Code and sxh take settings and key changes.

## v0.1.110 — 2026-12-21 — Claude Code 2.1.353; background agents' agents in the panel

- Parity with Claude Code 2.1.352 and 2.1.353: every change of both releases is triaged in `docs/cc-parity/diff-2.1.351-2.1.353.md` (153 rows: 88 done, 52 already matching, 11 not applicable, 2 adapted).
- The agent panel as Claude Code 2.1.353: viewing a background agent lists its own agents under it as a `├`/`└` tree (with its siblings and ancestors); the viewed row and its ancestors drop `(+N)`; every tree row opens with ↑/↓ and Enter; the viewed agent and its ancestors stay listed after they finish; the main view's `(+N)` follows agents started by agents; stop-all counts the whole tree. Inside an agent's view: `waiting on N subagents · <description> · since <time>`, the description at the end of the composer rule, `› From main` / `› From another agent` above its first prompt, and `N background agents launched (↓ to manage)`.
- Model requests as Claude Code 2.1.353: a failed stream is sent once more without streaming (max_tokens at most 64000; `SXH_DISABLE_NONSTREAMING_FALLBACK` or `CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK` turns it off); with a fallback model an HTTP 500 switches at once; a request moved to another model asks for that model's max_tokens; a failed turn's prompt joins the next prompt's user message; a gateway's 403 reads `api_error: request_forbidden`.
- Plugins: managed `pluginRedirects` keeps a managed-enabled plugin under its old id where only managed hooks run; managed plugins' hooks run under `allowManagedHooksOnly`, `--bare` and a non-managed `disableAllHooks`; safe mode loads only managed and built-in plugins; `plugin.validate` returns Claude Code's report text.
- `/mcp` no longer approves project servers: servers waiting for approval or rejected are listed under their own headings with what to do. The MCP sign-in question is a permission card as Claude Code's.
- Tool-call markers, stop causes and stop reminders, wait calls, `/code-review --stack`, `/doctor`'s machine checks, the 2.1.353 bundled skills, the sandbox's `Always` saving a `SandboxNetworkAccess` rule, and worktree mount handling, as Claude Code 2.1.353.
- A session switched to safe or bare mode loads the reduced set of plugins, skills and hooks at once: under load it could keep the normal set for up to a second.
- New features advertised: `workspace_git_repos`, `mcp_sign_in_confirm`. The preference `hasSeenAutoModeEntryWarning` is now `hasSeenAutoDefaultNotice`.

## v0.1.109 — 2026-12-20 — Claude Code 2.1.351 closed: SDK protocol, sandbox, signed-in screens, /btw as 2.1.353

- `/btw` as Claude Code 2.1.353: the answer is drawn with the conversation's full Markdown and shown only when complete (`Answering…` until then); an API error, a tool-call reply ("Side questions can't run tools. …") and an empty reply (`✘ No response received`) read as Claude Code's; the request carries Claude Code's side-question block and betas; `f` names the fork from the question's first three words, records `/btw <question>` (only a notice when asked during a turn) and works from a session that holds only a local command's record. A pane's `▔` rule sits right under the conversation's last row. Daemon: `session.side_query` result `synthetic` (feature `side_query_synthetic`).
- The Bash sandbox, compared live with Claude Code 2.1.351: the `## Bash command sandbox` system-prompt section, the Bash schema (`dangerouslyDisableSandbox`, `allowed_domains`), refused writes and hosts as Claude Code reports them (`Connection blocked by network allowlist`), a call outside the sandbox asks once (`Bash command · unsandboxed`), auto-allow in dontAsk and for Monitor, excluded commands as Bash rule patterns (a plain `$HOME` or `$?` no longer keeps one sandboxed), the `/sandbox` screens, and `sandbox_enabled` in the `-p` init only when the sandbox can start.
- Signed-in screens of 2.1.351: the auto-mode after-turn card (last call only, subagent card, denial texts), channel message rows and notices, the development-channels warning. SessionStart hooks run when the TUI starts and after `/clear` and `/new` (`hooks.session_start`); an `mcp_tool` hook waits for its server; an MCP server's first `tools/list` is retried and a `list_changed` during the first load lists again; a lone starting prompt is not compacted before the model answered.
- `sxh -p` SDK control protocol: a message sent while a turn works is taken into it and put back on interrupt (`interrupt_requeue_taken_v1`), queued messages start one turn; send-now on interrupt; idle and wakeup lifecycle events; unanswered AskUserQuestion annotations; SDK MCP list changes and manifests; rewind replacing a restart; hook promises and failed hook callbacks; `get_context_usage` grid and message breakdown; `get_settings` from every source; local allow rules and Claude Code's suggestions in an undecided folder; Claude Code's init texts. The init lists 14 of Claude Code's 30 capabilities. Daemon features `cancel_put_back`, `model_requesting` (an optional event, `events.subscribe {accept}`), `queue_joined_named`.
- Per-model system prompts of 2.1.351 (fable-5, fable-5-1, mythos-5-1, mythos-5-2, sonnet-5's legacy prompt), subagent and teammate system blocks, the request-only note after tool results, the guide agent's prompt (`/feedback` off under the nonessential-traffic variable), the dontAsk refusal text, usage up to a turn (`session.usage {until_turn}`).
- A print session marked non-interactive reads its local settings at once: a permission prompt right after the mark kept Claude Code's addRules (localSettings) suggestion only after 200 ms.
- A JavaScript engine study (goja → ekuma) is in `docs/tui/research/js-engine-goja-to-ekuma.md`; sxh stays on goja.

## v0.1.108 — 2026-12-19 — WebSearch on any search engine

- `daemon.web.search.backend` takes three new backends, so WebSearch can use any search engine described in settings (a deliberate difference from Claude Code, which has no search engine setting):
  - `http`: any JSON search API. Give the URL (or a POST body) with `{query}`, `{count}`, `{url}` and `{api_key}` placeholders, headers whose `${NAME}` values come from the environment or the settings `env` block, dotted paths to the results and to each result's title, URL and snippet, and an optional `siteFilter` for `allowed_domains`.
  - `command`: a helper program that gets the query as JSON on stdin and prints `{"results":[...]}`, with a timeout (`web.search.timeout`). Only user, managed or flag settings can set it.
  - `mcp`: a tool of one of the session's MCP servers runs the search.
- `brave`, `tavily` and `searxng` now run on the `http` backend, with the same requests and errors as before; an `http` block overrides a preset's fields.
- Results are always filtered by the call's domains. Settings are checked when the daemon starts, and errors say what failed (HTTP status and body, a missing `${NAME}`, exit status and stderr, output that is not JSON).
- The WebSearch budget refills as Claude Code 2.1.290+'s: about 100 searches an hour come back in an interactive session, none in others. `SXH_WEB_SEARCH_REFILLS_PER_HOUR` (or `CLAUDE_CODE_WEB_SEARCH_REFILLS_PER_HOUR`) and `web.search.refills_per_hour` set the rate.
- The WebSearch description leaves out "US-only." unless Anthropic's server search runs.
- Web-search key variables are removed from the model's shell commands under `SXH_SUBPROCESS_ENV_SCRUB`, and `sxh daemon restart` carries them.
- `sxh daemon stop` reads `stopped` in the agents view every time: SIGTERM no longer cancels the running turns before the daemon marks its shutdown (they read cancelled).
- A job queued when the daemon's job runner stops always runs cancelled.

## v0.1.107 — 2026-12-19 — The session id on every model request

- Every model request carries the conversation's session id (the main conversation's for a subagent or teammate; the same after `--resume` and `--continue`): `X-Claude-Code-Session-Id`, as Claude Code 2.1.353 sends it, to every endpoint except api.anthropic.com, and `X-SXH-Session-Id` and `X-Session-Id` (OpenCode's header) to every endpoint. LLM gateways key on it: Command Code's `session_id_required` (from 2026-12-23) needs no setting. A custom header of the same name wins.
- `sxh daemon stop` always leaves the turns that ran interrupted (the agents view reads `stopped`): a turn whose end did not reach its session before the daemon stopped was taken for a crash and resumed by the next daemon.

## v0.1.106 — 2026-12-18 — Agents hub: respawn, background dispatch, stop, as Claude Code 2.1.351

- A turn whose worker or daemon died is respawned after 10 s (`daemon.workers.respawnDelay`, `SXH_RESPAWN_DELAY`) with Claude Code's resume prompt; the row reads `exit -1; respawning`; at most 20 starts, and 3 crashes within 5 s give up (failed). A daemon stop reads `stopped`.
- Every hub dispatch is a background session (shared ones with `bg_isolation: none`), and the session the hub is opened from becomes one: the end-of-turn verdict applies to all.
- Stopping a session from the hub ends its background subagents, shells, monitors and pending wake-ups.
- Needs texts `allow network: <host>` and `MCP input: <server>`.
- Protocol: features `overview_respawn`, `overview_stop_work`, `session_bg_isolation`; config key `bg_isolation`.

## v0.1.105 — 2026-12-18 — Claude Code's SDK control protocol for sxh -p

- `sxh -p --input-format stream-json --output-format stream-json` answers Claude Code 2.1.351's control requests: initialize (SDK hooks and SDK MCP servers), interrupt, set_permission_mode, set_model, set_max_thinking_tokens, the MCP requests, get_usage, get_settings, apply_flag_settings, reload_plugins, reload_skills, stop_task, get_task_output, cancel_async_message, rewind_files, rewind_conversation, generate_session_title, side_question, get_context_usage (no grid yet), end_session, remote_control; and sends can_use_tool (tools, MCP tools, AskUserQuestion, ExitPlanMode), hook_callback and mcp_message.
- The init lists the 5 capabilities whose behaviour matches Claude Code's; the rest are not built yet or are claude.ai, desktop or Remote Control features.
- Daemon: `permission_prompt_tool` "stdio" (feature `permission_prompt_tool_stdio`). Leaving plan mode gives the "Exited Plan Mode" reminder on the next turn even when no turn ran in plan mode, as Claude Code.
- Parity scenarios drive the protocol on both programs.

## v0.1.104 — 2026-12-18 — The agents hub groups sessions as Claude Code 2.1.351

- The hub groups by Claude Code's job state (the end-of-turn verdict): a finished turn whose job goes on stays Working, a blocked one or a trailing question needs input, a failed one is red under Completed; busy subagents and teammates, pending wakeups and crons, a finished /loop and queued prompts keep a session Working; retryable API errors need input with a retry.
- Claude Code's waiting texts (`approve Bash: …`, `answer: … (A · B)`, `approve plan`), a subagent's prompt on its parent; no stalled group or chip.
- Stop (Ctrl+X, `sxh stop`) vs interrupt (Esc): `turn.cancel {stop}`; Esc keeps the job's group.
- Protocol: feature `overview_working`, overview `job_state`, `busy`, `background_shells`; durable event `session.job_state`.
- The classifier request as Claude Code's (the session's model, 3072 max tokens).

## v0.1.103 — 2026-12-18 — Attribution and screens as Claude Code 2.1.351; per-daemon mods state

- Attribution texts as Claude Code 2.1.351: claude-code-guide's fifth domain (plugin eval) and reference, the code-review sentence on every model, the auto-mode Bash paragraph per model, the model line for `[1m]` ids, the plan model's prompt under opusplan/haiku, no skill listing for an agent without the Skill tool.
- Screens as Claude Code 2.1.351: the trust dialog (blank first row, progress row erased, the "adds skills, agents, plugins, MCP servers, memory" warning; feature `trust_adds`), one version in the header, no-break spaces where Claude Code has them, the teammate notice waiting behind the effort notice, the credit-balance link, `--model claude-sonnet-4-6` without a warning.
- stream-json init checked against a signed-in Claude Code: the capabilities and built-in plugin lists explained by observation.
- Mods state per daemon instead of package globals; a shutdown race in agents fixed; a race-detector CI job for the daemon packages.
- Side-by-side comparison: a-attribution 151 → 0, a-tui 29 → 0 on their runs.

## v0.1.102 — 2026-12-18 — Side-by-side comparison with Claude Code 2.1.351: model aliases and the remaining sxh bugs

- Claude Code's model aliases on Anthropic providers (`default`, `best`, `sonnet`, `opus`, `haiku`, `fable`, `<family>[1m]`, `opusplan`), with `ANTHROPIC_DEFAULT_*_MODEL` overrides, in /model, --model, settings, ANTHROPIC_MODEL, the fallback model and subagents; the `[1m]` beta; `/model` picker rows, `-p /model` and the header as Claude Code (feature `model_aliases`).
- `/context` counted with count_tokens as Claude Code (feature `context_count_tokens`); compaction figures; stream-json init lists, message usage and ids, held results, persisted outputs, Edit patches, `subcommandResults`, `request_id` (features `message_started`, `item_start_usage`, `tool_allowed_by`, `turn_error_request_id`).
- Print-mode `modelUsage.maxOutputTokens`, thinking messages and background-task fields in stream-json; the `-p` background-command text; the auto-mode classifier's rule list; no title request after a task notification.
- Read, Glob and Grep run in parallel, results recorded as they finish; a subagent's first message and tools as Claude Code.
- Side-by-side comparison: sxh-bug differences 1,139 → 184 (of 4,772, all classified); the rest are owner decisions and adaptations.
- Fixes: data races in tests (a test's list; a package global written by every daemon start).

## v0.1.101 — 2026-12-17 — Claude Code 2.1.351 parity, rounds 2 and 3

Every open row of the Claude Code 2.1.347–2.1.351 comparison probed against 2.1.351 and sxh side by side (OWN-076; rows in docs/cc-parity/diff-2.1.346-2.1.351.md, captures in docs/cc-parity/captures/cc-2.1.351/).
- **Shell and processes:** on Linux `pkill -f`/`pgrep -f` no longer match the command's own shell and never stop sxh; stopping a hook or command never signals a reused process id; `gh` is no longer killed mid-request (no sign-out); `git commit`/`push` stay in the foreground when a subagent messages; sandbox guard links are renamed aside, not deleted; an unsandboxed command that sets a variable asks when the shell reads a startup file; Monitor commands run in the sandbox and follow Bash's rules.
- **Providers and settings:** gateway 400 recovery as 2.1.347 (retry, then drop optional fields, remembered until /clear); the 5-minute first-response wait on gateways; company sign-in with managed `inferenceIdpOidc` (`sxh auth login`); `~/.sxh.json` saves in read-only folders; `sxh purge` texts and worktrees.
- **Plugins and MCP:** `.mcpb`/`.dxt` bundles; plugin options (`plugin install --config`, `plugin configure`, a Configure dialog, secrets in the credential store); plugin.json `mcpServers` read with `.mcp.json`; McpTaskCheck; Artifact search; MCP forms survive a reconnect; connectors keep their tools when a notification is refused; `plugin validate` checks marketplace hooks; `plugin test` evaluates each file once (identical output, much faster).
- **Sessions and -p:** `-p "/goal …"` sets the goal and follows it; goals start with Claude Code's messages; plan mode in `-p` ends the turn as Claude Code; forks keep their own copies of earlier subagents and messages over 1 MiB; `--fork-session` in `-p`; memory files are not overwritten unread; far fewer file watches; a mod's compaction hook can replace messages; images of a prompt are saved to files the model can open; a stopped reply keeps what was written with "[Request interrupted by user]"; a note given with "Yes" reaches the model; send now moves a starting subagent at once.
- **Screens:** `@./` completion; copying skips lines behind menus and the reply bullet; narrow `/model`, `/memory` and WebSearch prompts; slider clicks; split mouse reports no longer type stray text; undo through history; `⎿ [Image #N]` rows; plan files named after the first prompt; screen-reader mode reads markdown, labels replies `claude:` and takes a note on permission prompts.

## v0.1.100 — 2026-12-17 — Claude Code 2.1.351 parity, second part

The rest of the Claude Code 2.1.347–2.1.351 changes (OWN-076; rows in docs/cc-parity/diff-2.1.346-2.1.351.md).
- **Requests and prompts:** the cyber-verification beta to api.anthropic.com in 2.1.351's place; the title request retried after a turn when the answer was unusable (at most 3, prompts of 10+ characters); Claude Code's auto-mode notice ("While auto mode is active:", "## Exited Auto Mode"); MEMORY.md in its own quoted block; "Tool loaded." after ToolSearch; a 403 naming a beta drops it and retries once; up to 64 subagents at once (32 with ≤ 4 GiB of memory); NotebookEdit, Read (UTF-16LE), ScheduleWakeup and permission texts; the auto-mode classifier labels user messages, answers and approvals as `user`.
- **Behaviour:** a long `sleep` runs and moves to the background at its timeout or on a new message; a manual `/compact` no longer tells the model to continue without asking; `$1`/`$2` skill placeholders; piped `!` lines in `-p`; hook `attachments`; `/code-review` second look, filter, mistyped flags and stack targets; rewind stops the subagents of removed messages and `--rewind-files` exits 1 when nothing was restored; a marketplace update keeps a clone with local changes in `plugins/.trash`; plugins in your own `enabledPlugins` load in place; `CLAUDE_CODE_WEB_SEARCH_MODEL`; config restore from backup in `-p`; `sxh mcp list --json`; a server whose tool list fails stays connected.
- **Screens:** the trust dialog's warning and "No, exit" default; gray and light theme colours; keyboard selection (Shift+Left at an empty prompt; Ctrl+] opens the link under the cursor, otherwise the latest artifact as before); a stalled turn shown by the spinner's colour only (owner decision); the rewind confirm layout and backup-failure texts; pasted lines in question answers.
- **New, layout inferred from Claude Code's texts (not captured):** an after-turn card for a command auto mode blocked (Ctrl+X O allow once, Ctrl+X Y always allow in this project); a sandbox network card after the turn instead of a question mid-command (feature `sandbox_network_card`, `sandbox.network.allow`); an MCP sign-in prompt when a tool call needs one (feature `mcp_sign_in_prompt`).
- **Fixes:** Monitor hooks belong to each daemon (in tests, stale hooks of stopped daemons ran); a plugin's pane or status could be lost at launch (the plugin list is read once the event stream is live).

## v0.1.99 — 2026-12-17 — Performance overhaul, phase 3; Claude Code 2.1.351 parity, first part

Phase 3 of the overhaul (OWN-075, OWN-076) and the first fixes from the Claude Code 2.1.351 comparison. Numbers in docs/perf/results/phase3-*.md.
- **Launch in two requests** (PERF-BOOT-05, -06, -10, -12, -13; feature `session_open`): the launch's steps and start-up reads go in `session.open`; the first screen is unchanged. Start-up requests 28 → 4, `sxh -p hello` 17 → 5, resume of a 5,000-item session 903 → 397 ms. Settings at start-up are read as values (197 KB → 13 KB). The GitHub PR check runs after the first screen.
- **The context figure is pushed** (PERF-WIRE-15, -17; feature `context_changed_event`): requests per turn 4 → 2.
- **Fewer daemon statements per launch and turn** (PERF-DMN-18..21): one statement per sequence number, cached attachments, no git processes for the worktree sweep after the first session in a folder. Every write is still immediate.
- **`perf` workflow** (PERF-GUARD-11): benchmarks and end-to-end probes with a trend across runs; manual only.
- **Claude Code 2.1.347–2.1.351 recorded** (docs/cc-parity/diff-2.1.346-2.1.351.md) and the side-by-side comparison re-run against 2.1.351. Fixed: the auto-mode beta in `-p`, safeguards provenance, the Read/Workflow/Monitor/ExitWorktree tool texts, the Monitor timeout cap (10 min), ExitWorktree keeping a branch it cannot delete, `tool_calls` counts in the stream-json result, the 400 recovery steps, subagent and teammate request metadata, and the title request's shape.
- **Shell permissions as Claude Code 2.1.351**: an allow rule no longer covers a program run through `xargs` (with Claude Code's text); here-document bodies are not matched by deny/ask rules; with `blockReadsOutsideWorkingDirectories` the auto-mode classifier decides shell commands; `rm` of the working folder or a parent cannot be allowed by a rule; an `rm` guard refuses deleting the home folder, a top-level folder or a drive, even inside scripts; `git status`/`diff`/`log` ask first when only a subfolder of the repository is trusted.
- **Fixes:** Up-arrow history walks past recalled `/` and `!` commands (a recalled entry shows no menu until edited, as Claude Code); withdrawing workspace trust takes effect at once for skills, hooks, MCP servers and plugins (it could take up to 3 s); a daemon restart could leave the old daemon stuck and ignoring SIGTERM (fixed in v0.1.98's tree, listed here for the record of the bug).

## v0.1.98 — 2026-12-17 — Performance overhaul, phase 2: streaming and history

Phase 2 of the overhaul in docs/perf/ (OWN-074). Numbers in docs/perf/results/phase2-*.md; a summary in docs/perf/results/SUMMARY.md.
- **Resuming a long session loads only its latest history** (PERF-TUI-19, PERF-HIST-01..08, PERF-WIRE-16): the daemon answers the newest ~200 items in one call (feature `session_snapshot_tail`) and older ones page in as you scroll up, jump to the top or use a feature that needs the whole history (`conversation.list {before_seq}`, feature `conversation_list_before`). Resuming a 5,000-item session: ready in 0.48 s (1.30 s), 33 MB of memory (62 MB); attach and load 19 ms (909 ms). Old daemons get the full history as before.
- **Linear mode resumes from the last compaction**, as Claude Code's classic renderer does.
- **No streamed text is lost under load** (PERF-WIRE-13, feature `merged_deltas`): adjacent deltas are merged, never dropped (a stalled reader lost 65 % of a flood before, 0 % now). `sxh -p --include-partial-messages` writes merged deltas under backlog where some were missing.
- **Compact delta frames, encoded once** (PERF-WIRE-14, feature `compact_delta`): about 98 bytes per streamed token on the TUI link (478); publish → TUI 0.45 ms p95.
- **The TUI redraws only what changed** (PERF-TUI-13, -14, -16): an unchanged frame costs ~0.1 µs with no allocations; streamed lists 0.3–0.5 ms per word (10.9 ms), code blocks 0.2 ms (2.5 ms); the idle frame no longer grows with session length.
- **Transcript search** (PERF-TUI-17) indexes in slices without freezing the screen (one 1.1 s freeze at 5,000 items before), and the search bar reads as Claude Code's: `indexing…`, `indexed in Nms`, `i of n`, `enter to keep` / `esc to cancel`; the query applies once the index is complete.
- **Fix:** lists the TUI fetches (processes, monitors, schedules, goal, tree, workflows, preferences, extension dialogs) are read again when a live event overtook the answer, as for the plugin list in v0.1.97.
- PERF-TUI-18 closed by measurement: the daemon's tool summaries would save no decoding.

## v0.1.97 — 2026-12-16 — Performance overhaul, phase 1: costs stop growing with session length

Phase 1 of the overhaul in docs/perf/ (OWN-072). Every database write stays immediate (owner decision O-DMN-1). Numbers in docs/perf/results/phase1-*.md; a summary in docs/perf/results/SUMMARY.md.
- **The daemon keeps each live session's state in memory** (PERF-DMN-10..12): the session row, the mapped history (only new messages are mapped), and the request preview, rebuilt only when one of its inputs changes. At 2,000 items the context figure costs 2 ms of CPU (300–380 ms before phase 1) and Enter to the request leaving the daemon takes 35–41 ms (789 ms).
- **The `~/.sxh` mirror writes only what changed** (PERF-DMN-14, -17): in a long session it went from about half of the daemon's CPU to about 5 %, and a turn from 22–31 s to about 3.5 s.
- **Workspace facts are cached** (PERF-DMN-15): git root, settings and instruction files, trust and shell search are answered from a cache kept exact by file watches; file-system calls per tool call fell from about 870 to about 110.
- **Old outbox rows and checkpoints are pruned** (PERF-DMN-16; migrations 0057, 0058).
- **Requests run in parallel, in order within each session** (PERF-WIRE-10, feature `concurrent_requests`): a request of one session never waits behind another session's; the TUI's start-up reads went from 1.6–1.9 s each to tens of milliseconds.
- **Events carry their records** (PERF-WIRE-11, -12; features `event_records_inline`, `event_tool_summary`): message, turn and approval events include the full record, so the TUI no longer refetches them (requests per turn 12 → 4); tool events carry the tool name, call id, exit code and memory kind.
- **The TUI decodes each item once and redraws only the changed turn** (PERF-TUI-10..12, -15): a new item at 5,000 items costs 0.14 ms (48.5 ms), a chunk of command output 0.06 ms (43–45 ms), the same as at 100 items.
- **Two-phase daemon start** (PERF-BOOT-11, feature `two_phase_boot`): the daemon answers health and capabilities as soon as its socket is bound; recovery, resumed turns and queued messages load behind a gate.
- **Fix:** rows of a cancelled or interrupted turn (the summary row, an Edit's Interrupted/Error label) always match a fresh render, as Claude Code draws them from the final records (BG-32).
- New CI guards: incremental view equals a full rebuild after every event; every TUI hook's cost flat in session length; file-system calls counted per tool call; tighter SQL budgets.

## v0.1.96 — 2026-12-16 — Performance overhaul, phase 0: less lag while streaming, shorter pauses between tool calls, faster `-p`

Phase 0 of the overhaul in docs/perf/ (OWN-070, OWN-071). No screen changed; numbers in docs/perf/results/.
- **Typing while an answer streams** stays responsive: the desktop-notification check no longer re-reads the session on every message, decoded tool results and block layout are cached, the composer finds `@` and `/` tokens without a regexp, and search no longer rebuilds on every streamed word (PERF-TUI-01..05). In a 100-turn session the echo while streaming went from 115 ms (829 ms worst) to 35 ms (71 ms worst); one streamed word costs about 1 ms whatever the session length up to 2,000 items.
- **Shorter pauses between tool calls:** prepared statements are reused, the session row is cached, notices read item metadata only, workflow and trust reads are cached, and new indexes back the history lookups (PERF-DMN-01..07). Daemon CPU per tool call is down about 64 % and SQL statements per call from about 550 to about 100.
- **An idle daemon is idle:** the outbox dispatcher and the other background loops wait for work instead of polling the database (0 statements per second, about 0.2 % CPU).
- **No request waits behind a slow read:** read-only methods run beside the ordered lane (owner decision D3; docs/protocol.md § Framing). The SDK decodes each answer once, streamed text is passed on without a 16 ms hold, and the per-connection queue for streamed frames holds 1,024 frames (PERF-WIRE-01..05).
- **The context figures** refresh after each model call as before, with bursts merged (PERF-WIRE-06).
- **`sxh -p` ends right after its answer** when the run started no background work, as Claude Code does (PERF-BOOT-01); the version policy is answered by the running daemon (PERF-BOOT-02), certificates load on first use (PERF-BOOT-03), and an autostarted daemon tells the client when it is ready (PERF-BOOT-04).
- **Profiling for lag reports:** `SXH_CPUPROFILE`, `SXH_TRACE` and an opt-in daemon profile socket `SXH_PPROF_SOCKET` (docs/troubleshooting.md).
- **Fixes:** a mod pane closed under load no longer comes back; a background subagent waiting on a Monitor no longer reports a second start when the monitor ends during a turn.
- CI guards count hook cost, SQL statements, RPCs, allocations and route lanes, so these gains cannot quietly regress.

## v0.1.95 — 2026-12-15 — Skills rows under the prompt as in Claude Code; Code Mode subagent framing

- **`⎿  N skills available` hangs under the prompt** (OWN-069, Claude Code 2.1.341). The skills and agent-types rows sit directly under the prompt that brought them, with no blank row above or between them (agent types first), also when the announcement comes late, under a wrapped prompt, in ctrl+o, in the plain-text dump and after a resume. `skills.announced` and `agents.announced` are now stored events (feature `announced_rows`), so a resumed session shows them again. Linear mode prints `system: 1 skill available`.
- **The model-fallback line comes back after a resume** (CONF-137): replayed events were dropped by the snapshot cursor.
- **Code Mode subagents see what the user was answering** (OWN-068, layout inferred). A Code Mode subagent's task framing adds "[Code Mode — what they were answering]" with the end (last 1,000 characters) of Claude's message before the user's request, after the "what the user asked" block. Claude Code 2.1.346 has the text but its code does not show the layout; sxh's is a best guess (docs/differences-from-cc.md).

## v0.1.94 — 2026-12-15 — Code Mode (experimental), as in Claude Code 2.1.346

- **Code Mode** (OWN-067, CODEMODE-01..15). Turned on with `SXH_EXPERIMENTAL_CODE_MODE=1` (or `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1`) from the shell, user settings, `--settings` or managed settings. Project and local settings can't turn it on, and a `0` anywhere wins. A one-time opt-in dialog stores `codeModeCaveatsAcceptedV1` in `~/.sxh.json`. A start-up line and a `/status` row say whether it is on, or why not.
- **The REPL tool:** the model gets one tool, `REPL`, and writes JavaScript. Scripts run in one sealed goja VM per session that keeps its variables, with top-level await and the last expression as the result. Scripts call every session tool as a global, plus `tools`, `searchTools`, `describeTool`, `$`, `edit`, `write`, `file` and `log`. The result reaches the model as `<repl-output>`. Limits: 30 s of the script's own time by default (600 s max), 10 minutes of waiting, and caps on calls and output.
- **Permissions and hooks inside scripts:** every tool call a script makes goes through the normal checks, prompts and PreToolUse/PostToolUse/PermissionRequest hooks under its own name. `REPL` itself asks only when a rule names it, and then shows the script's description. No or Esc at a prompt stops the script; No with a comment refuses that one call. A hook's `continue:false` refuses the rest of the script. Auto mode reviews a script once and refuses calls a hook changed ("This code was NOT run…").
- **Terminal:** the calls a script makes show as ordinary rows, live; the script is a collapsed Code row in ctrl+o; a failed script gets a one-line error label, and Esc shows Interrupted.
- **Background scripts** in auto and bypass modes: `(dispatched #N)`, results delivered as events, `Poll`, a 2-hour cap, and a Scripts section in `/tasks` with stop. A script the daemon lost on exit is reported as lost.
- **Resume, fork and subagents:** a session resumed without Code Mode moves to the ordinary tools for good. Forks, and subagents whose tools name `REPL`, inherit Code Mode.
- Protocol: `session.code_mode`, `session.code_mode.scripts`, `session.code_mode.stop`, the `code_mode.script` event and `parent_call_id` on tool events; feature `code_mode`; see docs/protocol/code-mode.md.
- Deliberate differences (docs/differences-from-cc.md): any model may use it; no gateway, account or HIPAA refusals (a goja engine self-check instead); no restart after the opt-in; goja instead of Bun; sxh's own model-facing prompt where Claude Code's text is not known.

## v0.1.90 — 2026-12-14 — Gap wave 3 against Claude Code 2.1.346: /config as 2.1.346, changed-files notes after a range mention, thinking replayed after a daemon restart, plugin agents held per session, held /reload-plugins changes nothing, bundled skills as 2.1.346, lenient plugin agent files, open parity rows re-measured

- **/config as Claude Code 2.1.346** (OWN-060, walked live side by side). The search matches a setting's key, name and values (`vim` finds Editor mode) and lists the names that start with what you typed first; Esc on the empty search line goes to the list and Esc there closes; Tab only switches tabs from the tab row; the name column is as wide as the longest name; `No settings match "…"` as Claude Code words it; "Switch to stable channel" is a numbered confirmation, Language and Output style are drawn as in Claude Code; "Always deliver in this session" sits in the Messaging group; the record left on close shows the values bold, with the Auto-compact window line last (`Auto-compact window for <model> set to 500k tokens`).
- **A held `/reload-plugins` changes nothing** (OWN-061, EXT-17). When the prompt-cache gate holds a reload (it would add or remove a plugin MCP server in a warm conversation), the plugins' skills, commands, agents and hooks stay as they were too, as in Claude Code, also across the daemon's own rescans; `/reload-plugins --force` (or a reload without `hold_on_cache_impact`) applies everything at once.
- **Earlier thinking survives a daemon restart** (knowledge 01:113, D346-21, CACHE-22). The signed thinking blocks of an answer are stored with the session's history (item field `thinking_replay`, feature `item_thinking_replay`) and sent back with that answer to the model that wrote them, also after `sxh daemon restart`, as Claude Code replays them from its transcript: the first request after a restart keeps the prompt cache. Refused replayed thinking follows Claude Code's rules: a refusal that names a thinking block strips it; an unexplained 400 or 422 from an endpoint other than Anthropic's API sends the same request once more, then once without the thinking (recorded once answered; put back, with the first refusal shown and "If other sessions work and this one keeps failing, start a new session (/clear).", when that is refused too); an unexplained 400 from Anthropic's API no longer strips thinking. `CLAUDE_CODE_DISABLE_REPLAYED_THINKING_PROBE` turns the probe off.
- **Plugin agents are kept for the session until `/reload-plugins`** (OWN-059, EXT-31). A session and its subagents keep their plugins' agent definitions as first read, as Claude Code does: a plugin agent file edited or deleted, or a plugin enabled or disabled, changes the session's agents only at `/reload-plugins` (which the `/plugin` dialog runs when it closes after a switch), an install from the session, or an in-session plugin auto-update. Feature `plugin_agents_held`.
- **Files changed on disk are told to the model** (D346-11, TOOL-122, Claude Code 2.1.346). Before every model call, a file the session wrote with Write or Edit (or showed with `cat`) that changed on disk since is read again and told in the system message: `Note: <path> changed on disk since you last read it. …` with the new side of the diff (8 lines of context, numbered as Read numbers lines), or "The changes are not shown here; use Read if you need the current content." for a file over 4096 bytes. An `@file#L2-3` mention of some lines no longer hides the change, so the model no longer writes its own copy back over your edits. Feature `changed_files_notice`.
- **`sxh plugin test` reports a skipped inline hook as Claude Code does** (MOD-16): `the engine reported:` / `  closer's tool.call hook was skipped: closer: outer is not defined`.
- **A plugin's agent file loads as in Claude Code** (EXT-13, live 2.1.346). A plugin agent file with a frontmatter that does not parse or is missing, or without a name or description, still gives an agent, named `<plugin>:<file name>`, described "Agent from <plugin> plugin", with the rest of the file as its prompt; only a file over the frontmatter limit is refused. User agent files stay strict; `sxh plugin validate` still reports the faults.
- **A failed background hook reads as in Claude Code** (D345-08). The transcript shows `∷ <name> hook failed` (or `hook reported a problem` for exit code 2) and the stderr for an `async` hook, where it said `hook error`.
- **`CLAUDE_CODE_DEBUG_LOGS_DIR` naming a folder** (HEAD-11, Claude Code 2.1.337). A folder that exists gets the debug log inside it; any other value is still the log file's path.
- **Knowledge rows re-measured** (gap wave 3 W3-C): the open rows of the knowledge base, the 2.1.341 → 2.1.346 string diff and changelog diff were measured again against v0.1.89 and settled; environment variables CLAUDE_BG_SILENT_PEER_TIMEOUT_MS, CLAUDE_CODE_JIT_POLICY_AFTER_STARTUP and EMBEDDED_SEARCH_TOOLS are recorded as not applicable.
- /code-review of a branch, tag, commit, range or path that is not checked out: the read-in-place section of Claude Code 2.1.346 is now tested for every target kind (TestTargetReadInPlace); D345-19 and D346-25 settled.
- Bundled skills measured against Claude Code 2.1.346 (CMD-44 done): dataviz's legend rule, references and new scripts/render.js; the /update-config settings schema (disableMcpEvents, permissions.webFetchAllowRulesSkipAsk, sandbox.allowNewRepositories, sandbox.allowManagedExcludedCommandsOnly); claude-api's text and files with async tools, and so /doctor prompt-audit; goldens re-captured, plus the [hooks-only] variant.
- /team-onboarding: the usage data opens with sessionProvenance, and over 60 sessions are kept by title and pull requests, as Claude Code does.
- /insights: each request opens with Claude Code's helper marker line.

## v0.1.89 — 2026-12-13 — Gap wave 2 against Claude Code 2.1.346: MCP skill versions, MCP event headers and saved cursors, the holdsTools early send, the auto-compact raise in print/SDK sessions, every slash command in linear mode with the editor, failed --bg launches, the IDE selection context

- **Linear mode opens the editor** (OWN-053). `/keybindings` and a file opened from `/memory` run `$VISUAL`/`$EDITOR` on the terminal, as Claude Code's screen-reader mode does; linear mode stops reading while the editor runs and reads again when it exits. `/keybindings` is no longer refused there.
- **Every slash command works in linear mode** (OWN-048, A11Y-03). Linear mode (screen-reader mode) runs the terminal UI's own commands: skills, plugin commands, MCP prompts, `/compact`, `/clear`, `/model <name>` and the rest record, submit and switch sessions as in the full interface; a command's dialog is drawn flat and answered with typed keys (a digit chooses, Escape then Enter goes back); `/` and `/help` list the commands as plain text; `/tui` and `/focus` answer in Claude Code's screen-reader words; an unknown `/word` is `Unknown command: /word` instead of a prompt. The list: docs/tui/linear-commands.md.
- **A skill an MCP server serves is approved for one version** (OWN-045, Claude Code 2.1.337). Its version is `sha256:` and a hash of the server, the skill's address and its files' digests. Only `Skill(<name>@<version>)` in the user or managed settings or the session, or `Skill(mcp__<server>__*)` in the user or managed settings, allows it; a rule on the whole Skill tool does not, and plan mode or an ask rule always asks. The prompt reads `[Skill changed. ]Load skill "<name>". It can direct sxh to run code. …`; the TUI dialog offers "Allow once", "Allow this version of <name> (saved in your user settings)" (written to the user settings) and "Deny". With nobody to ask the model reads "… Do not try to approve it yourself."; a skill whose version changed between the prompt and the load is not loaded. The channel relay carries `mcp_skill.version`. Feature `mcp_skill_versions`.
- **MCP events: arguments marked `x-mcp-header` go as `Mcp-Param-<Name>` HTTP headers** (SEP-2243, Claude Code 2.1.346), with the MCP SDK's declaration rules and encoding; event types with invalid declarations are left out, and a value no header can carry refuses the subscription with Claude Code's text. Feature `mcp_event_headers`.
- **MCP events: resume positions survive a daemon restart** in `~/.sxh/mcp-event-cursors.json` (Claude Code 2.1.346's file), with its "over the cap" and "the file is full" messages. Feature `mcp_event_cursor_file`.
- **holdsTools sends the next request early** (OWN-046, EXT-01). While a held `PostToolUse` hook of Anthropic's security-guidance plugin runs, the next model request is already sent; nothing of its reply shows and no tool runs until the hook ends, and the reply is dropped and the request sent again when the hook added context, blocked or stopped the turn (`usage.recorded` with `dropped: true`). As Claude Code, only with a provider of type `anthropic` and Claude Code's flags available; otherwise the hook is an ordinary one, its rewrite included.
- **`autoCompactRaisedForLoad` raises the auto-compact window** (OWN-051, SESS-10). From the flag settings (`--settings`, a profile, `sxh-daemon --settings`) and only in print/SDK sessions (OWN-056; interactive sessions never raise), a user-settings window of 300k to 1M tokens is raised to twice what loads with every request when that load passes half its threshold; `/context` shows `raised from N to M tokens in this conversation, to fit what loads with every request` (`session.context` `load_raise`, feature `context_load_raise`).
- **A pending approval survives another agent finishing** (D346-12, PERM-06). Confirmed by a test: a background subagent that ends while an edit waits for approval leaves the approval pending.
- **`sxh --bg` with an option Claude Code refuses starts a failed background session** (OWN-050). `sxh --bg --hard-fail hello` (also `-m`, `--routine`, `--nested-model-access`, `--nested-model-call-budget`, any unknown option) prints `backgrounded · <id>` and exits 0, as Claude Code 2.1.346; the session failed before start (`exit 1 before init — error: unknown option '--hard-fail'`): state.json says failed, `sxh agents --json --all` lists it, `sxh logs` and `sxh attach` refuse it with Claude Code's texts, the agents view lists it as completed and Enter runs its prompt. `sxh --bg` without a prompt prints `(idle — send a prompt to start)`. Feature `session_start_error`.
- **The connected editor's selection** (knowledge 01:104). With an editor connected through `/ide`, the composer shows `[⧉ 2 lines selected]` or `[⧉ In a.txt]` before the draft; the prompt sends it to the model as Claude Code's `selected_lines_in_ide` / `opened_file_in_ide` note, and the transcript shows `⎿  ⧉ Selected 2 lines from a.txt in <editor>`. Backspace on the pill dismisses the selection; a file a Read deny rule covers is not sent; the editor's at-mention inserts `@file#L3-5`. Events `ide.selection_changed`, `ide.at_mentioned`, `turn.submit ide_selection`, feature `ide_selection` (docs/protocol/ide.md).

## v0.1.88 — 2026-12-13 — Gap wave against Claude Code 2.1.346: MCP events and the channel permission relay, holdsTools and the gated bundled skills, gateway metadata and auto-mode safeguards, iTerm2 panes, processWrapper, the /code-review rewrite, /plan for review, linear mode as screen-reader mode, fleet flags and IDE extension install

- **A plugin's forked skill does not fall back to another agent** (S346-21, EXT-04). A `context: fork` skill of a plugin that names an agent of its own plugin is refused when that agent is not loaded (`Skill <x> did not run: it needs its plugin's agent '<a>', which is not loaded, and it won't fall back to another agent. …`, with Claude Code's bare-mode hint) or when the plugin's file for it is invalid (`…the definition of its agent '<a>' is invalid. Fix it and start a new session.`). Any other missing agent still runs on general-purpose with the note.
- **`sxh plugin details` lists hook events and the kinds' notes** (S346-20). The inventory shows `Hooks (n)  <events>  (harness-only — no model context cost)` and `MCP servers (n)  <names>  (tool schemas resolved at runtime; not counted)`, and the cost table lists skills, agents, then commands, as Claude Code 2.1.346.
- **Forked skills answer as Claude Code 2.1.346** (D346-19, EXT-04). A `context: fork` skill's result is `Skill "<name>" completed (forked execution).`, `Result:` and the subagent's report. A skill that names an agent that is not loaded now runs on `general-purpose` and says so (`NOTE: the agent '<x>' that this skill names is not loaded. …`); it was an error.
- **A skill saved a moment ago is never "unknown"** (D345-20). When the Skill tool does not find a skill, it re-reads the skill folders at once.
- **An over-budget skill listing keeps the descriptions of the skills you use most** (Claude Code 2.1.337's usage rank); bundled skills are never shortened.
- **The frontmatter `compatibility` key is read** (at most 500 characters) and listed by `skills.list`. As in Claude Code 2.1.346 on your own computer, the Skill result carries no line for it.
- **The skill listing is written to the session's transcript file as Claude Code's `skill_listing` attachment row** (`content`, `skillCount`, `isInitial`, `names`, `digests`, `rendered`).
- **`sxh plugin validate`: files in a plugin's `bin/` are a note, not a warning** (D346-39), so `--strict` passes; the JSON report has `notes` and `bin`.
- **`sxh plugin uninstall` and `/plugin` say when a plugin's data folder could not be deleted** (D346-02): `Its data folder could not be deleted (<dir>); you can delete it yourself.` `plugin.uninstall` returns `dataLeft` and `warning`.
- **A plugin's `agents/` folder is read recursively**; a subfolder is part of the agent's ID (`<plugin>:review:security`).
- **Claude Code's switched-off bundled skills are ported** (OWN-033): `commit`, `pr`, `explain-usage`, `setup-claude` and `eval-builder` ship off, as there. `SXH_ENABLE_GIT_SKILLS=1` turns on commit and pr, `CLAUDE_CODE_ENTRYPOINT=remote_cowork` explain-usage and setup-claude, `SXH_ENABLE_EVAL_BUILDER=1` eval-builder.
- **Mods: `$.prompt.media` and `$.prompt.suggest`** (MOD, knowledge 22:57). A mod reads an image of the prompt being submitted and proposes the prompt box's dim suggestion.
- **Mods: `$.telemetry.log` and `$.telemetry.mark`** are accepted and can be hooked (`telemetry.log`, `telemetry.mark`); sxh sends the records nowhere.
- **Mods: `$.wasm.compile` and the `WebAssembly` global** run WebAssembly modules in a hooks module, on wazero (function imports only).
- **`sxh plugin test`: `test(name, { plugins })`** loads inline plugins beside the plugin under test (MOD-16).
- **The plugin-authoring skill ships the type file of Claude Code 2.1.346** (knowledge 22:96).
- **GitHub marketplaces are cloned over SSH when SSH to GitHub is set up**, else over HTTPS, and the other way when the first fails (knowledge 07:69). `CLAUDE_CODE_PLUGIN_PREFER_HTTPS` (`SXH_PLUGIN_PREFER_HTTPS`) or `CLAUDE_CODE_REMOTE` makes it HTTPS only.
- **Marketplace auto-update** (knowledge 07:70). `/plugin` → Marketplaces has *Turn on auto-update* / *Turn off auto-update*; a settings entry's `autoUpdate` wins. When the first session of a project starts, the daemon refreshes those marketplaces and updates their plugins, and the terminal says `Plugin updated: <name> · reloaded for this session` or `· Run /reload-plugins to apply`. `DISABLE_AUTOUPDATER` switches it off unless `FORCE_AUTOUPDATE_PLUGINS` is set. Feature `plugin_auto_update`.
- **`/reload-plugins` protects the prompt cache** (knowledge 11:69). A reload that adds or removes a plugin's MCP server in a conversation that sends its tools in full is held with Claude Code's warning; `/reload-plugins --force` applies it. `extensions.reload` takes `hold_on_cache_impact` and `force` and answers `held`, `cache_impact` and `warning` (feature `reload_cache_gate`).
- **Plugin settings keys** (knowledge 09:69). `additionalMarketplaces` is read as `extraKnownMarketplaces` (a file that sets both gets Claude Code's warning). The managed `pluginTrustMessage` is added to the trust warning before an installation (`plugin.list` `trust_message`, feature `plugin_trust_message`). The managed `disableSideloadFlags` refuses `--plugin-dir`, `--plugin-dir-no-mcp`, `--plugin-url`, `--agents` and a `--mcp-config` that brings a server, with Claude Code's text.
- **A plugin's root `settings.json` is offered as the plugin settings base** (knowledge 09:18, plugin side).
- **`holdsTools` is honoured for Anthropic's official security-guidance plugin only** (OWN-032), as in Claude Code. Its `UserPromptSubmit` hook no longer holds the prompt: the model is asked at once, the hook's output is ignored, and tools and Stop hooks wait until the hook ends; a hook that times out, cannot start or fails is reported. Its `PostToolUse` hook cannot rewrite a tool's output. In every other hook the key is ignored.
- **The organization's guard `cc-plugin-sec-default@builtin`** (MOD-148, knowledge 22:90). It is seated with managed settings. `allowManagedModsOnly` leaves out the mods a person installs; by default the organization's classic hooks, prompt content, settings and tool policy pass over those mods, and their `allow` stands over a deny only with `allowModsToOverrideDenyRules`. `/plugin` lists it as `Security default`, locked. Feature `mods_guard`.
- **Closing `/plugin` after a switch runs `/reload-plugins`** (MOD-149, knowledge 22:23), and the reload re-reads the session's mods: one switched off stops, one switched on loads.
- **`/plugin` shows a plugin whose hooks module is not running**: `mod off` in the Installed tab and `Its hooks module is not running: <reason>` in the Errors tab; a mod's details name the events the organization's guard passes over. `mods.list` lists such a plugin with `state: "failed"` and `errors`, and a loaded mod's `note`.
- **Mods: the `BesidePrompt` site** (D346-32, MOD-150). A mod's cell stands at the right of the footer row and the prompt gives its columns up. A Box of the cell with `position: "absolute"` and `anchor: "above"` floats over the rows above the prompt and, as in Claude Code 2.1.346, is cut at the rows of a queued message. A toast box takes at most 40 columns and three lines of text.
- **Auto mode follows Claude Code 2.1.345 and 2.1.346** (PERM-24, OWN-025, OWN-027, OWN-028; D345-33, D345-36, D345-37, D346-34, 04:69). A `PreToolUse` hook of your settings or of a plugin that answers `allow` approves the call again without the classifier; the `allow` of a hook that a skill, a command or an agent declares is ignored there (live probe on 2.1.346), for `PermissionRequest` hooks too, with Claude Code's warning "Auto mode ignored an approval from a skill's, command's, agent's, or plugin's hook. A hook in settings can still answer most prompts." A sandboxed Bash command is checked like any other: `sandbox.autoAllowBashIfSandboxed` approves nothing in auto mode, and an ask rule on all of `Bash` asks. An edit of a script that your `PreToolUse` or `PermissionRequest` hooks run goes to the classifier instead of running as an ordinary edit. The classifier now reads your CLAUDE.md files and the auto-memory index, so a go-ahead that you asked sxh to remember ("always push after you commit") can clear a soft block when it names the action; it is also told which tools a compaction summarised and, before a `git push` or `gh` command, which repository the command publishes to and whether it is public. docs/protocol/permissions.md.
- **Auto mode texts of Claude Code 2.1.346** (S346-13, S346-14, S346-19). A blocked call tells the model "If another way does not do what was denied, take it. But do not get the denied action itself done with a different tool, in smaller steps or with a script…". When the conversation no longer fits the classifier's model you are asked about the call ("The conversation is too long for auto mode's check…"), and where nobody can be asked it does not run; deny rules and `autoMode` lists over about 1 MB refuse the calls that need the check. A sandboxed command that fails to write in a hidden credential folder (`~/.ssh`, `~/.aws`, …) tells the model to ask you before writing there outside the sandbox.
- **A call auto mode refused without a safety check is marked** (15:125, for the `-p` output): its `permission.blocked` event carries `auto_mode_unchecked`, `no_check_in_session` (no classifier, or rules too large to send) or `no_verdict` (no verdict, as in an outage), as Claude Code's `permission_denials`. Feature `auto_mode_unchecked`; docs/protocol/permissions.md.
- **`permissions.webFetchAllowRulesSkipAsk`** (managed settings; Claude Code 2.1.345, D345-03): with it, `WebFetch(domain:…)` allow rules fetch their sites without asking even when a rule asks about all others.
- **`cp` and `sed` that only read a protected folder no longer count as writing it** (D346-27): `cp .sxh/skills/x/SKILL.md notes.md` and `sed -n 1,5p` on a skill, agent or command file are not "always confirmed", and accept-edits runs such a copy into the working directory.
- **Sandbox as Claude Code 2.1.346** (D346-01, D346-33, D346-38, D346-40). The sandbox starts the system's `bwrap` whatever `PATH` says (a `bwrap` found only on `PATH` is used with a warning), and only the managed settings choose another with `sandbox.bwrapPath`. sxh's own programs are read-only for sandboxed commands. An `allowRead` key behind a linked `~/.ssh` is readable. `sandbox.allowNewRepositories` is accepted. docs/protocol/sandbox.md.
- **An invalid value in the managed settings' `sandbox` object restricts instead of being skipped with its file** (Claude Code 2.1.345, D345-38): switches take their restrictive value (`enabled` true, `allowUnsandboxedCommands` false, …), other invalid values are ignored one by one, and `sxh doctor` and `/status` list each with Claude Code's sentence. A managed settings file that your own account could change is reported in `/status` (09:36).
- **A managed settings file is never skipped for one bad value** (as Claude Code): each value is read alone. A switch that can only restrict takes its restrictive value (`allowManagedHooksOnly` true, `permissions.disableBypassPermissionsMode` "disable", …), an allowlist becomes empty, `permissions.allow` and its like are withheld while `deny` or `ask` beside it cannot be read, and any other invalid field is ignored alone. `sxh doctor` and `/status` list each repair. Before, a typo dropped the whole managed policy.
- **Plugin settings layer** (09:18): the settings store takes a plugin base under the user settings that holds a plugin's `agent` and `subagentStatusLine` (`settings.Store.SetPluginBase`), for the plugin loader to fill.
- **`sxh purge` as Claude Code 2.1.346** (D345-23, D346-29). The plan lists each item as `dir:`, `file:`, `config:` or `filter:` with its description below, and the result names what was deleted by group. A project folder that is a link is left, a transcript folder that cannot be read is named, and both end with `Couldn't delete N item(s):` and status 1; nothing to delete is an error with status 1.
- **Deleting a background session keeps a worktree another session uses** (D346-07): the hub's delete and `sxh rm` leave such a worktree and say so.
- **`-p` waits and reports as Claude Code 2.1.346** (gap wave P8). After 5 s of waiting for background work stderr gets `Waiting for background work to finish (shell "npm run dev", subagent "…", scheduled wakeup). Press Ctrl+C to exit now.`, again only when new work appears; the idle ceiling no longer ends the wait while a running command's `timeout` lies ahead (D346-10). A custom command or skill that cannot build its prompt prints Claude Code's text and exits 1 in text and JSON output (D346-35). Invalid `--mcp-config` entries are skipped and listed in init's `mcp_server_errors`. stream-json warns when a turn starts in a deleted working directory. Calls auto mode could not check are `permission_denials` with `auto_mode_unchecked`; the result is an error and the run exits 1 (`CLAUDE_CODE_DISABLE_UNCHECKED_ACTIONS_ERROR` turns that off).
- **stream-json task messages for MCP tasks and remote agents** (gap wave P8). An MCP call moved to the background is a task of type `mcp_task`, an agent on a remote daemon one of type `remote_agent`, with Claude Code's notification summaries (`<server>/<tool> completed`, the error of a failed call); the Agent call's `tool_use_result` carries `agentType`, `resolvedModel`, the totals and usage of the child and its worktree, and `remote_launched` for a remote agent.
- **`sxh login` and `sxh logout` at a terminal suggest `sxh auth login`/`logout`** and exit 1, as Claude Code 2.1.345 does (D345-35). `CLAUDE_CODE_DEBUG_LOGS_DIR` (`SXH_DEBUG_LOGS_DIR`) is the debug log's file path, as in Claude Code.
- **`/ide` installs the editor extension** (OWN-037). With no editor that has the extension, `/ide` finds the running editors and installs `anthropic.claude-code` with the editor's command line (VS Code, VSCodium, Cursor, Windsurf), or names the JetBrains Marketplace; the global `autoInstallIdeExtension` (default on, `/config` row in an editor's terminal) and `CLAUDE_CODE_IDE_SKIP_AUTO_INSTALL` turn it off.
- **`sxh --bg --exec <command>` starts a background shell job** (OWN-038), with Claude Code's messages; `sxh self-hosted-runner` checks Claude Code's nested-model options and then stops, since the runner serves claude.ai cloud sessions. docs/cli.md.
- **Print mode names the context window assumed for an unknown model**, as Claude Code 2.1.339: stderr gets `sxh doesn't recognize the model "X", so it assumes a context window of 1m tokens. Update sxh, or see <docs> to set the window.` when sxh-daemon reports the window it assumes (`model.list` `session.assumed_context_window`); the older line stays for an older daemon. At Anthropic's own API a near miss gets `sxh doesn't recognize the model "X". Did you mean "Y"?` instead, and the line `[sxh:unrecognized_model] {"model":"X","query_source":"sdk"}` follows, as Claude Code's signal line.
- **Deep links** (Claude Code's `claude-cli://`, as `sxh-cli://`). `sxh-cli://open?q=<prompt>&cwd=<folder>&repo=<owner/repo>` opens sxh in a terminal with the prompt waiting in the prompt box; `sxh-cli://install-plugin?plugin=<name>&marketplace=<source>` fills in the plugin install command. `sxh --handle-uri <uri>` checks the link with Claude Code's rules and messages, finds the folder (`cwd`, the newest local clone of `repo`, or home) and a terminal (Linux: `$TERMINAL`, `x-terminal-emulator`, ghostty, kitty, alacritty, wezterm, gnome-terminal, konsole, xfce4-terminal, mate-terminal, tilix, xterm; macOS: iTerm2, Ghostty, kitty, Alacritty, WezTerm, Terminal). An interactive start registers the handler with the operating system (a desktop entry and `xdg-mime` on Linux, an app bundle on macOS) unless `disableDeepLinkRegistration` is `disable`, and remembers the folder of a GitHub clone for `repo=`. docs/cli.md, "Deep links".
- **`modelUsage.webSearchRequests` and the Agent result's `toolStats`** in print mode. The web searches sxh-daemon counted for the run are printed in `modelUsage[m].webSearchRequests` and `usage.server_tool_use.web_search_requests`; a finished subagent's `tool_use_result` carries `toolStats` (reads, searches, shell commands, edits with lines added and removed, other tools), `toolsUsed` and `modelsUsed`, which the daemon now writes on the Agent call's `tool_result` item (docs/protocol/turns.md).
- **A prompt the launch supplied is marked** above the prompt box: `Prompt from an external link · review before pressing Enter` for a deep link, `Pre-filled prompt` for `--prefill`, until the box is emptied.
- **McpEvents, as Claude Code 2.1.346** (owner decision OWN-043). MCP servers that declare the events extension (SEP-3415) get the deferred tool `McpEvents`: it lists their event types and subscribes to one once a person approves it (title `MCP event subscription`, no "don't ask again"). Events start turns and `ReadNotifications` reads them; subscriptions are MCP tasks, refused in subagents and in `bypassPermissions` mode, and end with Claude Code's `[Subscription ended: …]` and `[Subscription stopped: …]` notices. Feature `mcp_events`.
- **`disableMcpEvents`**: Claude Code's managed setting; `true` in the managed settings refuses `McpEvents` and stops running subscriptions.
- **Oversized MCP tool definitions** (Claude Code 2.1.346): while the MCP tool definitions of a request are over the model's context window, the largest is cut down to its description, its parameters' names and types and the start of its schema, for the rest of the session; `mcp.tool_schema_reduced` carries Claude Code's notice. Feature `mcp_tool_schema_reduced`.
- **The MCP channel permission relay is off by default** (owner decision OWN-042). Set `daemon.mcp.channelPermissionRelay` to `true` to turn it on; until then no channel server is sent a permission prompt, and an answer from one is dropped. Claude Code holds the relay behind a server flag that is off by default; this setting takes the flag's place.
- **Tool groups name git operations, as Claude Code 2.1.346** (REND-24; live captures cc-2.1.346/tool-groups). A Bash command that committed, pushed, merged, rebased or opened a pull request is named in the group's row by what it did (`Committed 1abb2b9, merged side, read 1 file`) and no longer counts as a shell command. Hooks that ran without output no longer end a group; ctrl+o shows `N PostToolUse hooks ran` under a call.
- **Code blocks are highlighted in the background** (REND-04): a block is drawn plain at once and coloured when the worker is done, so a large block no longer delays a frame.
- **The detailed transcript's footer is Claude Code's** (TERM-08): `Showing detailed transcript · ctrl+o to toggle · ↑/↓ to scroll · v to open in <editor> · ? for shortcuts`, `n/N to navigate` while searching.
- **Shift-click extends the selection** (TERM-07, Claude Code 2.1.345): click the start, Shift-click the end.
- **A selection dragged past the edge keeps scrolling** (TERM-07, Claude Code 2.1.346): while the pointer rests above or below the conversation the view scrolls 2 rows every 50 ms, and the copied text holds every line once, also after a wheel scroll or a window resize during the drag.
- **`/scroll-speed` knows high-rate wheel terminals** (CMD-42): Cursor, VS Code 1.92 to 1.104 and terminals that answer as xterm.js get auto speed 1 and the row `· high-rate wheel events`; xterm.js and Windows Terminal without a flood use Claude Code's decay curve, with stops from 1.
- **A hook's `terminalSequence` reaches the terminal** (hooks): the TUI writes the checked sequence (window title, notification or bell) when the daemon sends `hook.terminal_sequence`.
- **Notices use Claude Code's times**: the selection-copied notice, the effort notices (8 s) and the teammate notices; docs/cc-parity/research/notice-timeouts.md lists every Claude Code notice with its priority and time.
- **`sxh update` inside a session says how to restart it** (Claude Code 2.1.346): `After updating, restart this background session from another terminal (may end running work): sxh respawn <id>`.
- **Linear mode follows Claude Code's screen-reader mode** (A11Y-03, owner decision OWN-034, Claude Code 2.1.345). An MCP server's input form is asked one field per line, every answer is read back (`Selected: Title: Fix login`) and the whole form once more before it is sent; a URL request reads the address. `/diff` lists the changed files by number and says which file it reads (`Selected: a.go, file 1 of 2, 2 added, 1 removed`). A question's choice is read back. Ctrl+C clears the typed line and keeps the session (`status: input cleared · press Ctrl+C again to exit`); a second Ctrl+C within 2 seconds exits. A wrong number and Enter alone are refused in Claude Code's words (`"7" isn't an option. Enter a number between 1 and 4.`, `Nothing was chosen. …`).
- **Hook inputs as Claude Code 2.1.346** (gap wave P1; live probes cc-2.1.346/hooks-p1). The tool, permission and Stop hooks receive `model` and `context_window.context_window_size`; `SessionStart` carries `session_title` and runs with the sources `fork`, `clear` and `compact` too; a `PostToolUse` hook gets Claude Code's result objects for `Skill` and `ScheduleWakeup`, and for `AskUserQuestion` the answered input, `afkTimeoutMs` and a `duration_ms` without the time the dialog waited.
- **A blocked prompt reads as in Claude Code**: `UserPromptSubmit operation blocked by hook:`, the reason and `Original prompt: …` (left out with `suppressOriginalPrompt`), or `Operation stopped by hook: …`.
- **Background (`async`) hooks report**: one that exits with code 2 tells the model `<name> hook ran in the background and exited with code 2, so it didn't block anything. Its stderr: …` with its next request (many reports end in `N more background hook reports were left out.`), and a failed one writes a hook row. The stdout of an async hook that exits 0 is no longer sent to the model.
- **Esc on a question dialog rejects the call and interrupts the turn**, as in Claude Code: no `PostToolUse`, `PostToolUseFailure` or `Stop` hook runs. `interaction.cancel` with reason `chat about this` tells the model the user wants to clarify and the turn goes on. docs/protocol/interactions.md.
- **A hook's `terminalSequence` reaches the clients** in the ephemeral `hook.terminal_sequence` event (feature `hook_terminal_sequence`).
- **Hooks, smaller**: a `Stop` prompt hook reads at most half the model's context window, with Claude Code's note for what was cut; an `mcp_tool` hook with `onFailure: "block"` blocks with Claude Code's texts; plugin hooks run in the order `prependPlugins` and `appendPlugins` give; the daemon lists the scripts of the `PreToolUse` and `PermissionRequest` hooks (`HookScriptPaths`) and records each skill listing sent to the model (`skills.listed`).
- **MCP channel permission relay** (owner decision OWN-029, as Claude Code): a channel server that declares `claude/channel/permission` is sent each permission prompt (`notifications/claude/channel/permission_request`) and may allow or deny it (`notifications/claude/channel/permission`); a denial reads `Denied via channel <server>`. A prompt for a skill an MCP server serves names the skill and its server (`tool_kind`, `mcp_server`, `mcp_skill`) and is not sent to that server. The first answer wins, the client's included; tools that need the person are not relayed. Feature `channel_permission_relay`; docs/protocol/extensions.md.
- **MCP output limits as Claude Code 2.1.346** (live probes cc-2.1.346/mcp-p1): a result over 50,000 characters is saved under `tool-results/` and the model reads the `<persisted-output>` block; the result of a call that moved to the background is saved to a file when it is over 50,000 characters (or the tool's `anthropic/maxResultSizeChars`) instead of being cut at 16 KiB; one server message is at most 16 MiB; a result estimated over 10,000 tokens carries `large_response_tokens` for the clients.
- **MCP sign-in checks the issuer**: an OAuth redirect whose `iss` names another authorization server ends the sign-in. `MCP_SDK_GENERATION=v1` keeps the older handshake and only logs the mismatch.
- **`sxh mcp get` and `sxh mcp add` print `[REDACTED]`** for header and environment values whose names look like secrets (Claude Code 2.1.346).
- **MCP, smaller**: `WaitForMcpServers` is offered only when tool search is off; `sxh -p` holds its turn until each server has connected or failed (up to `MCP_TIMEOUT`); a permission prompt tool no longer answers for a tool that requires user interaction.
- **Auto mode sends the afk-mode beta and the `safeguards` field, as Claude Code does** (OWN-030). A main conversation call in auto mode carries `afk-mode-2026-01-31` and `safeguards: [{"type":"dangerous_tool_use","classifier_context":{…}}]` (permission mode, folders, permission and auto-mode rules, git state, user name). Not in subagents and not with `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS`; an endpoint that refuses either is not sent it again.
- **`metadata.user_id` through an LLM gateway** (OWN-031, D346-03). An anthropic provider whose host is not api.anthropic.com gets `metadata.user_id` as Claude Code 2.1.346 writes it (`device_id`, `account_uuid`, `session_id`, `cc_entrypoint`); `CLAUDE_CODE_ATTRIBUTION_HEADER=0` leaves `cc_entrypoint` out. api.anthropic.com still gets nothing of sxh's own.
- **Demo mode and Termux** (OWN-041). `IS_DEMO` (`SXH_IS_DEMO`) is Claude Code 2.1.346's demo mode: the launch asks for folder trust as usual and skips the Bypass Permissions warning and the approval of a project's new MCP servers. On Termux (`TERMUX_VERSION`, `PREFIX`) the runtime folder falls back to `$PREFIX/tmp`.
- **Turning Auto-memory off or on in an open conversation tells the model** (Claude Code 2.1.346): "Auto-memory was turned off, …" after the next prompt, and "Auto-memory was turned back on, …" when it returns; a conversation that began without memory is told nothing.
- **Web searches are counted** (HEAD-01): the searches a model request ran on the provider's side are in `usage.recorded` (`web_search_requests`, `purpose: "web_search"`) and in the usage totals per session and per model (feature `usage_web_search`).
- **Request shape as Claude Code 2.1.346**: `CLAUDE_CODE_EXTRA_BODY` and `CLAUDE_CODE_EXTRA_METADATA` keep Claude Code's body key order; `CLAUDE_CODE_EXTRA_BODY` in a settings file is ignored when it names a use case or replaces the system text; per-turn-control comes before the mid-conversation betas; a custom system prompt is cut at `__SYSTEM_PROMPT_DYNAMIC_BOUNDARY__`; helper requests of a terminal session carry redact-thinking; thinking blocks are replayed in adaptive mode, and a refused replayed block is stripped and the request retried.
- **Credentials and betas from the environment**: `ANTHROPIC_AUTH_TOKEN` (sent as `Authorization: Bearer`), `ANTHROPIC_BETAS`, `CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR`.
- **Proxies**: a SOCKS proxy no longer stops the daemon; each request through it is refused with Claude Code's text. `CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR` leaves a `host:port` proxy unrepaired.
- **API refusals**: a 403 `permission_error` (a blocked IP address, a permission the key lacks) reads `API Error: 403 …` without the advice to fix the key, as Claude Code 2.1.346; a refused picture or document is classified for the retry (D345-07, provider half).
- **Effort**: `maxEffortLevel` also caps the model's default effort when `CLAUDE_CODE_EFFORT_LEVEL` is `auto`, unset or a number (D346-23); `CLAUDE_CODE_ALWAYS_ENABLE_EFFORT`; `CLAUDE_CODE_MAX_EFFORT_REMINDER`.
- **Prompt cache**: `/usage` names three more causes of a miss: auto mode toggled, extra request fields changed, deferred tool loading changed.
- **Session titles** use Claude Code 2.1.346's prompt ("Name the goal, not the step of the moment …") and its marker line.
- **`/code-review` as Claude Code 2.1.346**: a branch, tag, commit or range that is not checked out is read in place through git (fetched once with the default branch, diffed against the remote's default branch, unshallowed when a shallow clone has no merge base, never copied), and the paths of Read deny rules are named so they are not read through git either; Sonnet 5 and Opus 4.8 run the default review recipes.
- **More environment variables**: `CLAUDE_CODE_DISABLE_STRUCTURED_OUTPUTS` (no `output_config.format`, for gateways that refuse it), `CLAUDE_TMPDIR` (`SXH_SANDBOX_TMPDIR`: where sandboxed commands get their temporary folders), and `--args-from-env` with `CLAUDE_CODE_ARGS_FROM_ENV` (a program that starts sxh passes the arguments as a JSON list).
- **`/workflows`: `p` resumes a failed or a stopped run** (WF-14, D345-01; Claude Code 2.1.345), with Claude Code's prompt for each; agents that finished do not run again. A run the user stopped tells the model `Task "…" was stopped by the user`.
- **Calls after a question do not run** (TOOL-78, D345-32; Claude Code 2.1.345). When a model response asks with AskUserQuestion, the calls after it in the same response get `[Tool call skipped: the turn paused before this call ran. …]` and the model decides again with the answer.
- **A picture or document the API refuses is removed and the request sent again** (NET-29, D345-07; Claude Code's media-strip retry), with one notice: `API Error: an image in the conversation could not be processed and was removed. …`.
- **Stop and Esc end a command that Send now moved to the background** (COMP-41, D345-16; Claude Code 2.1.345).
- **A refused edit leaves no checkpoint** (SESS-08, D345-06), so `/rewind` neither lists the file nor reports a conflict for your own change to it.
- **Plan mode texts of Claude Code 2.1.346** (PERM-23, D345-31): the plan-mode reminder without the phased workflow, and the EnterPlanMode and ExitPlanMode descriptions.
- **Subagents** (AGENT-11; Claude Code 2.1.346). A child stopped at its `maxTurns` says so at the head of its result (`NOTE: this agent stopped at its N-turn limit before finishing. …`, D346-19); a child that starts while named agents run is told who they are (the sibling roster); the Agent result data carries the run's totals, tools and `tool_stats` for stream-json; a background agent without progress for `CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS` (default 600 s) is stopped with `Agent stalled: no progress for Ns (stream watchdog did not recover)`.
- **`@` mentions** (COMP-17, D346-13; Claude Code 2.1.346). The `@` list inserts a name in quotes when the plain form would not name the same file (`@"café"`, `@"日本語"`, `@"notes."`); a mention may follow `。、？！`; an @-mentioned PDF of more than ten pages is referenced with Claude Code's note, and the model reads page ranges.
- **Read and Grep** (TOOL-20, TOOL-02; Claude Code 2.1.346). Read takes `offset` and `limit` for a Jupyter notebook too large to read whole (cells, from 1); Grep's `$` matches at the end of CRLF lines.
- **`/cd` loads the folder's CLAUDE.md and AGENTS.md** (CMD-41, D346-18). A shell command whose working directory was deleted is refused with Claude Code's text, and the session goes on.
- **`Prompt is too long · compacted, but the request is still about Nk tokens, over the Mk context limit`** (SESS-10, D346-06) when a request is still too long after a compaction.
- **`/btw`: `f` no longer asks the question twice** (CMD-26, D346-26): the fork gets the question, the answer, and a reminder to pick up from the answer.
- **`jobs/<short>/state.json` as Claude Code writes it** (STORE-08, OWN-036): states `working`, `blocked`, `done`, `failed`, `stopped`, tempo, `needs`, and for a background session a `detail` written by the small, fast model with Claude Code's classifier request (daemon key `agents.job_state_detail`, default on).
- **`CLAUDE_CODE_PROJECT_DIR_NAME`** (OWN-039; alias `SXH_PROJECT_DIR_NAME`) names the project's storage folder, read from each session's environment.
- **`CLAUDE_CODE_GOAL_CHECKIN_MINUTES`** (BG-30; alias `SXH_GOAL_CHECKIN_MINUTES`) sets the first Goal check-in. The model's `SetGoal`, `GetGoal` and `PauseGoal` tools are offered only with `daemon.goals.modelTools`, off by default as in Claude Code 2.1.346 (CONF-97).
- **iTerm2 teammate panes** (CONF-179, OWN-035): `teammateMode` `auto` and `iterm2` open a teammate in an iTerm2 split with Claude Code's `it2` command sequence and fallback notices.
- **`processWrapper` and `CLAUDE_CODE_PROCESS_WRAPPER`** (OWN-040; alias `SXH_PROCESS_WRAPPER`): the corporate launcher prefixes sxh-daemon, its successor on restart, the `/autofix-pr` watcher and a teammate pane's `sxh attach`; a launcher that cannot be used refuses the start with Claude Code's texts.
- **Subagents and Monitor** (AGENT-11, D346-09, S346-04; Claude Code 2.1.346). A background subagent that ends its turn with a monitor of its own still running no longer finishes early: it waits (the parent is told `Agent "…" is waiting on its own background work`), each monitor event continues the same run, and it ends once. A synchronous subagent's monitor is stopped at its final response, and its Monitor result says so.
- **Grep refuses what it cannot search, in Claude Code's words** (TOOL-02, S346-02): a backreference or a look-around (`PCRE2 cannot be turned on here: write the pattern without backreferences and look-around.`) and a pattern that asks for a NUL byte.
- **"Summarize from here" names where the recent portion starts** (SESS-10, S346-11; Claude Code 2.1.346's request), so an earlier summary after that point is carried into the new one.
- **ScheduleWakeup with scheduled tasks off** (BG-22, S346-30) answers `Scheduled tasks are turned off in this session, so no wakeup was scheduled. Reminders and timed check-ins aren't available here.`
- **The Bash description's shell sentence** is Claude Code 2.1.346's (S346-01).
- **`/compact` stopped with Esc keeps no row** (D346-04; Claude Code 2.1.346): the command is back in the composer and the next message is answered.
- **Verified with new tests** (Claude Code 2.1.346 fixes that sxh already had): Ultracode off holds after `/compact` (D346-24); the next message is answered after Esc on a `!` command and after a rewind to a command (D346-04); "Summarize from here" before an earlier summary keeps the conversation (D346-05).
- **`/changelog`** (alias `/release-notes`), as Claude Code 2.1.346 (gap wave P6, D345-34): a searchable list of versions with counts (`9 features · 58 fixes · 16 other changes`), `Everything new` after an update, the `You updated from <version>` separator, and a detail view by kind.
- **Esc and Ctrl+C follow Claude Code's decision table** (gap wave P6; live captures cc-2.1.346/esc-ctrlc-table). In an agent's view Esc stops the running agent and the view stays; Esc on an agent that does not run returns to main; Ctrl+C stops the viewed agent and returns to main. With no turn running, Esc or Ctrl+C on an empty composer takes the queued prompts back for editing. Ctrl+C also stops a running `!` command, and on the idle session it stops the background agents: the transcript reads `∷ Background agents stopped`, the model hears of it at its next turn, and the press arms exit.
- **`@` suggestions list configuration files outside the working directory** (gap wave P6): the markdown files under `commands`, `agents`, `output-styles`, `skills`, `workflows` and `routines` of the user's and the managed configuration folders, with absolute paths, as Claude Code does.
- **Text typed while an MCP server's form opens stays in the prompt** (gap wave P6, D346-31): the form is covered by the type-ahead protection of the permission, plan and question prompts.
- **Settings dialog and questions in small windows** (gap wave P6, D345-24; live captures cc-2.1.346/settings-height, config-narrow, ask-small): the Settings dialog starts on screen row 3 and may reach the last row; `/config` stacks a setting's name over its value below 54 columns and wraps long names; a question keeps the selected option and its description on screen and says how many options are cut.
- **`/rewind` shows `+A -R` line counts** and `can't restore N more` (gap wave P6): `session.checkpoints` carries a `restore` object per checkpoint (docs/protocol/history.md).
- **`/plan` writes a plan for review, without plan mode** (owner decision OWN-044; Claude Code 2.1.346's plan sidebar, S346-09). `/plan [description]` asks sxh to write the plan to the session's plan file, without a permission prompt for that file, and shows `Start the plan` with the plan when it is written: `[ Start ]` starts it, `Comment on the plan` sends a comment that sxh works into the plan before showing it again, Esc closes the prompt. `/plan` inside plan mode, `/plan open` and Shift+Tab work as before. Turn off `Plans for review` in `/config` (`sxhTui.planSidebar`) to have `/plan` enter plan mode again.
- **A requested compaction that got no summary says so** (gap wave P6, S346-12): `sxh didn't write a summary. Your conversation is unchanged. Try again.`
- **Smaller fixes as Claude Code 2.1.346** (gap wave P6): typed `/model <name>` asks `Switch model?` on a warm cache (CMD-06); a built-in and a skill of one name are both listed in the `/` menu and the built-in's row runs the built-in (D346-16); `/stop` typed in the agents view gives the hint instead of starting a session (D345-17); forking a `/btw` side question sends the question once (D346-26, TUI half); a background session cannot turn Auto-memory on in `/memory`; the Stop hook spinner reads `running Stop hook` or `running Stop hooks… n/m`; queued prompts are drawn in grey; the expanded `› Message from <agent type>` form; Enter on a finished agent in `/tasks` opens its transcript; the external editor's header reads `sxh's last response`.

## v0.1.87 — 2026-12-13 — Teammate plan approval and team mail as Claude Code 2.1.341; CLAUDE_CODE_DISABLE_ATTACHMENTS, simple and bare mode trim the per-turn notices; bashEditDiff shared and skipped; cancel-rewind scenarios

- **Agent teams send Claude Code's own mail** (AGENT-16, MSG-22; Claude Code 2.1.337). `TaskUpdate` that gives a task an owner sends the owner a `task_assignment` (a teammate that starts an unowned task becomes its owner; teammates keep the task tools and are told to call TaskList after completing a task); an approved shutdown gives the teammate's open tasks back and sends the lead `teammate_terminated` from `system`, naming them; a plain-text `SendMessage` that is a protocol or lifecycle frame is refused with Claude Code's texts. In the TUI, invisible characters in team mail are spelled `\u{…}` with Claude Code's count line (ctrl+o), and a sender colour that is no agent colour is drawn as `ansi:<colour>`.
- **Team mail is drawn as Claude Code 2.1.341 draws it** (AGENT-16, MSG-22, OWN-022 follow-up; agent teams; live captures cc-2.1.341/team-mail). A message from a teammate or the lead is one dim row, `› Message from @<name> (ctrl+o to expand)` (`2 messages from @<name>` when several follow each other), and ctrl+o shows `@ <name>❯ <summary>` over the text. This includes a teammate's opening task, which was one dim row starting with the raw `<teammate-message …>` tag. A shutdown request, a rejected shutdown, a task assignment and a stopped teammate are panels (`Shutdown request from team-lead`, `Shutdown rejected by <name>`, `Task #<id> assigned by <name>`, `Teammate stopped (from <name>)`); a completed task is `✔ Completed task #<id>`; an approved shutdown draws nothing. With ctrl+o the idle notice shows the whole result, the completed task and `Last DM:`, and the shutdown and plan panels name their `Request ID`. Two blank rows now separate the mail from what is above it, and a panel from what follows, as in Claude Code.
- **`CLAUDE_CODE_DISABLE_ATTACHMENTS` and bare mode cut the per-turn notices as Claude Code 2.1.341 does** (OWN-022, MSG-03, LAUNCH-10; live captures cc-2.1.341/disable-attachments). With the variable (alias `SXH_DISABLE_ATTACHMENTS`, any value) a model call carries only the agent types, the environment, the model, the output style and the language, in that order, plus the date, hook context and a compaction's own notices; the deferred tools, the skill listing, MCP instructions, nested memory, plan mode, the task reminder and the token reminders are not sent. In bare mode (`--bare`, `CLAUDE_CODE_SIMPLE`) no notice is sent, the system prompt is Claude Code's bare one (the identity line, `CWD: <dir>`, `Date: <date>`, then any appended text) and the git status is left out. docs/protocol/turns.md.
- **`bashEditDiff` says `skipped` and `shared` as Claude Code does** (OWN-022, TOOL-73 follow-up). A plain git command that moves the working tree (`git checkout main`, `git stash`, `git pull`, …) is not diffed and its result carries `skipped`; two foreground Bash calls that run in one repository at the same time both carry `shared`. A command moved to the background or interrupted carries no diff. The TUI already draws both notes. docs/protocol/shell.md.
- **A teammate's plan goes to its team lead, as in Claude Code** (AGENT-16, MSG-22, OWN-022; agent teams, `--agent-teams`). A lead in plan mode spawns its teammates in plan mode. When such a teammate calls `ExitPlanMode`, no plan dialog opens: the plan is sent to the lead as a `plan_approval_request`, and the teammate's transcript reads `● Plan submitted for team lead approval`, `Plan file: <path>` and `Waiting for team lead approval…`. The lead's transcript shows the `Plan Approval Request from <name>` panel with the plan. A teammate that had to plan from its start is approved at once and works in the lead's mode (plan reads as default), while the lead keeps planning; a teammate that you put in plan mode yourself waits for the lead, which answers with `SendMessage` (`plan_approval_response`, approve or reject with feedback). The teammate then reads `[Plan Approved] …` and leaves plan mode, or `[Plan Rejected] <feedback>` and keeps planning; its transcript shows `Plan approved by team-lead` or `Plan rejected by team-lead`. Moving a waiting teammate out of plan mode tells it to continue. A teammate now keeps its own permission mode: a lead that enters plan mode later no longer puts its teammates in plan mode. Feature `team_plan_approval`; docs/protocol/agents.md §7.
- **End-to-end scenarios for Esc before any output** (COMP-32, OWN-022): `tests/tui` checks in a terminal (pty and tmux) that the prompt returns to the composer, that the transcript has no row for it and that the next request to the model does not carry it, and that Esc after output keeps the prompt. The fake provider's scripts can now check the conversation of a request (`expect.conversation_contains`, `expect.conversation_not_contains`).

## v0.1.86 — 2026-12-12 — `sxh config` (sxh only) with `config init`; the mid-input "/" menu, plan rows, tables and the Bash file-change view as Claude Code 2.1.341; cancel before output rewinds the prompt; hook wake-up limits

- **`sxh config`: manage the settings files from the shell (sxh only; owner decision 2026-12-12, D22, CFG-18..23).** A difference from Claude Code, which has no config command and reads the word `config` as a prompt: in sxh `sxh config list` now runs the command, and the "isn't an sxh command" notice no longer applies to `config`.
  - **`sxh config init`** writes a working `~/.sxh/settings.json` (the provider your environment shows, named by its key variable and never the key; deny rules for `.env` files and `~/.ssh`; empty `permissions`, `env` and `hooks` blocks; no pinned defaults) and `~/.sxh/settings.example.jsonc`, the commented reference of every key, which sxh never reads. An existing file is kept unless `--force`, which leaves a `.bak` copy. `--project` and `--local` write a team and a personal file.
  - **`set`, `unset`, `add`, `remove`** change one key in the user file (or `--project`, `--local`), validated as sxh validates the file when it loads it; key order and unknown keys are kept, and a broken file is not overwritten. Plain words work as values (`sxh config set model gpt-6-luna`, `set cleanupPeriodDays 90`). The command says what changed and where, reminds you of `sxh daemon restart` for the keys sxh-daemon reads at its start (`--restart` does it), says when a higher file sets the same value and wins, and warns about secret-looking `env` names (refused in the checked-in project file).
  - **`get`, `list`, `path`** show the settings in effect or one file's; `--show-origin` names the files that set a value.
  - **`keys`, `describe`** print each key's type, choices, whether sxh acts on it and which files may set it.
  - **`edit`** opens the file in `$EDITOR` and checks it afterwards; **`validate`** checks the files without a daemon and exits with status 1 on errors (for CI and hooks).
  - Key addresses reach below `providers`, `daemon`, `sandbox` and `hooks` (`providers.work.baseUrl`), in `sxh config` and in the protocol's `settings.update`.
  - Guides: `docs/configuration.md` starts with a quick start and recipes; `docs/cli.md`, `docs/getting-started.md`.
- **The "/" command menu later in the input is Claude Code 2.1.341's** (COMP-15, owner report; live side by side, captures cc-2.1.341/midinput-slash). A `/word` typed after other text now opens the command menu also when the input starts with a slash command (`/goal finish the task /us` lists `/usage`) and on a later line. No row is selected when it opens, so Enter sends the prompt as typed (it completed the word and sent nothing); Tab completes the first row, Down or Up selects one, and Enter then completes it. The dim ghost text after the caret is gone. The menu is worked out when the text changes and stays while the caret moves; Tab and Enter complete only with the caret in the word. Only names the word starts are listed (no alias); deleting the word down to `/` keeps the open menu with every command. The menu comes before a command's argument values (`/effort lo /us`), except in the arguments of `/add-dir`, `/cd` and `/resume`, which keep their own completions.
- **Esc before any output takes the prompt out of the conversation, as Claude Code 2.1.341 rewinds it** (COMP-32, OWN-014 P2; Claude Code's `auto_restore_cancel`). When the composer is empty and the turn has produced nothing, the TUI puts the prompt back and cancels with `turn.cancel {restore_prompt: true}`. The daemon then hides the turn's items in the transaction that ends it `CANCELLED` and records `session.rewound {reason: "cancelled_before_output"}` after `turn.cancelled`. The next request no longer carries the cancelled prompt, and the transcript no longer shows it; `session.unrewind` brings it back. A turn with assistant text, a tool call, newer items or waiting steering input keeps its items, and so does a plain `turn.cancel`. Feature `cancel_drops_prompt`; docs/protocol/turns.md §9.
- **asyncRewake hook wake-ups as Claude Code 2.1.341** (EXT-02, OWN-014 P9). A hook's `rewakeMessage` replaces the prefix of the text the model gets, and `rewakeSummary` the line the user sees; a plugin of an official marketplace may also give `rewakeSummary` in the first JSON line of its output. A hook that keeps waking the session is held after `CLAUDE_CODE_STOP_HOOK_BLOCK_CAP` (8) short runs in a row: its output waits for the next turn, with the event `hook.rewake_held` and Claude Code's notice text. An exit 2 that comes from a script the interpreter could not open is reported once as a broken hook installation, and identical repeats are dropped. Feature `hook_rewake`; docs/protocol/extensions.md.
- **`worktree.baseRef: fresh` resolves the base as Claude Code 2.1.341** (TOOL-73, OWN-014 P10). The default branch is origin's HEAD, else `main` or `master`. An existing `origin/<default>` is refreshed when the last fetch is older than a day (5 s limit). Local HEAD is used only when the fetch fails. When the fetch succeeds and the ref still does not resolve, the worktree is refused with Claude Code's text instead of starting from HEAD.
- **`CLAUDE_CODE_DISABLE_ATTACHMENTS`** (alias `SXH_DISABLE_ATTACHMENTS`; MSG-03, OWN-014 P8). With any non-empty value, or in bare mode, `@` mentions are sent as plain text and a `SendMessage` moves no running tool call to the background. docs/protocol/messaging.md and MSG-03 now name every exclusion of the move (a subagent that started in the foreground, kept in memory only).
- **One `session.stalled` per stall** (OWN-014 P5). A turn that stalls again after it moved gets `session.unstalled` before the next `session.stalled`, so the two events alternate.
- **HEAD-01 text** (OWN-014 P4): the requirement and docs/cc-parity/research/usage.md name `modelUsage` in camelCase with Claude Code's key names, as sxh emits.
- **Key chords wait 3 seconds for their second key, as Claude Code 2.1.341 does** (OWN-014 P3; it was 1.5 seconds). The keybindings-help skill text says so too.
- **Plan rows as Claude Code 2.1.341 draws them** (OWN-014 P1). While the approval dialog is open the transcript has no row for the call. Approved: `● Approved sxh's plan`, a dim `Plan saved to: <path> · /plan to edit` and the plan. Rejected or cancelled with Esc: a dim `Rejected sxh's plan:` above the whole plan in a round box in the plan colour (`No plan found` without one); a call interrupted before a decision reads `Interrupted · no decision saved on sxh's plan:`. An empty plan reads `● Exited plan mode`.
- **Markdown tables wrap their cells inside the grid** (OWN-014 P10). A table wider than the terminal keeps its box: each column keeps at least its longest word, cells wrap and sit centred in their row, the header is centred and no longer bold. Only when the grid cannot fit, or a cell would need more than 4 lines, is the table drawn as records (`Header: value`, with a `─` rule between records). More than 200 rows are cut with a count.
- **The files a Bash command changed are shown under its output** (OWN-014 P10; needs `bashEditDiffEnabled` or auto mode): `Created`, `Deleted` or `Updated <path> +N -M` with the diff (40 lines a file before ctrl+o), `… +N files changed` for the rest, and Claude Code's notes (a git step that can move the working tree hides the hunks until ctrl+o). Such a call keeps its own row instead of folding into `Ran N shell commands`.
- **`maxProseWidth` also caps expanded thinking and the recap row** (OWN-014 P6). Expanded thinking (ctrl+o) is drawn as in Claude Code: `∴` and the dim text, with no `Thought for` line above it.
- **`CLAUDE_CODE_SYNTAX_HIGHLIGHT` (or `SXH_SYNTAX_HIGHLIGHT`) set to `0`, `false`, `no` or `off` turns code highlighting off** (OWN-014 P6). The theme picker then reads `Syntax highlighting disabled (via NAME=value)` and Ctrl+T does nothing, because the environment decides.
- **Keys typed into a permission prompt's edit field (Ctrl+E) or comment field (Tab) always go to that field** (OWN-014 P7). Fast typing right after the prompt appeared could go to the composer instead.
- **A hook that keeps waking the model shows Claude Code's notice** (OWN-014 P9): when the daemon holds a background hook's output at the wake limit, a warning says `A background hook woke sxh N consecutive times—holding its output for the next turn. …`.

## v0.1.85 — 2026-12-11 — No minimum terminal size: small terminals drawn row for row as Claude Code 2.1.341

- **No minimum terminal size: small terminals are drawn as Claude Code 2.1.341 draws them** (TERM-11, owner decision 2026-12-11; checked live side by side at heights 14 to 1 and widths down to 13, captures cc-2.1.341/small). The "Terminal too small" screen is gone, and keys work at every size.
  - **Main view.** Under 12 rows the composer block (rule, input, rule, footer) gets at most half the rows less one, cut from its end: the footer goes first, then the lower rule, the input and the upper rule. The conversation draws above it. A message cut by the top edge down to its last line leaves that row empty.
  - **Header.** It starts with an empty row. Under 43 columns each part takes its own lines beside the centred logo, wrapped at words and cut inside a word too long ("Code v2" / ".1.341"). Under 14 columns there is no header. The path is shortened 4 cells before the edge.
  - **Footer.** The mode alone is cut at a word ("⏵⏵ auto").
  - **Permission prompt on a short screen.** It takes every row. Its options shrink to the rows past eight, with ↑/↓ on the options at the edges. The rest scrolls to its end under "↑ N more lines", above the key row.
  - **Option rows and key rows.** Options wrap hard with their "· detail". Key rows wrap at words within the margins and drop "↑/↓ to navigate" when they do not fit.
  - **Pickers.** /model, /export, /config and the other pickers leave the conversation two rows (/resume three), shrink their lists, and are cut at the bottom. Detail columns wrap in their column, labels are cut at half the row, and dialog text wraps within both margins.
  - **Trust dialog at startup.** On a short screen it shows its end: the empty rows between its blocks go, its options shrink to the rows past eight, and an empty row stays under the key row.
  - **Agents view.** It keeps its first row and cuts its bottom rows from their end. A list taller than the screen scrolls to the selected row. With one session, the sections under it give way before the header. The moved notice wraps within both margins.

## v0.1.84 — 2026-12-11 — /clear, /cd, /add-dir and the trust prompts as Claude Code 2.1.341; /add-dir loads skills, commands and agents; the agents view header, footer, "/" menu and Ctrl+X as Claude Code; MCP tool-schema checks; /release-notes; settings reload race fix

- **The agents view's footer, `?` grid and "/" menu are Claude Code 2.1.341's** (HUB-10, HUB-11, HUB-12, live side by side). The footer starts with the window's permission mode in its colour (`⏵⏵ auto mode`; nothing in the default mode) instead of the model, says `esc twice to clear`, and `esc again to clear` goes after 800 ms. The `?` grid reads `ctrl+j to add a line` and `esc to quit` and no longer lists reorder or F1. The "/" menu lists every command of the session as `<kind> · <description>` above the input: /model, /effort, /fast, /resume and /exit run in the view; a skill, custom command or workflow is completed, and Enter again starts a new session that runs it; other commands answer `/<name> isn't available in agent view. Open a session and run it there`; an unknown name is a task. Typing filters by name (those the text starts first), and long descriptions wrap when every match fits. Ctrl+X twice now removes the session the view was opened from too: it leaves the view but is kept, and Esc then prints `Your session moved to the background. Resume it with: sxh --resume <id>`. Leaving from the view with Ctrl+C twice or /exit prints no resume line. The view's rules are dim and the group names bold. Its first row is empty, a short list keeps its rows while the header gives way from the top on a small screen, and one session is shown inside the three explained sections, as Claude Code shows it. Daemon: `session.update merge_metadata {hub_removed_at}` and `session.overview` `removed` (feature `overview_removed`).
- **`/add-dir` loads the skills, commands and agents of the folders it adds, as Claude Code 2.1.341** (CMD-114 to CMD-117, live side by side). A folder inside the working directory says `sub is inside the current working directory <cwd>; loading its skills, commands, and agents for this session.` (named as typed; `…are already included for this session.` the second time) and its skills, commands and agents join the session; bare mode loads skills and commands only, and safe mode, a session without the project setting source or the managed `strictPluginOnlyCustomization` keep the "disabled in this session, so nothing was loaded" text. An outside folder now brings its commands and agents as well as its skills. The "/" menu lists them at once, the next turn shows `⎿  1 agent type available` and `⎿  2 skills available`, and the model gets only what joined: `# Environment update` with `Additional working directories added:`, the new agent types, and the new skills and commands. The user's and the project's commands are listed to the model with the skills, and an agent file without tools reads `(Tools: All tools)`. Daemon: `session.add_dir` answers `inside`, `loads` and `included` (feature `add_dir_extensions`, session config `extension_dirs`), `workspace.roots_changed` carries `loaded`, new ephemeral event `agents.announced`.
- **The agents view header and its /model, /effort, /fast are Claude Code 2.1.341's** (HUB-10, HUB-16, live side by side): the logo beside `sxh v… · sxh-daemon v…`, `New sessions: Opus 5.5 · medium effort · <workspace>` (the workspace on its own row when it does not fit) and the counts, only the counts when the list needs the rows; no `live`, mode or isolation on the header. `/model`, `/effort` and `/fast` in the view answer in Claude Code's words (`Effort set to low for new sessions from this window (not saved)`, `Model for new sessions reset to Opus 5.5`, `Unknown effort 'x'. Use low, medium, high, xhigh, max, or default`) and without an argument open its picker; a session dispatched after `/fast on` starts in fast mode.
- **The `/cd` and `/add-dir` trust prompts as Claude Code 2.1.341** (live, CMD-120, CMD-121). The rule and heading are in the warning colour with a blank line under the heading, the folder's path is shown in full, `Security guide` is a link, a digit no longer answers, and the loads line follows the warnings directly. `/add-dir` no longer lists the folder's settings, which do not apply to an added directory. A folder trusted only through a folder above it keeps its own allow rules and additional directories off until it is trusted itself (feature `inherited_trust_rules`): starting there asks "No, continue without these permissions" / "Yes, I trust this folder", and `/cd` there moves, then asks "Now in a new directory:" with "No, keep them off" / "Yes, trust it and apply them".
- **`/clear` looks like Claude Code's** (CMD-110, checked live side by side with 2.1.341): the agents view keeps one row for the session (the replaced one is no longer listed beside it, the counts leave it out, and the new one reads `current session` until it runs something); the session's running background shells and monitors stay (`1 shell · ↓ to manage`), and so do its effort, model, permission rules, added directories and launch flags; no effort notice comes back after `/clear`, and a saved effort counts as the default for the rule's label. When the agents view had opened before `/clear`, its row keeps the old conversation until the session runs something, as Claude Code's background job does. A background Bash call folds like any shell call (`Ran 1 shell command`), and the done row's `· 1 shell still running` goes once a prompt or a command recorded as a user message (`/effort`) follows. The prompt's `❯` is the terminal's default colour while idle and dim while a turn runs. After `/clear` the agents view names the session's model, not `default model`. The `/add-dir` menu's hint is `enter to confirm · esc to cancel`. Daemon: `session.create {cleared_from}` keeps the old session's configuration and moves its processes and monitors (`process.moved`, `monitor.moved`), `session.overview` reports `cleared` and `cleared_from` (feature `overview_cleared`).
- **Settings edited on disk reach every reader of a session at once.** When the poll reloaded a changed settings file, a read of the session's settings already under way could return the new file while `session.configure`'s checks, reading the settings held for the session's ConfigChange hooks, still saw the old one: `permission.rules.list` reported a newly managed `disableBypassPermissionsMode` while `session.configure {permission_mode: bypassPermissions}` was still accepted (ci flake of `TestL3DefaultsReachTheSession`). The sessions are now held in the same step as the reload, and a read that ends while its session is held returns the held settings (`TestSettingsReloadHoldIsConsistent`).
- **The workspace trust prompt as Claude Code 2.1.341** (live, CMD-111). The pre-approved tool permissions and added directories are listed with their rules and directories and the dim "These will apply without asking. Only proceed if you trust this configuration."; the hooks warning has no count and a status line command counts as a hook; `.mcp.json` and helper commands get no warning of their own; the warnings are bold and wrap to the margin; "Trusting this folder loads …" names the settings files with "(runs commands)" or "(sets environment variables)" and ".mcp.json here or above (MCP servers)", joined as Claude Code joins lists, and nothing for the home folder's own settings. "No, exit" and Esc now say "sxh didn't start because this folder isn't trusted. Run sxh again and choose Yes, or run it in another folder." The project MCP server approval that follows has Claude Code's look: bold warning-coloured title and rule, "Learn more in the MCP documentation." with its link, no command line and no numbers (a digit no longer chooses). `workspace.trust.get` reports `disclosures.env_sources`.

## v0.1.83 — 2026-12-11 — Slash commands a–z as Claude Code 2.1.341; Ctrl+X Ctrl+S with slash commands; one ← opens the agents view; API keys (`sxh auth`, restart carries keys); silence nudge; `-p` stdin wait

- **Slash commands a–l as Claude Code 2.1.341** (checked live side by side, CMD-84 to CMD-92):
  - `/autocompact`, `/context` and `/config` know Claude Code's own windows of Claude models (1M for the 4.7+ and 5.x families, 200K before; `[1m]` gives 1M) and the window `auto` stands for (400K on the 1M models): `Current setting for Opus 5.5: auto (400k tokens)`, `21.6k/400k tokens (5%)`, `Auto-compact window:  auto (400k tokens)`, the /config row `auto (400k tokens)` with "Applies to Opus 5.5". Models are named as Claude Code names them (`Opus 5.5`, also in `/fast` and the `/model` menu line). Compaction measures against the tuned window while none is configured. `session.context` reports `auto_compact_auto_window` and `context_window_model_default` (feature `context_auto_window`).
  - `/branch` keeps the session's title only when the user named it, and draws `code` spans in the suggestion colour; `/fork` shows "edits this checkout" only for a fork sharing the checkout, and a fork of a session in the main checkout gets Claude Code's briefing note (`session.fork {briefing}`, feature `session_fork_briefing`). Forks are user-named.
  - `/clear` keeps a user-given title and records `/clear` in the new session.
  - `/help`: Claude Code's focus states (tabs, search, list) with their hints, the `⌕` search line, the dim `❯`, `↓ N more`, three shortcut columns and the blank line before "New here?".
  - `/config`: "Always deliver in this session" (session key `always_deliver`, feature `session_always_deliver`), the AGENTS.md mod's "Project instructions" row, the dim "Thinking can't be turned off for <model>" note, prompt suggestions, push and remote delivery rows hidden as Claude Code hides them, `auto-updates disabled (set by env: …)`, and `/config model=` / `<value>` hints as Claude Code lists them.
  - `/export`: the "File name" caption over a bare `> ` field, `✘ File name is required`, and the overwrite question with a warning-coloured title, no numbers and `enter to confirm`.
  - `/effort`: the `▲`, `Ultracode` and the chosen level are bold, as Claude Code draws them; `/btw`'s `/btw ` prefix is bold.
  - `/background` (`/bg`) records the command and opens the agents view with Claude Code 2.1.341's notice `Your session moved to the background · enter to open · esc to return · ctrl+c twice to exit and keep it running` (it exited sxh; it still does with the agents view turned off).
  - `/compact` no longer shows `Conversation compacted (ctrl+o for the summary)` beside its record (Claude Code 2.1.341 shows none).
  - `/config` and `/status`: the selected tab turns bold reverse while the search line or the list has the focus.
  - Reloading keybindings shows no toast; `/hooks` puts "Learn more" on its line as a link; `/goal`'s "No goal set" is dim; `/debug` names its log file; `/list-agents` shows other sessions as `idle` and marks forks `⑂`; the context legend sits three columns right of the grid; command output wraps at spaces only.
  - The footer's `← for agents` shows again for 10 s each time the agents view hands the screen back, as Claude Code 2.1.341 does (it ran from start only); the agents view lists the session it was opened from, idle after a turn, under Needs input with `… ctrl+c twice to exit and keep it running` (` and end it` for a session that never got a prompt is now confirmed live). The `/btw` pane ends its footer with `← for agents` (or `← N agents`, `← N done`) once the agents view opened in this client, and ← there leads to the agents view (CMD-91, CMD-92).
  - One ← on an empty prompt opens the agents view, as in Claude Code 2.1.341 (it took two presses with `press ← again for the agent list`); a ← that arrives in one burst with other keys does nothing, `!` alone counts as an empty prompt, and the `/btw` pane takes ← the same way (HUB-01).
  - Earlier on this branch: model-only skills are left out of the `/` menu, workflow commands are labelled as Claude Code labels them, aliases show their command's argument hint, `/agents` has its Docs line, dialog titles are bold and tabs use Claude Code's selected style, and `/add-dir` and `/cd` style the trust question as Claude Code does.
- **Ctrl+X Ctrl+S with slash commands, as Claude Code 2.1.341** (live, COMP-41). Send now with a slash command in the composer submits it as Enter does, then sends the queue now; it no longer leaves the command waiting for the end of a long turn. A custom command or skill is delivered into the running turn (`❯ /name args`, then the model answers it in the same turn). Any other command (/context, /compact, /clear, …) moves the running shell or subagent to the background, or cuts the model's answer, and the turn ends there without asking the model again, so the command runs at once; prompts sent with it are delivered first and the command runs when that turn ends. `!` input typed is queued and nothing is sent now (the draft stayed in the composer); with only `!` input queued, or `!` input queued before the rest, the turn is interrupted and the queue runs in order. Daemon: `turn.send_now {held}` and command turns submitted with `delivery: "mid_turn"` (feature `send_now_held`, docs/protocol/turns.md "Send now"). A tool call cut by send now shows `⎿  Interrupted` alone from the moment send now cancels the turn (it showed the "What should sxh do instead?" question until the turn ended). With Anthropic models, input taken at a tool round (a prompt or a command sent now, a task notification) now goes in the user message of the tool results, as Claude Code sends it, not in a user message of its own. A shell moved to the background so that input sent now reaches the model stays in its activity group (`Ran 1 shell command`), and the turn ends with `· 1 shell still running`, as in Claude Code (prompts sent now did this wrong too).
- **Claude Code's silence nudge** (live, TOOL-121). After the fifth tool step in a row without a word to the user, the next request carries Claude Code 2.1.341's system message "The user hasn't heard from you in a while. As you continue, keep them updated when there's something to tell — a finding, a change of plan.", placed and cached as Claude Code places it, and kept in the history. The count starts again after it, after a response with text and at each turn. Main conversation only, on Opus 5.5, Sonnet 5.5, Fable 5.1 and Mythos 5.1, the models Claude Code sends it to. New parity scenario `quiet`.
- **`sxh -p` no longer hangs on a stdin left open** (live, HEAD-24). As Claude Code 2.1.341, it waits 3 s for piped input, then prints `Warning: no stdin data received in 3s, proceeding without it. …` and runs with the prompt argument. Piped input is joined to the argument with one newline and sent as it came (it was a blank line, and the prompt was trimmed); a prompt of only white space gets Claude Code's `Error: Input contained only whitespace. …`.
- **API keys reach a running daemon** (owner decision 2026-12-10, AUTH-01..07). `sxh daemon restart` now gives the new daemon the provider key variables of the shell that runs it (each provider's `apiKeyEnv`, `headerEnv` values and `customHeadersEnv`, the web-search key, a detected `ANTHROPIC_API_KEY`/`OPENAI_API_KEY`, and their `SXH_` aliases) and nothing else; a variable the shell does not set keeps the old daemon's value; `SIGHUP` keeps the old environment. The values travel over the control socket (`runtime.restart {env}`, admin, feature `restart_env`), never on a command line, in a file or in the log.
- `sxh auth set <provider>` stores an API key (hidden prompt, or standard input) in the macOS Keychain, the Linux secret service (`secret-tool`) or `~/.sxh/credentials.json` (`0600`), as Claude Code's `/login` stores its key; `sxh auth remove <provider>` deletes it. The daemon reads it at each request (kept 10 s): no restart. Order, as Claude Code's: an authorization header, the variable (session `env`, then the daemon's environment), `apiKeyHelper`, the stored key. `SXH_CREDENTIAL_STORE` picks the store. A provider no longer needs a key source to start; a request without any key fails with the command that fixes it. A key stored for `anthropic` or `openai` selects that provider when none is configured.
- `sxh auth status` lists each provider, where its key comes from (stored, variable, helper, headers), whether it is present, an 8-digit hash of it, and whether this shell's value is the daemon's (salted hashes, never values); `sxh daemon env` lists the key variables the daemon has by name; `sxh doctor` has an "API keys" section with the fixing command.
- The terminal UI shows a notice at start when the default provider has no key, `/model` shows a reason line under a provider without a key or whose key was refused (401/403; `model.list` `key_problem`, `key_hint`), and an interactive `sxh` offers once per launch, in Claude Code's dialog style, to restart sxh-daemon with the terminal's keys when one is missing from the daemon or differs. Values are sent only after Yes; `-p` never asks.
- **Stored keys hardened** (security review 2026-12-11, AUTH-08..10). `sxh auth set|remove` refuse inside an sxh session, `sxh daemon restart` run there carries no key, the terminal's offer is not made there, and sxh-daemon takes `runtime.restart {env}` only over its control socket from a client judged at connection not to be a session's process, failing closed (unknown, unreadable, exited or detached clients without a terminal are refused, while terminals under WSL's /init or in containers are not; never over HTTP/WebSocket) — accident prevention, not a boundary; the "no API key" message now addresses the user at their own terminal. `credentials.json`, `credentials-meta.json` and `http.token` are closed to the model's tools (reads denied in every mode; commands with a word that resolves to them (following the command's `cd`s), that name `.sxh/credentials.json`, `cd` into their folder or complete it at run time, and every Keychain or secret-service read not naming another service as a plain word, always ask — best effort, the sandbox's hiding is the control) and hidden from the sandbox. A stored key is bound to the origin (scheme, host, port) of its provider's base URL and is checked against the URL each request goes to, so a session's settings `env`, model discovery, an unparseable base URL or an https-to-http move do not get it; keyed requests refuse cross-origin redirects; `sxh auth status` and `sxh doctor` warn about mismatched and unbound keys, and `sxh auth set` refuses to store a key it cannot bind; key ids are salted with a private per-install salt; `secret-tool` runs only from root-owned system directories; a key too long for `security -i` goes to the file, and a key is read first from the store that took it.
- Protocol: `runtime.keys` (feature `restart_env`, [docs/protocol/keys.md](docs/protocol/keys.md)); SDK `Client.Keys`, `Client.Restart`, `KeysParams`, `CallerKeyEnv`, `KeyEnvDiffers`.
- **Slash commands m–z as Claude Code 2.1.341** (checked live side by side, CMD-93 to CMD-109; docs/cc-parity/commands-audit.md §13).
  - Command output is drawn with Claude Code's Markdown: `code` in the suggestion colour, bold, italic and `▎` quotes, the line layout kept; failures stay plain.
  - Dialog titles are bold; a tab header's selected tab is bold black on the suggestion colour, bold reverse once the focus moves below it.
  - `/memory`: Claude Code's list (`Auto-memory  on`, the files with their notes beside or under them, `· L` imports), the focus on the last file opened, ↑ to the toggle, the folder opened with the system opener.
  - `/model`: the picker's colours and `↑/↓ to navigate` hint, a ✔ for the session model ANTHROPIC_MODEL sets, `/model default` names the model (`Opus 5.5 (default)`) and adds `ANTHROPIC_MODEL is set to …` when the variable overrides the saved default.
  - `/permissions`: the header has the focus first, ↓/↑ move between it and the list, `⌕ type to search` (type to search, `esc to clear`, `No rules match "x"`); no `Mode:` line.
  - `/resume`: the one-row search, the project's folder name, the current session no longer listed, Claude Code's hints (ctrl+w only with worktree sessions).
  - `/stats`: Overview and Models sub-tabs (↓ to reach them, ←/→ to switch, r for the dates, ctrl+s copies the stats as text), month names over the week each month starts in, model names as Claude Code writes them.
  - `/status`, `/usage`, `/cost`: bold labels in Claude Code's column, `0 lines added, 0 lines removed` before any edit, the wall time counted from when this client attached, `↑/↓ to scroll` only when the tab overflows.
  - `/theme`: Claude Code's preview diff (highlighted added line, no colour-sample row) and hint; `/powerup`: aligned taglines, `/rewind, esc twice`; `/scroll-speed`: `Terminal:`; `/skills` no longer lists the bundled skills; `/workflow-authoring`'s menu line; the output styles' descriptions; the argument hint after an alias.
  - `/vim` is gone (Claude Code 2.1.341: unknown command; the editor mode is in `/config`), and plan mode no longer draws a `Planning: <file>` row above the prompt.
  - `/workflows` says "Ask the model to run a workflow…" and shows `Dynamic workflows dialog dismissed` only when closed while a turn runs.
  - `/resume` stays on the project when it has nothing to resume (`No sessions in this project yet`), offers ctrl+b outside git, where the branch reads `HEAD`.
  - `/status` shows `Auth token` and `API key` (where the provider key comes from, by name), `Proxy`, and `/rename to add a name` until the session is named.
  - MCP servers' tool lists are checked as Claude Code checks them: one invalid tool schema (`"required": null`, a missing name, …) refuses the whole list, and `/mcp` shows `couldn't load tools · connected` with the reason; a tool whose schema the API would reject is left out, the model is told, and `/mcp` says `1 tool left out`.
  - `/release-notes` lays the versions out as Claude Code: counts in a column, a long list scrolls with `↓ N more`, and the notes land as `∷ Version X:` rows.
  - `/mcp` with servers draws Claude Code's list and views: each server's detail right after its name, nothing after a failed server, bold headings and labels, `tools · resources · prompts`.
  - `/permissions`' Allow tab says `Rules off in auto mode aren't listed.` whenever auto mode is available; `/skills` closed unchanged leaves no record; the empty Stats tab offers no `r`/`ctrl+s`; `/model`'s default row names the model (`Opus 5.5`).


## v0.1.82 — 2026-12-11 — /artifacts and /skill-doctor run mid-turn; tools as Claude Code 2.1.341: editing unread files, truncated reads with count_tokens, tool-result order and tool_use_error, the Shell line; soft line breaks; "What should sxh do instead?"

- **Tool results on the wire as Claude Code 2.1.341 sends them** (live, TOOL-119). The `tool_result` keys keep Claude Code's order (a failed call: `type, content, is_error, tool_use_id`; a result: `tool_use_id, type, content`). A call refused before it ran (its input does not fit, or the tool's own checks: "String to replace not found", "File has not been read yet", a blocked `sleep`, a page range) reaches the model wrapped in `<tool_use_error>`, as in Claude Code; the screen still shows the text alone. An integer parameter given a string says "expected as `number`". A call to Glob or Grep, off in the session, gets Claude Code's hint to use `find` or `grep` through Bash.
- **`Shell:` in the environment message, and the shell of Bash commands, as Claude Code 2.1.341** (live, TOOL-120). The line is always there (`Shell: bash` without `$SHELL`; it was left out) and names the shell commands run in, with `(login shell: dash)` when `$SHELL` names another program. The shell is found as Claude Code finds it: CLAUDE_CODE_SHELL, then `$SHELL`, when they name bash or zsh (`zsh-5.9`, `mybash2` included); else zsh or bash on PATH and in the usual folders, bash first when `$SHELL` names bash, zsh first otherwise.
- **Read sizes a large file as Claude Code 2.1.341** (live, TOOL-20). A text (or a notebook's cells) whose estimate is over a quarter of the 25000-token cap is counted with the provider's `count_tokens` (Anthropic providers; the request is Claude Code's), and the first page of a whole-file read over the cap is cut where Claude Code cuts it (7001 lines counted at 42743 tokens: lines 1-3480; sxh's estimate cut at 3721). The `[Truncated: PARTIAL view — …]` banner names the absolute path and goes after the tool result as a mid-conversation system message, as Claude Code sends it; it was appended to the result. The estimate is Claude Code's (UTF-16 length / 4, rounded), used when the count fails and on OpenAI-compatible providers, which have no token counting (docs/differences-from-cc.md).
- **Edit and Write on a file never read, as Claude Code 2.1.341** (live, TOOL-01). An existing file the session has not read is changed after the permission prompt (it was refused with `File has not been read yet`); a Write after a Read cut at the token cap is still refused. Edit's result says `(file state is current in your context — no need to Read it back)` only when the session held the whole file; an Edit that creates a file says `The file … has been updated successfully.`. `cat <file>` through Bash counts as a whole read.
- **Bash: `[This command modified N files you've previously read: … Call Read before editing.]`** after a command that looks like it rewrites files (Claude Code 2.1.341's WRITE_COMMAND_MARKERS: `--write`, `--fix`, `sed -i`, `black`, `go fmt`, …), naming the read files changed on disk since (TOOL-118).
- **Line breaks in answers** stay line breaks, as Claude Code draws them; sxh joined single lines into one paragraph (REND-29). While answer text streams no spinner row is drawn, as in Claude Code (checked live).
- **Wording:** `⎿  Interrupted · What should sxh do instead?` (it said "the agent"; Claude Code says "Claude").

## v0.1.81 — 2026-12-11 — /btw as Claude Code's modal pane; live rows over mid-turn dialogs; tool calls at a permission prompt; hub sessions default to a worktree; /buddy left out; API-key docs

- **Live rows over mid-turn dialogs, as Claude Code 2.1.341** (live, CMD-82). A slash-command dialog or the /btw pane opened while a turn runs keeps the queued prompts, the spinner and its tip above the dialog; they go while the turn waits for the user.
- **Tool calls at a permission prompt, as Claude Code 2.1.341** (live, REND-28). Fixed: Write, Edit and Read rows lost their file name (`● Write`, `Wrote 1 line to`), because the TUI read a `path` argument and the tools take Claude Code's `file_path`; files in the workspace are named relative to it. A call waiting for approval is its header alone (`● Write(note.txt)`, no `Waiting for approval…`); a Read refused with Esc reads `Read 1 file`; an MCP call that did not run names its tool and arguments; AskUserQuestion has no row while its question is open.
- **`/btw` is Claude Code 2.1.341's modal pane** (checked live, CMD-81). The side question replaces the prompt and the footer under a `▔` rule; typed keys go to the pane instead of the prompt; the footer says `tab to browse` and wraps by words; PgUp/PgDn move half the box, `↑`/`↓` in the last column show there is more, and the box is at most rows − 14 − the history rows. Mid-turn the spinner stays above the pane; a permission request that arrives waits under it with `A request is waiting for your answer. It shows once this panel closes.`
- The agent hub starts new sessions in a git worktree by default, as Claude Code 2.1.341 does (owner decision 2026-12-10; it was the shared workspace): the session starts in the workspace and moves into its own worktree under `.claude/worktrees/` before its first edit (the `worktree.bgIsolation` guard; a folder outside git is left as it is), or gets one at once from a daemon without `session_background`. A `!` shell job runs in the workspace. The empty Working section reads Claude Code's "Sessions at work, even after you exit. New ones default to a git worktree"; it is Claude Code's fixed text, shown whatever the isolation; the defaults line and the `/new` form start on `new worktree`; `/isolate shared` and `/isolate ask` still change it.
- An unknown command typed with arguments gets Claude Code 2.1.341's second notice row, `∷ Args from unknown skill: <args>`, under `∷ Unknown command: /<name>`. `/buddy` is left out by owner decision (Claude Code's is a built-in mod gated by a claude.ai login and a server flag that talks to Anthropic's BuddyService), so it answers `∷ Unknown command: /buddy` as Claude Code does with its gate off; see docs/differences-from-cc.md. CMD-49, CMD-83.

## v0.1.80 — 2026-12-10 — The caret as Claude Code draws it; session environment variables and one MCP process per session; the retry notice and slash commands mid-turn as Claude Code 2.1.341; mods area 3 follow-ups; hint fix

- The retry notice of `/permissions` no longer flashes under the running turn's text for a moment before it lands where the dialog closed (a live row was drawn while the item was on its way). Closing `/permissions` with blocked calls approved or marked for a retry while a turn runs no longer shows `Permissions dialog dismissed`: as in Claude Code 2.1.341, only a close without an outcome does. PERM-40.
- Mods on the terminal (area 5): a pane a mod opens on its own no longer docks below 144 columns when the session's mods list reaches the terminal before the pane's open event; it is seated by the terminal's current width either way (seen as a flaky `TestModsSamplesPane` on the tmux backend).
- Mods on the terminal (area 5): the prompt draws a plugin's `$.prompt.paint` runs and `$.prompt.fill`'s `decorations` as Claude Code 2.1.341 does: each run in its style keys (a later entry, and a later painting plugin, winning per key), a `virtualText` drawn before its start in its own keys (a tab as four spaces, a newline ending the row, counted in the wrap, the caret on its first cell), all of them gone at the draft's next change; `$.prompt.fill` puts the caret at `cursor`; the box's offsets and caret travel in UTF-16 code units. A mod's colour names (`red`, `blue`, …) draw in Claude Code's 256-colour palette (red 168, blue 68, magenta 169, …), no longer the 16 ANSI colours.
- The prompt wraps its text two columns short of the right edge (the width less four), as Claude Code 2.1.341 does; the caret after a full row stands in that margin. Up and Down keep the caret's column across a mod's virtual text.
- The caret is drawn as Claude Code 2.1.341 draws it: a reverse-video cell in the style of the text under it (a colour that would hide it dropped), in the prompt, the agent hub's inputs and the question's "Type something." field; the terminal's cursor stays hidden, parked on the caret for input methods and screen readers, and is shown again on exit. Linear mode keeps the terminal's cursor.
- The agent hub's input reads `describe a task for a new session`, Claude Code 2.1.341's placeholder (it was sxh's own `start a task · @ for agent or workspace, ! for a shell job`). The empty hub's paragraph is Claude Code's, naming sxh: "A different way to work with sxh: hand off a bigger task than you would chat through, and sxh organizes it in the sections above so you know when it needs you."
- The processes a session starts get Claude Code 2.1.341's variables, each with its `SXH_` name: Bash commands, command hooks, stdio MCP servers and the statusLine command now carry `CLAUDE_CODE_SESSION_ID`, `CLAUDECODE`, `CLAUDE_CODE_ENTRYPOINT` (`cli`, or `sdk-cli` in -p), `AI_AGENT` (`sxh_<version>_agent` in Bash, `_harness` elsewhere), `SXH_VERSION`, `COREPACK_ENABLE_AUTO_PIN=0` and `NoDefaultCurrentDirectoryInExePath=1`, plus where Claude Code sets them `CLAUDE_CODE_CHILD_SESSION`, `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_PID`, `CLAUDE_EFFORT`, `CLAUDE_PROJECT_DIR`, `CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS` (MCP), `CLAUDE_CODE_EXECPATH` and `GIT_EDITOR=true` (Bash). New aliases `SXH_ENTRYPOINT`, `SXH_EXECPATH`, `SXH_LAUNCHED_BY_SESSION_IDS`.
- Each session runs its own process of every stdio MCP server, as in Claude Code (a subagent uses its main session's); the process stops when the session ends or is archived. Remote MCP servers keep one connection per workspace.
- A session's stdio MCP processes stop when its last client detaches (or a turn ends with no client attached) and no turn runs, and start again on the next use. A client whose connection drops (a crash, a killed terminal) and does not come back within 2 s counts as detaching from every session it was attached to (feature `detach_on_disconnect`).
- A hook that fires in a subagent reads the main session's `session_id` and `transcript_path`, as in Claude Code; the subagent is `agent_id`.
- Protocol: `session.child_env` returns the variables a session gives its child processes at a place (`bash`, `hook`, `mcp`, `statusline`; feature `session_child_env`; SDK `Client.SessionChildEnv`); the terminal UI uses it for the statusLine command.
- Mods load when the session opens, before the first prompt, and hear `session.end` with `prompt_input_exit` (interactive exit) or `other` (headless) when the last client leaves; `/clear` keeps them loaded (`session.end` `clear`, `$.state` reset), as in Claude Code 2.1.341.
- `prompt.mention`, `prompt.attachment` and `agent.offer` are raised; `prompt.compose` sections carry Claude Code's section ids.
- plugin-authoring's secret scan (`mcp__plugin-authoring__scan_secrets`) as Claude Code ships it.
- `sxh plugin list` ends with the `Built-in plugins:` section, as `claude plugin list` does.
- Fixed: repeating `--plugin-dir` kept only the last folder.
- `$.session.append`, `$.session.load`, `$.agent.call`, `$.agent.register` and `$.prompt.read`/`fill`/`paint` work as in Claude Code 2.1.341.
- `$.session.load` binds rows: a branch (new session) or a rewind through the rows with handles, rows with no handle sent as the plugin's notes; `session.fork` takes `at_item_id` (feature `fork_at_item`).
- A plugin's user row appended during a turn reaches the turn's next request; the prompt box is shown only to a plugin that read it; `$.session.authorize` refuses in Claude Code's words.
- TUI: with motion off, a Bash command that started just before a quiet wait now shows its background hint at 3 s every time; the frame for it was asked for only once the command had been drawn.
- **Slash commands typed while a turn runs, as Claude Code 2.1.341** (checked live command by command, CMD-79, CMD-80). `/diff` and unknown names now wait in the queue and run after the turn (`∷ Unknown command: /x` is printed then); a dialog dismissed mid-turn shows Claude Code's text on the notifications row (`Settings dialog dismissed`, `Stats dialog dismissed`, `Config dialog dismissed`, `Help dialog dismissed`, `Permissions dialog dismissed`, `Hooks dialog dismissed`, `Theme picker dismissed`); the `/model` notice shows the model name without backticks; `/effort` mid-turn shows only `<glyph> <level> · may wait for your next message`; a notice too long for its row is cut to one row with `…` instead of wrapping. As in Claude Code, an immediate command's row and output never enter the transcript mid-turn.
- **The retry notice of `/permissions`, as Claude Code 2.1.341 (live).** When blocked calls are approved (or marked for a retry) while a turn runs, `∷ At your next prompt, sxh will be told it may retry …` now lands at once where the dialog closed, and the turn's later rows come under it, instead of riding under the running turn until it ended. The row stays in the transcript, as in Claude Code: nothing clears it. On an idle session the `❯ /permissions` record follows the notice, and the model reads that record and then the grant. Mid-turn, the grant alone reaches the model with the next prompt. The Recently blocked tab shows `esc to approve N blocked calls` (or `retry`, or `tell sxh about … at your next prompt`) under the list once a row is marked, and its key hint then drops `↑/↓ to navigate`. The parity stub can script Claude Code's server-side auto mode verdicts (`safeguard_results`). PERM-40.

## v0.1.79 — 2026-12-10 — Mods: tools, commands and services (area 2), session wiring (area 3), the TUI surfaces (area 5), area 4 follow-ups; Claude Code 2.1.341 retarget (wave 11: compaction prompts, lower-case hints, repository trust, auto-mode default dialog)

- **Claude Code 2.1.341 (non-mod retarget).** The compaction prompts (full and partial) are 2.1.341's; Bash `run_in_background` has the new text and a timeout over the maximum is cut (`backgroundTimeoutCutToMs`); Read names UTF-32 LE files; TaskCreate without a subject fails with Claude Code's text; accept-edits mode asks before `mv`; a skill, command or agent with over 64 KB of frontmatter is refused; `/code-review`'s REVIEW.md section and `/insights` (a long transcript is sent whole) match captures of 2.1.341.
- `--allow-account-switch`: `-p --resume` refuses a session that began with another API key (only a 12-digit salted fingerprint is kept; `model.list` `key_fingerprint`, `key_fingerprint_at_start`, feature `api_key_fingerprint`); `--teleport` help as 2.1.341.
- Settings: `customHeadersHelper` (headers for the default provider, refreshed on 401/403, no redirects), `lockedEffortLevel` (managed only; `effort_source: "locked"`), `sandbox.credentials.preset` (sandboxed commands cannot read SSH, cloud and similar logins), `blockedMarketplaces`/`strictKnownMarketplaces` path spellings, a top-level `"defaultMode": "default"` starts manual mode; the settings texts and the update-config skill are 2.1.341's.
- TUI: dialog key hints are lower case; typing while "Yes" is selected in plan approval starts the feedback; the agents view keeps finished sessions for 4 hours.
- **Repository trust, as Claude Code 2.1.341.** Trust is recorded for a git repository as well as a folder: the trust dialog in a repository's subfolder names the repository and "Yes, I trust this folder and its repository" trusts it all, its linked worktrees included (a repository holding the home folder can be trusted too). A trusted folder of an untrusted repository with skills or commands higher up is asked "No, continue without trusting the repository"; until then those skills and commands load without allowed-tools, hooks or shell commands. EnterWorktree enters worktrees of a repository nested in the launch directory and asks before it uses an untrusted one (`WorktreeTrust` approval). Protocol feature `repository_trust`. The trust dialog's heading and path are bold, as in Claude Code.
- "Make auto mode your default permission mode?" is asked once when the user settings start sessions in manual, accept edits or plan mode (feature `auto_default_nudge`).
- MCP OAuth listens on a random high port; `-p "/compact"` with nothing to compact prints "Error: No messages to compact".

- Mods on the terminal (area 5): sxh draws what mods render, as Claude Code 2.1.341 does in fullscreen. Toasts are a rounded box at the top right (a grey line with `place: 'bar'`), status lines are yellow `⚠ <plugin>: text` rows under the prompt, the band above the prompt has its `[-]` fold mark, and panes dock on the right from 110 columns or sit in a rounded box above the prompt below that. `ctrl+x tab` moves the focus prompt → band → panes, `ctrl+x x` closes the focused pane and `ctrl+x ctrl+a` (or a click on `[-]`) folds the band. In a pane, a Box with `overflowY: 'scroll'` takes the rows the rest leaves and scrolls alone, with a `↑ N more · ↓ N more` row while it holds more than shows. The trees use all 12 terminal elements, `Client` modules run in the TUI, and keys a mod hooks wait at most 50 ms. Mods can fill and read the prompt and copy to the clipboard, and the "Turn on the mods Claude writes in this session?" question has its dialog.
- `/plugin` names the loaded mods (`N mods active · names`) and has a Built-in tab: Example prompts, Spinner tips, Spinner verbs, Tab title mark, Terminal progress, Diff, Extras, AGENTS.md and Plugin authoring, each switchable with space; the Installed tab's group headings sit at four columns, bold, as in Claude Code.

- Mods: a plugin's `$.command.run` of a built-in and `$.config.set` of a terminal-written row run in the attached terminal (`mods.client_call`); sxh's diff and status views raise `vcs.detect`, `vcs.diff` and `vcs.status`; `tool.judge` matches Claude Code 2.1.341 live (it fires without a classifier; deny, and ask where nobody can be asked, refuse with "Permission to use <Tool> denied by plugin <plugin>: <reason>"; ask prompts; allow runs the call); the built-in command names moved to `internal/builtincmds`.
- Claude Code 2.1.341: `$.settings` policy read holds `managedTiers` and `administratorPolicy` with several managed tiers; Bash's background start reports `backgroundTimeoutCutToMs` when the timeout is cut to the max.
- Mods, tools and commands: a mod's `$.tool.register` tool reaches the model as `mcp__<mod>__<tool>`, asks for permission as "<mod> — <Tool> (MCP)", is served by the mod's `tool.run` hooks (a result of the wrong shape goes to the model with Claude Code's text), and `/plugin` lists its server "<mod> MCP". `$.command.register` adds `/<name>`, whose output row reads `<plugin>: <text>`.
- Mods hook sxh's engine: `tool.call` (a deny reaches the model as `<tool_use_error><plugin>: reason</tool_use_error>`), `tool.check`, `tool.run`, `tool.judge` (where the auto mode classifier runs), `tool.list`, `tool.describe`, `tool.offer`, `command.run` (every typed command, built-ins included), `command.describe`, `config.describe`, `config.set`, `skill.prompt`, `vcs.isolate`, `vcs.release` and `classic.<Event>` for every settings hook event (`classic.PreToolUse` ask and deny show as a settings hook's). `$.ui.notify` runs the Notification hooks.
- Mods' host services: `$.fs`, `$.http`, `$.process`, `$.env`, `$.settings`, `$.vcs`, `$.tool`, `$.command` and `$.config`, without permission prompts for `$.fs`, `$.http` and `$.process`, as in Claude Code.
- A `--plugin-dir` is one plugin when `.claude-plugin`, `hooks`, `skills`, `commands`, `agents`, `output-styles`, `monitors`, `themes`, `.mcp.json` or `.lsp.json` is at its top (a root `plugin.json` no longer counts); a bad `userConfig` value and `sxh plugin test` on a folder with no hooks module now say what Claude Code says (the latter exits 1).
- Mods reach the session (Claude Code 2.1.339): a session's mods load on its first prompt and serve its subagents. `prompt.submit` rewrites or drops the prompt (the rewrite is what the transcript and the model see), `prompt.compose`/`prompt.section`/`prompt.context` rewrite the system prompt and the instruction blocks, `turn.start`/`turn.step`/`turn.complete` wrap each model call and turn, and `session.state`, `session.stop`, `session.attach`/`detach`, `session.receive`, `session.compact`, `agent.spawn` and `agent.report` are raised where the daemon does those things. `$.session`, `$.turn.abort`, `$.prompt.submit`/`compose`, `$.model.complete`/`classify`/`stream`, `$.agent.list`/`limits`/`spawn` and `$.mcp.call`/`connect` work.
- The dev-mods folder hot-reloads as in Claude Code: in auto mode the first mod Claude writes turns mods on and starts a turn; in default mode the question "Turn on the mods Claude writes in this session?" is asked.
- Built-in plugins: nine of Claude Code's built-ins (example prompts, spinner tips, spinner verbs, tab title mark, terminal progress, diff, extras, AGENTS.md, plugin authoring) are listed as `cc-plugin-<x>@builtin` and switch with `sxh plugin enable|disable` or `enabledPlugins`.
- A mod whose hook grows the heap past 1 GiB is unloaded with the watchdog's row.
- Fixed: a subagent of a session started with `--plugin-dir` hung its parent's Agent call.

## v0.1.78 — 2026-12-10 — @ mentions inside slash-command arguments; mods protocol and daemon-side drawing (area 4)

- **`@` mentions inside a slash command's arguments** (`/goal fix @src/ma`) open the mention list, as in Claude Code; the command's own argument list used to win.

- Mods draw and talk to the person (the daemon side): `$.ui.toast` (with `place: "bar"`, `key`, `priority`, `undefined` to remove), `$.ui.status`, `$.ui.log`, `$.ui.notice`, `$.ui.open`/`close`/`panes`, `$.ui.place`, `$.ui.render`, `$.ui.invalidate`, `$.ui.resolve`, `$.ui.ask` (the question dialog), `$.ui.copy`/`selection`/`scroll`/`focus`/`view`/`notify`/`cancelNotify`/`blit` through the attached client, `$.theme.set` (answers `isDrawn: false` on the terminal, as Claude Code) and `$.audio`. A `ui.render` hook's tree is checked against the terminal's 12 elements, and a press, typed text or pick runs the mod's own handler through `ui.press`, `ui.input` and `ui.select`.
- Mods: a band now appears after the first turn (the daemon told clients the loaded mods before it knew their sites), and a drawing no longer stays stale when a mod writes `$.state` while it is being drawn; a waiting pane's reason and the held-pane refusal read as in Claude Code, and `pluginPanes.asked` in `~/.sxh.json` has Claude Code's shape.
- Mods: a `ui.resolve` hook can restyle an element, or leave one out, for every other plugin's drawings, as in Claude Code; a pane id the person opened is remembered across sessions (`pluginPanes.asked` in `~/.sxh.json`) until they close it by hand; a mod's toasts, status rows and log lines land in the order it made them; refusal texts now match Claude Code's.
- Protocol: `mods.list`, `mods.reload`, `mods.render`, `mods.ui_event`, `mods.prompt_event`, `mods.reply`, `mods.hot_reload_answer`, `mods.test`, and the `mods.*` events (docs/protocol/mods.md; features `mods`, `mods_render`, `mods_client`; SDK pkg/client/mods.go).
- `sxh plugin test`: drawing tests with `$.ui.mount` (`find`, `press`, `input`, `select`, `keepsBeneath`, `unmount`) and `$.ui.press`/`input`/`select`.
- Mods (Claude Code 2.1.339's hooks modules), core runtime: a plugin whose `hooks/hooks.json` lists `"modules": ["./register.tsx"]` runs that TypeScript or JavaScript module in the daemon, one JS runtime per mod, bundled in-process (no node or bun needed). Hooks are `($, e, next)` chains with tiers, matchers, globs, `.catch`, budgets and `next.to/is/signal/budget/called`; `$.state`, `$.store`, `$.clock` and `$.plugin` work; a hook that throws is skipped with Claude Code's dim row, and a mod that never yields is unloaded ("it crashed the hooks worker").
- Mods are found in installed plugins, `--plugin-dir` folders (a folder of plugins loads each one), `CLAUDE_CODE_PLUGIN_DIRS` (`SXH_PLUGIN_DIRS`), skills folders and the session's dev-mods folder, and hot-reload with Claude Code's load, reload and failure lines. New variables `SXH_PLUGIN_DIR_WATCH` / `CLAUDE_CODE_PLUGIN_DIR_WATCH` and `SXH_HOOKS_SAME_THREAD` / `CLAUDE_CODE_HOOKS_SAME_THREAD`.
- `sxh plugin validate` scans a hooks module as Claude Code does: it lists the hooks, calls, spelled names and state reads and writes, warns of a gating hook without `.catch`, and fails with Claude Code's refusal text when the module breaks a rule of the scan.
- `sxh plugin test [dir]` runs a mod's `*.test.ts(x)` files with the `claude-code/testing` kit (`test`, `describe`, `expect`, `mock`, `tier`) and prints bun's reporter format; it exits 1 when a test fails.

## v0.1.77 — 2026-12-10 — @ mentions as Claude Code 2.1.339 (wave 10): the list above the prompt, ranking, path completion, request layout, Read rows, deny-only permissions; the mods studies

- **`@` mentions behave as in Claude Code 2.1.339.** The list is an overlay
  right above the prompt (at most 5 rows over the transcript, the footer
  kept), with Claude Code's rows, colours, ranking (15 rows: top level for
  an empty query, its file index and scorer, agents and MCP resources),
  path completion for `./ ../ / ~/`, quoting and Tab. Sent mentions use
  Claude Code's message layout; a too-large file, an MCP resource and an
  agent become system notes after the prompt; a file read whole and
  unchanged is not attached again; only deny rules keep a file out (files
  outside the working directories are read). The transcript shows `Read
  a.txt (3 lines)`, `Listed directory src/`, `Referenced …`, `Read MCP
  resource …` under the prompt. `workspace.files` gains `mode` (feature
  `workspace_files_mention`); `user_message` items gain `mention_images`,
  `mention_notes` and `mentions`.
- **`@` mentions and permissions, as in Claude Code 2.1.339 (checked
  live).** Only a deny rule keeps a typed `@` file out: an ask rule, a
  file outside the working directories and dontAsk mode no longer do. An
  `@server:uri` is read unless a deny rule names the whole
  `ReadMcpResourceTool`; then the model gets Claude Code's "Not read"
  note and the transcript shows `Did not read MCP resource <name> from
  <server> (blocked by permission settings)`. A line range shows the
  whole file's line count (`Read README.md (5 lines)` for
  `@README.md#L2-3`).

## v0.1.76 — 2026-12-10 — read-only shell commands without asking, command results during a turn as notices, request ids, --name, /init (wave 9)

- The away recap ("※ recap: …") starts at column 0, with wrapped lines under column 2, as Claude Code 2.1.339 draws it; it was indented by 2 (4 on wrapped lines).

### Changed (wave 7 and 8 follow-ups, parity with Claude Code 2.1.339)
- **Read-only shell commands run without asking** in default, acceptEdits,
  plan and auto mode, with Claude Code's read-only lists (any-argument
  commands, safe-flag commands, git, gh and docker read-only
  subcommands), its one-`cd` and no-`cd`-with-`git` rules and its
  bare-repository check. A path outside the working directories, an ask
  or deny rule and a `deny` default keep their effect.
- **Model-only skills** (keybindings-help) are in the `/` menu; running
  one answers "This skill can only be invoked by the model, not directly
  by users…" (commands.list `model_only`).
- **Results of an immediate command during a turn** show as a notice on
  the row above the prompt box for 8 seconds instead of entering the
  transcript, as in Claude Code; idle, the record stays. `/effort` says
  "Effort is fixed on" only for a model whose effort is declared; the
  effort slider has Claude Code's layout and hints.
- **`/init` is the bundled init skill** (the TUI's own /init is gone);
  `CLAUDE_CODE_NEW_INIT` gives Claude Code's interactive /init (AGENTS.md,
  CLAUDE.local.md, skills, hooks).
- **`--name`** names the session at creation (`session.create
  {name_source}`), so the divider shows the name.
- **`turn.failed` carries `error_class`**; the TUI's error placeholder no
  longer guesses from the message text.
- **`--teammate-mode`** overrides the teammateMode setting; `/config`
  shows "Teammate mode [overridden: tmux]". An unset teammateMode is
  in-process, as in Claude Code.
- **stream-json `message.id` and `request_id`** are the provider's message
  and request ids (items carry `message_id` and `request_id`, feature
  `item_api_ids`).
- **Session title**: a teammate's message to the lead counts as a prompt
  for the title (a failed first title is retried from it).

### Fixed
- TestL3GrantScopesAcrossRestart no longer depends on the real npm's
  start-up time.

## v0.1.75 — 2026-12-10 — the command line as Claude Code 2.1.339's (wave 8 CLI): --permission-prompt-tool, the new options, plugin and auto-mode commands, parsing and errors

### Changed (command line, parity with Claude Code 2.1.339)
- Every option and command was compared with Claude Code 2.1.339
  ([docs/cc-parity/cli-flags.md](docs/cc-parity/cli-flags.md)); tests
  check sxh's trees against its recorded option list.
- **New 2.1.339 options:** `--fast-mode <on|off>`, `--proactivity`
  (choices checked; not implemented yet, so refused with the reason),
  and the refused `--launch-model-request`, `--runner-declares`,
  `--watch-artifact-no-autoreact`. `--thinking-display` takes
  `highlights`. `--cowork`, `--gateway-json` and
  `--organization-gateway` are gone (2.1.339 refuses them as unknown).
- **`--permission-prompt-tool`:** Claude Code's errors and answers: a name
  that is no MCP tool ends `sxh -p` at start with `Error: MCP tool <name>
  (passed via --permission-prompt-tool) not found. Available MCP tools:
  …`; a deny message reaches the model as it stands; any other answer
  is denied with Claude Code's invalid-result text; a failed call is
  the call's error.
- **Parsing:** `--version` acts as soon as it is read and `-V` alone
  prints the version; `--tmux=<other>` is an unknown option; `--effort`
  warns when read; JSON values report JavaScriptCore's errors;
  `--agents`, `--session-id` and `--mcp-config` use 2.1.339's texts; a
  missing `-p` prompt is reported before sxh-daemon starts.
- **Commands:** `sxh auth` alone prints its help (it crashed);
  `auto-mode` and `plugin` are commander trees with Claude Code's help,
  errors and subcommands (`plugin configure`, `restore-set-aside`,
  `eval init`, `test`, aliases `i`, `remove`, `new`, `autoremove`,
  `rm`; `validate --strict`); `attach`, `logs`, `stop`, `rm` and
  `respawn` warn about extra arguments, `agents`, `setup-token`,
  `purge` and `accept-program` refuse them; `import` gives Claude Code's
  own "not yet available" text; `gateway` asks for `--config` first;
  `mcp add --web` is refused (no claude.ai connectors).

## v0.1.74 — 2026-12-10 — the older models' prompt and tool texts, built-in skills, SubagentHandback, blind-heal tools (wave 8 wire)

### Added (wave 8 wire, parity with Claude Code 2.1.339)
- **Older Claude models get Claude Code's older prompt.** The Claude
  models that take no mid-conversation system message (claude-sonnet-4-6,
  claude-opus-4-6, claude-sonnet-4-5, claude-haiku-4-5, …) get Claude
  Code's older full system prompt (# System, # Doing tasks, # Executing
  actions with care, # Using your tools, # Tone and style, # Text output,
  the fork bullet, the long "# auto memory" section), its older Agent,
  Bash, Edit, Read, Write, AskUserQuestion and Explore texts, the
  "<system-reminder>" wording of Skill, ToolSearch and Workflow, and its
  reminder layout: each announcement its own `<system-reminder>` block
  before the prompt, and after tool results the reminders joined to the
  last result's text.
- **Bundled skills keybindings-help, claude-api, plugin-authoring and
  init**, as Claude Code 2.1.339 lists them. keybindings-help is the
  model's skill; its tables are sxh's keymap (~/.sxh/keybindings.json).
  claude-api ships its Claude API reference files, the detected-language
  section and the subcommand sections; `CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL`
  turns it off, and `/doctor prompt-audit` now hands off to it.
  plugin-authoring ships Claude Code's text and files; sxh has no mod
  engine. init is a bundled skill (AGENTS.md prompt) and replaces the
  TUI's built-in /init.
- **SubagentHandback.** Subagents of interactive sessions deliver their
  final report through the SubagentHandback tool, as Claude Code 2.1.339.
  The first prompt explains it; up to 3 enforcement reminders follow; the
  parent reads the report under the hand-back frame, or a notice that
  none was delivered. Not offered under -p. Turn off with
  agents.disable_subagent_handback, SXH_DISABLE_SUBAGENT_HANDBACK or
  CLAUDE_CODE_DISABLE_SUBAGENT_HANDBACK. Feature `subagent_handback`.
- **Blind heal inlines the deferred tools.** From the third attempt after
  an unrecognised HTTP 400, every deferred tool is declared in full
  without ToolSearch, and the system message says so (Claude Code's
  text); the request carries the deferred definitions
  (`providers.Request.DeferredTools`).

### Changed
- The first total-tokens reminder of a user prompt goes in the turn's
  mid-conversation system message, after the skills and before the date.
- A compaction request carries Claude Code's `fallback-credit-2026-06-01`
  beta (not to api.anthropic.com).
- The unknown-tool result is Claude Code's
  `<tool_use_error>Error: No such tool available: X</tool_use_error>`,
  with its TodoWrite sentence.
- A Bash command refused under print mode (`-p`) tells the model the
  reason alone, and a command that writes inside the working directories
  names the path ("touch in '…' needs approval. The path is inside the
  working directories for this session …").
- A long output saved to a file is announced in Claude Code's
  `<persisted-output>` form: size, path and a 2 KB preview.

### Fixed
- The skill listing keeps the line breaks of a bundled skill's
  description, as Claude Code does for claude-api.

## v0.1.73 — 2026-12-10 — print mode as Claude Code (wave 7 headless), terminal screens and whole-line streaming (wave 7 TUI)

- Deleting a session leaves none of its files behind even when an event listener was still writing one (job state, a mirror): the daemon ignores the deleted session's later events and removes its files again 2 s later (STORE-10; main's ci caught `TestDeleteRemovesSessionFiles` once).

### Changed (terminal interface, parity with Claude Code 2.1.339)
- **Streaming text** appears a whole row at a time, with no `▍` caret
  (owner decision 2026-12-10): the bullet stands alone until a row is
  complete, a wrapped line shows row by row, a closing code fence waits
  for its newline, the last row shows when the text block ends, and the
  spinner row is hidden while streamed text is on screen.
- **Turn time:** `✻ Baked for 2s` and the spinner's clock leave out the
  time a permission prompt or a question waited on the user, as Claude
  Code pauses its turn clock.
- **Header:** the model's display name and `API Usage Billing` (Claude
  Code's name for a Claude model or alias, `Opus 5.5`, when the provider's
  catalog has none); the
  auto-mode notice is Claude Code's short four-row notice in the header
  (`▎` bar), shown once.
- **Trust dialog:** `sxh'll be able to read, edit, and execute files
  here.` and the `Security guide` link.
- **Permission prompt:** the command's description under the title, a
  blank row after it and before the question, no `expires in` countdown and no
  `ctrl+e to edit` hint (the key still works); a call waiting for
  approval shows in its group row (`● Creating the marker file`,
  `⎿  $ cmd`); a mode-switch answer reads `Yes, and switch to <bold long
  mode name> for this session`.
- **Transcript:** no `(ctrl+o to expand)` on thought rows (`Thought for
  1s`, the duration bold); the session name is on the prompt divider
  only when the user named the session; an API error hangs under the
  prompt without a `✻ Failed` row, and the empty prompt then says what
  to do (`Once fixed, resend your message`, `Resend your message to try
  again`, `Run /rewind to go back`); no `Try "…"` example placeholder.
- **Detailed view (ctrl+o):** answers are stamped `10:31 AM <model>`; a
  call's PreToolUse/PostToolUse hooks are counted under it (`⎿  1
  PostToolUse hook ran`).
- **Scheduled tasks:** a run shows `✻ Running scheduled task (Dec 7
  10:34am)` instead of the prompt.
- **Composer:** word motions follow readline (`_` separates words;
  `keybindingFlavor` stays a no-op, as in Claude Code); `ctrl+y to paste
  deleted text` only after a Ctrl+U kill of three characters or more;
  `Taking your message back…` while queued prompts are taken back;
  `Message @<agent>…` cuts the name to 20 cells.

### Fixed
- With motion off (`sxhTui.motion`, the e2e scenarios), a running
  command's `(ctrl+b to run in background)` hint appeared only when
  something else repainted the screen; the TUI now asks for that frame
  itself.
- `Once fixed, resend your message` after a credit-balance refusal: the
  placeholder no longer waits for the turn's error class, which
  turn.failed does not carry.

- **Agent teams on the lead's screen** as Claude Code 2.1.339 draws
  them: a teammate's `Agent(...)` call has no row under it; its idle
  notification reads `● Teammate @mate finished` (the name bold in its
  colour) with the start of its result two columns in (all of it with
  ctrl+o) instead of `Another Claude session sent a message:`; `1
  teammate started` for five seconds on the notifications row; the
  agents panel keeps an idle teammate (`◯ mate  Look around   idle`);
  no turn summary row while the session leads a team.
- **Background agents:** `(↓ to manage · ctrl+o to expand)` stays after
  the agent ends; the model shows after `Agent(...)` only when the call
  chose one; a turn that ended with background agents running keeps
  `✻ Waiting for 1 background agent to finish`; the finished row is
  `● Agent "<description>" finished · 0s`, without tokens or the
  report; `/tasks to see subagents` replaces `? for shortcuts`.

### Added
- **teammateMode (TUI side of agent teams):** a `Teammate mode` row in
  /config while the session has agent teams; inside tmux each teammate
  gets a pane running `sxh attach <session>`, split, titled and coloured
  as Claude Code does, closed when the teammate leaves; elsewhere the
  teammate runs in the session with Claude Code's fallback notice.
### Changed
- **`sxh -p` matches Claude Code 2.1.339's print mode** (harness findings 13 to 20):
  - Exit status: a failed turn exits 1 and still prints its result (text mode prints the API error text on standard output); `-c`/`-r` with no session exits 1; SIGINT exits 0 after `Execution error` (stream-json: `[Request interrupted by user]` and an `error_during_execution` result); SIGTERM exits 143 with no output. Plan decision D15's codes 5, 10 and 130 are superseded.
  - `--permission-mode default` is accepted (manual approval).
  - The text output and `result` keep only the last assistant text, after the last tool call.
  - `/context` prints Claude Code's `## Context Usage` markdown report (stream-json: `context_usage`); `/compact` writes `system/status` (`compacting`, then `compact_result`), `compact_boundary`, the continuation message and `Compacted`; `/compact` with nothing to compact prints nothing; `/model` names the model and its aliases; `/cost` counts 0 lines when nothing changed.
  - stream-json `system/init`: `capabilities`, `fast_mode_state`, `fast_mode_disabled_reason`, `per_turn_effort_active`, `ultrathink_available`, `ultrathink_typed_raises`, `messaging_socket_path`; `apiKeySource` names the environment variable the daemon's provider key comes from (`model.list` `providers[].auth_env`); tools, skills and slash commands in Claude Code's names and order.
  - stream-json `result`: `fast_mode_state`, `subagent_stats`, `ttft_ms`, `ttft_stream_ms`, `time_to_request_ms`, `first_content_frame_ms`, `model_usage_since_last_result`, Claude Code's full `usage` keys, `modelUsage` with `maxOutputTokens`, `thinkingTokens`, the 5m/1h cache-write counts, `canonicalModel` and provider `firstParty` for the Anthropic API; `modelUsage` and cost are cumulative over the process; `costBasis` is `list` (or `unknown` without a price); `num_turns` counts one plus one per tool result; the json result has no `written_at` or `model_usage_since_last_result`; an API error result has `stop_reason` `stop_sequence` and no timings; a local command's result has no `api_error_status`; `begun_message_ids` with `--include-partial-messages`.
  - stream-json messages: the subagent fields (`agent_id`, `subagent_type`, `task_description`), `tool_use_result` as Claude Code's objects, `tool_result_meta`, the `stream_event` sequence from `message_start` (after `system/status` `requesting`, each block's assistant message before its `content_block_stop`); the synthetic assistant message of an API error (`error`, `is_api_error_message`); task messages with `written_at`, the Agent prompt and the report as the notification's summary; `served_by_anthropic` for the Anthropic API itself; `system/api_retry` counts retries from 1 (`max_retries` 10) and names `server_error`.
  - `CLAUDE_CODE_FORWARD_SUBAGENT_TEXT` (`SXH_FORWARD_SUBAGENT_TEXT`) works as `--forward-subagent-text`.
  - `-p` waits for the session's background agents, commands and monitors after a completed turn and runs each notification turn with its own init and result (`origin` `task-notification`), up to `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS` idle (default 10 minutes); plan decision D15's "does not wait" is superseded.

## v0.1.72 — 2026-12-10 — harness fixes: request shapes (wave 7 wire), compaction, titles, /model, trust (wave 7 sessions), agent teams (wave 7 teams)

### Added
- **Agent teams (AGENT-16, MSG-22),** as Claude Code 2.1.339's
  experimental teams: `sxh --agent-teams`,
  `CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1` or `agents.agent_teams` (never
  in `-p`). A main session leads team `session-<id8>`
  (`~/.sxh/teams/<team>/config.json`, shared task list
  `~/.sxh/tasks/<team>/`); the Agent tool's `name` spawns a teammate that
  talks through mailboxes (`<teammate-message>`, idle notifications,
  shutdown and plan-approval messages, Claude Code's texts); teammates
  cannot spawn teammates or background agents; `TeammateIdle` hooks
  (exit 2 keeps the teammate working). Protocol: `team.get`,
  `team.updated`, `team.message`, feature `agent_teams`
  (docs/protocol/agents.md §7).

### Changed
- A background agent's launch result and completion notice follow
  Claude Code 2.1.339: "Do not duplicate this agent's work …",
  `output_file:` (the subagent's transcript, which the model must not
  read) and `<output-file>`.
- Subagents no longer get `ListAgents` (Claude Code 2.1.339's subagents
  have none).

### Fixed (sessions, parity with Claude Code 2.1.339)
- **Compaction keeps the conversation.** `/compact` summarizes the whole
  conversation, the last answer included, and keeps nothing after the
  summary; the compaction request has Claude Code's shape (the
  conversation's system message, thinking, effort and context_management)
  instead of dropping the last round.
- **Session titles:** no title request in `-p` (Claude Code makes one only
  interactively); the small, fast model on an anthropic provider is
  `claude-haiku-5-5` behind a base URL too (titles, WebFetch, the Explore
  agent, hooks).
- **`/model` in a session:** a family alias (opus, sonnet, haiku, fable)
  resolves to Claude Code's model with the notice "Set model to Sonnet
  5.5"; the false "isn't recognized · 1m tokens" warning is gone; local
  command records that open a conversation are not sent to the model.
- **Workspace trust** also reads `hasTrustDialogAccepted` from
  `~/.sxh.json` with Claude Code's precedence; a project can never trust
  itself, and the home folder is never trusted from the file.
- **Daemon start:** a daemon that is alive but slow is waited for up to
  two minutes, with a progress line and a clear message at the limit.
- **Project agent memory** lives in `<project>/.sxh/agent-memory/` (and
  `agent-memory-local/`); existing memory is moved once from
  `~/.sxh/projects/<slug>/agent-memory/` and copied from `.claude/`.
- **Hook inputs** carry `scratchpad_dir` when the session has a scratchpad
  (`CLAUDE_CODE_SCRATCHPAD_DIR` / `SXH_SCRATCHPAD_DIR`).

### Changed (wire parity with Claude Code 2.1.339)
- **Betas:** advisor-tool is no longer sent, and inline-tools only with
  `CLAUDE_CODE_INLINE_TOOLS` (or `SXH_INLINE_TOOLS`). Added per-turn-control (the turn's effort as
  `output_config` on the environment system message, dropped once if
  the API refuses it) and mid-conversation-system-clear-at on the first
  party. api.anthropic.com still gets no Claude Code identity.
- **Effort and thinking:**
  - The default effort is `medium` for claude-opus-5-5, claude-sonnet-5-5,
    claude-haiku-5-5 and claude-fable-5-2, and stays `high` elsewhere.
  - `alwaysThinkingEnabled: false` and `MAX_THINKING_TOKENS=0` no longer
    turn off the adaptive thinking of the 5.5 models.
  - `sxh -p --output-format stream-json` asks for `thinking.display`
    `updates` (thinking-display-updates beta).
- **Requests:**
  - One message cache breakpoint: the message before the last is no
    longer pinned.
  - Replayed Bash results carry `is_error`, Agent results are text
    blocks, and a replayed Edit input gets `replace_all: false`.
  - An HTTP 400 that names nothing is retried as Claude Code does:
    without thinking-token-count, then without the display, then with
    the tools inline, six requests in all.
- **Prompts:**
  - Per-model sections:
    - claude-opus-5-5: the games paragraph.
    - claude-haiku-5-5: the autonomy paragraphs.
    - claude-opus-5: "# Delivering work" and "# Corrections".
    - claude-fable-5-2: the model's introduction, the games paragraph,
      "# Finishing work" and "# Memory, notes and feedback".
    - claude-opus-4-8: the reminder-tags line.
  - The Write and Edit result texts are Claude Code's ("The file X has
    been updated successfully.", "File created successfully at: X", with
    the file-state note).
  - New Bash text in `-p` for running in the background.
  - New Agent.model sentence on costlier models.
  - AskUserQuestion has no option `preview` unless a preview format is
    set.
- **Fallback:** `--fallback-model` takes over after the third 529 (it was
  the second) and sends the alias as the model id (`sonnet` →
  `claude-sonnet-5-5`), keeping thinking and effort.
- **`api_retry` (stream-json):** `attempt` counts from 1, `max_retries`
  is the retry limit, and a 5xx is `server_error`.

## v0.1.71 — 2026-12-10 — the side-by-side parity harness (wave 5); headless, configuration, memory, permissions (wave 6B)

- `sxh -p --output-format stream-json`: the result of a turn a provider refusal ended carries `api_error_status` and `api_error_type` (the API's `error.type`, such as `authentication_error`), as Claude Code 2.1.339's does. `turn.failed` now carries `error_api`, `error_status` and `error_type` (docs/protocol/turns.md §5.1).

### Added
- **Side-by-side parity harness (wave 5).** `scripts/parity/run.sh`
  drives Claude Code 2.1.339 and sxh through the same scenarios (plain
  prompt, Bash with and without permission, Read/Edit/Write, parallel
  tool calls, a subagent, TodoWrite, thinking and effort levels, model
  selection, API errors 400/401/429/500/529, output formats, slash
  commands in `-p`, compaction, long outputs), in `-p` mode and
  interactively in tmux, against a recording stand-in for the Messages
  API (`tests/parity/stub`, also an HTTPS proxy so what is sent to
  api.anthropic.com itself can be seen). It compares the requests
  (headers, betas, body fields, system blocks, tools, thinking,
  cache_control), the output, exit codes and screens, and writes
  docs/cc-parity/harness-report.md with every difference classified.
- **CI guard on request shapes:** `go test ./tests/parity` replays the CI
  scenarios with sxh alone and fails on any difference from Claude Code's
  stored captures that `tests/parity/known.json` does not classify (a
  beta header sent to api.anthropic.com, a dropped body field, a changed
  tool schema).

### Fixed
- The `artifacts` settings key no longer stops the daemon (only the former
  `artifacts.dir` / `artifacts.max_bytes` keys are refused, naming
  `daemon.artifacts.*`).
- `sxh doctor` resolves `~/` in permission rules against the home folder
  instead of reporting each one invalid.
- `/config` key status: plugin keys, `sxhTui`, `dialogExpiry` and
  `remoteMessageReceipts` are labelled as the code treats them
  (docs/config.md regenerated); comments on the goals model and the MCP
  call timeout corrected.

### Changed
- **Print mode as Claude Code 2.1.339**: a provider failure ends with
  `subtype` `success`, `is_error`, `terminal_reason` `api_error`,
  `api_error` and `api_error_status`; `system/init` adds `original_cwd`,
  `additional_directories`, `memory_paths`, `sandbox_enabled`,
  `terminal_slash_commands`, `analytics_disabled`,
  `product_feedback_disabled`, `served_by_anthropic`, `view_mode` and
  `written_at`; hooks stream as `hook_started`, `hook_progress` and
  `hook_response` with one `hook_id`.
- `-d`/`--debug` logs the session's daemon activity under Claude Code's
  categories (`api`, `hooks`, `mcp`, `tools`, `permissions`, `session`,
  `agents`).
- `model.list` reports the session's effective effort and its source
  (`effort_level`, `effort_source`; feature `effort_source`).
- Compaction records the memory files the summarised turns saved
  (`memories_changed`; feature `compaction_memories`).
- `/btw`: a side question's usage counts in `/usage` (`usage.recorded`,
  purpose `side_question`; feature `side_query_usage`); closing the panel
  while a fork starts cancels the fork.
- `/status` lists keybindings.json problems in its diagnostics, as Claude
  Code; the `?` panel lists the hints of features the daemon lacks,
  dimmed, with `· needs <gate>`.

## v0.1.70 — 2026-12-09 — terminal interface (wave 3E) and agents, sessions, hub (wave 6A)

### Fixed
- The hint after `--permission-mode bypassPermissions` is refused, and the
  daemon's error, name the key the daemon accepts:
  `daemon.permissions.allowBypass` (the old `permissions.allow_bypass`
  is refused since the settings move).

### Changed
- **The working line as Claude Code 2.1.339's**: while a tool runs, its
  group row says what the call does, from its description in the
  running form (`● Verifying the build · 3s`) or the tool's activity
  (`● Running sleep 7`, `● Reading notes.md`), with no `…`; group rows
  no longer end with `(ctrl+o to expand)`. The spinner row drops the
  `running <tool>` phrase, shows its `(time · tokens)` only once output
  is counted, a phrase applies or 16 s have passed, and says `thought
  for 3s` for 2 s after the model reasons. The hint to move a command to
  the background appears after about 3 s instead of 15 s. Research and
  frame captures: docs/cc-parity/research/working-line.md.
- **The context limit row** adds `· auto-compact is off · /config to
  turn it on` when auto-compact was turned off, as Claude Code's.
- **`/plugin`'s search box** takes `j` and `k` as letters, as Claude
  Code's, instead of moving the cursor.
- **The first-run notice's provider example** names a `model`: the
  daemon refused the example as shown.
- **Ctrl+R opens Claude Code 2.1.339's prompt history picker** instead
  of the inline `search prompts:` search: `Search prompts · everywhere`,
  the prompts newest at the bottom with their age, a preview box (right
  of the list from 100 columns, below it otherwise) and a `⌕ Filter
  history…` field pre-filled with the draft. Typing filters, ↑/↓ (or
  Ctrl+P/N, Ctrl+R, PgUp/PgDn, the wheel) move, Ctrl+S cycles
  session → project → everywhere, Enter or Tab (or a click) puts the
  prompt in the composer without sending it, Esc and Ctrl+C keep the
  draft.
- **Images in the question dialog's "Type something else" field**:
  Ctrl+V adds `[Image #N]` chips under the field; ↓ selects them, ←/→
  move, Backspace removes, Esc goes back to the text (Claude Code's
  Attachments keys). The answer carries the images
  (`interaction.answer` `images`, capability `question_images`).
- **Alt+O shows the fast mode panel**, as Claude Code's `chat:fastMode`.
- **Ctrl+N on the last row of the prompt focuses the footer**, as Down
  does, and the footer drops its `↓ to manage` hint while the prompt
  holds text, as in Claude Code 2.1.339.
- The Ctrl+R picker's preview follows the mouse while it is open.
- Diff syntax highlighting runs in the background, a hunk at a time, and
  is cached: a large diff no longer stalls each frame of the side diff
  panel (2,000 lines: about 2 ms a frame once highlighted).
- **`/plugin` completes its arguments**, as Claude Code's: the verb,
  then the plugins it applies to (enable: those off, disable: those on,
  with their version), `list`'s filters, the marketplaces' plugins not
  installed for `install`, and `marketplace add|remove|update|list` with
  the known marketplaces.
- **`/diff` is a panel beside the conversation**, as in Claude Code
  2.1.339: a dock right of the transcript (45 % of the terminal, at most
  90 columns, hidden under 110) with the changed files, their counts and
  each file's diff, syntax-highlighted. `ctrl+x b` walks this session's
  changes, the uncommitted changes and the branch against its base
  (`workspace.git_diff` takes `base: "branch"`); `ctrl+up` and
  `ctrl+down` scroll the file list; a click on `[ ask ]` puts a file's
  diff in the prompt. The panel and its mode are kept
  (`diffSidebarOpen`, `diffSidebarBaseMode`); a terminal of 144 columns
  or more opens it by itself at the session's first edit. The former
  `/diff` dialog and its per-turn source list are gone.
- **Key bindings use Claude Code's contexts and action names**:
  `keybindings.json` accepts Claude Code's context names (`Chat`,
  `Settings`, `Confirmation`, `Footer`, `ModelPicker`, `ThemePicker`,
  `DiffPanel`, `Attachments`, …) and its actions (`chat:submit`,
  `select:pageDown`, `footer:openSelected`, `app:cycleDiffBase`, …);
  actions of features sxh does not have are accepted and bind nothing.
  New defaults: page up/down, home and end in lists, `shift+tab` and
  `tab` between tabs, Claude Code's transcript keys. The `?` panel shows
  Claude Code's three columns.
- **The question dialog is Claude Code 2.1.339's**: `Ask · <header>` or
  tabs `Ask  A   B   Submit`, options at a two-column margin, `Type
  something else`, a `Next`/`Submit` row for a multi-select question,
  no `Chat about this` row, and a Submit tab that lists `Header:
  answer` and submits with questions left `Not answered` (the daemon
  accepts an `unanswered` annotation for any question).
- Edit and Write diffs in the transcript are syntax-highlighted by the
  file's language; removed lines stay plain.
- The status line command's JSON gains `prompt_id`,
  `cost.total_duration_ms`, `cost.total_lines_added`,
  `cost.total_lines_removed`, `context_window.current_usage`,
  `context_window.remaining_percentage`, `vim.mode`, `agent.name`, `pr`,
  `worktree`, `workspace.git_worktree` and `workspace.repo`; it runs
  again when the vim mode or the terminal size changes.
  `statusLine.refreshInterval` under 1 is ignored, as Claude Code does,
  and `statusLine.hideVimModeIndicator` hides the composer's vim label.
- `/hooks` lists and details are laid out as Claude Code's; a slash
  command's dialog is topped by a `▔` rule; the background-tasks pill
  uses Claude Code's colour; the goal row has no `ctrl+o` hint; a fresh
  session shows `← for agents` for ten seconds; the second step back in
  the prompt history shows `ctrl+r to search history`; an empty `/btw`
  reply reads `No response received`.
- The Auto theme follows the terminal's light or dark background, also
  while sxh runs (DEC mode 2031). Synchronized output (DEC 2026) is not
  used under tmux unless `synchronizedOutput` is set. The agents view
  asks the terminal for every mouse motion.
- With `externalEditorContext`, the external editor opens with the last
  response as commented lines above the draft.
- Thinking phrases are Claude Code's (`still thinking`, `thinking
  more`, `thinking some more`, `deep in thought`);
  `CLAUDE_AX_SCREEN_READER` turns the screen reader mode on.
### Changed (agents, sessions, hub: Claude Code parity)
- **Subagent type errors are Claude Code's**: `subagent_type is required:
  the general-purpose agent is not available in this session. Available
  agents: …` and `Agent type 'X' not found. Available agents: …`; a
  main-thread agent whose tools list `Agent(a, b)` may only start those
  types.
- **A fork runs at its caller's effort**: neither a fork nor the built-in
  web-fetch agent takes the configured subagent effort.
- **`daemon.schedules.maxPerSession` is enforced**: `schedule.create`
  refuses past it and CronCreate answers `Too many scheduled jobs (max N).
  Cancel one first.`
- **A foreground subagent's background commands end with its run**, as in
  Claude Code; a background subagent still waits on its own work.
- **Agent descriptions warning**: `agent.definitions.list` reports
  `description_tokens`; past 15,000 the TUI shows Claude Code's start-up
  warning.
- **Job state files** (`jobs/<short>/state.json`) carry Claude Code's
  `tokens`, `inFlight {tasks, kinds}`, `children`, `output.result` and
  `template` keys.
- **Hub round trip keeps the draft's caret and collapsed pastes.**

### Removed
- The `worker.*` and `turn.dequeued` event names, which were never
  emitted.

## v0.1.69 — 2026-12-09 — best-guess features, /plugin Installed tab, PR worktree credentials, Claude Code's API error texts, documentation refresh

### Added
- **A complete settings example**: `docs/settings.example.jsonc` comments
  every key of a user settings file (providers, model, permissions,
  sandbox, hooks, env, status line, MCP, plugins, skills, worktrees,
  auto mode, TUI preferences, `sxhTui`, the `daemon` section), and
  `examples/settings.json` is the same content as plain JSON to copy
  (settings files take no comments). `TestSettingsExample`
  (internal/config) parses both with sxh's own loaders and fails on any
  key sxh does not know.

### Changed
- **README rewritten**: what sxh is and how it relates to Claude Code,
  features, quick start (install, `sxh update`, provider, first run),
  usage (TUI, `-p`, background sessions), configuration, architecture,
  the docs map and development.
- **Documentation matches v0.1.68**: daemon examples sit under
  `"daemon"` (top-level `network`, `web`, `mcp`, `auth`, `http` were
  refused); the sandbox asks about hosts off the list; `Cd` and
  `Skill(name)` rules; the daemon's permission rules and defaults; goals,
  agents, history and instruction keys; `processes.logCapBytes`;
  `sxh update` and `sxh install`; plugins and marketplaces; skill
  locations, precedence and frontmatter; hook events; tools; CI jobs;
  turn resumption after a restart.
### Changed
- A failed turn's "There's an issue with the selected model" row names
  a model the catalog knows by its display name, as Claude Code does,
  and any other model by its id.

### Added
- Features of Claude Code that cannot be checked offline, built from a
  best guess (owner decision 2026-12-09; each one and what it rests on is
  listed in docs/differences-from-cc.md, "Built from a best guess"):
  - `CLAUDE_CODE_MANAGED_SETTINGS_PATH` moves the managed settings folder
    or file. Only the user's or the daemon's environment may set it:
    settings files never apply it and client launches never forward it.
  - Managed `policyHelper` and `policyHelpers` now run: their output
    becomes the managed settings, with retries, a refresh interval and
    `onFailure` (`refuse` stops the daemon from starting).
  - `CLAUDE_CODE_EXTRA_METADATA`, the stream watchdogs
    (`CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS`, `CLAUDE_SLOW_FIRST_BYTE_MS`,
    `CLAUDE_ENABLE_STREAM_WATCHDOG`, `CLAUDE_ENABLE_BYTE_WATCHDOG`),
    `CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS` (`hook.progress` heartbeats,
    feature `hook_heartbeat`), `ANTHROPIC_DEFAULT_<FAMILY>_MODEL_SUPPORTED_CAPABILITIES`,
    `CLAUDE_CODE_AUTO_MODE_MODEL`, and the `proxyAuthHelper` setting
    with `CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER` and
    `CLAUDE_CODE_PROXY_AUTH_HELPER_TTL_MS`. Each has its `SXH_` alias.
  - Plugin dependencies: `plugin.json` `dependencies` lists other
    plugins, with optional semver ranges. `sxh plugin install` installs
    and enables them at the same scope; for a plugin with its own git
    repository, a range picks the highest `<name>--v<version>` tag.
    `enable` turns them on; `disable` refuses a plugin another enabled
    plugin needs; `prune` / `uninstall --prune` remove auto-installed
    ones nothing needs. A plugin whose dependency is missing, off or out
    of range does not load (`plugin.list` status `unsatisfied`,
    `dependency_errors`; feature `plugin_dependencies`).
  - `sxh plugin eval` and `sxh plugin eval init`, Claude Code's plugin
    evaluation harness: eval cases in `evals/`, six grader types, a
    no-plugin baseline arm, MCP mock stand-ins, the summary table,
    `aggregate-result.json` and an HTML report. Runs are print-mode
    sessions on your configured provider; the report is never published.
  - `CLAUDE_CODE_PLUGIN_CACHE_DIR` (`SXH_PLUGIN_CACHE_DIR`) moves the
    user's plugins folder.
  - MCP protocol revision 2026-07-28: stdio and HTTP servers are probed
    with `server/discover` and, when they support it, used without
    `initialize` (request `_meta` envelope, `resultType`,
    `input_required` rounds, `subscriptions/listen`); 2025-11-25 servers
    fall back to `initialize`, and `MCP_PROTOCOL_NEGOTIATION=legacy`
    skips the probe. Skills served by MCP servers (the
    `io.modelcontextprotocol/skills` extension) are offered as
    `<server>:<skill>`, checked against their digest and never run shell
    expansions. MCP connections no longer block a turn: it waits at most
    `MCP_CONNECT_TIMEOUT_MS` (5 s) and the model gets the
    `WaitForMcpServers` tool while a server is still connecting
    (`MCP_CONNECTION_NONBLOCKING=0` restores the wait);
    `MCP_SERVER_CONNECTION_BATCH_SIZE` (3) and
    `MCP_REMOTE_SERVER_CONNECTION_BATCH_SIZE` (20) limit how many servers
    connect at once.

- /plugin: the Installed tab lists the session's MCP servers and skills
  next to the plugins, as Claude Code 2.1.339 does: failed servers under
  "Needs attention", a plugin's servers under it (else "· from
  <plugin>"), skills with "~N tok" and their usage ("1× today", "never
  used"), plugin rows with their marketplace, favorites ("f", saved as
  favoritePlugins in ~/.sxh.json) under "Favorites", plugins last used 14
  days and 10 starts ago under "Not used recently", and turned-off
  plugins and servers under "Show disabled (N)". Enter opens the
  server's /mcp view or the skill's view (Source, Usage, Path, State);
  Space turns a server off or on and cycles a skill's state (local
  skillOverrides). plugin.list carries Claude Code's pluginUsage (feature
  plugin_usage), counted whenever a plugin's commands, skills, agents,
  hooks or MCP tools, resources and prompts run. A skill or prompt
  command the user types counts in skillUsage, at most once a minute,
  as Claude Code.
- MCP: each server keeps a JSONL log of its connection events and stderr
  lines, as Claude Code's mcp-logs
  (`~/.sxh/cache/<workspace slug>/mcp-logs-<server>/`); mcp.list gives
  its `log_path` (feature `mcp_log`), and a failed server's view in /mcp
  and /plugin shows it as the Log line.

### Fixed
- A failed turn shows Claude Code's text for the API error, for every
  provider: credit balance, invalid key, prompt too long (the "Context
  limit reached · /compact or /clear to continue" row), 413, 404 model,
  429, 5xx with a status page or gateway hint, the "Repeated 529" cutoff
  on Opus/Fable/Mythos, timeouts with their API_TIMEOUT_MS or
  CLAUDE_STREAM_IDLE_TIMEOUT_MS advice, and connection and TLS errors,
  drawn as Claude Code draws them (a red "∷" row, or a "⎿" row for the
  special cases); Claude Code's "Please run /login" reads "Fix external
  API key". The daemon sends the text as `error_message` in `turn.failed`
  and on `Turn` (feature `turn_error_messages`). The transcript keeps the
  raw error, the request id and the status in Claude Code's API error
  row; the request id is never printed (owner report).
- `sxh --worktree "#N"` fetches the pull request with the user's git
  configuration and credential helper, so private repositories work;
  only that fetch gets the user's environment (owner decision
  2026-12-09).
- Print mode's `system/init` lists the tools the session is offered
  (`--tools`, `--disallowedTools`, deny rules) and the plugins of
  `--plugin-dir`: `tools.list` takes an optional `session_id` (feature
  `session_tools_list`) and `plugin.list` lists a session's own plugins
  at scope `session`.
## v0.1.68 — 2026-12-09 — commands as Claude Code's (wave 3H)

### Added
- **`/autofix-pr`** ("Monitor and autofix any issues with the current
  PR"), with Claude Code 2.1.339's notice, progress pane, checks and
  texts: a background agent of the session, on your own model, watches
  the branch's PR with `gh` (CI results, reviews, comments, conflicts)
  and pushes fixes to it; it never merges. It shows in `/tasks` and
  stops like any background agent. Daemon method `agent.autofix_pr`
  (feature `autofix_pr`); `agent.cancel` now stops a waiting agent's
  background shells.
- **Every command of Claude Code 2.1.339 is accounted for**
  (docs/cc-parity/commands-audit.md §10): `/login`, `/mobile` (`/ios`,
  `/android`), `/passes`, `/pro-trial-expired`, `/setup-bedrock`,
  `/setup-vertex`, `/claude-api` and `/plugin-authoring` answer `isn't
  available with <provider>`, as Claude Code's do; `/workflow-launch-exec`
  is a hidden stub with Claude Code's answer.
- **Slash commands complete their arguments**, as in Claude Code: `/cd`
  and `/add-dir` list the folders of the path being typed, `/resume
  <text>` the sessions whose title holds the text, and `/color`, `/tui`,
  `/effort`, `/model`, `/config` (`key=` then `key=value`) and `/mcp`
  (`reconnect|enable|disable`, then the servers) their values. Tab takes
  the first row (or the selected one); Enter runs what was typed unless a
  row was chosen with the arrows.
- **`Cd` permission rules** limit where `/cd` may move a session: a deny
  rule `Cd` turns `/cd` off, `Cd(~/secret/**)` excludes folders, and
  allow rules such as `Cd(~/code/**)` make an allowlist. The refusals are
  Claude Code's (`Can't move to … — it's excluded by the Cd(…) rule in
  user settings. …`). Capability string `cd_rules`.
- **`/heapdump`** (hidden, as in Claude Code) writes a heap profile of
  sxh and of sxh-daemon (`<session>.heap.pprof`,
  `<session>-sxh-daemon.heap.pprof`, each with a `-diagnostics.json`) to
  `~/Desktop`, or to the home directory on Linux without a Desktop
  folder, and prints the memory split. Open the files with `go tool
  pprof`. New method `runtime.heapdump`, capability string `heap_dump`.

- **`/auto-mode-setup`** ("Teach auto mode about your environment"), as
  in Claude Code 2.1.339: a consent form (how you use sxh here, and
  whether to also scan the shell history and your other repositories),
  a scan that runs as a background task (`auto-mode scan`) and keeps
  names only, a proposal drafted by the session's own model, its review,
  and the write to `autoMode` of `~/.sxh/settings.json` (add to the
  existing entries or start fresh). Broad `permissions.allow` rules that
  skip auto mode's checks can be removed in the same step. After five
  blocks in auto mode sxh offers the setup once, and `/insights`
  recommends it. Nothing is sent to Anthropic. New methods
  `permission.auto_mode.setup.status|propose|cancel|write`, capability
  string `auto_mode_setup`.
- **`Cd(/x)` rules** are rooted at their own source, as in Claude Code: a
  project or local settings rule at the project root, a user, managed or
  flag settings rule at the folder of its settings file.

### Changed
- **An unknown command is a notice row in the conversation**, as in
  Claude Code 2.1.339: `∷ Unknown command: /x. Did you mean /y?` (it was
  a `●` line above the prompt that the next key removed).
- **Commands of Claude Code that need Anthropic's services say so**
  instead of being unknown: `/upgrade`, `/desktop`,
  `/chrome`, `/voice`, `/schedule`, `/remote-control`, `/teleport`,
  `/ultrareview`, `/usage-credits`, `/privacy-settings`,
  `/install-github-app`, `/install-slack-app`,
  `/remote-env`, `/web-setup`, `/import`, `/advisor`, `/logout` answer
  `∷ /<name> isn't available with <provider>. See
  https://code.claude.com/docs/en/feature-availability`.
- **`/tasks` and `/workflows` have Claude Code's descriptions** ("View
  and manage this session's background work", "Browse running and
  completed workflows"); `/effort`'s hint lists `ultracode [on|off]` when
  the model takes it; `/config`'s help and completions list `theme`.
- **`/scroll-speed` is not offered in a JetBrains terminal** (not listed,
  and typing it is an unknown command), as in Claude Code.

## v0.1.67 — 2026-12-09 — Anthropic API keys work again

### Fixed
- Anthropic: requests to api.anthropic.com no longer carry the
  `claude-code-20250219` beta. Since v0.1.57 it was sent there, and
  Anthropic refused an API key's requests with "Your credit balance is
  too low…" although the same request without it is accepted (owner's
  report; reproduced and bisected against the live API). Gateways at
  another base URL still get Claude Code's exact beta list.
- Print mode no longer says it doesn't recognize a model when the
  provider's model list is not complete (an Anthropic provider without a
  configured or discovered list holds only its default model). A dated
  id in a list (`claude-haiku-4-5-20251001`) now matches its undated
  name.

## v0.1.66 — 2026-12-09 — storage and sessions as Claude Code's (wave 3G)

### Changed
- **The transcript files under `~/.sxh/projects` carry Claude Code
  2.1.339's other rows** (wave 3G): the session facts `mode`,
  `ai-title`, `agent-name`, `queue-operation`, `file-history-snapshot`,
  `file-history-delta`, `tools-used` and `cost-state`, written where
  Claude Code writes them (the mode rows at the head of the file, the
  facts again after each turn, `last-prompt.leafUuid` naming the last
  row); the `compact_boundary` system row before a compaction's summary;
  the `instructions`, `nested_memory` and `prompt_snapshot` attachments;
  `hook_success` rows and `durationMs` on hook rows; and the request
  records `api-request-route`, `api-request-shape`, `api-request-blob`
  and `api-request`, with `requestRef` on assistant rows (feature
  `transcript_request_records`, docs/protocol/storage.md).
- **The system prompt snapshot is on by default**, as in Claude Code:
  a session's first system prompt is reused by its later requests, so a
  change of settings or instruction files mid-session does not break the
  prompt cache. It is off under `--bare`, and
  `--system-prompt-snapshot off` renders the prompt fresh every request.
  Sections that follow the session's state (auto mode, the brief tool,
  the agents list, the token budget) still change with it.
  The record (`<data_dir>/system-prompts/<session>.json`) is removed
  with its session.
- **Rewind keeps the last 100 checkpoints of a session** (prompts with
  file states), as Claude Code does; `history.snapshot_retention` now
  counts checkpoints (default 100) instead of rows (was 5000).
- **Hooks that run before a session's first turn keep their rows**: the
  rows of SessionStart hooks are stored ahead of the first prompt, as in
  Claude Code's transcript, instead of being dropped.
- **`~/.sxh.json`**: a new project entry has Claude Code's default
  object (`mcpContextUris`, `mcpServers`, `enabledMcpjsonServers`,
  `disabledMcpjsonServers`, `hasClaudeMdExternalIncludesApproved`,
  `hasClaudeMdExternalIncludesWarningShown`); the file gets
  `migrationVersion`, the project figures `lastAPIDurationWithoutRetries`,
  and `sxh install` records `installMethod: "native"`,
  `autoUpdates: false` and `autoUpdatesProtectedForNative: true`. The
  idle notification waits `messageIdleNotifThresholdMs` (default 60000).

### Fixed
- **A transcript file removed while the daemon was writing to it** (by
  the user or the retention sweep) could come back holding only the
  rows of that last write, the conversation lost for good. The write
  now finds the file gone and writes it again from the start.
- **Settings given with `session.configure` could be missed by the next
  call** for up to 200 ms: a read of the session's settings that began
  before the change could store the old selection after the change had
  dropped it. A read that began before a change is no longer kept.

### Added
- **A prompt sent by another client of the session is marked**
  `› from <client>` in the TUI. The `user_message` of a `turn.submit`
  carries `client`, the sender's client id (feature `prompt_client`).

## v0.1.65 — 2026-12-09 — Anthropic: system notices after a failed turn

### Fixed
- Anthropic: a mid-conversation system message is sent only where the
  API accepts one (right before an assistant message or at the end).
  After a turn that failed before the model answered, a notice such as
  the `/model` one sat between two prompts, and every later request was
  refused with "role 'system' must precede an 'assistant' message or end
  the array". Such a notice now travels as a system reminder in a user
  message (owner report).

## v0.1.64 — 2026-12-09 — agents, background and sandbox leftovers (wave 3F)

v0.1.63 has no published files: GitHub cancelled its macOS ci job three
times for lack of Apple Silicon runners. The ci macOS job now runs on
Intel macOS (owner decision); v0.1.63's changes are released here.

### Changed
- **The sandbox asks about a host off the allow list**, as Claude Code
  does: "Network request outside of sandbox", with "Yes", "Yes, and don't
  ask again for <host>" (saved as `WebFetch(domain:<host>)` in the
  project's local settings) and "No, and tell Claude what to do
  differently (esc)". Bypass mode allows the host, `dontAsk` refuses it,
  auto mode has its classifier review it. Before, every unlisted host was
  refused. Set `sandbox.network.strictAllowlist` to keep that. A sandbox
  without allowed domains now has a network: each host is asked about.
- **Refused file writes are reported** (Linux, kernel 5.5 or later): the
  command's result lists them in `<sandbox_violations>` as
  `deny openat /path`, next to the refused hosts. The TUI shows "⧈ Sandbox
  blocked N operations · ctrl+o for details · /sandbox to disable" for
  five seconds. `sandbox.status` returns the session's violations, and the
  new event `sandbox.violation` carries each one.
- **Plan mode after a bypass session** follows Claude Code: plan mode does
  not ask when bypass mode is available in the session
  (`--allow-dangerously-skip-permissions`, or the session entered bypass
  mode), and it asks again when the model entered plan mode itself with
  `EnterPlanMode`.
- **`EnterWorktree` in an agent pinned to a directory** refuses with both
  of Claude Code's endings (inside the repository: "call EnterWorktree
  with `path`"; elsewhere: "spawn an Agent with `cwd`").
- **Goals** re-prompt a turn that ended early after 1, 5 and 15 minutes,
  pause or clear by cause with Claude Code's notices, and the evaluator
  can declare a goal impossible. It uses the small fast model unless
  `goals.model` is set.
- **Background commands**: a warning when one waits for interactive
  input; a time limit in unattended sessions (30 minutes, 10 for a
  single-prompt `-p`, at most 2 hours; `BASH_DEFAULT_BACKGROUND_TIMEOUT_MS`);
  an optional quiet check-in (`processes.quiet_checkin`).
- **`SendMessage` to a running background subagent** moves its running
  command to the background and answers as Claude Code does. Moves for
  agent reports (60 s) and sleeping commands are optional.
- **`ScheduleWakeup`** results have `scheduledFor`, `clampedDelaySeconds`
  and `wasClamped`.
- **Cron tool jobs** have 8-character ids and Claude Code's jitter; an
  expired recurring job runs one last time with a note;
  `CLAUDE_CODE_DISABLE_CRON` turns the tools off.
- **`CLAUDE_CODE_DISABLE_BACKGROUND_TASKS`** also covers Bash
  `run_in_background`, Ctrl+B and MCP calls;
  `CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS` and `CLAUDE_AUTO_BACKGROUND_TASKS`
  are read.
- **Agents view**: `defaultToAgentsView`, `leftArrowOpensAgents` and
  `fleetViewGroupMode` in `~/.sxh.json` work as in Claude Code. Pins,
  order and seen markers are kept in the daemon (`client.prefs`, key
  `hub`) and shared between clients. The view notifies when a session
  needs input or finishes (terminal notification and `Notification` hooks
  `agent_needs_input` / `agent_completed`; new method `hooks.notify`).
- **`sxh agents --json`**: `status` is `busy`, `waiting` or `idle`, with
  `waitingFor`. Before, `status` was the agents view's status; scripts
  that read it must change.
- **Large workflows** show `⚠ Large workflow · /workflows to stop` in the
  footer (25 agents or 1.5M tokens; `SXH_WORKFLOW_SIZE_WARNING_AGENTS`,
  `SXH_WORKFLOW_SIZE_WARNING_TOKENS`).
- **`-p --output-format stream-json`** prints Claude Code's task messages
  (`task_started`, `task_progress`, `task_updated`, `task_notification`,
  `background_tasks_changed`).
- **Stopping all agents sends one notice**: the new method
  `agent.cancel_all` stops every running subagent and tells the session
  once, in Claude Code's words (`N background agents were stopped by the
  user: …`). Ctrl+X Ctrl+K twice and `/stop-agents` use it.
- **Subagent reports are scanned** for instruction-shaped text (harness
  tags, permission settings, turn markers): matches are neutralised and
  named in a marker line before the report.
- **Subagents no longer get** AskUserQuestion, EnterPlanMode,
  ExitPlanMode (outside plan mode), Workflow, ScheduleWakeup,
  EndConversation, propose_skills and WaitForMcpServers.
- **A subagent's provider error reads as Claude Code's**: `Agent
  terminated early due to an API error: …`, with partial output under
  the PARTIAL note and a warning when the model was switched. Before,
  the Agent tool gave sxh's own failure text. The event `subagent.retry`
  reports retried requests; `-p --output-format stream-json` prints it
  as `tool_progress` with `subagent_retry`.
- **Budget**: the session key `max_budget_usd` (set by
  `--max-budget-usd`). At the limit the Agent tool refuses with `Budget
  limit reached …`, and a headless tree stops its background agents
  (`agent.budget_halt`, printed on stderr by `sxh -p`).
- **Built-in agents**: `web-fetch` (off by default,
  `agents.web_fetch_agent`), `agents.disable_explore_plan`,
  `agents.disable_builtin`; Explore and Plan skip CLAUDE.md and the git
  status.
- **Hooks**: SubagentStart runs on every start of a subagent and its
  context survives compaction; SubagentStop gets `background_tasks` and
  `session_crons` and also runs for side questions.
- **Messaging**: a `notify_when_idle` request expires after 12 hours
  with Claude Code's notice; SendMessage is reviewed by auto mode's
  classifier. The text for auto mode without a classifier changed for
  every tool: `Auto mode is unavailable: its safety check does not run
  for this session, so <Tool> was not run. …`.
- **`CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY`** (`SXH_MAX_TOOL_USE_CONCURRENCY`)
  limits how many tool calls of one turn run at the same time (1 to 10,
  default 10).
- **`sxh agents --json`** reports `waitingFor: "sandbox request"` while
  the sandbox asks about a host.
- **Refusing a host in the sandbox prompt** (Esc or "No") refuses the
  connection only, as Claude Code: the command and the turn go on. The
  prompt takes no comment (`Enter to confirm · Esc to cancel`), and the
  Bash call is drawn as running, then with its result, instead of
  `Not run · rejected`.
- **`SendMessage` moves nothing** for a subagent that started in the
  foreground (moved to the background with Ctrl+B) or under
  `CLAUDE_CODE_SIMPLE` (`--bare`), as Claude Code.
- **`/clear` keeps a `/loop`'s id and cron jitter**: the new method
  `schedule.move` (feature `schedule_move`) hands each live schedule to
  the new session. Before, each was recreated with a new id and ran at
  exact times.
- **A side question's SubagentStop hook** is run and its answer ignored
  (a block or added context changes nothing), as Claude Code's
  single-turn side agent.
- **`CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY`** also limits the read-only
  calls of one response that run in parallel (wave 3B).

## v0.1.63 — 2026-12-09 — wave 3B released; a test race fixed

v0.1.62 has no published files: the release's ci found
`TestLogCapIsReported` failing. It contains wave 3B, released here.

### Fixed
- `internal/procs` tests read the `process.exited` event right after
  seeing the record say "exited". `Get` reports the exit from the live
  record at once and the event is stored just after, so on a busy
  machine the tests looked too early. They now wait for the event
  (`TestLogCapIsReported`, `TestIdleReapStopsQuietProcesses`).

## v0.1.62 — 2026-12-09 — skills, plugins and MCP as Claude Code's (wave 3B)

### Added
- **Plugin marketplaces, as in Claude Code 2.1.339.** `sxh plugin
  marketplace add|list|remove|update`, `sxh plugin install|uninstall|
  enable|disable|update|list|details|prune|init|tag`, with Claude Code's
  files (`known_marketplaces.json`, `installed_plugins.json`, the plugin
  cache) and texts. `/plugin` has the Discover, Installed, Marketplaces
  and Errors tabs; installing closes the dialog with `✓ Installed <name>.
  Plugin is now active.`. sxh fetches a marketplace only from the git
  repository, URL or folder you add; nothing comes from Anthropic, so the
  Built-in tab and the Anthropic directory are not offered.
- **MCP URL-mode elicitation, roots and resource tools.** A server may
  ask you to open a URL; `roots/list` answers with the working folder;
  the model has `ListMcpResourcesTool`, `ReadMcpResourceTool` and
  `ReadMcpResourceDirTool`. A tool marked
  `anthropic/requiresUserInteraction` asks in every permission mode.
- **Skills**: named arguments (`arguments:`), the `\$` escape, the
  `${CLAUDE_*}` variables, `Skill(name)` rule forms, the managed skills
  folder, nested and `--add-dir` skill folders, reserved names. `/skills`
  shows `never used` or `2× today` per skill. A `N skills available` line
  appears when a skill is added while the session runs.
- `/skill-doctor` answers Claude Code's `/skill-doctor isn't available
  while CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set.`
- `plugin.json` `experimental` block; `strictPluginOnlyCustomization`
  also locks skills, agents and hooks.

### Changed
- **MCP tool calls follow Claude Code's limits.** The call timeout is
  100,000,000 ms (was 120 s); a call is aborted when its server stays
  silent for the idle limit (5 minutes remote, 30 minutes stdio;
  `CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT` or a server's `timeout`); a remote
  request must start its response within 60 s. sxh speaks MCP
  `2025-11-25`. Calls of read-only tools in one response run in
  parallel. A 403 from a server with an OAuth grant asks for a sign-in.
  Error results carry Claude Code's texts (`Connection closed`, the
  server's own message).
- **A plugin's MCP server with the command line or URL of another
  configured server is left out**, as in Claude Code.
- **Shell expansions of a skill never ask for permission**: they run
  unless a deny rule matches, with Claude Code's two error texts and its
  2-minute limit. A skill's `model`, `allowed-tools` and
  `disallowed-tools` hold for its turn.
- An MCP tool without a title is named with a capital in its permission
  prompt (`probe — Slowrw Tool: (MCP)`), as in Claude Code.
- A call to a tool that does not exist answers `Error: No such tool
  available: <name>`, and such an MCP call is shown outside its group.
- `sxh mcp list` shows `✘ Blocked by enterprise managed policy` for a
  server the managed policy refuses.
- The `/plugin` tab row is `Discover   Installed   Marketplaces   Errors`.
- Session transcripts under `~/.sxh/projects` hold Claude Code's rows for
  a skill's turn (command tags, a hidden companion row with the
  instructions, `attributionSkill` on the answers).

### Fixed (release workflow)
- The release downloads only the binary artifacts; the ci jobs that now
  run in the same workflow upload test artifacts of their own.

## v0.1.61 — 2026-12-09 — CI is the release gate; four bugs it found fixed

### Fixed
- **Esc pressed twice quickly was lost in terminals without the kitty
  keyboard protocol** (tmux before 3.5, many ssh sessions). Such a
  terminal sends Esc as the single byte ESC; two or more of them read
  at once were decoded as Alt+Esc, which is bound to nothing, so a
  dialog stayed open. Alt+Esc now acts as one Esc.
- **A refusal followed at once by a cancel was recorded as a cancel**:
  when a tool call's approval was denied and the turn cancelled right
  after (as "No, and tell sxh what to do differently" does, or an SDK
  client), the waiting call could take the cancel instead of the
  decision already committed. The call's result then read "permission
  check failed: context canceled", and the transcript lacked the
  "[Request interrupted by user for tool use]" row. A decision
  committed before the cancel is now always the call's answer.

- **`sxh daemon start` could report a daemon that then exited**: the
  daemon opened its control socket before its HTTP transport, so with
  the HTTP port taken the start was reported as done (exit 0) and the
  daemon stopped a moment later. The HTTP transport now starts first;
  the control socket answers only once the daemon is up.
- **The job timeline of a short turn had no "working" line**
  (`jobs/<short>/timeline.jsonl`, and `state.json` in between): the
  state was read from the session after the turn had already ended.
  The turn's start now writes the working state itself.

### Tests
- The CI failures are fixed at their cause: `TestWorkflowsDialog` (tmux
  backend) waits for each level before the next Esc;
  `TestQueuedCommandAndShellRunAfterTurn` reads the order of the queued
  `/context` and `!` command from the final 120x40 screen instead of
  catching the "Context usage" title before the shell output scrolled
  it away at 80x24.

## v0.1.60 — 2026-12-09 — stale agent worktree sweep fixed for git 2.56

### Fixed
- The sweep of stale agent worktrees could remove a worktree whose
  branch held commits found nowhere else, with git 2.56 or later: git
  2.56 matches `rev-list --exclude` against the short branch name, so
  the worktree's own branch counted as holding its work. Both forms are
  now excluded. (The v0.1.59 release build failed on this; v0.1.59 has
  no published files.)

## v0.1.59 — 2026-12-09 — headless, configuration and launch as Claude Code's (wave 3C)

### Changed
- **`sxh -p --output-format stream-json|json` prints Claude Code's
  messages** (`system`/`init`, `assistant`, `user`, `result`,
  `permission_denied` before the denied call's result, hook and partial
  messages), with its member names. sxh-daemon's own events need the new
  `--include-sxh-events`. Scripts that parsed the former sxh event lines
  must switch to Claude Code's shape or pass that flag.
- **Slash commands and skills run in print mode**: `/cost`, `/context`,
  `/compact`, `/fast`, `/output-style`, custom commands and skills; a
  `context: fork` skill runs in the foreground. Piped stdin is capped at
  10 MB; `--max-budget-usd` counts subagents.
- **`--bare`, `--safe-mode` and `--restricted` behave as in Claude Code
  2.1.339** (docs/cli.md, "Reduced modes"), also through
  `SXH_SIMPLE`, `SXH_SAFE_MODE`, `SXH_RESTRICTED` and their
  `CLAUDE_CODE_` names. Safe mode shows its notice under the header and
  turns instruction files, custom themes, key bindings and the status
  line off.
  `--setting-sources` now also decides where skills, commands, agents
  and `.mcp.json` servers come from.
- **`--system-prompt` leaves the git status out** of the first message.
- **The first start shows Claude Code's theme chooser** ("Let's get
  started."), and the choice is saved as the `theme` setting.
- **The welcome header names the effort level** when one is set:
  `<model> with high effort · <provider>`.
- **The status line command** gets `transcript_path`,
  `workspace.added_dirs`, `output_style.name`, `exceeds_200k_tokens`,
  `fast_mode` and `thinking.enabled`, the live effort level, and a newer
  update now cancels a script that still runs.
- **A mistyped model name is answered with a suggestion**: `Model "X"
  isn't recognized · did you mean "Y"?`.
- **Settings messages use Claude Code's source names** (`cli flag`,
  `project, gitignored`); diagnostics carry `status_only`. A project
  that asks for the screen reader mode gets Claude Code's notice
  (`Screen reader mode is off: project settings can't turn it on …`).
- **Before a folder is trusted, the `env` variables of Claude Code's
  short list in its settings files already apply** (review C item 19);
  the others are named in a note.

- **A mistyped subcommand is refused** as Claude Code refuses it (`sxh
  mcpp`: `× unknown command "mcpp"` and `Did you mean sxh mcp?`) instead
  of being sent as a prompt; `sxh -p "mcpp"` still sends it. A
  `--settings` file over 2 MiB is refused.
- **Removing a session with a git worktree from the hub asks about the
  worktree** (`y remove · n keep`), and names unpushed commits and
  uncommitted changes before discarding them. The hub's `/new` form has
  a Title and a Run (background or foreground) field.
- **`--worktree "#123"`** (or a pull request URL) starts the worktree
  `pr-123` at the pull request's head; `--resume` takes a transcript
  file; `--fallback-model` keeps at most three models; the flags Claude
  Code reads outside its option table (`--teammate-mode`,
  `--task-budget`, `--agents-view-if-allowed`, …) are accepted or
  answered as there.
- **`opusplan` works**: the provider's model with the alias `opus` in
  plan mode, the one with the alias `sonnet` otherwise.
- **Settings keys now applied**: `crossSessionInbound` (`refuse`,
  `hold`), managed `modelPricing` (overrides, `longPrompt`, multiplier),
  `advisorModel`.
- **`--prompt-suggestions`** prints a `prompt_suggestion` message after
  the result (stream-json with `--verbose`).

### Added
- **Environment variables of Claude Code, each with its `SXH_` name**
  (docs/daemon-settings.md): `BASH_DEFAULT_TIMEOUT_MS`,
  `BASH_MAX_TIMEOUT_MS`, `BASH_MAX_OUTPUT_LENGTH`,
  `CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR`,
  `CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS`, `ANTHROPIC_MODEL`,
  `ANTHROPIC_DEFAULT_MODEL`, `CLAUDE_CODE_MAX_CONTEXT_TOKENS`,
  `CLAUDE_CODE_DISABLE_1M_CONTEXT`,
  `CLAUDE_CODE_DISABLE_FILE_CHECKPOINTING`,
  `CLAUDE_CODE_DISABLE_TERMINAL_TITLE`, `CLAUDE_CODE_DISABLE_AGENT_VIEW`,
  `CLAUDE_AX_SCREEN_READER`, `CLAUDE_CODE_ACCESSIBILITY`,
  `CLAUDE_CODE_IGNORE_PERSISTED_TRUST`,
  `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB` (credentials are stripped from the
  environment of shell commands, hooks and MCP servers),
  `CLAUDE_CODE_SHELL`, `CLAUDE_CODE_TMPDIR`,
  `CLAUDE_CODE_DEBUG_LOGS_DIR`, `CLAUDE_CODE_PLUGIN_DIRS`,
  `CLAUDE_CODE_EXIT_AFTER_STOP_DELAY`,
  `CLAUDE_CODE_ALT_SCREEN_FULL_REPAINT`, `CLAUDE_CODE_EXTRA_BODY`,
  `ANTHROPIC_DEFAULT_<FAMILY>_MODEL_NAME` and `_DESCRIPTION`,
  `DISABLE_FEEDBACK_COMMAND`, `DISABLE_BUG_COMMAND`,
  `DISABLE_DOCTOR_COMMAND`, `FORCE_HYPERLINK`.

## v0.1.58 — 2026-12-09 — permissions, sandbox and shell as Claude Code's (wave 3A)

### Changed
- **Permission prompts offer Claude Code 2.1.339's answers.** A shell
  command offers `Yes, and don’t ask again for: <prefix> *`, which is
  written to `permissions.allow` of the project's
  `.sxh/settings.local.json` (owner decision: as Claude Code). The
  session and workspace grant answers are gone from the prompt. Other
  answers: `Yes, and switch to auto mode`, `Yes, and don't ask again for
  <host>` (WebFetch), `Yes, and don't ask again for <tool> commands in
  <cwd>`, a plain `No`. Tab turns `Yes` or `No` into the answer with a
  note. The key row reads `Tab to amend · Esc to cancel`.
- **An edit in the project's `.sxh` folder or in `~/.sxh` offers `Yes,
  and allow sxh to edit files in this project's .sxh folder for this
  session`**, as Claude Code does for its `.claude` folders. Other
  protected paths keep `Yes` and `No`.
- **The detailed view shows a refused write with its absolute path**, and
  `ctrl+x ctrl+k` stops background agents while a permission prompt is
  open.
- **MCP, WebFetch, WebSearch and Agent prompts are laid out as Claude
  Code's**; an MCP prompt shows the `About the <server> — <tool> Tool:`
  block with the tool's description.
- **`ExitPlanMode` without a plan asks `Exit plan mode?`** with `Yes, and
  switch to default (ask each time) for this session` and `No`.
- **Plan mode does not ask in a session that used bypass permissions**,
  and shows Claude Code's notice. It still denies writes.
- **`/diff` is a panel above the composer.** The composer stays usable:
  typed text goes to it, Esc returns to the panel, Esc there closes it.
- **The edit preview is shown for a file outside the working
  directories.**
- **The unknown-model warning names the assumed context window.**

### Added
- **The sandbox applies every key of Claude Code's sandbox settings**
  (PERM-17): `filesystem.denyRead`, `allowRead`, `denyWrite`, `disabled`
  and `allowManagedReadPathsOnly`; `credentials` (files hidden, variables
  unset); `network.allowAllUnixSockets`, `allowUnixSockets`,
  `allowLocalBinding`, `allowMachLookup`, `httpProxyPort`,
  `socksProxyPort`, `strictAllowlist`, `allowManagedDomainsOnly`;
  `ignoreViolations`, `enableWeakerNestedSandbox`,
  `allowNestedUserNamespaces`, `enableWeakerNetworkIsolation`,
  `allowAppleEvents`, `allowManagedExcludedCommandsOnly`. Claude Code's
  rules on which settings files may set which key apply, and
  `WebFetch(domain:…)`, `Edit(…)` and `Read(…)` rules join the sandbox's
  lists. `sandbox.status` reports the new values. Not applied: credential
  masking (a `mask` entry hides the credential as `deny` does) and
  `network.tlsTerminate`.
- **Transcript rows carry Claude Code's permission fields**:
  `permissionDecision`, `toolDenialKind`, `toolDenialBeforeRun` and the
  `rowSource: "harness"` row after a refused call.
- **Rule matching strips `stdbuf`, `command`, `builtin`, `noglob` and
  `xargs`**; the shell path check resolves relative arguments and uses
  Claude Code's read and write wordings; a whole-tool `Bash` deny also
  removes `Monitor`.
- **Auto mode**: a block made because the classifier gave no verdict
  counts once per model response and is taken back when the call gets its
  verdict; a dedicated classifier model is asked with 64 tokens and
  thinking disabled.
- Protocol: feature `permission_local_grants` (`grant_options` fields
  `settings_rules`, `add_dir`, `then_mode`, `hint`; scope `local`;
  `then_mode: "auto"`; approval `about`; session config
  `permission_bypass_started`); `assumed_context_window` on the session
  model.

## v0.1.57 — 2026-12-09 — wire, memory, tools and code review as Claude Code's (wave 3D)

### Changed
- **Requests to an Anthropic provider have Claude Code 2.1.339's shape**:
  `POST /v1/messages?beta=true`, its beta list per kind of call,
  `thinking.display` as Claude Code decides it. A beta the server refuses
  is dropped and the request is sent again. The thinking budget is
  clamped to `max(1024, min(max_tokens - 1, budget))`; `max_tokens` is no
  longer raised. Effort `auto` is the model's default, and `max` or
  `xhigh` is lowered for a model that lacks it.
- **Instruction files**: `CLAUDE_CODE_DISABLE_CLAUDE_MDS` loads none,
  `--bare` (`CLAUDE_CODE_SIMPLE`) loads none and turns auto memory off,
  `CLAUDE_CODE_DISABLE_AUTO_MEMORY` turns auto memory off (0 forces it
  on); each has its `SXH_` name. `@import` tokens are read by Claude
  Code's rules, a path-scoped rule has Claude Code's glob budget, and the
  cap of an on-demand file follows the context window.
- **Memory files**: a memory file written with Write or Edit gets Claude
  Code's frontmatter stamp (`node_type`, `originSessionId`, `modified`).
  A `MEMORY.md` near or over 200 lines or 25,000 bytes brings Claude
  Code's size notice. Reading a memory file older than a day leads with
  `This memory is N days old. …`. The transcript counts file tools in the
  memory folders as memory activity (`Recalled 2 memories`, `Wrote 1
  memory`).
- **Memory recall** (`SXH_MEMORY_RECALL=1`, off by default as in Claude
  Code, which switches it on from its server): a small request picks up
  to five memory files for each prompt, and `MEMORY.md` is then no longer
  loaded.
- **Edit** finds `old_string` when the file has curly quotes or the model
  wrote `\uXXXX` escapes, and keeps the file's quote style.
- **Grep** has its own time limit (20 s, 60 s under WSL,
  `CLAUDE_CODE_GLOB_TIMEOUT_SECONDS`) and Claude Code's timeout message.
- **CronCreate**: a job lasts for the session unless `durable: true`
  (`Session-only (not kept across a restart, dies when sxh-daemon
  exits)`); CronList marks `[session-only]` jobs. **A cron job created
  without `durable` no longer survives a daemon restart.**
- **ExitWorktree** refuses `remove`, even with `discard_changes`, while
  another session with a client attached or a turn running works in the
  worktree.
- **ToolSearch**: the tools it loaded stay loaded after a compaction; the
  next request still asks the model to load a schema again before a call.
  A call to a deferred tool that is not loaded now runs when its input
  fits the tool's schema; otherwise the result is the validation error
  with Claude Code's `Load the tool first` text.
- **/code-review** reads `--include-nits` and `--include-pre-existing`
  (Claude Code 2.1.339) and keeps them out of the review target.
### Fixed
- **Model aliases work in every request.** A session whose model is an
  alias ("sonnet", for example from a main-thread agent's `model:` or
  the settings) sent the alias itself to the provider in compaction,
  `/btw` and summaries ("not_found_error: model: sonnet"). As in Claude
  Code, the alias stays in the settings and every request names the
  model id: the provider's own alias, else on an anthropic provider
  `ANTHROPIC_DEFAULT_<ALIAS>_MODEL` or Claude Code's alias table.
- **Ctrl+B right after a Bash call starts moves it to the background.**
  A request that came before the command's process existed was refused;
  the daemon now waits up to 3 s for it.
- **MEMORY.md byte cap is 25,000** as in Claude Code (was 25,600).

### Changed
- **Session-only scheduled jobs end when the daemon restarts.** A
  CronCreate job without `durable: true` is session-only, as in Claude
  Code (where it ends when Claude exits); before, every job survived a
  restart.

## v0.1.56 — 2026-12-09 — error causes shown; ConfigChange veto race

### Fixed
- **An internal error shows its cause.** A request that failed inside
  the daemon showed only "internal error" (for example `/btw`'s "Side
  question failed: internal error"); the TUI now adds the cause the
  daemon sends ("internal error: <cause>").
- **A ConfigChange hook that refuses an outside edit keeps the old
  settings at once.** The session went on reading the refused file while
  the hook ran, and a read in that window could make the refused values
  stick; the prior settings now hold from the moment the edit is seen
  until the hooks accept it.

## v0.1.55 — 2026-12-09 — agents and their rendering as Claude Code's (wave 2D)

### Changed
- **Subagent limits are Claude Code's**: three levels of nesting, 20
  running agents per session tree (`CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH`,
  `CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS` and their `SXH_` names), a shell
  command backgrounded at its timeout (not `sleep`), a 5 GB output kill.
  Subagents have no AskUserQuestion.
- **Agent memory lives in the project**, as Claude Code's:
  `.claude/agent-memory/<agent>/` and `.claude/agent-memory-local/<agent>/`.
  Existing memory under `~/.sxh/projects/<slug>/agent-memory` is moved.
- **Agent definitions read Claude Code's frontmatter keys**: `maxTurns`,
  `autoCompactWindow`, `skills`, `mcpServers`, `hooks`, `initialPrompt`,
  `omitClaudeMd`, `isolation`, `color`; managed agents; nested folders.
- **Agent colours, the spawn block and the activity text are Claude
  Code's**: per-theme colour values, `● Running N agents…` collapsing to
  `● N background agents launched (↓ to manage)`, `Searching for 2
  patterns, reading 3 files…`.
- **`⎿ Loaded <path>`** shows under the tool call that loaded a nested
  instruction file or a path-scoped rule.
- **The `/tasks` dialog and the agent detail are Claude Code 2.1.339's**
  (captured live). Rows read `running · <model>` or `stopped · <type> ·
  started 3m ago`. The detail shows `type · elapsed · tokens · N tools ·
  model`, a `Progress` list of the last five calls (`› Bash(make test)`),
  two lines of the prompt, and Claude Code's key hints. **Enter and Space
  now close the detail**; they no longer open the agent's view (use the
  agent panel for that). `/tasks` opens the detail directly when one agent
  is the only task.
- **Commands typed in an agent's view follow Claude Code**: `/btw`,
  `/back`, skills and custom commands act on the agent; `/model` and
  `/fast` answer `/model changes the main conversation's model, not this
  agent's`; `/compact`, `/clear` and `/rewind` ask first (`/compact acts
  on the main conversation, not this agent`); **every other built-in
  command now leaves the view and runs on the main conversation**.
- **An agent's view opens with `› From main`** above its prompt.
- **A waiting agent is announced to the main model**: when a background
  agent stops while a shell of its own still runs, the parent gets `Agent
  "<description>" is waiting on its own background work` with the interim
  result; the transcript shows the row with the elapsed time.
- **Fork rules are Claude Code's**: a fork cannot fork again or run
  remotely; `CLAUDE_CODE_FORK_SUBAGENT=0` (`SXH_FORK_SUBAGENT`,
  `agents.disable_fork`) takes `fork` out of the Agent tool and brings
  `run_in_background` back in interactive sessions. `/subtask` is never
  refused by the limit of running agents.
- **`sxh -w --tmux` follows Claude Code**: the tmux session is named
  `<repo>_<branch>` (was `sxh-<id>`), inside tmux it is a session you are
  switched to (was a new window), a worktree name is made up when none is
  given (`swift-fox-1a2b`), and the start fails early with Claude Code's
  messages when tmux is missing or the folder is not trusted. The client
  shows `tmux session: <name> · detach with C-b d`.
- **ExitWorktree also leaves a worktree the session was started in
  (`-w`)**, kills its tmux session on `remove` and names it on `keep`.
  EnterWorktree and ExitWorktree refuse a subagent isolated in its own
  worktree, with Claude Code's texts.
- **`↓ N tokens` counts a foreground agent's output** (`-p`, or fork mode
  off).

### Added
- The branch of an agent isolated in a worktree shows beside it (spawn
  row, Agent row, tasks detail).
- **Stopping an agent whose worktree holds work asks first** (`Stop this
  agent?`, an sxh addition): the worktree is kept, and the dialog says how
  many files and commits it holds.
- Stale agent worktrees are swept after `cleanupPeriodDays`, never when
  they hold work; `worktree.baseRef` applies to agent worktrees.
- Protocol: `agent.worktree`; `subagent.started` `worktree_path` and
  `worktree_branch`; `subagent.progress` `tool_use` and `output_tokens`;
  `session.update` `merge_metadata`. Features `agent_worktree`,
  `subagent_tool_use`, `session_merge_metadata`.

### Fixed
- **Esc stops a `!` command typed a moment earlier.** A cancel that
  reached the daemon before the command had started was dropped, so the
  command ran on; the daemon now keeps it and stops the command as soon
  as it starts.

## v0.1.54 — 2026-12-09 — input as Claude Code's (wave 2B)

### Added
- **Image paste.** Ctrl+V puts the clipboard's image in the prompt as an
  `[Image #N]` chip (wl-paste on Wayland, xclip on X11, the system
  clipboard on macOS and WSL); pasting the path of an image file does
  the same. The images go to the model with the prompt. Protocol:
  `turn.submit` image blocks and `input.image.upload` (feature
  `image_input`).
- **`@` mentions attach their content.** The files, folders and MCP
  resources a prompt names with `@` are read into the turn the way
  Claude Code attaches them (feature `mention_attachments`); a file is
  attached only when reading it needs no permission prompt.
- **Several skills in one message.** `/a /b /c text` expands the first
  command and up to five more, each with `text` as its arguments
  (feature `command_stack`).
- **Thinking and effort controls**: Alt+T thinking dialog, the thinking
  environment variables (`MAX_THINKING_TOKENS`,
  `CLAUDE_CODE_EFFORT_LEVEL` and their `SXH_` names), effort keys
  (Shift+Up / Shift+Down), the effort notice, `thinking with <level>
  effort` in the activity row, the confirmation before a change that
  loses the prompt cache, Ultracode (`/effort ultracode`, Tab in the
  slider, Alt+W), Ctrl+Enter to send now.
- A draft over 10,000 characters shows `[...Truncated text #N +L
  lines...]` for its middle; the prompt is sent whole.
- An empty prompt at session start shows `Try "<example>"`.

### Changed
- **Prompt suggestions are off by default**, as in Claude Code; turn
  them on with `promptSuggestionEnabled` or
  `CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION=1`. They are skipped early in a
  conversation, with a cold cache and after 8 unattended turns.
- **Amended approvals are checked again**: a command edited in the
  permission dialog is validated and evaluated against the deny rules
  before it runs (feature `permission_amend`); the editor has a caret.
- The `@` menu opens with no row selected; Tab takes the first row.

### Fixed
- **A `/config` change is no longer lost when Esc follows quickly.** The
  Config tab applies a toggled or chosen value during the key itself, so
  a key typed right after it (Esc closing the panel) cannot overtake the
  change and its "Set … to …" summary line.

## v0.1.53 — 2026-12-09 — usage and sessions as Claude Code's

### Added — usage and sessions as Claude Code's (wave 2, group C)
- **Prompt-cache state.** The daemon follows each conversation's prompt
  cache (hits, misses with their likely cause, expected rebuilds, warm
  or cold, lifetime) and reports it as `prompt_cache` in `usage.recorded`
  and `session.usage`. `/usage` shows Claude Code's `Prompt cache (main):`
  line and the status line command receives `prompt_cache`.
- **Provider rate limits.** The rate-limit headers of the providers'
  responses become `rate_limits` windows: a `Limits` block in `/usage`, a
  warning notice in the footer, `rate_limits` for the status line
  command. Nothing is asked of the provider for it.
- **What's contributing to your usage?** `/usage` attributes the last 24
  hours and 7 days to behaviours, skills, subagents, plugins, MCP servers
  and scheduled prompts, with Claude Code's recommendations;
  `runtime.usage {attribution: true}` also returns the text form
  (`Approximate · sessions on this machine only · shares overlap`). The
  figures come from this machine's records only.
- **`Resume this conversation?`** Resuming a long conversation (100,000
  tokens or more) whose cache went cold asks first, with Claude Code's
  dialog, and offers `Start a new conversation`.
- **MCP output limit.** An MCP tool result over `MAX_MCP_OUTPUT_TOKENS`
  (25,000) is saved to a file the model is told to read in parts, as
  Claude Code does; results above 10,000 tokens show `Large MCP response
  (~N tokens) · can fill context quickly`.
- **`/context` categories are Claude Code's**: MCP tools, MCP server
  instructions, deferred tools, Custom agents and Skills beside System
  prompt, System tools, Memory files and Messages, with their detail
  sections in `/context all`.
- **`/metrics`** serves `sxh_tokens_total`, `sxh_cost_usd_total` and
  `sxh_model_requests_total` by model, provider and session kind.

### Changed
- The context warning in the footer is read again after a compaction.

## v0.1.52 — 2026-12-09 — hooks as Claude Code's

### Added
- **Hooks as Claude Code 2.1.337's.** Hook handlers of type `http`,
  `prompt`, `agent` and `mcp_tool` besides `command`; `async` and
  `asyncRewake` (a background hook that exits with code 2 wakes the
  session), `onFailure: "block"`, `if`, `once`, `args` (exec form) and
  `shell`. Matching hooks of one event run in parallel and identical
  ones run once. http hooks follow Claude Code's trust model, with the
  managed `allowedHttpHookUrls` and `httpHookAllowedEnvVars`. Skills and
  agent definitions may declare `hooks:` in their frontmatter.
- **Hook answers**: `PreToolUse` `permissionDecision`
  allow / deny / ask / defer and `updatedInput`; `PermissionRequest`
  `updatedInput`, `updatedPermissions` and `interrupt`; `PostToolUse`
  `updatedToolOutput`; `sessionTitle`, `reloadSkills`,
  `initialUserMessage`; a `PreCompact` hook's stdout joins the summary
  instructions; `terminalSequence` (OSC 0/1/2/9/99/777 and BEL only).
- **Hook inputs**: `prompt_id`, `permission_mode`, `effort`,
  `scratchpad_dir`, the tools' own result objects in `tool_response`
  (AskUserQuestion's `{questions, answers}` included),
  `permission_suggestions`; `Stop` gets `background_tasks` and
  `session_crons`, a resumed `SessionStart` the seconds since the last
  response, the context tokens and whether the prompt cache likely
  expired. Command hooks get `CLAUDE_EFFORT`.
- **Hooks show in the transcript** the way Claude Code shows them:
  `PostToolUse:Bash hook error` with `Failed with non-blocking status
  code: …`, `… hook returned blocking error`, `<hook> says: …` for a
  `systemMessage`, `… hook stopped Claude`, and `Ran N stop hooks` with
  the errors of the turn's Stop hooks. The `~/.sxh/projects` transcript
  writes Claude Code's hook attachments and its `stop_hook_summary` row.
- **Notification hooks** for a question or plan dialog nobody answers
  (`permission_prompt`), an idle session (`idle_prompt`), an MCP
  elicitation dialog (`elicitation_dialog`), and background agents
  (`agent_needs_input`, `agent_completed`). `PermissionRequest` hooks run
  for `AskUserQuestion` and `ExitPlanMode` and may answer them.

### Changed
- Settings files are read leniently, as Claude Code reads them: an
  unknown hook event or a handler that does not fit is dropped with a
  warning and the rest of the file loads (before, the whole file failed).
- A `Stop` hook that answers `continue: false` ends the turn; it no
  longer continues the session with `Stop hook feedback`.
- A `ConfigChange` hook can refuse a settings file edited outside sxh:
  the session keeps its settings.
- The permission and idle notifications read `Claude needs your
  permission` and `Claude is waiting for your input` (Claude Code's
  texts, owner decision 2026-12-09).
- Hook commands no longer inherit `OTEL_*` variables or an effort
  variable from the daemon's environment.

### Fixed
- An `asyncRewake` hook that exited with code 2 never woke the session.

## v0.1.51 — 2026-12-09 — slash commands as Claude Code's

### Changed
- **The `/` menu is Claude Code 2.1.337's.** It opens right above the
  prompt (not below the footer), shows five rows with no "more" line, and
  every description may wrap to a second line. Commands are ranked as
  Claude Code ranks them (fuzzy match on names, parts and aliases, then
  description words), listed in its order when nothing is typed, and an
  alias match reads `/exit (quit)`. Commands this daemon cannot run are
  no longer listed.
- **Descriptions, argument hints and aliases are Claude Code's.** `/model`
  names the current model (`Switch model (currently gpt-6-luna)`),
  `/effort`'s hint lists the model's levels, `/rename` gains the alias
  `/name`, `/plugin` `/marketplace`.
- **Custom command labels are Claude Code's**: `(user)`, `(project)`,
  `(project, gitignored)`, `(managed)`, `(plugin) description`; MCP
  prompts and bundled skills carry no label.
- **Commands that run at once while a turn runs** follow Claude Code's
  fullscreen renderer: `/config`, `/add-dir`, `/theme`, `/diff` always,
  `/help` without arguments.
- The audit of every command is in
  `docs/cc-parity/commands-audit.md`.
- **Skill and command names follow Claude Code's precedence**: a user
  skill beats a project skill, any skill beats a command file, and your
  own skill or command replaces a bundled skill (the artifact companions
  included) or a built-in command of its name (its aliases still reach
  the built-in). Before, project files won over user files, a command
  over a skill, and a bundled skill over yours.
- **`/sandbox` writes `.sxh/settings.local.json`**, as Claude Code writes
  `.claude/settings.local.json`, and a session reads its sandbox from its
  project and local settings too (Claude Code's precedence; lists add up;
  under the strict sandbox only trusted scopes' exclusions count).
  Sessions with different allowed domains get their own proxy.
- **The loops pane is gone** (Claude Code has none).
- `--forward-subagent-text` waits for the subagents it forwards, which now
  run in the background, before writing the result.
- **Every command behaves as Claude Code's**: outputs, records under
  `❯ /cmd`, dialogs and errors (worktree-agent-cmd-a..f). Highlights:
  `/model help|list|default`, `/effort` slider and texts, `/config
  key=value` parsing, `/status`/`/usage`/`/stats` as the Settings tabs,
  `/context` recorded inline (the model reads its markdown), `/copy`
  picker, `/fork` and `/btw f` forks, `/goal` panel, `/list-agents` as a
  record, `/add-dir` and `/cd` trust prompts, `/rename` generated names,
  `/rewind` actions, `/resume` matching, `/diff` panel, `/plan open`,
  `/release-notes` picker, `/keybindings` template, `/terminal-setup`
  installers, `/feedback` bundle, `/memory`, `/permissions`, `/hooks`,
  `/plugin` tabs and subcommands, `/skills` toggles, `/help <command>`.
  `/statusline` and `/init` are prompt commands; `/agents` prints Claude
  Code's removal note; `/vim` (hidden) points to Editor mode in `/config`.

### Added
- **Claude Code's commands sxh lacked**: `/autocompact`, `/background`
  (`/bg`), `/recap`, `/tui`, `/sandbox`, `/scroll-speed`, `/subtask`,
  `/ide`, `/powerup`, `/insights`, `/team-onboarding`, and
  `/radio`/`/stickers` (hidden, "isn't running").
- **Claude Code's bundled skills**: `/batch`, `/debug`, `/simplify`,
  `/doctor` (`/checkup`), `/fewer-permission-prompts`, `/update-config`,
  `/verify`, `/run`, `/run-skill-generator`, `/dataviz`, `/loop`
  (`/proactive`), served by sxh-daemon; they replace the TUI's local
  `/doctor` and `/loop`. `disableBundledSkills` turns them off (but
  `/doctor`).
- **Merged with v0.1.48**: one `/simplify` (the bundled skill, its prompt
  from `internal/codereview`, golden-tested against Claude Code 2.1.337;
  its 4-agent or single-pass text follows the session's `Agent` tool),
  one `/security-review` (v0.1.48's run-built bundled skill; the TUI's
  `commands.builtin_prompt` entry is gone), shown once in the `/` menu;
  a rendered command's `allowed_tools` (`/security-review`'s git
  commands, a custom command's frontmatter, `/team-onboarding`'s) hold
  while its turn runs (`command_allowed_tools`); a bundled skill's notice
  (`/doctor`, `/code-review`) shows under the command line; typing an
  alias (`/checkup`, `/review`) runs the command under its name.
- Daemon: `agent.fork`, `plugin.uninstall`, `sandbox.update`,
  `session.generate_name`, `session.update {unique}`,
  `session.record_local_command {display: "displayOnly", meta}`,
  features documented in `docs/protocol/`.

## v0.1.50 — 2026-12-09 — parity measured (docs)

- Every requirement and knowledge-base fact re-checked against the code: requirements 89.1 % done or n.a. (838/940), knowledge facts 68.9 % matching or approved deviation.
- `docs/cc-parity/diff-2.1.337-2.1.339.md`: Claude Code 2.1.339 compared with 2.1.337 (every text sxh copies is unchanged).
- `docs/cc-parity/remaining.md`: the single list of what remains, the wave 2–3 groups and the owner decisions of 2026-12-08/09.

## v0.1.49 — 2026-12-08 — parity fixes from the knowledge base

### Changed
- **Subagents run in the background as in Claude Code 2.1.337**: always in an
  interactive session; under `-p` the main session's unless
  `run_in_background: false`, a nested subagent's only with
  `run_in_background: true`; `background: true` in an agent's frontmatter
  forces the background, `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS` the
  foreground. Forked skills keep their own mode.
- **Glob and Grep are opt-in** on every provider (`--tools` or
  `--allowedTools` naming them), Monitor is deferred behind ToolSearch.
- **Deferred tools in Claude Code's wire shape** on Anthropic endpoints:
  `DeferredToolPlaceholder` before the last tool, ToolSearch results as
  `tool_reference` blocks, loaded tools with `defer_loading`, the
  `advanced-tool-use-2025-11-20` beta; the system prompt keeps its global
  cache scope (CACHE-18). A gateway that refuses the shape gets one retry in
  sxh's own shape, kept for the provider.
- **Root and bypass permissions**: refused with Claude Code's text and exit
  code 1 unless `IS_SANDBOX=1`, `CLAUDE_CODE_BUBBLEWRAP` or
  `daemon.permissions.allowBypass`.
- **Stream idle timeout** floored at 5 minutes and no longer capped.
- **Hooks**: all 35 events of Claude Code 2.1.337 (new: PostToolUseFailure,
  PostToolBatch, PermissionDenied, StopFailure, Interrupt,
  UserPromptExpansion, PreSkillShellCommand, PreModelSwitch,
  PostModelSwitch, Elicitation, ElicitationResult, WorktreeCreate,
  WorktreeRemove, CwdChanged, FileChanged, DirectoryAdded, MessageDisplay;
  TaskCreated, TaskCompleted and TeammateIdle are accepted) with Claude
  Code's matcher rules (name lists, regular expressions), payloads and
  answers; `CLAUDE_ENV_FILE` for Setup, CwdChanged and FileChanged too;
  default hook timeout 10 minutes (Interrupt and PreModelSwitch: 30 s).
  FileChanged watches through the system's file notifications
  (fsnotify) with chokidar's semantics (initial state ignored, writes
  reported once settled for 500 ms, directories with their tree), and
  polls only when notifications fail. New durable event
  `hook.message_display`. A `PreModelSwitch` hook that
  answers `ask` gets Claude Code's "Switch model?" confirmation in the
  model picker (`session.configure {confirm_model_switch}`, feature
  `model_switch_confirm`).
- **AGENTS.md as cc-plugin-agents-md loads it**: by default only in a
  project without CLAUDE.md (`claude-md-or-agents-md`); the plugin option
  `instructionFiles` (in `pluginConfigs["cc-plugin-agents-md@builtin"]`,
  legacy `projectInstructions`) selects `claude-md-and-agents-md`,
  `claude-md` or `managed-only`; `.claude/AGENTS.md` is read too; a
  directory's AGENTS.md goes after its CLAUDE files.
- **Spinner**: Claude Code's 2.0 s cosine-eased loop; under reduced motion
  the breathing `●`.
- **Footer** of the detailed transcript: "v to open in <editor>" and the `v`
  key.
- **Hook matchers read as Claude Code reads them (behaviour change)**: a
  matcher of letters, digits, `_` and `|` (for most events also `,`) is a
  list of exact names; anything else is a regular expression searched in
  the subject. sxh no longer reads a matcher as `|`-separated globs:
  `mcp__*` still selects every MCP tool (as a regular expression), but
  `mcp__db__*` now means `mcp__db_` followed by any `_`, `write_* | git_*`
  no longer matches `git_commit`, and an invalid expression matches
  nothing. Rewrite such matchers as regular expressions
  (`mcp__db__.*`, `^(write|git)_`).
- **Agents hub**: Ctrl+X "remove", `✢` for /loop sessions; the queue
  selection hints are gone, as in Claude Code.

### Added
- **Auto-dream** (setting `autoDreamEnabled`, off by default): Claude Code's
  background memory consolidation, 24 hours and 5 sessions after the last
  one, in a background fork limited to the memory directory; the session
  then shows "Improved N memories". As in Claude Code, a permission rule
  that refuses memory writes (or asks for each) skips it and the session
  is told once ("Claude isn't saving memories to … in the background").

## v0.1.48 — 2026-12-08 — task tools, user memory, ReportFindings, /code-review, /simplify, /security-review

### Added
- **Claude Code's task list in place of TodoWrite** (owner decision
  2026-12-08): `TaskCreate`, `TaskGet`, `TaskList` and `TaskUpdate` with
  Claude Code 2.1.337's definitions, results, errors, validation steering
  and input repairs (TOOL-94). Tasks are files as in Claude Code:
  `~/.sxh/tasks/<list id>/<id>.json`, `.lock`, `.highwatermark`; the list
  is the main session's (a foreground agent shares it) or
  `CLAUDE_CODE_TASK_LIST_ID` (TOOL-95).
- Claude Code's gates: the task tools are offered when `tools.opt_in`
  names one of them (or `TodoWrite`), in a background session, to older
  Claude models, or with `CLAUDE_CODE_ENABLE_TODO_TOOLS`;
  `CLAUDE_CODE_ENABLE_TASKS=false` offers `TodoWrite` with Claude Code's
  text instead; background agents get neither. `session.tasks`, event
  `tasks.updated`, feature `tasks`; a shown list whose tasks are all
  completed is emptied after 5 s (TOOL-96).
- The task panel: under the spinner and on its own when idle, Claude
  Code's glyphs, blocked marks, row limit and overflow line; the spinner
  shows the task in progress; ctrl+t hides it and the row under the
  spinner names the next task; the task tool calls draw nothing outside
  the detailed view (TOOL-97).
- Hooks `TaskCreated` and `TaskCompleted` (TOOL-98); Claude Code's task
  reminder after 10 responses without the tools,
  `CLAUDE_CODE_TODO_REMINDER_MODE=off` (TOOL-99).
- `SXH_` aliases: `SXH_ENABLE_TODO_TOOLS`, `SXH_ENABLE_TASKS`,
  `SXH_TASK_LIST_ID`, `SXH_TODO_REMINDER_MODE`.
- **ReportFindings** (owner decision 2026-12-08): Claude Code 2.1.337's tool
  with its description, schema and validation errors, in every main
  session (never a subagent's), read-only; the TUI draws its code review
  card (findings by file, verdict, line, severity, category, ctrl+o for the
  failure scenario) (TOOL-100, TOOL-106).
- **/code-review** (alias **/review**) and **/simplify** are bundled skills,
  as in Claude Code: Claude Code's prompts for every model family, level
  and flag, the level and `--max-findings` kept in `~/.sxh.json` and reused
  with Claude Code's notice under the command line, a forked background
  review named `@code-review`, `@code-review-2`, …, or the ReportFindings
  call in the conversation with `SXH_REPORT_FINDINGS`
  (`CLAUDE_CODE_REPORT_FINDINGS`); REVIEW.md from the default branch is
  followed as Claude Code does. Feature `bundled_skills` (TOOL-101 to
  TOOL-105, TOOL-107, TOOL-108).
- **/security-review**, Claude Code 2.1.337's built-in command (owner
  decision 2026-12-08): its description and prompt, unedited; it runs in
  the conversation, its `git status`, `git diff` and `git log` against
  `origin/HEAD` run first, allowed by the command's allowed-tools as in
  Claude Code, and the prompt ends with its reply rule; outside a git
  repository the model is told what to tell the user. The model may run it
  with the Skill tool (TOOL-111).
- The Skill tool is in every session, as in Claude Code (the bundled
  skills are always there); the `/` menu labels a row found through an
  alias (`/code-review (review)`, `/clear (reset)`).

### Changed
- **User memory is shown to the model** (owner decision 2026-12-08, over
  D12): `~/.sxh/CLAUDE.md` is loaded as the user's instructions with
  Claude Code's label, and the user memory index comes before the
  project's, labelled as auto-memory (MEM-19).
- `TodoWrite` takes Claude Code's description and schema and no longer
  limits the list to one task in progress; its result is Claude Code's.
  Its input is checked as Claude Code's (owner decision 2026-12-08):
  `content`, `status` and `activeForm` are required (no `active_form`, no
  default), other item keys are dropped, and errors are Claude Code's
  InputValidationError texts (TOOL-110).
- `todoFeatureEnabled: false` hides the task panel only; the model keeps
  its tools (owner decision 2026-12-08, CONF-94).
- `homestore` no longer mirrors the todo list into `tasks/`: that
  directory is the task store.

## v0.1.47 — 2026-12-08 — output limit and recovery (fixes empty subagent reports)

### Fixed
- **Every model call states its output limit, per model, on every provider.** The fixed 4,096 (anthropic) and the endpoint's default (openai, 4,096 on gateways of Claude models) cut long answers, thinking and large tool calls. The limit is now Claude Code 2.1.337's: its per-model table for Claude models (also through a gateway), the catalog's `max_output` for other models, else 32,000 (OUT-01, OUT-04).
- **`SXH_MAX_OUTPUT_TOKENS` / `CLAUDE_CODE_MAX_OUTPUT_TOKENS`** set the limit, capped at the model's maximum (OUT-02).
- **A response cut at the limit is continued, not dropped.** Its text is kept, its tool calls never run (no more Write with `{}` and "path is required"), and Claude Code's continuation follows, at most 3 times in a row (OUT-06):
  - the resume text in a main conversation;
  - "give the whole answer again, more briefly" (then "at most half the length") for a subagent cut in its answer (OUT-08);
  - "reasoning was not kept" for a response cut while still thinking, which ended turns silently (OUT-13).
- **Continuations spent: the turn ends with Claude Code's error**, "API Error: Claude's response exceeded the N output token maximum. …", which is also the subagent's `<result>` (OUT-09). A subagent no longer completes with an empty report.
- **A turn's result is its last assistant text** when the last response has none (OUT-11).
- **A refused limit is lowered**: a 400 stating the model's maximum is sent again once with it, remembered per model (OUT-03, OUT-10).
- **openai `maxTokensField`**: `max_completion_tokens` for OpenAI's reasoning models on api.openai.com and Azure, `max_tokens` elsewhere, and a fallback when the endpoint refuses the field (OUT-05).
- **Tool input is checked against the tool's schema** with Claude Code's InputValidationError texts ("Write failed due to the following issue:\nThe required parameter `file_path` is missing"); arguments that are no JSON never run (OUT-12).
- **Compaction and side calls** (titles, /btw, WebFetch, brief advisor) take the model's default limit, as Claude Code; a compaction summary cut at the limit is continued or the compaction fails, never kept cut (OUT-14).

| Call site | Old limit | Claude Code 2.1.337 | New limit |
|---|---|---|---|
| Main and subagent turns (agent loop) | 4,096 (anthropic), endpoint default (openai) | model default (getMaxOutputTokens) | model default / env, recovery |
| Compaction and precompute (`summary_max_tokens` 0) | 4,096 / endpoint default | model default (querySource compact, no override) | model default / env, recovery |
| /btw side question | 4,096 / endpoint default | model default | model default |
| Session title, session name | 4,096 / endpoint default | model default (generate_session_title, no override) | model default |
| WebFetch summarizer | 4,096 | model default (web_fetch_apply, no override) | model default |
| Brief advisor | 4,096 | model default | model default |
| Auto mode critique | 4,096 | 4,096 (auto_mode_critique) | 4,096 |
| Auto mode classifier | 2,112 / 10,240 | 2,112 / 10,240 | unchanged |
| Goal evaluator | 512 | — (sxh's own) | unchanged |
## v0.1.47 — 2026-12-08 — PushNotification, artifacts, DesignSync

### Added
- **PushNotification** (Claude Code 2.1.337's tool, deferred): a desktop
  notification through the attached terminal and a push to ntfy or a
  webhook from the new `pushNotifications` setting; Claude Code's
  presence check (terminal focus, or a key in the last 60 s) from the new
  `session.presence`. `/config` gains "Push when actions required" and
  "Push when Claude decides"; the first pushes a permission prompt or a
  question left waiting (PUSH-01 to PUSH-05).
- **Artifact**: Claude Code's tool publishing to sxh's own page store:
  pages served by the daemon's HTTP server at `/artifact/<id>/`
  (unguessable ids, Claude Code's skeleton and sandboxing CSP) or copied
  to `artifacts.publishDir` for a static host at `artifacts.baseUrl`;
  read, edits, supporting files, comments, the page database (`_db/`).
  `/config` "Artifacts", `/artifacts`, and `page.*` methods
  (ART-01 to ART-12).
- **DesignSync**: Claude Code's tool on a local design store
  (`designSync` setting): the same methods, plans, reserved paths and
  limits; `design.project.list` (DSYNC-01 to DSYNC-06).
- **Bundled skills**: Claude Code's `artifact-design` and
  `artifact-diagramming` (with Artifact) and `/design-sync` with its
  converter (with DesignSync), adapted to sxh's backends;
  `disableBundledSkills` and `CLAUDE_CODE_DISABLE_BUNDLED_SKILLS` remove
  them (ART-13, DSYNC-07, BUNDLED-01).
- ctrl+] opens this session's most recent artifact (ART-14); DesignSync
  rows are titled "Design: <summary>" (DSYNC-06).
- Artifact follows Claude Code's gate: on by default once sxh can serve
  a page; `enableArtifact: false` in any settings scope turns it off.
- Tools can declare per-call effects (`tools.CallEffecter`): an
  Artifact database write or a DesignSync plan asks; reads do not.
## v0.1.47 — 2026-12-08 — Workflow tool (WF)

### Added
- **Turn input in several text blocks** (feature `input_blocks`).
  `turn.submit {input}` also takes an array of text blocks (strings or
  `{type: "text", text}`); a string still works. The model gets one user
  message with one text block each. Workflow agents now get the relayed
  user request and the computed task as two blocks, as in Claude Code.
- **The `Workflow` tool** (alias `RunWorkflow`; WF-01..WF-10). This is
  Claude Code 2.1.337's dynamic workflow:
  - **Scripts.** The model writes a script that orchestrates subagents
    (`agent`, `parallel`, `pipeline`, `phase`, `log`, `args`,
    `workflow()`, `budget`, schema structured output). The script runs
    in the background as task `w…`. Description, schema, validation
    errors, result text and `<task-notification>` are Claude Code's
    texts.
  - **Agents.** Each `agent()` is a subagent session. It uses Claude
    Code's workflow-subagent prompts and harness frames, and has no
    SendUserMessage, Agent or Workflow tools.
  - **Resume.** `{scriptPath, resumeFromRunId}` replays a run's
    finished agents from `journal.jsonl`, keyed as Claude Code keys
    them.
  - **Stopping.** `TaskStop` stops a run.
  - **Engine.** goja, a pure-Go ECMAScript engine (new dependency).
- **Named workflows** (WF-11):
  - saved `.js` workflows in `.sxh/workflows/`, `.claude/workflows/` and
    `~/.sxh/workflows/`;
  - the built-in `deep-research`, run as `/deep-research`.

  Every named workflow is a slash command.
- **The bundled `workflow-authoring` skill and ultracode** (WF-12):
  - the `ultracode` keyword reminder;
  - the `ultracode` setting's notices;
  - the workflow-size change notice.

  The settings `enableWorkflows`, `disableWorkflows`,
  `workflowSizeGuideline`, `workflowKeywordTriggerEnabled` and
  `ultracode` are applied.
- **TUI** (WF-13..WF-15):
  - **The Workflow row.** It reads `Running in background · /workflows
    to monitor and save`, then `✔ Completed in … · N agents · N
    tokens`.
  - **`/workflows`.** It lists the runs. For a run, it shows its phases
    and agents, side by side when the terminal is at least 64 columns
    wide, and each agent's card. `x` stops the selected agent or the
    run, `r` restarts an agent, `p` pauses or resumes the run, `f`
    filters the agents by state, `s` saves the script and space closes.
  - **The permission prompt.** It is titled `Run a dynamic workflow?`.
- **Protocol.** The methods `workflow.list/get/stop/save/named`, the
  events `workflow.started`, `workflow.progress` and `workflow.ended`,
  and the feature `workflows` ([protocol/workflows.md](docs/protocol/workflows.md)).
  With the feature `workflow_controls`: `workflow.pause`,
  `workflow.resume`, `workflow.agent.skip` and `workflow.agent.retry`.

## v0.1.46 — 2026-12-08 — output limit stopgap

### Fixed
- **Anthropic replies were capped at 4,096 output tokens.** No turn sets a limit, so the adapter's 4,096 default applied, thinking included. Long answers, large tool calls and long thinking were cut and dropped. The owner saw:
  - empty subagent reports;
  - Write failing with "path is required";
  - turns ending silently while thinking.
- **The default is now 32,000, Claude Code's default.** Per-model limits and Claude Code's output-limit recovery follow (`worktree-agent-outlimit`).

## v0.1.45 — 2026-12-08 — remote approvals, no small models

### Added
- **Remote approvals**: a remote agent's permission prompts appear in the
  local session as the subagent's prompts, and the local answer goes back
  to the remote daemon, as Claude Code relays a cloud session's prompts.
  Relayed prompts are decided in the parent's mode (acceptEdits and
  bypassPermissions ask), offer "Yes" once only and run no
  PermissionRequest hook. Escalated prompts (user ask rules, protected
  paths, paths outside the working directories), questions, MCP, Skill
  and plan mode tools stay on the remote daemon. A task is reported
  blocked only when nobody here can answer (REMOTE-15..18).
  `permission.requested` carries `escalated`; the local daemon attaches
  to the remote session as `approver` (remote token role `approver`).
  Feature `remote_approvals`.
- **`CLAUDE_CODE_SUBAGENT_NO_SMALL_MODELS`** (`SXH_SUBAGENT_NO_SMALL_MODELS`,
  `agents.subagent_no_small_models`): no subagent runs on a sonnet or
  haiku model; the provider's opus, else the parent's model, replaces it,
  else the subagent is not started with Claude Code's text. On every
  provider (Claude Code: host-managed providers only; owner decision)
  (AGENT-34). Feature `subagent_no_small_models`.

## v0.1.44 — 2026-12-08 — Agent model and remote isolation

### Changed
- **Agent `model`** is Claude Code 2.1.337's enum (`sonnet`, `opus`,
  `haiku`, `fable`) and description; the Agent tool's schema is Claude
  Code's, unedited (`model` and `isolation` restored). Precedence as Claude
  Code: the call, the agent definition, `agents.subagent_model`
  (`SXH_SUBAGENT_MODEL` / `CLAUDE_CODE_SUBAGENT_MODEL`), the parent. An
  alias maps onto the session's provider: the provider's own
  `models[].aliases`, then on anthropic `ANTHROPIC_DEFAULT_<ALIAS>_MODEL`
  or Claude Code's table, else the parent's model (AGENT-30..33).

### Added
- **`isolation: "remote"`** runs the agent on a remote sxh daemon
  configured in `daemon.remotes` (`url`, `tokenEnv` or `tokenHelper`,
  `workspace`, `gitRemote`, `default`, `blockedAfter`, `lostAfter`). The
  parent's state, uncommitted files included, is pushed to a branch
  `worktree-agent-<hex>`; the remote daemon runs the agent in a worktree on
  it, commits and pushes its work; the local daemon follows it over the
  client protocol, fetches the branch and notifies the parent with Claude
  Code's remote `<task-notification>` (`<task-type>remote_agent</task-type>`).
  Blocked, cancelled, restart and refusal cases as in Claude Code; without a
  configured remote the call is refused (REMOTE-01..14).
- Protocol methods `agent.remote_start` and `agent.remote_finish`
  (controller); features `agent_model_aliases`, `remote_agents`,
  `remote_agent_host`. Setup and TLS or SSH-tunnel guidance in
  docs/configuration.md "Remote agents" and docs/daemon-settings.md
  "remotes".

## v0.1.43 — 2026-12-08 — Claude Code knowledge base (docs)

### Added
- `docs/cc-parity/KNOWLEDGE.md` and `docs/cc-parity/knowledge/`: everything learned about Claude Code 2.1.337 while building sxh, in 20 areas (about 2,380 facts). Each fact gives its bundle source, the study it comes from and sxh's status. Also included: 40 contradictions between earlier notes, resolved against the bundle, and "How to research Claude Code" (extracting the bundle, searching it, the capture proxy, pitfalls). AGENTS.md and CLAUDE.md link to it.

## v0.1.42 — 2026-12-08 — compaction strategy as Claude Code's (COMPACT)

### Changed
- **Cut point**: a compaction keeps the last round (the last model response,
  its tool calls and results) verbatim and summarises the rounds before it;
  the threshold compaction's summary request reads the conversation as sent
  (COMPACT-08 to COMPACT-10).
- **Enforced or reactive**: as Claude Code 2.1.337, the threshold compacts
  only when the auto-compact window is configured, a ratio is set, or the
  model's window is unknown; with a known window sxh sends the request and
  compacts when the provider refuses it as too long (COMPACT-02, COMPACT-06).
- **Partial compaction** uses Claude Code's prompts: "summarize from here"
  forks the whole conversation with the recent-portion prompt, "up to here"
  uses the earlier-portion prompt (COMPACT-11).
- **After a compaction** the 5 most recently modified files read come back
  (5000 tokens each, 50000 in all) and count as read; skills are cut to 5000
  tokens each, 25000 in all (COMPACT-18, COMPACT-19).
- A compaction runs even when the system prompt and tools alone exceed the
  threshold (Claude Code logs it and compacts).
- **Unknown models** get Claude Code's 1M window: `history.default_context_window`
  now defaults to 1000000 (it stays an override); the threshold is enforced
  for them (COMPACT-06).
- **Summary without a `<summary>` block**: asked once more with Claude Code's
  paragraph; a second such reply is kept (Claude Code fails; owner decision)
  (COMPACT-21).
- `SXH_` aliases of the new variables (`SXH_DISABLE_COMPACT`,
  `SXH_DISABLE_AUTO_COMPACT`, `SXH_AUTOCOMPACT_PCT_OVERRIDE`,
  `SXH_BLOCKING_LIMIT_OVERRIDE`, `SXH_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT`).

### Added
- **Reactive compaction** on a provider's prompt-too-long (Anthropic and
  OpenAI-compatible messages, HTTP 413): the oldest rounds are summarised and
  the call is sent again once; `session.compacted` carries
  `trigger: "reactive"` (COMPACT-12, COMPACT-13).
- **Environment**: `DISABLE_COMPACT` (also refuses `session.compact` with
  `compact_disabled`), `DISABLE_AUTO_COMPACT`, `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`,
  `CLAUDE_CODE_BLOCKING_LIMIT_OVERRIDE`,
  `CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT` (COMPACT-01, COMPACT-03).
- **Context levels** in `session.context` (`level`, `percent_left`, `warn_at`,
  `blocking_limit`, `context_tokens`, `enforced`, `threshold_source`,
  `compact_disabled`) and Claude Code's token warning in the TUI
  (`N% until auto-compact`, `N% context used`, `Context low (N% remaining)`)
  (COMPACT-04, COMPACT-05).
- **Blocking limit**: a request at the model's window minus the answer room
  minus 3000 is not sent when no compaction made room ("Prompt is too long")
  (COMPACT-23).
- **Breakers**: 3 failed automatic compactions stop the attempts for the turn;
  3 rapid refills stop compacting ("Autocompact is thrashing") (COMPACT-22).
- **Anthropic context management**: `context_management` with
  `clear_thinking_20251015` (`keep: "all"`) and its beta when thinking is on,
  dropped when the API refuses it (COMPACT-15).
- Capabilities: `reactive_compaction`, `context_level`, `post_compact_files`.
## v0.1.41 — 2026-12-08 — bypass permissions in the Shift+Tab cycle

### Changed
- **Shift+Tab always offers bypass permissions** (owner decision; a
  deliberate difference from Claude Code, recorded in
  `docs/differences-from-cc.md`): default → accept edits → plan → bypass
  permissions → auto → default, with no launch flag needed. sxh-daemon
  still refuses the mode unless `daemon.permissions.allowBypass` is on and
  `permissions.disableBypassPermissionsMode` is not `"disable"`; a refused
  bypass is skipped.

## v0.1.40 — 2026-12-08 — prompts as Claude Code's, part 2 (PROMPT)

### Changed
- **Tool search** is on by default as in Claude Code 2.1.337: `ENABLE_TOOL_SEARCH`
  values, unsupported models, the declared latch (PROMPT-16).
- **MCP sign-in tools**: a server waiting for OAuth offers Claude Code's
  `mcp__<server>__authenticate` and `complete_authentication` (PROMPT-17).
- **ListAgents** has Claude Code's description and cursor pages (PROMPT-18).
- **Session titles** come from Claude Code's title request (its prompt, the
  small, fast model, a JSON schema answer) (PROMPT-19). Plan files use Claude
  Code's plan slug, and an approved plan names the session with Claude Code's
  request (PROMPT-20).
- **Background subagents** get Claude Code's progress labels every 30 s
  (PROMPT-21).
- **After a compaction**, the summary names the transcript path and everything
  is announced again in Claude Code's order (PROMPT-22).
- **Agent messages** use Claude Code's coordinator text and
  `<cross-session-message>` envelope (PROMPT-23).
- **`sxh -p`** trusts the folder for the run as Claude Code's print mode does;
  `--ignore-persisted-trust` reads it as untrusted (PROMPT-24). AskUserQuestion,
  EnterPlanMode and ExitPlanMode are offered in `-p` only with a permission
  prompt tool, which answers them (PROMPT-25).
- **No attribution guidance**: the Bash description and the context no longer
  ask for attribution lines (owner decision, PROMPT-29).

### Added
- **Pasted text** is sent between Claude Code's `<pasted_content>` tags, with
  its harness bullet (or a one-time note with a replaced system prompt); the
  transcript shows the text without the tags (PROMPT-26).
- **`/fast [on|off]`** (no argument: Claude Code's fast mode panel) and `session.fast_mode`: fast output on the session's
  model (`speed: "fast"` with the fast-mode beta on Anthropic, the `priority`
  service tier on OpenAI-compatible providers) or a switch to Opus where the
  model has none, with Claude Code's messages; saved as `fastMode`;
  `CLAUDE_CODE_DISABLE_FAST_MODE`; the system prompt's fast mode bullet
  (PROMPT-27, docs/protocol/models.md).
- **Built-in agents** `claude`, `claude-code-guide` and `statusline-setup` with
  Claude Code's texts, adapted to sxh's settings folder and status line input
  (PROMPT-28).

### Fixed
- Tests that script fake provider steps turn the session title request off, so
  it no longer takes their first step.

## v0.1.39 — 2026-12-08 — fixes: global cache scope with MCP tools; total tokens reminder

### Fixed
- **Anthropic API with MCP tools.** On `api.anthropic.com`, every turn
  failed with HTTP 400 ``cache_control.scope: "global"` is only valid when
  every preceding block is also globally scoped`` when the request sent MCP
  tools inline (an MCP server with few tools, below the `mcp.tool_search`
  threshold). As Claude Code 2.1.337 does
  (`skipGlobalCacheForSystemPrompt`), such a request now caches its system
  prompt without the global scope. If the API refuses the scope anyway,
  sxh logs it, retries the request once without it, and leaves it off for
  that provider (CACHE-18..21).
- **Total tokens reminder.** It is now on by default only for models whose
  Claude Code catalog entry has the `total_tokens_reminder` capability.
  `claude-sonnet-5-5`, `claude-opus-5-5`, `claude-fable-5-2` and
  `claude-mythos-5-2` no longer get it unless `totalTokensReminder` or
  `SXH_TOTAL_TOKENS_REMINDER` asks for it (CONF-180). The TUI no longer
  shows the reminder in the transcript, ctrl+o view included, as Claude
  Code never does (REND-25).
## v0.1.39 — 2026-12-08 — prompts as Claude Code's (PROMPT)

### Changed
- The texts sxh sends to the model now match Claude Code 2.1.337 word for
  word, with "sxh" for the product name and `~/.sxh` for `~/.claude`:
  - The user context comes first in the first user message: instruction
    files with the MEMORY.md index, git status, and the attribution
    reminder (main sessions only).
  - Mid-conversation notices: the model, output style, language, nested
    instruction files, hook outputs, agent and deferred tool deltas, MCP
    server instructions, and plan mode (full reminder, the short one every
    five prompts, exit and re-entry).
  - A subagent's prompt carries its persistent agent memory.
  - `-p` runs as `sdk-cli`: AskUserQuestion and EnterPlanMode are not
    offered.
  - Refused tool calls: the user's refusal ends the turn with
    "[Request interrupted by user for tool use]". The calls after it in the
    same response are not run. A subagent's refusal and a settings deny
    rule have their own wording.
  - Compaction uses Claude Code's prompt. The summary comes back as its
    "This session is being continued…" message, with the tools used before
    it.
  - A fork keeps the forking call and starts from Claude Code's
    `<fork-boilerplate>` directive.
  - The Skill tool answers "Launching skill: <name>" and puts the skill's
    content after it. A second identical load says the skill is already
    loaded.
  - After a compaction the plan file, the skills loaded before it and the
    tools ToolSearch had loaded come back with Claude Code's texts. The
    loaded tools go back to deferred.
  - `-p` sessions get Claude Code's sdk-cli Agent text, with
    `run_in_background`.
- OpenAI-compatible providers keep text that follows tool results in the
  same message.

## v0.1.38 — 2026-12-08 — daemon shutdown waits for the event dispatcher

### Fixed
- Shutdown now stops the outbox dispatcher and waits for it before closing
  the database. A query still in flight used to keep a connection open past
  the close, so SQLite's final checkpoint wrote `sxh.db` after shutdown had
  returned. This failed the v0.1.37 release build
  (`TestPermissionSettingsSources`: "directory not empty"). v0.1.37 was
  never published; v0.1.38 carries its changes.

## v0.1.37 — 2026-12-08 — prompt caching over OpenAI-compatible providers (CACHE-13..17)

### Added
- **Claude through a gateway caches.** LiteLLM and OpenRouter cache a
  Claude model only when the request marks it with `cache_control`. An
  `openai` provider now sends Claude Code's breakpoints for such models,
  on the chat content parts, the system parts and the last tool call.
  The positions, the count (at most four), the lifetimes and the disable
  switches are the Anthropic adapter's, from the same code. The new
  setting `providers.<name>.cacheControl` (`"auto"`, `true` or `false`;
  also per model in `models`) controls it. `"auto"`, the default, marks
  ids that contain `claude` (`anthropic/claude-…`, `bedrock/…`,
  `vertex_ai/…`). Plain OpenAI and other models get the same request as
  before, byte for byte.
- **OpenAI's `prompt_cache_key`.** It keeps a conversation on the same
  prompt cache. sxh sends the session's id, shared by its subagents and
  forks; it is never user data. The new setting
  `providers.<name>.promptCacheKey` (`"auto"`, `true` or `false`)
  controls it. `"auto"` sends it to api.openai.com, Azure OpenAI,
  OpenRouter, xAI, Moonshot and Fireworks.
  `providers.<name>.promptCacheRetention` (`"in_memory"` or `"24h"`) is
  sent with it.
- **Gateway cache usage.** `/cost`, the status line and usage accounting
  now count cache writes as well as reads from `prompt_tokens_details`
  (`cached_tokens`, `cache_write_tokens`, `cache_creation_tokens`, the
  one-hour split) and from Anthropic's names that LiteLLM passes through.
  Such a Claude model's unset cache prices are Anthropic's (a read 0.1, a
  write 1.25, a one-hour write 2 times the input price).
- Sources and wire format: `docs/cc-parity/prompt-caching.md`, "Beyond
  Claude Code". Examples: `docs/configuration.md`, "Prompt caching over
  OpenAI-compatible providers".

## v0.1.36 — 2026-12-08 — configuration as Claude Code's, with any number of providers (CONF)

### Changed
- **`config.json` is gone; sxh is configured by settings files, as
  Claude Code.** sxh reads `~/.sxh/settings.json`,
  `<project>/.sxh/settings.json`, `<project>/.sxh/settings.local.json`,
  `--settings` and the managed file `/etc/sxh/managed-settings.json`,
  merged as Claude Code merges its own (lists add up, objects merge,
  single values from the highest file). `~/.sxh/config.json`, `--config`
  and `$SXH_CONFIG` are not read and not converted: **rewrite your
  `config.json` by hand, once**. In short: `providers.registry.<name>`
  becomes `providers.<name>`; `providers.default` and the provider's
  `model` become the top-level `"model": "<name>/<model>"`; keys are
  camelCase (`base_url` → `baseUrl`, `api_key_env` → `apiKeyEnv`);
  `mcp.servers` go to `~/.sxh.json` (`sxh mcp add --scope user`);
  every other section (`http`, `auth`, `workspace`, `network`, ...) moves
  under `"daemon"`. The full table and a before/after example:
  `docs/configuration.md`, "Coming from config.json". A leftover
  `config.json` gets a warning, and an old key in a settings file is
  refused with the name of the new key.
- `sxh-daemon -config`, `sxh --config` and `sxh daemon start --config`
  are replaced by `sxh-daemon --settings <file-or-json>`,
  `sxh --daemon-settings` and `sxh daemon start --settings`
  (`$SXH_DAEMON_SETTINGS`): a settings file or inline JSON for a daemon
  of its own. Most setups need none of them.
- A misspelt key under `daemon`, `providers` or `sandbox` stops the
  daemon at start with the file, the key and the nearest known key.

### Added
- **Any number of providers, each with several models.** `providers` in
  `~/.sxh/settings.json` names them. A provider's models come from its
  `/models` endpoint (`"discoverModels": true`), from a list you write
  (`"models"`, with aliases), or both; `"allowedModels"` restricts them
  to ids or `*` patterns. A provider that only lists from its endpoint
  needs no `model`.
- **`provider/model` everywhere.** `--model`, `/model`, the `model`
  setting and `session.configure` take `provider/model`, `provider/`
  (its default), an alias or an id; an alias or id is looked up across
  providers, and naming a model of another provider switches to it.
- **Model lists are kept and can be refreshed.** A provider's list is
  kept for `discoveryTtl` (10 minutes) and on disk
  (`~/.sxh/cache/models/<provider>.json`), so sxh starts with the last
  list when the endpoint is slow or down; `/model` fetches it again on
  request and shows whether each provider's list is fresh, stale or
  failed (`model.list {refresh, provider}`; features `model_refresh`,
  `model_ref`).
- **`apiKeyHelper` per provider**: a command that prints the API key, as
  Claude Code's setting. It runs when the provider is first used, after
  `apiKeyHelperTtl` (5 minutes) and after a 401.
- `docs/configuration.md` is now a guide to writing the files, with
  worked provider examples; `docs/daemon-settings.md` is the reference
  of the daemon's keys; `docs/differences-from-cc.md` lists where sxh
  departs from Claude Code on purpose.

- **Command line and `sxh mcp` as Claude Code's**: every flag and
  command (`-p` limits, stream-json, `--bg`, `agents`/`logs`/`stop`,
  `doctor`, `install`/`update`) with Claude Code's names, help, errors
  and exit codes; `sxh mcp add/add-json/get/list/remove/...` with the
  local/user/project/managed scopes. `sxh config` is removed, with
  Claude Code's notice.
- **`/config` and the `/model` picker** show Claude Code's rows; the
  picker groups models by provider (`r` refreshes).
- **Settings errors** show Claude Code's Settings Error dialog;
  `sxh doctor` and `/doctor` list invalid settings.
- **`defaultView: "chat"`** opens sessions in the chat view (brief
  mode), as Claude Code; ctrl+o shows everything.

### Behaviour changes
- A 200k context window auto-compacts at 167,000 tokens (Claude Code's
  formula), not 180,000.
- Models that support thinking think by default (`alwaysThinkingEnabled`).
- Hooks from `--settings` files and profiles now run.
- `allowManagedPermissionRulesOnly` also ignores `--settings` deny rules;
  command-line rules are their own `cli` source.
- `--system-prompt` replaces the whole system prompt, identity included.

## v0.1.35 — 2026-12-07 — Claude Code's tool set and tool names (TOOL-88..TOOL-93)

### Breaking
- The model-facing tools are Claude Code 2.1.337's default interactive set,
  with its names, input schemas and descriptions (owner decision
  2026-12-07). Tool events, approvals, grants, `tools.list`, hook
  `tool_name` and the transcript file use the new names. Settings rules,
  hook matchers, agent `tools` lists and skills' `allowed-tools` that name
  an old tool match nothing: rename them (no automatic migration).

  | Up to 0.1.34 | Now |
  |---|---|
  | `execute_shell` | `Bash` |
  | `read_file` / `write_file` / `edit_file` (`path`) | `Read` / `Write` / `Edit` (`file_path`) |
  | `notebook_edit` (`path`) | `NotebookEdit` (`notebook_path`) |
  | `search_files` / `search_text` | `Glob` / `Grep` (opt-in) |
  | `web_fetch` / `web_search` | `WebFetch` / `WebSearch` |
  | `todo_write` | `TodoWrite` (opt-in) |
  | `ask_user_question` | `AskUserQuestion` |
  | `enter_plan_mode` / `exit_plan_mode` | `EnterPlanMode` / `ExitPlanMode` |
  | `cron_create` / `cron_list` / `cron_delete` | `CronCreate` / `CronList` / `CronDelete` |
  | `schedule_wakeup` (`delay_seconds`) | `ScheduleWakeup` (`delaySeconds`, `reason`) |
  | `skill` (`name`, `arguments`) | `Skill` (`skill`, `args`) |
  | `task` | `Agent` |
  | `send_message` (`text`) / `list_agents` | `SendMessage` (`message`) / `ListAgents` |
  | `process_stop`, `monitor_stop`, `mcp_task_stop` | `TaskStop` (`task_id`) |
  | `monitor` | `Monitor` |
  | `enter_worktree` / `exit_worktree` | `EnterWorktree` / `ExitWorktree` |
  | `list_directory`, `process_output`, `git_status`, `git_diff`, `git_commit`, `create_worktree`, `remove_worktree`, `memory` | removed (Claude Code has none) |

  Stored sessions keep their old names; they are mapped when a session is
  resumed, shown, exported or mirrored (feature `claude_code_tools`;
  [tools.md](docs/tools.md#names-before-the-claude-code-names)).
- Glob, Grep and TodoWrite are off by default, as in Claude Code:
  `tools.opt_in` (`SXH_TOOLS_OPT_IN`) turns them on.
- Plan mode as Claude Code: the model writes the plan file with Write/Edit
  (allowed for that file in plan mode); ExitPlanMode takes no plan and
  reads the file; its results and the plan-mode prompt are Claude Code's.
- Memory as Claude Code: no memory tool; the prompt's `# Memory` section
  names the project memory directory, which the model writes with
  Write/Edit without a prompt. The user scope is no longer shown to the
  model.
- ScheduleWakeup clamps `delaySeconds` to [60, 3600], takes `stop` and
  `noop`, and a new wakeup replaces a pending one, as Claude Code's.

### Added
- The Agent tool's `subagent_type: "fork"` (feature `agent_fork`): the
  child starts with a copy of the caller's conversation.
- The agent types are announced in a system message (`Available agent
  types for the Agent tool:`), as Claude Code does, instead of in the tool
  description.

## v0.1.32 — 2026-12-07 — shell results as Claude Code's (TOOL-87)

### Changed
- A command stopped at its timeout gets SIGTERM, then SIGKILL after 1.5 s
  for what is left of its process group, as Claude Code stops a Bash
  command (was SIGKILL at once). Its result reads `Exit code 143`,
  `Command timed out after 1m 30s`, then the output written before the
  stop (was `Exit code 137`).
- The model's shell commands write stdout and stderr down one pipe: their
  result reads the output in the order it was written, without the
  `--- stderr ---` marker, and their `tool.output` chunks are all
  `stdout` (feature `shell_one_stream`).
- The notes of a shell result are Claude Code's: `Shell cwd was reset to
  <dir>` after a successful command (was `[cwd reset to …]`), the sandbox's
  refusals as a `<sandbox_violations>` block (was `[sandbox: …]`). A command
  that ran outside the sandbox and a timeout reduced to the maximum are no
  longer told to the model (clients keep `sandbox_note` and
  `timeout_clamped`). With `sandbox.fail_if_unavailable` a command is
  refused with Claude Code's text, and excluded commands still run.
- The transcript file (`projects/<slug>/<session>.jsonl`) holds the text
  the model reads for a result without output (`(<tool> completed with no
  output)`, `Exit code N`), and `Error: <text>` as the `toolUseResult` of
  an error, as Claude Code's does.

## v0.1.30 — 2026-12-07 — tool results are never empty (TOOL-85, TOOL-86)

### Fixed
- A shell command that failed without output left the session stuck: the
  Anthropic API rejected every later request with `content cannot be empty
  if is_error is true`. This happened when a command killed its own shell
  (`pkill -f` or `pgrep -f … | xargs kill` matching words of its own command
  line: exit code 143, no output). A failed command's result now reads as
  Claude Code's does, `Exit code 143`, then the output; a session that
  already holds such a result works again at its next message.
- No tool result is sent to a model empty, for any tool and provider: a
  failed call reads `Command failed with no output`, a successful one
  `(<tool> completed with no output)`.

### Changed
- A command stopped at its timeout reads `Exit code 137`, `Command timed
  out after 1m 30s`, then its output (was the output and `[command timed
  out]`).
- Exit code 1 of `grep`, `rg`, `find`, `diff`, `test` and `[` (also `git
  grep`, `git diff`) as the last command of a line is no failure any more,
  as in Claude Code; the terminal shows `No matches found` for a quiet one.
- A shell result reports 128+signal for a command ended by a signal in
  every case.

## v0.1.29 — 2026-12-07 — one directory, `~/.sxh`, laid out as Claude Code's (STORE)

### Changed
- **Files moved to `~/.sxh` in 0.1.28; move yours by hand.** sxh keeps
  its files in `~/.sxh` (with `~/.sxh.json` beside it), in the layout of
  Claude Code's `~/.claude`, and reads nothing else. The directories of
  versions up to 0.1.27 (`~/.config/sxh`, `~/.local/state/sxh`,
  `~/.local/share/sxh`) are not read and not moved: without them the new
  version starts empty. Stop the daemon with the old version
  (`sxh daemon stop`), install the new one, then in short:
  ```sh
  mkdir -p ~/.sxh
  cp -a ~/.config/sxh/. ~/.sxh/
  cp -a ~/.local/share/sxh/. ~/.sxh/
  rm -rf ~/.sxh/sxh.db.lock ~/.sxh/sxh.sock ~/.sxh/sxh.pid ~/.sxh/run ~/.sxh/shell
  cp -a ~/.local/state/sxh/tui ~/.sxh/
  chmod 700 ~/.sxh
  ```
  The prompt history (another line shape), the memory directories
  (`memory/<hash>/` became `projects/<slug>/memory/`) and git worktrees
  need the further commands of
  `docs/cc-parity/claude-storage.md` §7, which lists every old path
  with its new one.
- **Sessions without activity for 30 days are deleted.**
  `cleanupPeriodDays` is applied and defaults to 30 days, as in Claude
  Code; before, nothing was ever deleted. The first start of this
  version removes every session (conversation, files, transcript) that
  had no activity for 30 days. To keep older sessions, put a longer
  period in `~/.sxh/settings.json` before that start, for example
  `{"cleanupPeriodDays": 3650}`. Sessions that are working, attached,
  scheduled, have a goal or a running background process are kept, and
  memory is never touched.
- `SXH_CONFIG_DIR` now names sxh's own directory. It was an alias of
  `CLAUDE_CONFIG_DIR`, which alone names Claude Code's directory now.
- The daemon log is `~/.sxh/daemon.log` (was `sxh-daemon.log`).
- `cleanupPeriodDays` must be at least 1.

### Added
- A transcript file per session, `~/.sxh/projects/<slug>/<session>.jsonl`,
  in Claude Code's row shape, with subagent transcripts, todo and task
  files, file versions (`file-history/`), a state file per session
  (`jobs/`) and per-project figures in `~/.sxh.json`. The database stays
  the source of truth. Features `home_store`, `session_transcript_file`.
- `history.jsonl` in Claude Code's line shape, long pastes in
  `paste-cache/`.
- Hooks receive `transcript_path`; a `SessionStart` hook gets
  `CLAUDE_ENV_FILE` / `SXH_ENV_FILE`, and what it exports there reaches
  the session's later shell commands.
- Retention: sessions without activity for `cleanupPeriodDays` days (30
  when unset) are deleted with their files, at daemon start and then
  once a day; paused while a settings file has errors. Methods
  `storage.status` and `storage.cleanup`, feature `retention`.
- Deleting a session removes every file kept for it.
- The other files Claude Code keeps, written from the database in its
  shapes: `jobs/<short>/timeline.jsonl`, `scheduled_tasks.json`,
  `stats-cache.json`, `usage-data/session-meta/`,
  `teams/session-<id8>/config.json`, `image-cache/<session>/`,
  `mcp-needs-auth-cache.json`, Claude Code's keys in
  `sessions/<short>.json`, `cache/changelog.md`.
- Storage for an Anthropic sign-in, billing and telemetry in Claude
  Code's shapes, unused: nothing reads it, writes it or sends it.

## v0.1.1 — 2026-12-05 — background tasks (BG)

### Added
- Model tools `cron_create`, `cron_list` and `cron_delete` (Claude Code's
  CronCreate, CronList and CronDelete, with its wording): recurring or
  one-shot cron jobs of the session on the daemon scheduler, 30-day
  expiry. They are the only recurring-schedule tools; the interim
  `schedule_create` / `schedule_list` / `schedule_delete` set is gone.
  Feature `cron_tools`.
- Monitor over a WebSocket: the `monitor` tool takes `ws: {url,
  protocols?}`. Each text frame becomes an event, binary frames are
  reported as `[binary frame, N bytes]`, and the close code ends the watch.
  Private, loopback, link-local and cloud-metadata addresses are refused
  (`monitors.ws_allow_private` lifts this). Feature `monitor_ws`.
- Plugin monitors: `monitors/monitors.json` entries (`name`, `command`,
  `description`, `when`). `when` is `always` (start with the session and on
  `/reload-plugins`) or `on-skill-invoke:<skill>`. Feature
  `plugin_monitors`.
- Idle reaping: `processes.idle_reap_after` (off by default) stops a
  background process that wrote nothing for that long. Each reap is logged,
  recorded in the process detail and held as a notice for the agent. A
  capped log is reported (`log_truncated`, the exit notice and the TUI
  detail). Feature `idle_reaping`.
- The Background dialog (`/tasks`) lists `Scheduled` tasks and the `Goal`.
  `x` asks `Stop this scheduled task?` or `Stop the goal?` before it stops
  anything. A goal cleared by the user prints `Goal cleared: <condition>`.

### Changed
- A Monitor approval is titled `Monitor` and shows the description and the
  command. Shell `PreToolUse` hooks (matcher `execute_shell`) also run for
  monitor commands.
- `UserPromptSubmit` hooks fire once for every automatic input (monitor
  events, process exits, agent completions, scheduled prompts). The
  payload's `source` names the trigger.
- The tasks dialog heading for child agents is `Background agents`.

## v0.1.1 — 2026-12-05 — no iteration limits by default

### Changed
- `sxh daemon stop` accepts `-config` and `-socket` after the subcommand,
  and stops a daemon that has no pid file (one the TUI auto-started, or an
  older daemon) through its socket (`runtime.shutdown`). It returns once
  the socket stops answering. `sxh daemon status` honours the same flags.
- A turn no longer fails with `agent: iteration limit 25 reached`:
  `workers.max_turn_iterations` (`SXH_MAX_TURN_ITERATIONS`) now defaults
  to `0`, meaning no limit, as in Claude Code's interactive mode.
- `/goal` no longer stops after 20 continuations: `goals.max_iterations`
  defaults to `0` (no limit), and the 100 maximum is gone.
- Both stay configurable, up to the largest unsigned 64-bit integer; a
  goal may still set its own `max_iterations`. Goals set before this
  change keep the cap they were stored with.

## v0.1.1 — 2026-12-05 — custom provider headers

### Added
- Providers accept custom request headers: `headers` (literal values),
  `header_env` (header name to an environment variable) and
  `custom_headers_env` (a variable of `Name: Value` lines, Claude Code's
  `ANTHROPIC_CUSTOM_HEADERS` format), plus `SXH_PROVIDER_CUSTOM_HEADERS`
  for the default provider. A configured `Authorization` (or, for
  anthropic, `x-api-key`) header replaces the key header, and
  `api_key_env` is then optional. See `docs/configuration.md`.

## v0.1.1 — 2026-12-05 — runtime directory for the socket (RUNDIR-1)

### Changed
- The daemon's Unix socket moved out of the data directory. The default
  is now `sxh.sock` in a **runtime directory**: `$SXH_RUNTIME_DIR/<id>`,
  else `$XDG_RUNTIME_DIR/sxh/<id>`, else `<temp dir>/sxh-<uid>/<id>`,
  else `<data_dir>/run` (`<id>`: 8 hex digits of the hash of the data
  directory path). It was `<data_dir>/sxh.sock`.
- Nothing needs migrating: clients without a configured path connect to
  a daemon that still answers at the old path, and an explicit
  `socket.path`, `SXH_SOCKET_PATH` or `--socket` is used as before.
  Scripts that hard-code `~/.local/share/sxh/sxh.sock` must set
  `SXH_SOCKET_PATH` or read `runtime.capabilities.runtime.socket`.

### Security
- A runtime directory is used only when it is a real directory owned by
  the daemon's user, mode `0700`, under ancestors other users cannot
  write. A directory that fails (for example an `XDG_RUNTIME_DIR` that
  belongs to another user, or a pre-created `/tmp/sxh-<uid>`) is never
  used: the daemon logs the path, its owner, its mode and the fix, and
  tries the next candidate. `runtime.capabilities` (`runtime`, feature
  `runtime_dir`) and `/doctor` report the result.
- Tools cannot write the daemon's own state (runtime directories, pid
  file, database and lock, HTTP token, shell snapshots, process
  records), in any permission mode.

## v0.1.1 — 2026-12-05 — one binary, installer, first run (REL-1)

### Changed (breaking)
- `sxh-tui` is now `sxh`: the terminal UI is the default action. The
  former `sxh` CLI commands are its subcommands (`sxh daemon …`,
  `sxh session …`, `sxh turn …`, `sxh events …`, `sxh worker …`,
  `sxh permission …`, `sxh config validate`, `sxh version`); only the
  first argument selects one (`sxh -- session` sends a prompt).
- `sxhd` is now `sxh-daemon`. Its autostart log is
  `<data_dir>/sxh-daemon.log`. `SXH_*` variables and the data directory
  are unchanged.
- The deterministic `fake` provider is no longer built into the
  binaries' configuration. It exists only when the configuration names
  it; `config.Default()`/`config.Load` (in-process test daemons) keep it.
  The rule "the fake provider must remain configured" is gone.

### Added
- `install.sh`: `curl -fsSL …/install.sh | sh` installs `sxh` and
  `sxh-daemon` into `~/.local/bin` after verifying the archive's SHA-256
  (`SXH_VERSION`, `SXH_INSTALL_DIR`, `SXH_DOWNLOAD_BASE`). Releases
  publish `checksums.txt` and `install.sh` next to the archives.
- Configuration discovery: `sxh-daemon`, the subcommands and the UI read
  `-config`, else `$SXH_CONFIG`, else `~/.config/sxh/config.json`.
- Provider detection when none is configured: `ANTHROPIC_API_KEY`, then
  `OPENAI_API_KEY`. With neither, the daemon runs with the
  `unconfigured` placeholder provider: `turn.submit` is refused with an
  explanation and the UI shows a first-run notice.

### Fixed
- `SXH_CONFIG=… sxh daemon start` started the daemon on built-in
  defaults and then waited forever for the configured socket. It now
  passes the resolved `-config` and `-socket`, detaches the daemon, and
  fails with the log path when the daemon exits or is not healthy in
  10 s.

## v0.1.1 — 2026-12-05 — security: HTTP/WebSocket transport (SEC-1)

### Security
- The HTTP/WebSocket transport was enabled by default on
  `127.0.0.1:7600` without authentication: any local user or process,
  and any web page in a local browser (cross-site `text/plain` POST, DNS
  rebinding, WebSocket), could call every method as admin and run code
  as the daemon's user.
- `http.enabled` now defaults to `false`.
- When enabled, every request and WebSocket upgrade must pass a Host
  check (`http.allowed_hosts`), an Origin check
  (`http.allowed_origins`), a bearer token (`auth.tokens`, or a
  generated token in `<data_dir>/http.token`, mode 0600) and, on
  `POST /rpc`, `Content-Type: application/json`. Refusals are 403, 401
  and 415.
- `http.insecure_no_auth` is the explicit opt-out (loopback only, WARN
  at startup). A non-loopback listener refuses to start without
  `auth.tokens`.

- SEC-2: the daemon's state is private to its user whatever the umask.
  The Unix socket is `0600` (it was group-writable under umask 0002,
  which made every group member admin), state directories are `0700`,
  the database, WAL, SHM and lock files are `0600` (they were `0644`:
  other local users could read every conversation). Existing
  installations are tightened at startup when the daemon's user owns
  the paths; a state directory writable by other users that the daemon
  cannot make private is reported with a WARN.
- `runtime.capabilities.transports` lists `http` and `ws` only when
  `http.enabled` is set.

### Changed (breaking for HTTP/WS clients)
- Set `http.enabled: true` (or `SXH_HTTP_ENABLED=true`) to keep using
  HTTP/WS, and send `Authorization: Bearer <token>`.
- Anonymous HTTP/WS connections (observer role with `auth.tokens`, admin
  without) no longer exist; `/healthz`, `/metrics` and `/` need the
  token too.
- `pkg/client`: `DialHTTP`/`DialWS` read the token file for loopback
  URLs (`Options.TokenFile`, `DefaultTokenFile`); refusals are
  `*HTTPStatusError`. `server.NewHTTPTransport` returns an error.
- Capability string `http_auth_token`.

## v0.1.1 — 2026-12-05 — Phase 0 (foundations)

### Fixed
- B1 entering/leaving the approval window emits `turn.status_changed`.
- B2 resuming a session without an active turn makes it `IDLE`; every
  session update bumps its version.
- B3/B4 restart cancels orphaned pending approvals ("daemon restart")
  and interrupts every slot-holding turn; turn cancellation cancels its
  approvals; `INTERRUPTED` turns can be cancelled.
- B5 the `user_message` item is written when a turn starts, never at
  submission.
- B6 debug prints removed from the server.
- B8 shell tools inherit the daemon environment (`Options.Env` appends).
- B9 approvals carry `input`, `call_id` and a human `summary`
  (migration 0002).
- B10 `events.replay` cursor is the last returned sequence.
- B11 `checkpoint.taken` carries its `checkpoint_id`.
- B12 database/socket/artifact paths derive from `data_dir`.
- B13 subscriptions heal bus overflow from the store; otherwise they end
  with `events.gap` / `events.closed`, never silently.
- B14 responses and durable frames are never dropped; stalled
  connections are closed (real socket / WebSocket).
- B14b the SDK never drops durable events silently (`ErrConnectionLost`,
  `ErrStreamGap`, `ErrStreamOverflow`, `Client.Done/Err`).
- B15 `turn.submit` never blocks on worker capacity.
- B16 the outbox dispatcher is woken after permission transactions.
- B17 single daemon per database (`flock` on `<db>.lock`), the Unix
  transport never unlinks a live socket or a non-socket file, and
  `runtime.shutdown` stops the daemon.
- B18 permission rules: deny > ask > allow, most specific rule first.
- `worker.cancel` now requires a controller attachment; `session.create`
  requires a controller transport.

### Added
- Turn queue: `turn.submit {queue}`, `QUEUED` status, `turn.queued`,
  `turn.queue.list`, `turn.queue.remove`, turn `source`,
  `EnqueueInput`.
- `session.configure` (core keys plus any key an area registers) with
  `session.config_changed`; SDK `SessionConfigure`.
- Session lineage (`kind`, parents, fork origin) and `session.list`
  filters.
- Provider reasoning deltas, cache usage, stop reasons, `Request.Effort`;
  durable `usage.recorded`; `message.delta` correlated by `item_id`;
  live `tool.output`.
- Scriptable fake provider (`ScriptStep`, holds, expectations,
  `SXH_FAKE_SCRIPT`).
- Extension seams (see docs/architecture.md): route modules
  (`RouteSpec`, `RegisterRoutes`, `RegisterFeatures`), application
  modules (`RegisterModule` + `internal/modules/all`), agent loop
  hooks, turn-start hooks, event commit hooks and listeners, config
  validators with cross-key checks and caller identity, effort levels,
  session create checks, coded errors, tool providers, `CallContext`,
  tool `Effects`, item and ephemeral event registries, config area
  structs and validators, set-based migrations.
- `internal/testutil/daemontest` end-to-end harness.

## v0.1.0 — 2026-12-02

Initial implementation of the sxh PRD: a lightweight, event-driven,
actor-oriented coding-agent runtime as a single Go daemon.

### Added
- **Actor runtime** (`internal/actor`): goroutine-per-actor engine,
  bounded mailboxes (block/fail/drop), correlated Ask with cancellation
  and late-reply safety, explicit lifecycle with observer hooks,
  registry with duplicate prevention, one-for-one supervision with
  restart budget/backoff and restart-generation isolation.
- **Domain model** with explicit state machines: session, turn,
  conversation items, attachments (roles), approval requests, workers.
- **Storage**: pure-Go SQLite (WAL, FK, busy timeout), versioned
  embedded migrations, repositories with optimistic concurrency,
  idempotency keys, per-scope sequence allocation.
- **Event system**: durable envelopes with per-session monotonic
  sequences, atomic state+event commits, transactional outbox +
  dispatcher (retry, backoff, dead-letter), ephemeral pub/sub with
  drop accounting, race-free replay-to-live with gap detection.
- **Providers**: neutral interface, deterministic fake, OpenAI and
  Anthropic streaming adapters (SSE, tool calls, usage, error
  classification) with httptest fixture suites.
- **Agent runtime**: context assembly, streaming, permission-gated tool
  orchestration, checkpoints, retry policy, artifact spill-over.
- **Tools**: registry + executor (gating, audit, timeouts) and 12
  workspace-confined built-ins (fs, search, shell, git, worktrees).
- **Permissions**: glob policy engine (allow/deny/ask) and durable
  approval workflow surviving daemon restarts.
- **Workers**: fenced leases with monotonic tokens, heartbeats,
  embedded manager, stale-token rejection.
- **Protocol**: JSON-RPC 2.0 over Unix socket, HTTP and WebSocket;
  35+ methods; role-based authorization; connection identity adoption.
- **Go SDK** (`pkg/client`): typed helpers, live subscriptions with
  cursor tracking, HTTP polling fallback, orphan-frame buffering.
- **CLI**: `sxh` (session/turn/events/worker/permission/config/version)
  and `sxhd` (daemon with graceful shutdown).
- **Observability**: slog structured logging, dependency-free metrics
  registry with Prometheus text rendering, `/healthz`, `/metrics`.
- **Recovery**: interrupted executions, stuck outbox rows, stale
  workers, expired leases, approval republication.
- **Quality**: 37 test suites (unit/integration/resilience/e2e), race-
  clean, benchmarks, Makefile, CI workflow, coverage gate tooling,
  documentation set.

### Known limitations
- Union statement coverage is 84.7% (73.9% strict per-package) against
  the PRD gate of >90%; the gate is armed and the follow-up is described
  in docs/development.md.
- Interrupted turns are marked INTERRUPTED and re-submitted; mid-turn
  checkpoint resume is recorded as follow-up work.
