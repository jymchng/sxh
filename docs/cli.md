# sxh command line

`sxh` takes Claude Code 2.1.339's command line: the same options,
commands, help pages, validation messages and exit codes, with `claude`
read as `sxh` and `.claude` as `.sxh`. This page lists each Claude Code
option and command and what sxh does with it. Where sxh has no
counterpart, the name still exists and answers with one line saying why
and what to use instead (exit status 1). sxh's own options and commands
are marked "(sxh only)" in `sxh --help`.

Every option and command, with Claude Code's form, sxh's and its status
(same, fixed, owner decision, sxh addition), is in
[cc-parity/cli-flags.md](cc-parity/cli-flags.md); tests compare sxh's
options with Claude Code 2.1.339's recorded list
(`docs/cc-parity/cc-2.1.339-options.txt`).

Sources: `claude --help` and each `claude <command> --help` of 2.1.339,
the study `docs/cc-parity/configuration.md` and its source notes
`docs/cc-parity/source-notes/configuration-2.1.337.md` (§1, §2).

## Reading a command line

`sxh [options] [command] [prompt]` is parsed as commander parses
Claude Code's:

- The first operand selects a command when it names one, even after
  options and after `--` (`sxh -- doctor` runs doctor, as `claude --
  doctor` does). Otherwise the operands are the prompt.
- Options given before a command are kept for it where they make sense:
  `sxh --socket <path> session list` and `sxh --daemon-settings <file>
  doctor` talk to that daemon; `sxh --model x agents` sets the default
  model of the hub's sessions.
