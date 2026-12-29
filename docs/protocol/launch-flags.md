# Session keys of Claude Code's launch options

Claude Code 2.1.337's launch options that change a session reach
sxh-daemon as `session.configure` keys (docs/protocol.md, "session").
The client checks the feature in `runtime.capabilities` first and
answers with the option's name when the daemon lacks it. A subagent
inherits each key from the nearest ancestor session that sets it,
unless noted. Values are strings; `""` clears a key.

| Key | Feature | Option | Value and effect |
|---|---|---|---|
| `betas` | `session_betas` | `--betas` | comma-separated beta names, sent as `anthropic-beta` to Anthropic providers |
| `thinking_display` | `thinking_display` | `--thinking-display` | `summarized` or `omitted`: how the provider returns thinking content |
| `ignore_persisted_trust` | `ignore_persisted_trust` | `--ignore-persisted-trust` | `"true"`: remembered permission decisions are not used |
| `slash_commands` | `disable_slash_commands` | `--disable-slash-commands` | `"off"`: no skills or custom commands |
| `plan_mode_required` | `plan_mode_flags` | `--plan-mode-required` | `"true"`: leaving plan mode is refused (-32004 `denied`, "plan mode is required before implementation: …") until a plan is approved |
| `permission_bypass_started` | `plan_bypass_available` | `--allow-dangerously-skip-permissions` | `"true"` only, and only from a caller that may select `bypassPermissions`: the mode is available in the session, so plan mode does not ask (Claude Code: "Session was started with bypass permissions, so plan mode won't ask …"). The daemon sets it itself when the session enters the mode. It does not apply while `plan_entered_by` is `model` (the model entered plan mode with `EnterPlanMode`; cleared by the next mode change) |
| `plan_mode_instructions` | `plan_mode_flags` | `--plan-mode-instructions` | the workflow lines of the plan-mode section (the preamble and the `ExitPlanMode` footer stay) |
| `subagent_append_system_prompt` | `subagent_system_prompt` | `--append-subagent-system-prompt[-file]` | appended to the system prompt of every subagent below the session (not to the session itself) |
| `exclude_dynamic_sections` | `exclude_dynamic_sections` | `--exclude-dynamic-system-prompt-sections` | `"true"`: the per-user sections of the system prompt (the auto-memory section with its directories) leave it and open the first user message in a `<system-reminder>` block, after the user context (the instruction files and the git status are always there, as Claude Code's). No effect with `system_prompt_replace` |
| `entrypoint` | `session_entrypoint` | `-p` / `--print` | `"cli"` (default: the terminal UI) or `"sdk-cli"` (headless), Claude Code's `cc_entrypoint`: a headless session's system prompt opens with Claude Code's SDK identity line ("You are a Claude agent, built on sxh.") and has no `!` guidance. Not inherited by subagents (theirs is the subagent layout) |
| `deny_prompts_setting` | `deny_prompts_setting` | `-p` with `--settings` that carry `permissions.denyInsteadOfPrompting` | `"true"`: the user wrote the setting. A print-mode client puts the setting in its flag settings in any case (nobody answers its prompts), so without this key the daemon reads it as the client's own. The same calls are refused either way; the key only chooses what the model is told: with it, Claude Code's "Permission for this tool use was denied. It requires approval, and this session has no approval surface — nobody can answer a permission prompt here — …"; without it, the reason alone (a subagent or teammate: "Permission to use <tool> has been denied. IMPORTANT: …"). The client sends it only to a daemon with the feature |
| `json_schema` | `structured_output` | `--json-schema` | a JSON Schema object: the session offers `StructuredOutput` (input schema = the schema); a successful call ends the turn; a response without a tool call before it gets "[structured-output-enforce] You MUST call the StructuredOutput tool to complete this request. Call this tool now." once; 5 refused objects (`MAX_STRUCTURED_OUTPUT_RETRIES`) end the turn. The validated input is the tool result's data `structured_output` |
| `agents` | `session_agents` | `--agents` | a JSON object `{name: {description, prompt, tools?, disallowedTools?, model?, …}}`: agent definitions over the file agents (source `flagSettings`) |
| `plugin_dirs`, `plugin_dirs_no_mcp` | `session_plugins` | `--plugin-dir`, `--plugin-dir-no-mcp`, `--plugin-url` | newline-separated plugin directories (a folder of plugins loads each child) loaded for this session only (scope `session`); `_no_mcp` skips their MCP servers; `plugin.list` with the session lists them, status `enabled` |
| `plugin_dirs_person` | `plugin_dirs_person` | `--plugin-dir`, `--plugin-dir-no-mcp`, `--plugin-url` at a terminal | the entries of the two keys above that the person named on the command line (not those of `CLAUDE_CODE_PLUGIN_DIRS`, and nothing when an SDK host drives `sxh` with stream-json input or `--permission-prompt-tool stdio`): under the managed setting `allowManagedPermissionRulesOnly` their plugins keep their allowed-tools. The daemon takes it only from an admin caller at a terminal on the control socket (docs/protocol/extensions.md) |
| `restrict_personal_config` | `restrict_personal_config` | variable `CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG` (`SXH_RESTRICT_PERSONAL_CONFIG`) | `"true"` when the variable is 1, true, yes or on in the environment `sxh` starts in: the person's own files cannot widen the session's permissions (docs/protocol/extensions.md); cannot be cleared |
| `personal_config_fix`, `personal_hooks_off` | `restrict_personal_config` | variables `CLAUDE_CODE_PERSONAL_CONFIG_FIX`, `CLAUDE_CODE_PERSONAL_HOOKS_OFF` (`SXH_…`) | sent with `restrict_personal_config`: the sentence the program that started `sxh` gives for fixing the person's own files (at most 300 characters), and why it kept the person's hooks out (`retry`, `fix`, `launch`, `host`); they change words of the session's notices only |
| `permission_prompt_tool` | `permission_prompt_tool` | `--permission-prompt-tool` | `mcp__<server>__<tool>`: each permission request of the session, after the hooks, is sent to that tool as `{tool_name, input, tool_use_id}`; a text result `{"behavior":"allow"}` approves (decider `tool:<name>`), `{"behavior":"deny","message":…}` denies; an `updatedInput` object in an allow answer is the input the call runs with (as `permission.approve {updated_input}`). `"stdio"` (feature `permission_prompt_tool_stdio`, Claude Code's `--permission-prompt-tool stdio`): no tool is asked; the prompts, questions and plan approvals stay pending for the session's clients (`sxh -p` sends them to its SDK host, [sdk-control](sdk-control.md)), and a non-interactive session is offered AskUserQuestion, EnterPlanMode and ExitPlanMode as with a prompt tool With feature `permission_prompt_tool_at_call`, a tool that no connected server has ends the turn at its first tool call, whether or not that call needs a prompt: the call does not run, no model request follows, and the turn fails with `error_code: "prompt_tool_missing"` and the text `Error: MCP tool <name> (passed via --permission-prompt-tool) not found. Available MCP tools: <list or none>`; a turn that calls no tool completes |
| `mcp_channels` | `session_channels` | `--channels`, `--dangerously-load-development-channels` | newline- or comma-separated `server:<name>` (or a bare name) and `plugin:<name>[@<marketplace>]`: the session receives those servers' `notifications/claude/channel` messages, besides the daemon-wide `mcp.channels` |
| `system_prompt_snapshot` | `system_prompt_snapshot` | `--system-prompt-snapshot` | `"on"` (the default; unset is on, except in a `bare` session): the first rendered system prompt is kept in `<data_dir>/system-prompts/<session>.json` and reused until the session compacts or its history reloads, while the sections that follow the session's state (auto mode, the brief tool, the agents list, the token budget) are still rendered; `"off"` renders it on every request |
| `project_config_root` | `project_config_flags` | `--project-config-root` | a directory: the project settings, agents, skills and instructions come from it instead of the workspace |
| `instruction_dirs` | `project_config_flags` | `--instruction-dirs` | a JSON array of directories whose instruction files are read as well |
| `brief` | `brief_mode` | `--brief` | `"true"`: the `SendUserMessage` tool (`{message, status?}`; the result's data `message`) and the brief-mode section of the system prompt |
| `proactivity_level` | `proactivity_level` | `--proactivity` | `"ask"`, `"default"` or `"proactive"` (`""` clears it; another value is refused): the model is told the level in a reminder inside the conversation (`## Proactivity: low`, `medium` or `high` and the level's rules), once, again when the level or the tools the text names change, and `The proactivity setting announced earlier in this conversation no longer applies. …` when it is cleared. A subagent follows its parent's level. At `"ask"`, an `Edit`, `Write` or `NotebookEdit` call raises its approval in auto mode too. Nothing is sent in a `bare` session, with `CLAUDE_CODE_DISABLE_ATTACHMENTS`, or with `CLAUDE_CODE_DISABLE_PROACTIVITY` (`SXH_DISABLE_PROACTIVITY`) set. The key does not change the permission mode: the client chooses it (sxh asks for `auto` and takes `default` for `ask`, `acceptEdits` for `proactive`, when the daemon refuses auto mode) |
| `advisor_model` | `advisor` | `--advisor` | a model reference: the `Advisor` tool (`{question?}`) sends the transcript to that model; its usage is `usage.recorded` with `purpose: "advisor"` |
| `cli_permission_rules` | `cli_permission_rules` | `--allowedTools`, `--disallowedTools`, `--restricted` | `{"allow": [rules], "deny": [rules]}` in Claude Code's rule syntax: Claude Code's command-line rule source, listed with scope `cli` (`permission.rules.list`). Under `allowManagedPermissionRulesOnly` its deny rules stay in effect and its allow rules do not, while every rule of `--settings` (scope `flag`) is ignored like any settings file's. Approver role. A daemon without the feature gets the rules in the flag settings |
| `managed_settings` | `settings` area | `--managed-settings` | a JSON object: a policy layer over the session's settings |
| `mcp_non_interactive` | MCP area (`mcp_dynamic_config`) | `-p` | `"true"` (approver role): a session nobody watches. The project's `.mcp.json` servers that still wait for approval are used without asking ([mcp](mcp.md#session-configuration-dynamic-scope)), and the session is offered AskUserQuestion, EnterPlanMode and ExitPlanMode only with a permission prompt tool (feature `non_interactive_interactions`, [interactions](interactions.md)) |

## SessionStart hooks at session open (`hooks.session_start`)

`hooks.session_start {session_id}` → `{ran, messages?}` (controller)
runs the session's `SessionStart` hooks now, when they did not run yet
in this daemon's life; a second call, and a call for a subagent's
session, run nothing (`ran: 0`). A call made while another runs waits
for it. The source is the one the first turn would give (`startup`,
`resume`, `fork`, `clear`). What the hooks say joins the context of the
session's next turn, and their rows are stored at once (before any row
the client adds after the call returns, such as its `/clear` record).
The session's first turn does not run them again. An interactive client
calls it when it opens a session and after `/clear`, as Claude Code runs
these hooks then; a client that does not call it gets them with the
first prompt, as before. The method is listed in
`runtime.capabilities.methods`.

## Setup hooks (feature `setup_hooks`)

`hooks.run_setup {session_id, trigger, session_start?}` → `{context?,
blocked?, reason?}` runs the `Setup` hooks of the session's settings
(Claude Code's `--init`, `--init-only`, `--maintenance`). `trigger` is
`init` or `maintenance` and is the hooks' matcher subject (field
`trigger` of the hook input). Additional context the hooks return is
added to the session's next turn. Controller role.

## Pull-request links (feature `session_pr_links`)

When a `Bash` call of a session prints the URL of a pull request that
`gh pr create` opened, the session's metadata gets `pr_url`,
`pr_number` and `pr_repository` (`owner/name`). `sxh --from-pr <n|url>`
resumes the newest session with that pull request.