- An unknown option fails with `error: unknown option '--x'`; a value
  outside an option's choices with `error: option '--x <v>' argument 'y'
  is invalid. Allowed choices are ...`. Both exit with status 1.
- Unknown options are collected and reported after the parsing, the
  first one named; `-v`/`--version` prints the version as soon as it is
  read, and `-V` alone does too (Claude Code's fast path; `-V` with
  anything else is an unknown option).
- `-h`/`--help` prints the help of the command it follows on stdout
  (status 0). A command that only has subcommands, given none (`sxh
  auth`, `sxh plugin marketplace`), prints its help on stderr, status 1.
- Extra operands are ignored except where Claude Code refuses them:
  `agents`, `setup-token`, `purge` and `accept-program` fail with
  `error: too many arguments`; `attach`, `logs`, `stop`, `rm` and
  `respawn` warn `warning: extra arguments ignored: …` and use the first.
- JSON values (`--agents`, `--json-schema`, `--mcp-config`) report
  JavaScriptCore's parse errors, as Claude Code's runtime does (`JSON
  Parse error: Expected '}'`).
- With `-p`, a missing prompt (`Error: Input must be provided either
  through stdin or as a prompt argument when using --print`) and the
  `--resume` checks are reported before sxh-daemon is reached.

### Words Claude Code removed

`login`, `logout`, `status`, `help`, `migrate-installer` and `code` are
not commands. At a terminal they are a prompt like any other word. When
the output is not a terminal and `-p` is not given, sxh prints Claude
Code's two-line notice instead of starting a session nobody would see
(exit status 0 for `migrate-installer`, 1 for the others).

**Difference from Claude Code: `config`.** Claude Code 2.1.337 removed
`claude config`, and `config` is one of these words there: `claude
config list` at a terminal starts a session with that prompt, and
without a terminal it prints the notice (exit status 0). In sxh
`config` is a command, [`sxh config`](#sxh-config-sxh-only), an sxh
addition by owner decision (2026-12-12, plan.md D22): `sxh config list`
runs the command at a terminal or not, and the notice never applies to
the word. To send the word as a prompt, write `sxh -- "config list"` as
one argument or `sxh -p "config list"`.

### Exit status

| Status | Meaning |
|---|---|
| 0 | done |
| 0 | also `-p` interrupted (SIGINT), as Claude Code 2.1.339: text mode prints `Execution error`, `stream-json` writes `[Request interrupted by user]` and an `error_during_execution` result |
| 1 | an error, an invalid command line, a service sxh does not have, `-c`/`-r` with no session (`No conversation found to continue`), or a `-p` turn that failed (the result is still printed) |
| 11 | `-p --permission-prompts host`: the turn waits for an approval (sxh only) |
| 129 | hang-up |
| 143 | `-p` terminated (SIGTERM), with no output, as Claude Code |

## Options

### Same as Claude Code

| Option | sxh |
|---|---|
| `--add-dir <directories...>` | more directories for the session |
| `--agent <agent>` | agent of the session (overrides the `agent` setting) |
| `--allow-dangerously-skip-permissions`, `--dangerously-skip-permissions` | make `bypassPermissions` available, or start in it |
| `--allowedTools`, `--disallowedTools <tools...>` | session config `cli_permission_rules`, Claude Code's command-line rule source (scope `cli`, rule syntax `Bash(git *)`): under `allowManagedPermissionRulesOnly` the deny rules stay and the allow rules are ignored, while `--settings` rules are ignored whole |
| `--append-system-prompt[-file]`, `--system-prompt[-file]` | session config `append_system_prompt`, `system_prompt` + `system_prompt_replace` (one of each pair; both of a pair is Claude Code's error) |
| `--autocompact <auto\|tokens>` | auto-compact window |
| `--ax-screen-reader` | flat, append-only output (sxh's `--linear`) |
| `--bare`, `--safe-mode`, `--restricted` | Claude Code's three reduced modes (also `SXH_SIMPLE`/`CLAUDE_CODE_SIMPLE`, `SXH_SAFE_MODE`/`CLAUDE_CODE_SAFE_MODE`, `SXH_RESTRICTED`/`CLAUDE_CODE_RESTRICTED` set to a true value): see [Reduced modes](#reduced-modes) |
| `--bg`, `--background` | start in the background: see [Background sessions](#background-sessions) |
| `-c`, `--continue`, `-r`, `--resume [value]`, `--fork-session`, `--session-id <uuid>` | Claude Code's rules, including `--session-id` only with `--fork-session` when resuming; `--resume` also takes a transcript file (`<session id>.jsonl`) |
| `-d`, `--debug [filter]`, `--debug-file <path>`, `--verbose` | debug log, categories as Claude Code's |
| `--effort <level>` | `low`, `medium`, `high`, `xhigh`, `max` and levels the provider registers; another value warns as soon as it is read, as Claude Code 2.1.339 |
| `--fast-mode <on\|off>` | session config `fast_mode` (2.1.339) |
| `--proactivity <ask\|default\|proactive>` | How much initiative the model takes in the session, as in Claude Code: `ask` confirms before changing anything and never commits or pushes unasked; `default` asks only when it cannot go on; `proactive` does not stop to ask about what can be undone, and commits, pushes and opens pull requests when that is the next step. The model is told the level. With no `--permission-mode`, `ask` and `proactive` start a new session in auto mode (manual for `ask` and accept edits for `proactive` where auto mode is off); at `ask`, file edits ask for approval in auto mode too. `CLAUDE_CODE_DISABLE_PROACTIVITY=1`, `--bare` and `CLAUDE_CODE_DISABLE_ATTACHMENTS` keep levels off: `--proactivity ask` then starts in manual mode and says so |
| `--fallback-model <model>` | models tried in order when the main one is busy (comma-separated, at most three, as Claude Code) |
| `--include-hook-events`, `--include-partial-messages`, `--replay-user-messages` | stream-json output, with Claude Code's preconditions |
| `--input-format`, `--output-format` | `text`, `json`, `stream-json`: Claude Code's messages (`system`/`init`, `assistant`, `user`, `result`, …), see [Print mode output](#print-mode-output) |
| `--include-sxh-events` | sxh only. `-p --output-format stream-json`: also print sxh-daemon's own events (`{"type":"event","event":<envelope>}` lines) between Claude Code's messages |
| `--max-budget-usd <amount>`, `--max-turns <turns>` | `-p`: stop with `Error: Exceeded USD budget (X)` / `Error: Reached max turns (N)` (subtypes `error_max_budget_usd`, `error_max_turns`), status 1. sxh ships no prices: when a call of the run (a subagent's or a fallback model's too) has no configured price (`providers.<name>.models[].pricing`, or the managed `modelPricing`), the budget counts it as $0, and sxh says once on stderr `Warning: --max-budget-usd cannot be enforced: no price is configured for <model>, …` |
| `--mcp-config <configs...>`, `--strict-mcp-config` | JSON strings or files, merged in order, with Claude Code's errors (`MCP config file not found: <path>`, `MCP config is not a valid JSON`, `mcpServers: Invalid input: expected record, received ...`); sent as session config `mcp_config` and `strict_mcp_config` |
| `--model <model>` | `provider/model`, `provider/`, an alias or a model id, resolved by sxh-daemon |
| `-n`, `--name <name>` | session name |
| `--no-session-persistence` | `-p`: the new session is not listed, has no transcript, and is deleted with the logs of its background commands when the run ends. `CLAUDE_CODE_SKIP_PROMPT_HISTORY=1` does the same for `-p` and for a terminal session, which then also keeps no prompt history. A session opened with `--continue` or `--resume` stays saved |
| `--permission-mode <mode>` | `acceptEdits`, `auto`, `bypassPermissions`, `manual` (`default`), `dontAsk`, `plan` |
| `--permission-prompts <host\|none>` | `-p`: who answers prompts: `host` (another client of sxh-daemon, or `--permission-prompt-tool`) or `none`, which denies them (the run attaches as approver) |
| `-p`, `--print` | one turn, output to stdout; stream-json input reads Claude Code's SDK user messages |
| `--prompt-suggestions [value]` | prompt suggestions |
| `--settings <file-or-json>` | a JSON object (trimmed value starting with `{` and ending with `}`) or a file; `Error: Settings file not found: <path>`, `Error: Invalid JSON provided to --settings` |
| `--setting-sources <sources>` | `user,project,local`; `Error processing --setting-sources: Invalid setting source: x. Valid options are: user, project, local` |
| `--tools <tools...>` | session config `tools`: `""`/`none`, `default`, or tool names (`Bash,Read`; the former snake_case names are accepted too) |
| `--tmux`, `--tmux=classic` | with `--worktree`: the session runs in a tmux session named `<repo folder>_<worktree branch>` (`/`, `.`, `#` become `_`), attached with `new-session -A`; inside tmux it is created detached and switched to. Without a worktree name one is made up (`swift-fox-1a2b`). `ExitWorktree` kills that tmux session on `remove` and leaves it on `keep`. `classic` does the same: `--tmux` has no iTerm2 native-pane form in sxh |
| `-w`, `--worktree [name]` | a git worktree for the session; `"#123"` or a pull request URL fetches that pull request from `origin` (with your git config and credential helper, so private repositories work) and starts the worktree `pr-123` at its head. A name whose worktree sxh made earlier starts the session in that worktree (it must still be on its branch `sxh/<name>`) |
| `--teammate-mode <mode>` | `auto`, `tmux`, `iterm2` or `in-process` (another value is the choices error): how the terminal UI shows the teammates of an [agent team](getting-started.md#agent-teams), in panes of their own or in the lead's session. It wins over the `teammateMode` setting for this run, and `/config` then shows `Teammate mode [overridden: <mode>]` |
| `--task-budget <tokens>`, `--messaging-socket-path <path>` | accepted with Claude Code's checks (`--task-budget must be a positive integer`) and without effect: nothing in sxh reads a task budget from the command line, and sessions message through sxh-daemon |
| `--allow-account-switch` | `-p` with `--resume` or `--continue`: lets the current API key continue a session that began with another one. Without it such a run stops with `Nothing was sent: this session can't continue on your current API key. …` (`CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG=1` does the same as the option) |
| `--thinking <enabled\|adaptive\|disabled>`, `--max-thinking-tokens <tokens>` | hidden, as in Claude Code: the session's settings `alwaysThinkingEnabled` (`disabled` is false, the two others true) and `env.MAX_THINKING_TOKENS` |
| `--inherit-permission-mode <mode>` | hidden: the permission mode of a new session when neither `--permission-mode`, `--dangerously-skip-permissions` nor the settings name one (not with `--continue` or `--resume`) |
| `--debug-to-stderr` | hidden: the debug log goes to standard error instead of a file |
| `--include-unsupported-models` | hidden: accepted, without effect |
| `--args-from-env` | only as the first argument: the JSON list of strings in `CLAUDE_CODE_ARGS_FROM_ENV` (`SXH_ARGS_FROM_ENV`) takes its place (Claude Code 2.1.346). Anywhere else it is refused (status 1) |
| `--agents-view-if-allowed` | starts in the agent view unless it is turned off (`disableAgentView`, `SXH_DISABLE_AGENT_VIEW`) |
| `--handle-uri <uri>` | opens a deep link (below, "Deep links"): what the operating system runs for an `sxh-cli://` link |
| `--tree-ready-file <path>` | answered with an error: it needs `--project-config-root`, as in Claude Code |
| `--enable-auto-mode` | accepted; auto mode is always available |
| `--agents <json-or-file>` | session config `agents`: Claude Code's JSON object of agent definitions (a file path only with `-p`), over the file agents (feature `session_agents`) |
| `--append-subagent-system-prompt[-file]` | session config `subagent_append_system_prompt`: appended to the system prompt of every subagent of the session |
| `--forward-subagent-text` | `-p --output-format stream-json`: a subagent's text and thinking are printed as assistant/user messages with `parent_tool_use_id` (without it a foreground subagent's prompt and tool calls, and a background subagent's texts) |
| `--betas <betas...>` | session config `betas`: the `anthropic-beta` header of Anthropic providers |
| `--brief` | session config `brief`: the `SendUserMessage` tool and the brief-mode section of the system prompt |
| `--advisor <model>` | session config `advisor_model`: the `Advisor` tool, which asks that model about the transcript |
| `--channels <servers...>`, `--dangerously-load-development-channels <servers...>` | session config `mcp_channels` (`server:<name>` or `plugin:<name>[@<marketplace>]`): the session receives those MCP servers' channel messages (feature `session_channels`) |
| `--disable-slash-commands` | session config `slash_commands` = `off`: no skills or custom commands |
| `--exclude-dynamic-system-prompt-sections` | session config `exclude_dynamic_sections`: the per-user sections (the auto-memory section) move from the system prompt to the first user message, after the user context (instruction files, git status) that is always there |
| `--from-pr [value]` | resume the session that opened a pull request (`gh pr create` in the session records `pr_url`, `pr_number`, `pr_repository` metadata); `No conversations found linked to PR #N` |
| `--ide` | connect to the one editor whose lock file is in `~/.sxh/ide` or Claude Code's `ide` directory, as MCP server `ide` |
| `--init`, `--init-only`, `--maintenance` | run the `Setup` hooks (trigger `init` or `maintenance`, method `hooks.run_setup`); `--init-only` exits after them |
| `--json-schema <schema>` | `-p`: session config `json_schema`; the model returns its answer with the `StructuredOutput` tool, printed as the result's `structured_output` (one reminder when the tool is not called; subtype `error_max_structured_output_retries` and exit 1 after 5 refused objects, `MAX_STRUCTURED_OUTPUT_RETRIES`) |
| `--managed-settings <json>` | session config `managed_settings`: a policy layer over the session's settings |
| `--permission-prompt-tool <tool>` | `-p`: session config `permission_prompt_tool`. The MCP tool is called with `{tool_name, input, tool_use_id}` and answers with one text block holding `{"behavior":"allow","updatedInput"?:{…}}` (the input replaces the call's) or `{"behavior":"deny","message":"…"}` (the model reads the message as it stands). Claude Code's errors: a name that is no MCP tool of the session's servers ends the run at start with `Error: MCP tool <name> (passed via --permission-prompt-tool) not found. Available MCP tools: <list\|none>` (status 1); any other answer denies the call with `The permission prompt tool returned an invalid permission result. Expected {behavior: 'allow', updatedInput?: object} or {behavior: 'deny', message: string}. …`; a call that fails is the call's error (`<tool_use_error>Error calling tool (Bash): …`) |
| `--plan-mode-required`, `--plan-mode-instructions <text>` | session config `plan_mode_required` (start in plan mode; leaving it needs an approved plan) and `plan_mode_instructions` (the workflow of the plan-mode section) |
| `--plugin-dir <path>`, `--plugin-dir-no-mcp <path>`, `--plugin-url <url>` | session config `plugin_dirs`, `plugin_dirs_no_mcp`: plugins for this session only (directories, `.zip` files, or `.zip` URLs unpacked into the cache) |
| `--prefill <text>`, `--prefill-b64 <b64>` | text put in the prompt box without being sent |
| `--deep-link-origin`, `--deep-link-cwd-b64`, `--deep-link-repo`, `--deep-link-last-fetch` | Claude Code's deep-link launch: the workspace, and the notice "This session was opened by an external deep link in …" |
| `--project-config-root <dir>`, `--instruction-dirs <json>` | session config `project_config_root` (project settings, agents and skills come from that folder) and `instruction_dirs` (more folders whose instruction files are read) |
| `--resume-session-at <message-id>`, `--resume-drops-turn`, `--reply-on-resume`, `--rewind-files` | with `--resume`: `--resume-session-at` keeps the conversation through that message (`session.rewind {to_item_id}`; a tool call keeps its result), `--resume-drops-turn` hides the turn of that message, and `--rewind-files` restores the files to before it and exits; `--reply-on-resume` answers the last prompt again; `Error: --rewind-files requires --resume` |
| `--system-prompt-snapshot <on\|off>` | session config `system_prompt_snapshot`: `on` (the default, except under `--bare`) keeps the first rendered system prompt until the session compacts; `off` renders it fresh every request |
| `--thinking-display <summarized\|omitted\|highlights>` | session config `thinking_display`: how the provider returns thinking content |
| `--ignore-persisted-trust` | session config `ignore_persisted_trust`: remembered permission decisions are not used |

### sxh only

`--daemon-settings <file-or-json>`, `--socket <path>`, `--no-autostart`,
`--workspace <directory>`, `--role <observer|controller|approver>`,
`--profile <name>`, `--theme <name>`, `--motion <mode>`,
`--reduced-motion`, `--linear`, `--no-shell-env`, `--include-sxh-events`;
hidden: `--agent-teams` (turns [agent teams](getting-started.md#agent-teams) on), `--trust-workspace`
(trusts the workspace for the run), `--screen-reader` (former name of
`--linear`), `--config` (answers with the new settings place). Claude
Code 2.1.339 refuses `--agent-teams`, `--trust-workspace` (it has it
on `ultrareview` only), `--screen-reader` and `--config` as unknown
options.

### Not available, with the reason

Each answers `sxh: --<flag>: <reason>` and exits with status 1. All are
Anthropic services or internal options of Anthropic's hosted runners.

| Option | Reason |
|---|---|
| `--chrome`, `--no-chrome` | Claude in Chrome is Anthropic's browser extension |
| `--cloud`, `--remote`, `--environment`, `--pool`, `--teleport`, `--on-branch`, `--ref`, `--forward-home-settings`, `--metadata`, `--correlation-id`, `--attach-serve` | cloud sessions run on Anthropic's servers; sxh sessions run in sxh-daemon on this machine (`--bg`, `--resume`, `--worktree`) |
| `--desktop` | the Claude desktop app is Anthropic's; `sxh attach <id>` |
| `--file` | the Files API is Anthropic's; name files in the prompt or use `--add-dir` |
| `--remote-control`, `--rc`, `--remote-control-session-name-prefix` | Remote Control goes through claude.ai; `sxh attach <id>` or sxh-daemon's HTTP transport |
| `--watch-artifact`, `--watch-artifact-no-autoreact` | artifacts are hosted by claude.ai |
| `--host-auth-is-org-sign-in`, `--enable-auth-status`, `--client-data-url`, `--allow-other-models` | Anthropic sign-in and signed client configuration; providers authenticate with `apiKeyEnv` or `apiKeyHelper` |
| `--launch-model-request`, `--runner-declares` | options of Anthropic's hosted session launcher and runner (2.1.339) |
| `--checkout-stand-in`, `--stand-in-rules-from-checkout`, `--host-keeps-route`, `--self-hosted-runner-wizard` | options of Claude Code's self-hosted runner, which serves claude.ai cloud sessions |
| `--workload` | Anthropic's billing attribution header |
| `--sdk-url`, `--await-claim`, `--await-initialize`, `--initialize-fields`, `--managed-settings-in-initialize`, `--hold-repository-while-parked`, `--session-mirror`, `--session-began-as-copy` | internal options of Claude Code's SDK host and Anthropic's hosted session runner; clients talk to sxh-daemon over its socket or HTTP transport (docs/protocol.md) |
| `--agent-id`, `--agent-name`, `--agent-color`, `--agent-type`, `--team-name`, `--lead-verify-key`, `--parent-session-id` | internal options Claude Code passes to the teammate processes it spawns. sxh starts no teammate by flags: the teammates of an [agent team](getting-started.md#agent-teams), like subagents and peers, are sessions inside sxh-daemon (`sxh message`, `sxh peers`) |

The old `--config <file>` answers with the new settings place (no
migration: owner decision).

## Commands

| Claude Code | sxh |
|---|---|
| `agents [options]` | the agent hub; `--json` prints Claude Code's array (`pid`, `cwd`, `kind`, `startedAt`, `sessionId`, `name`, `status` `busy`, `waiting` or `idle`, for a background session also `id` and `state` (a session a terminal started and shows is `interactive` and has neither; one started with `--bg` stays `background` while attached), and for a waiting session `waitingFor`: `permission prompt`, `sandbox request` (the sandbox asks about a host), `input needed` or, for a subagent's request, `worker request`) of the active and background sessions, `--all` adds stopped background sessions, `--cwd` keeps those under a path; the other options are defaults of the sessions dispatched from the hub |
| `attach <id\|name>` | the session in this terminal (short id, id, name or part of it) |
| `logs <id\|name>` | the session's recent output (last 200 lines of its text export) |
| `stop\|kill <id>` | cancels its turns and shell job, `stopped <short>`; the conversation stays |
| `rm <id> [--discard-unpushed …] [--force-remove-worktree …]` | archives the session and removes its git worktree when nothing would be lost, as Claude Code |
| `respawn <id>\|--all` | restarts sxh-daemon in place so sessions run the current binary (running turns are suspended and resumed) |
| `auth login\|logout\|status` | `status` (JSON; `--text` for lines) lists each provider, where its key comes from (`stored`, environment variable, `apiKeyHelper`, headers), whether it is present, a short hash of the key in use and, with a daemon, whether this shell's value is the daemon's; never a key; status 1 when no provider has a key. `login`/`logout` are not available (no Anthropic sign-in); sxh adds `auth set <provider>` (store an API key from a prompt that shows `*` for each character, as Claude Code's key prompts, or standard input when it is not a terminal, in the macOS Keychain, the Linux secret service or `~/.sxh/credentials.json` `0600`; no restart needed) and `auth remove <provider>`; both refuse inside an sxh session, and a stored key is sent only to the origin it was stored for, and `status` warns about a key bound to none ([configuration.md](configuration.md#storing-a-key-sxh-auth)) |
| `auto-mode config\|critique\|defaults\|reset` | auto mode's classifier rules: the rules in use as JSON, the model's feedback on your rules, the built-in rules, and removing `autoMode` from the user settings (`/auto-mode-setup` in the TUI writes them). They start sxh-daemon when none answers (unless daemon autostart is off). A declined `reset` prints `Aborted.` on stderr and a failed `critique` prints `Couldn't analyze rules: …` on stderr, both with status 1, as Claude Code 2.1.358 |
| `doctor` | versions, binaries, daemon settings and state, providers, each provider's API key (source, whether sxh-daemon has it, the fixing command), settings files of the directory and Claude Code's "Invalid settings" list (`- <file> › <key>: <message>`), validated by sxh-daemon's settings package without a running daemon. As Claude Code 2.1.358, it says `Config install method:` (`installMethod` of `~/.sxh.json`, `unknown` without it), `Auto-updates:` (`enabled`, or `disabled (set by env: DISABLE_AUTOUPDATER)`, `disabled (config)`, `disabled (development build)`) and `Auto-update channel:`, and ends with `For a full setup checkup that can also fix issues, run /doctor in an sxh session on this machine.` |
| `install [target] [--force]`, `update\|upgrade` | download the release for this machine from sxh's GitHub releases (`$SXH_DOWNLOAD_BASE`, or the managed `downloadsMirrorUrl`, an https URL, moves the site), check its SHA-256 and replace `sxh` and `sxh-daemon` side by side. Claude Code's updater settings, read through `sxh-daemon updater-settings`: `autoUpdatesChannel` (`install stable\|latest` saves it; sxh's two channels are its one release line, and `stable` skips a release older than the running build), `minimumVersion` and the managed `requiredMaximumVersion` skip an update target; the managed `requiredMinimumVersion` and `requiredMaximumVersion` refuse to start any command but `update`, `install` and `doctor`, with Claude Code's texts. `install` prints `Checking installation…` first; a failure goes to stdout as `✘ Couldn't install sxh`, the reason and `Try running with --force to override checks`, status 1; a target that is no version or channel is refused with `Invalid channel: <target>. Use 'latest' or 'stable'` |
| `plugin\|plugins` | Claude Code 2.1.339's tree, parsed as commander does: `install\|i`, `uninstall\|remove`, `enable`, `disable`, `update`, `list`, `details`, `configure`, `restore-set-aside`, `prune\|autoremove`, `validate` (`--strict`: warnings exit 1), `init\|new`, `tag`, `eval` (and `eval init`), `test` (runs a mod's `*.test.ts` and `*.test.tsx` files), and `marketplace add\|list\|remove\|rm\|update`; `--json` prints Claude Code's result line ([extensions.md, Plugins](extensions.md#plugins)) |
| `mcp` | `add`, `add-json`, `add-from-claude-desktop`, `get`, `list`, `remove`, `login`, `logout`, `reset-project-choices`, `serve` ([extensions.md](extensions.md)); `mcp add --web` is not available (no claude.ai connectors) |
| `purge [path] [--all] [--dry-run] [-i] [-y]` | deletes a project's sessions in sxh-daemon and its files under `~/.sxh` (transcripts, tasks, todos, plans, file history, hook environment, debug logs, prompt history lines, `~/.sxh.json` entry), Claude Code 2.1.358's plan, prompts and messages. Without a path it asks `Delete data for which project?` in a numbered list (the current directory first, then the projects of `~/.sxh.json`; arrows or `j`/`k`, Enter, a digit, Esc to stop); without a keyboard it says so and names `sxh purge <path>`. `-i` asks for each item on the terminal (`Delete`, `Skip`, `Delete this and all remaining`, `Stop`) and deletes as it goes; the plain `[y/N]` question reads stdin. `--all` takes `projects/`, `tasks/`, `debug/`, `file-history/` and `history.jsonl` whole. A declined or stopped purge ends with `Stopped. Nothing was deleted.` (or `Stopped. N item(s) deleted.`) on stderr, status 1. A purge that deleted some items and left others (skipped, stopped or failed) writes their session ids and folder names to `~/.sxh/state/deleted-transcripts/` (`0600`) and says so, so that the next purge of the project finds the session folders no transcript names any more; a complete purge removes that record. Notes on stderr name `shell-snapshots/` (`--all`) and `backups/` when they exist |
| `accept-program [path]` | nothing to accept: sxh does not pin program paths. It prints `Nothing to accept.`; with a path, `Nothing was saved: on this system sxh doesn't use a saved path for <program>.` and status 1 |
| `gateway`, `setup-token`, `ultrareview` | not available (no enterprise gateway, no Anthropic sign-in, no cloud review); Claude Code's options parse, status 1; `gateway` without `--config` first fails with commander's `error: required option '--config <path>' not specified`, before an unknown option is reported |
| `import [source]` | Claude Code 2.1.339's own answer: ``` `sxh import` is not yet available in this build. Run `sxh` and use /mcp or edit ~/.sxh/settings.json directly. ``` (status 1) |

sxh only: `config`, `daemon`, `session`, `turn`, `events`, `worker`,
`permission`, `message`, `peers`, `memory`, `instructions`, `profile`,
`version`.

### `sxh config` (sxh only)

Reads and changes the settings files from the shell. **Claude Code has
no such command** (it removed `claude config` and reads the word as a
prompt): this is an sxh addition by owner decision, 2026-12-12
([differences-from-cc.md](differences-from-cc.md#4d-sxh-config-owner-decision-2026-12-12)).
The guide with recipes is
[configuration.md, Quick start](configuration.md#quick-start).

The files are read and written directly, with the validation sxh
applies when it loads them. sxh-daemon does not have to run (the
command also works when a broken setting keeps it from starting), and a
running daemon picks a change up as it does any edit of a file. Like
`sxh plugin` and `sxh mcp`, the command runs in the `sxh-daemon` binary
next to `sxh`.

| Command | Does |
|---|---|
| `sxh config path [--all]` | the path of a scope's file (user by default); `--all` lists every settings file with its scope and state (`not found`, `valid`, `invalid: skipped whole (N errors)`) |
| `sxh config init [--force] [--minimal] [--provider <name>] [--provider-type anthropic\|openai] [--provider-url <url>] [--api-key-env <NAME>] [--model <model>]` | writes a working starter `settings.json` and, in the user scope, the annotated `settings.example.jsonc` beside it (which sxh never reads); an existing file is left alone unless `--force`, which keeps it as `settings.json.bak` (`.bak.N`) |
| `sxh config get <key> [--json] [--show-origin]` | the effective value, or one file's with a scope; a string as it is, a list of strings one per line, the rest as JSON; `--show-origin` prints `scope<TAB>file<TAB>value` for each file that sets the key, highest first; **exit status 1 when the key is not set** |
| `sxh config set <key> <value> [--json\|--string]` | sets one key; the value is JSON when that is valid for the key, else a string |
| `sxh config unset\|rm <key>` | removes one key |
| `sxh config add <key> <values...>` | adds entries to a list of strings (`permissions.allow`, …), each once |
| `sxh config remove <key> <values...>` | removes entries from such a list |
| `sxh config list\|ls [--json] [--show-origin]` | the effective settings (or one file's) as `key = value` lines sorted by key, values as JSON; `--json` prints one object |
| `sxh config keys [pattern] [--json]` | the known keys matching a prefix, a part of the name or a glob: type and choices, `applied` or `stored`, the files that may set it, the first sentence of its description |
| `sxh config describe <key>` | everything sxh knows about one key, the reference page that covers it, and its value now |
| `sxh config edit` | opens the file in `$VISUAL`, `$EDITOR` or `vi` (a new file starts from init's content) and checks it when the editor exits; with errors it prints them and, at a terminal, asks `Fix it now? [Y/n]`; otherwise exit status 1 |
| `sxh config validate [<file>...]` | the files sxh reads here (or one scope's, or the files named) and their problems as `sxh doctor` prints them (`- <file> › <key>: <message>`); **exit status 1 when a file has an error** |

Scope options, on every command that reads or writes a file:
`--scope user|project|local|managed`, or `--user`, `-g`/`--global`
(user, as in Claude Code's former `claude config -g`), `--project`,
`--local`; `--cwd <dir>` names the project. A change goes to the
**user** file unless a scope is given. The managed scope is read-only.
`set`, `unset`, `add`, `remove`, `edit` and `init` take `--restart`:
run `sxh daemon restart` when the change is to a key the daemon reads
at its start.

Key addresses: a key name (`model`, `permissions.allow`), one entry of
a map (`env.NAME`, `modelSettings.<model id>.effortLevel`), or a member
below `providers`, `daemon`, `sandbox` or `hooks`
(`providers.work.baseUrl`, `daemon.http.enabled`), which is checked as
part of that object. A name that itself holds a dot cannot be addressed
below those four: set the object (`sxh config set providers '{…}'`).

After a write the command prints one line that says what changed and
where (`Set model = "gpt-6-luna" in ~/.sxh/settings.json (user)`;
`model is already …` when nothing changed and nothing was written),
then, when they apply: the restart note for a key sxh-daemon reads at
its start (only when a daemon is running), a note when a higher file
sets the same single value and wins, and a warning for an `env` name
that looks like a secret. A secret-looking `env` value is refused in
the project file. The loader's restrictions hold: `providers`, `daemon`
and `autoMode` are refused in project and local files, the managed-only
keys outside the managed files, and a file that cannot be parsed is not
overwritten.

Exit status: 0; 1 for a refused value, an unknown key, a wrong command
line, a key that is not set (`get`) and a file with errors (`validate`,
`edit`).

`sxh daemon start|stop|status|restart|env`:

- `restart [-drain 30s]` restarts sxh-daemon in place (sessions stay
  open, running turns resume) and gives the new daemon the provider key
  variables of this shell: each provider's `apiKeyEnv`, `headerEnv`
  values and `customHeadersEnv`, the web-search key variable, the
  detected `ANTHROPIC_API_KEY`/`OPENAI_API_KEY`, and their `SXH_`
  aliases. Nothing else changes; a variable this shell does not set
  keeps the old daemon's value. It prints the names it carried. Inside
  an sxh session it carries nothing and says so.
- `env [--json]` lists the provider key variables sxh-daemon has, by
  name, with whether each came with its start or a restart and whether
  this shell holds the same value (compared by salted hash). Never a
  value.

## Background sessions

`sxh --bg [prompt]` (or `--background`) creates the session in
sxh-daemon (or continues the one `-r`/`-c` name), applies the session
options, marks it with metadata `background` = `1`, names it after the
prompt's first line when no name was given, sets session config
`background` = `"true"` (the `worktree.bgIsolation` guard, feature
`session_background`), submits the prompt and
prints Claude Code's lines:

```
backgrounded · 93132ea8
  sxh agents             list sessions
  sxh attach 93132ea8    open in this terminal
  sxh logs 93132ea8      show recent output
  sxh stop 93132ea8      stop this session
```

`--bg` with `-p` is Claude Code's error. An untrusted folder is
refused (run `sxh` there once and accept the trust prompt). `sxh stop`
sets `background` to `stopped`; `sxh rm` archives the session.

When no daemon runs, `sxh attach <id>` starts it before it looks the
session up, and `sxh agents --json` starts it when the data directory
holds a store, so the sessions of before a reboot are found and listed
(`--no-autostart`, the autostart preference and the version policy keep
the daemon off). `logs`, `stop` and `rm` answer `No session matching`
until a daemon runs.

### Shell jobs: `--bg --exec`

`sxh --bg --exec <command>` (or `--exec=<command>`) starts a background
shell job, as Claude Code 2.1.346 does: a new session whose job is the
command (`session.shell {async, job}`, features `shell_async` and
`shell_terminal`). Everything after `--exec` is the command. It prints
`backgrounded · <id> · <name or command>` and the four rows above;
`sxh agents` lists the job, `sxh logs <id>` shows its output and
`sxh stop <id>` stops it.

| Command line | Result |
|---|---|
| `sxh --bg --exec` | `--exec requires a command.`, status 1 |
| `sxh --bg hello --exec make` | `--exec can't follow "hello", so nothing was started. Remove it, also if an alias adds it: sxh --bg --exec <command>`, status 1 |
| `sxh --bg --model x --exec make` | `warning: --exec ignores --model (only --name composes)`, then the job starts |
| `sxh --bg --name build --exec make` | the job is named `build` |
| `sxh --exec make` (no `--bg`) | `error: unknown option '--exec'`, as in Claude Code |

### Claude Code's fleet and runner flags

| Flag | Claude Code 2.1.346 | sxh |
|---|---|---|
| `--exec <command>` | only with `--bg`: a background shell job | the same (above) |
| `--hard-fail`, `-m <value>`, `--routine <name>` | `error: unknown option`; with `--bg` the job is listed and fails at once with that error | `error: unknown option '<flag>'`, status 1, also with `--bg` |
| `--nested-model-access`, `--nested-model-allow <models>`, `--nested-model-call-budget <n>` | options of `claude self-hosted-runner`, which runs an organization's claude.ai cloud sessions | `sxh self-hosted-runner` checks them with Claude Code's texts (the budget is a whole number from 0 to 999999999; `--nested-model-access` needs the allow list and excludes `--proxy-authorization-*` and `ANTHROPIC_UNIX_SOCKET`), asks for the environment secret, and then stops with status 2: sxh has no cloud sessions, so there is no service for a runner to register with |

## Deep links

A link opens sxh in a terminal with a prompt waiting in the prompt box, as
Claude Code's `claude-cli://` links do:

```text
sxh-cli://open?q=<prompt>&cwd=<absolute folder>&repo=<owner/repo>
sxh-cli://install-plugin?plugin=<name>&marketplace=<source>
```

| Part | Meaning |
|---|---|
| `q` | the prompt, at most 5,000 characters, no control characters except newline and tab. It is put in the prompt box and never sent: the box is marked `Prompt from an external link · review before pressing Enter` |
| `cwd` | the session's folder: an absolute path without `..`, network paths or invisible characters, at most 4,096 characters |
| `repo` | a GitHub `owner/repo`: the newest local clone sxh has run in (`githubRepoPaths` in `~/.sxh.json`), with `Resolved <repo> from local clones · last fetched …` in the start-up notice. Without a clone, and without `cwd`, the home folder |
| `install-plugin` | fills in `/plugin install <plugin> --marketplace <source>` (default source `anthropics/claude-plugins-official`); the source is a GitHub `owner/repo`, an `https://` URL or a git SSH address, with an optional ref after `%23` or `@` |

`sxh --handle-uri <uri>` handles a link: it checks it (`Deep link error:
<reason>`, status 1), finds a terminal and starts `sxh --deep-link-origin
…` in it. Linux: `$TERMINAL`, `x-terminal-emulator`, then ghostty, kitty,
alacritty, wezterm, gnome-terminal, konsole, xfce4-terminal,
mate-terminal, tilix, xterm. macOS: `deepLinkTerminal` in `~/.sxh.json`,
`TERM_PROGRAM`, then iTerm2, Ghostty, kitty, Alacritty, WezTerm,
Terminal. Without one: `Couldn't open a terminal. Make sure a supported
terminal app is installed.`

An interactive start registers the handler in the background when it is
not registered for this binary: on Linux the desktop entry
`~/.local/share/applications/sxh-url-handler.desktop` and `xdg-mime
default`, on macOS the app `~/Applications/sxh URL Handler.app`. The
setting `disableDeepLinkRegistration: "disable"` turns that off. sxh
registers `sxh-cli`, never Claude Code's `claude-cli`; `--handle-uri`
reads both.

## Session configuration from the command line

The client sends the options as `session.configure` keys
(docs/protocol.md): `permission_mode`, `model`, `effort`,
`system_prompt`, `system_prompt_replace`, `append_system_prompt`
(feature `system_prompt_flags`), `tools` (feature `session_tools`),
`extensions` (`--safe-mode`), `auto_compact`, `auto_compact_ratio`,
`settings`, `setting_sources`, `profile`, and `mcp_config`,
`strict_mcp_config` (the MCP area's keys), and the keys of the
options above (`betas`, `thinking_display`, `ignore_persisted_trust`,
`slash_commands`, `mcp_non_interactive`, `managed_settings`,
`plan_mode_required`, `plan_mode_instructions`,
`subagent_append_system_prompt`, `exclude_dynamic_sections`,
`json_schema`, `agents`, `plugin_dirs`, `plugin_dirs_no_mcp`,
`permission_prompt_tool`, `mcp_channels`, `system_prompt_snapshot`,
`project_config_root`, `instruction_dirs`, `brief`, `advisor_model`,
and `agent_teams` for `--agent-teams` or
`CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1` in the shell).
A key whose feature sxh-daemon does not advertise answers with the
option's name. `--allowedTools` and
`--disallowedTools` become session permission rules; the daemon's
`disallowed_tools` key, which removes tools from the offer, is there for
other clients.

## Mistyped subcommands

A first word one letter away from a subcommand is refused, as in Claude
Code, instead of being sent as a prompt:

```
× unknown command "mcpp"
  └ Did you mean sxh mcp?

Run sxh --help to list commands, or sxh -p "mcpp" to send as a prompt.
```

## Reduced modes

The three modes are Claude Code 2.1.339's (captured live). The session
config key `reduced_mode` (`bare` or `safe`, feature `reduced_mode`)
tells sxh-daemon which one applies.

| Mode | What the session gets |
|---|---|
| `--bare` | The tools `Bash`, `Edit`, `Read` (unless `--tools` names others); no hooks, no auto memory, no background tasks; no MCP servers except `--mcp-config`; user and project skills, commands and agents are not listed (a command typed by name still runs); bundled and plugin skills stay. The system prompt is Claude Code's bare one (the identity line, then `CWD: <dir>` and `Date: <YYYY-MM-DD>`, then any `--append-system-prompt` text), no git status and no per-turn notice is sent (see [Turns](protocol/turns.md#notices-under-claude_code_disable_attachments-and-in-bare-mode)). No banner. |
| `--safe-mode` | All tools, but no customization: no instruction files (CLAUDE.md, AGENTS.md, rules), no user or project skills, commands, agents, hooks, plugins or MCP servers, `--agents` is ignored, no auto memory; the TUI uses the built-in themes and key bindings and only a managed status line. Bundled skills stay. The header shows `⚠ Safe mode: all customizations are off (SXH.md, skills, plugins, hooks, MCP, agents, and more)` and how to leave (`Restart without --safe-mode …` or `Unset SXH_SAFE_MODE …`). |
| `--restricted` | No `Bash`, `Monitor`, `WebFetch`, `CronCreate` or `Workflow` (Glob and Grep are offered instead); the file tools stay inside the working directories (`permissions.blockReadsOutsideWorkingDirectories` and `blockWritesOutsideWorkingDirectories`); no user or project skills, agents or MCP servers. `--permission-mode bypassPermissions` is refused: `Error: bypassPermissions not supported in restricted mode`. |

`--setting-sources user|project|local` also decides where skills,
commands, agents and `.mcp.json` servers come from, as in Claude Code.

## Print mode output

`sxh -p --output-format stream-json|json` prints Claude Code's messages,
with the same member names: `system`/`init` (tools, `mcp_servers`,
`slash_commands`, `agents`, `skills`, `plugins`, `permissionMode`,
`output_style`, …), `assistant` and `user` messages with the Anthropic
content blocks, `system`/`hook_started|hook_response` with
`--include-hook-events`, `stream_event` with
`--include-partial-messages`, `system`/`permission_denied` right before
the denied call's error result, and one `result` (`subtype`
`success`, `error_max_turns`, `error_max_budget_usd`,
`error_during_execution`; `num_turns`, `duration_ms`, `usage`,
`modelUsage`, `permission_denials`, `total_cost_usd` when the model has a
price). A turn a provider failure ended is, as in Claude Code 2.1.339,
`subtype` `success` with `is_error` true, `terminal_reason` `api_error`,
the API error text as `result`, `api_error`, `api_error_status` and
`api_error_type`, after Claude Code's synthetic assistant message with
that text (`error`, `is_api_error_message`); text mode prints that text
on standard output, and the exit status is 1. The text output and
`result` are the turn's last assistant text, after its last tool call.
After a completed turn `-p` waits, as Claude Code does, for the
session's background agents, commands and monitors: each notification
turn runs with its own `system/init` and result (text output prints each
result's text, a blank line apart; `json` prints the last result). The
wait ends when nothing runs, or after
`CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS` (default 10 minutes) without
activity; what still runs is then named on standard error.
`/context` prints Claude Code's `## Context Usage` markdown report
(`context_usage` in stream-json) and `/compact` writes Claude Code's
`system/status` and `system/compact_boundary` messages. `json` prints the `result` object alone, or the
whole list with `--verbose`.

`stream-json` also carries Claude Code's task messages for the session's
subagents (`task_type` `local_agent`), background commands (`local_bash`)
and dynamic workflows (`local_workflow`): `system`/`task_started`
(`task_id`, `tool_use_id`, `description`, `subagent_type`,
`is_backgrounded`, `spawn_depth`, `task_type`, `workflow_name`, `prompt`),
`system`/`task_progress` for a working subagent (`usage {total_tokens,
tool_uses, duration_ms}`, `last_tool_name`, `summary`),
`system`/`task_updated` (`patch` with `status`, `end_time`, `error` or
`is_backgrounded`), `system`/`task_notification` when a task ends
(`status` `completed`, `failed` or `stopped`, `summary`, `output_file`,
`usage`, `duration_ms`), and `system`/`background_tasks_changed` with
every live background task after each change. `task_id` is the child
session's id, the process id or the workflow's task id.

Slash commands and skills run in print mode as in Claude Code: `/cost`,
`/context`, `/compact`, `/fast`, `/output-style`, a custom command or a
skill by name; a skill with `context: fork` runs in the foreground and
its messages carry the parent id `forked-command-<name>`. A command that
needs the terminal answers `/<name> isn't available in this environment.`

With `--prompt-suggestions`, stream-json and `--verbose`, a
`{"type":"prompt_suggestion","suggestion":…}` message follows each
successful result. With `--input-format stream-json`,
`SXH_EXIT_AFTER_STOP_DELAY` (`CLAUDE_CODE_EXIT_AFTER_STOP_DELAY`,
milliseconds) ends the run when no message follows a finished turn for
that long. A model the provider's list does not name is reported on
stderr before the run.

Standard input is read up to 10 MiB (`Error: piped stdin input exceeds 10MB. Pass large content as a file path in your prompt instead.`);
the budget of `--max-budget-usd` counts the cost of subagents.

Differences that remain by design: `claude_code_version` carries the sxh
version; `total_cost_usd` is left out when the model has no price list;
`--include-sxh-events` and `--permission-prompts host` are sxh's own.
