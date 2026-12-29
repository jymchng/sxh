package settings

import "strings"

// What sxh does with each key of Claude Code's schema: applied (the
// daemon acts on the value; the note says how or where) or stored (the
// value is validated, merged, served by settings.get and written by
// settings.update; the note says why sxh does not act on it). A nested
// key takes the entry of its nearest listed ancestor.

type keyStatus struct {
	status string
	note   string
}

func applied(note string) keyStatus { return keyStatus{StatusApplied, note} }
func stored(note string) keyStatus  { return keyStatus{StatusStored, note} }

// Reasons shared by several stored keys.
const (
	whyAccount   = "Needs an Anthropic account, organization or claude.ai service; sxh signs in to none."
	whyRemote    = "Belongs to Claude Code's remote, desktop and cloud sessions, which sxh does not have."
	whyCloudAuth = "sxh reaches models through the daemon's providers (docs/daemon-settings.md), which have no AWS, Google Cloud or proxy credential helper."
	whyClient    = "For clients: served by settings.get; the daemon does not act on it."
	byTUI        = "For clients: the TUI acts on it (the daemon serves it with settings.get)."
	whyVoice     = "sxh has no voice input."
	whyPolicy    = "sxh's managed policy is one folder (/etc/sxh/managed-settings.json and managed-settings.d, or CLAUDE_CODE_MANAGED_SETTINGS_PATH): no MDM source or Windows registry."
	whyHostOnly  = "Read by Claude Code only from the program that starts it (the desktop app, the SDK); sxh has no such host."
	whyUnlisted  = "Stored: validated, merged and served by settings.get."
	whyDaemon    = "Daemon-level: read by sxh-daemon from the user, flag and managed settings (docs/daemon-settings.md), not per session; ignored with a warning in a project, local or profile file."
)

var statusTable = map[string]keyStatus{
	"$schema": stored("Editor support only; no program reads it."),

	// Credentials and providers.
	"customHeadersHelper":        applied("Daemon-level: the header helper of the default provider when that provider names none (user, flag and managed settings); its JSON object of headers is added to the provider's model requests, which then follow no redirect. It never makes a provider, so it causes no request to Anthropic by itself."),
	"apiKeyHelper":               applied("Daemon-level: the key helper of the default provider when that provider names none (user, flag and managed settings; docs/daemon-settings.md)."),
	"proxyAuthHelper":            applied("Daemon-level (user, flag and managed settings): with CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER, its output is the Proxy-Authorization of the daemon's requests through the proxy, kept CLAUDE_CODE_PROXY_AUTH_HELPER_TTL_MS (best guess, docs/differences-from-cc.md)."),
	"awsCredentialExport":        stored(whyCloudAuth),
	"awsAuthRefresh":             stored(whyCloudAuth),
	"gcpAuthRefresh":             stored(whyCloudAuth),
	"otelHeadersHelper":          stored("sxh exports no OpenTelemetry data."),
	"allowedProviders":           stored("Names Anthropic's provider kinds; sxh's providers are the entries of the daemon's `providers` key."),
	"processWrapper":             applied("The corporate launcher: an argv prefix for the processes sxh starts of itself (sxh-daemon and its restart, the pull-request watcher, teammate panes); CLAUDE_CODE_PROCESS_WRAPPER wins when set. Read when sxh-daemon starts."),
	"policyHelper":               applied("Run by sxh-daemon from the managed settings at start and every refreshIntervalMs; its output's managedSettings replace the managed tier (best guess of the helper's exchange, docs/differences-from-cc.md)."),
	"policyHelpers":              applied("Per-OS policy helpers (path, or an inline sh script), with retries, onFailure, outputBehavior and static defaultSettings / default payloads, run by sxh-daemon from the managed settings (best guess of the helper's exchange, docs/differences-from-cc.md)."),
	"wslInheritsWindowsSettings": stored(whyPolicy),
	"parentSettingsBehavior":     applied("How a session's inline managed settings (--managed-settings) meet the managed files: first-wins (default) drops them, merge puts their restrictions under the files'."),
	"managedSourcesBehavior":     stored(whyPolicy),

	// Sessions, transcripts, attribution.
	"cleanupPeriodDays":               applied("Sessions without activity for that many days are deleted with their files (default 30). The sweep is daemon-wide: the user and managed settings count."),
	"desktopSessionCleanupPeriodDays": stored(whyRemote),
	"syncClaudeAiSkills":              stored(whyAccount),
	"syncClaudeAiPlugins":             stored(whyAccount),
	"skillListingMaxDescChars":        applied("Each skill's description in the model's skill listing (with its when_to_use) is cut at this many characters with … (default 1536)."),
	"skillListingBudgetFraction":      applied("The skill listing fits in this share (default 0.01) of the model's context window at 4 characters a token (SLASH_COMMAND_TOOL_CHAR_BUDGET replaces it); past it, the remaining skills are listed by name only."),
	"env":                             applied("Variables of the commands the session runs; they replace inherited values of the same name. Network and provider variables also govern the daemon's requests for the session."),
	"attribution":                     stored("sxh adds no attribution text to commits or pull requests, so there is nothing to change."),
	"attributionProject":              stored(whyAccount),
	"attributionProjectPolicy":        stored(whyAccount),
	"includeCoAuthoredBy":             stored("sxh adds no co-author trailer to commits, so there is nothing to switch off."),
	"includeGitInstructions":          applied("false: the Bash tool's text has no section on git, and the conversation starts without the git status."),
	"fileSuggestion":                  applied("The TUI runs the command for @ completion (stdin {session_id, cwd, hook_event_name, query}; the paths are its stdout lines), under the statusLine hook policy."),
	"respectGitignore":                applied("The TUI's @ completion lists ignored files too when false (workspace.files respect_gitignore, feature workspace_files_ignored)."),
	"breakReminder":                   stored("Claude Code 2.1.337 does not ship the wellbeing nudges (\"Wellbeing settings aren't available in this version\"), so the key has no effect there either."),
	"quietHours":                      stored("Claude Code 2.1.337 does not ship the wellbeing nudges (\"Wellbeing settings aren't available in this version\"), so the key has no effect there either."),

	// Permissions.
	"permissions":                                             applied("See the permissions.* keys."),
	"permissions.allow":                                       applied("Matching tool calls run without asking."),
	"permissions.deny":                                        applied("Matching tool calls are refused. A deny rule of any source beats every allow rule."),
	"permissions.ask":                                         applied("Matching tool calls always ask."),
	"permissions.defaultMode":                                 applied("Permission mode of sessions that have none set; \"manual\" is read as \"default\". bypassPermissions is honoured from the user and managed settings, user profiles and session settings only."),
	"permissions.disableBypassPermissionsMode":                applied("\"disable\" forbids the bypassPermissions mode."),
	"permissions.additionalDirectories":                       applied("Directories the file tools may use besides the workspace root."),
	"permissions.blockReadsOutsideWorkingDirectories":         applied("The file tools refuse reads outside the working directories in every mode; a shell command naming such a path asks. True in any source wins."),
	"permissions.blockFileToolReadsOutsideWorkingDirectories": stored(whyHostOnly),
	"permissions.blockWritesOutsideWorkingDirectories":        applied("The file tools refuse writes outside the working directories (and to settings files inside them) in every mode, with Claude Code's text; no allow rule lifts it; the session's plan file, job folder and project memory are let through. true in any source wins and latches for the session."),
	"permissions.blockReadsExemptPaths":                       stored(whyHostOnly),
	"permissions.workingDirectoriesAsGiven":                   stored(whyHostOnly),
	"permissions.workingDirectoriesExclude":                   stored(whyHostOnly),
	"permissions.disableAutoMode":                             applied("\"disable\" turns the auto mode off: sessions cannot select it and do not start in it."),
	"permissions.webFetchAllowRulesSkipAsk":                   applied("Managed settings only: a WebFetch(domain:…) allow rule that covers the site answers before the ask rules, so an ask rule on WebFetch asks only about the other sites. Deny rules still win."),
	"permissions.denyInsteadOfPrompting":                      applied("A call that would prompt is denied at once with Claude Code's text after rules, mode, classifier and PermissionRequest hooks; 20 refusals in a row cancel the turn; AskUserQuestion and the plan mode tools are not offered; MCP elicitations are cancelled; subagents inherit it."),
	"additionalDirectoryConfigRoots":                          stored(whyHostOnly),

	// Models.
	"model":                  applied("Model of sessions that have none set: an alias, a model id or provider/model. Below /model, --model and the ANTHROPIC_MODEL (SXH_ANTHROPIC_MODEL) environment variable, above ANTHROPIC_DEFAULT_MODEL."),
	"fallbackModel":          applied("The models a turn switches to, in order, when its model stays overloaded (two consecutive 503/529 or 5xx answers) or is not available (unknown model, no access), with Claude Code's notice (model.fallback notice); \"default\" is the default model, references are provider/model, aliases or ids; models outside availableModels or in deniedModels are skipped. --fallback-model (the flag scope) wins over every file. The next turn tries the main model again. Without it the provider's fallback_model applies."),
	"availableModels":        applied("The models a session may select: session.configure refuses the others and a settings \"model\" outside the list is ignored. The default model stays available unless enforceAvailableModels is true. A managed value replaces every other source's."),
	"enforceAvailableModels": applied("With true the default model must be in availableModels too. A managed value replaces every other source's."),
	"availableModelsMatch":   applied("\"exact\" makes availableModels entries match one model id instead of a family or a prefix (managed settings)."),
	"deniedModels":           applied("Models no session may select, whatever availableModels says: session.configure refuses them and a settings \"model\" naming one is ignored (managed settings)."),
	"modelOverrides":         stored("sxh maps model names per provider in the daemon's `providers` key (aliases, allowedModels)."),
	"modelPicker":            applied("Shapes model.list for a session (feature model_picker): the rows follow the provider models in their order with their labels and descriptions, or replace them (replaceBuiltInOptions: only the default model stays); availableModels and deniedModels apply to the rows; model.list picker carries the resolved rows."),
	"modelPricing":           applied("Managed settings only. overrides prices a model id at the given USD-per-million-token rates (a longPrompt row for prompts above its size) in place of the daemon's `providers` prices; multiplier scales the price of the other models. Every spend figure follows (/usage, the status line, total_cost_usd, --max-budget-usd)."),
	"modelCatalogUrl":        stored(whyAccount),
	"modelCatalogPublicKey":  stored(whyAccount),
	"defaultMode":            applied("A top-level \"default\" (user and managed settings) starts interactive sessions in manual mode, as Claude Code 2.1.341; other values are ignored."),
	"lockedEffortLevel":      applied("Managed settings only: the effort of every call (instead of /effort, --effort, the environment, effortLevel and the effort of skills and agents), under maxEffortLevel; /effort offers no other level."),
	"effortLevel":            applied("Reasoning effort of sessions that have none set; modelSettings.<model>.effortLevel beats it for that model. As in Claude Code, the user settings' level is left out for the models whose default is medium (Haiku 5.5, Opus and Sonnet 5.5 and 5.6, Fable 5.2, Mythos 5.2)."),
	"maxEffortLevel":         applied("Ceiling of the reasoning effort of every model call, the session's own choice included; the lowest value of any source wins; modelSettings.<model>.maxEffortLevel replaces it for that model."),
	"modelSettings":          applied("Per model: effortLevel is the effort of sessions on that model that have none set (it beats the top-level effortLevel), maxEffortLevel its ceiling. autoCompactWindow is stored."),
	"modelSettings.<model>.autoCompactWindow": applied("The auto-compact window of one model, merged as Claude Code merges it (\"auto\" is the model's own window)."),
	"ultracode":               applied("User turns get the ultracode notices (on, still on, off) and the first loads the workflow-authoring reference (docs/protocol/workflows.md)."),
	"autoCompactWindow":       applied("Lowers the window of the auto-compact threshold (window - min(max output, 20000) - 13000); CLAUDE_CODE_AUTO_COMPACT_WINDOW wins; below 100000 counts as 100000."),
	"advisorModel":            applied("Model of the Advisor tool of sessions that name none with --advisor: the tool is offered when either is set."),
	"fastMode":                applied("Fast mode at the start of a session (docs/protocol/models.md, Fast mode); /fast saves it. sxh -p takes it from --settings and the managed settings only."),
	"fastModePerSessionOptIn": applied("A saved fastMode is ignored: each session starts without fast mode."),
	"alwaysThinkingEnabled":   applied("false: model calls request no reasoning (Anthropic: no thinking; OpenAI-compatible: no reasoning_effort). Absent or true: models that support thinking think by default, as Claude Code (Anthropic adaptive thinking even without an effort). --thinking sets it in the flag scope."),
	"promptCacheTtl":          applied("Prompt cache lifetime (5m or 1h) of the main conversation's requests on an anthropic provider, its compaction, side questions and auto mode classifier included. Unset: 5m, or 1h under ENABLE_PROMPT_CACHING_1H; CLAUDE_CODE_PROMPT_CACHE_TTL wins."),
	"subagentPromptCacheTtl":  applied("Prompt cache lifetime (5m or 1h) of subagents' requests on an anthropic provider. Unset: the agent definition's experimental.cacheTtl, else 5m, or 1h under ENABLE_PROMPT_CACHING_1H; CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL wins."),

	// MCP.
	"enableAllProjectMcpServers":        applied("true approves every server of the project's .mcp.json without asking."),
	"enabledMcpjsonServers":             applied("The .mcp.json servers approved by name; the approval dialog writes it in the local settings file."),
	"disabledMcpjsonServers":            applied("The .mcp.json servers rejected by name; a rejection beats an approval of any scope."),
	"disableClaudeAiConnectors":         stored(whyAccount),
	"managedMcpServers":                 applied("MCP servers the organization delivers (http and sse only, no ${VAR} reference), merged one level deep from the managed sources; they need no allow-list entry."),
	"allowedMcpServers":                 applied("The MCP allow list (serverName, serverCommand or serverUrl entries), joined across sources; a set empty list allows no server outside the organization's own."),
	"deniedMcpServers":                  applied("The MCP deny list, joined across every source; it wins over every allow list and refuses mcp add."),
	"allowManagedMcpServersOnly":        applied("With true in the managed settings, only the managed allowedMcpServers counts."),
	"disableLocalMcpServers":            applied("With true in an administrator's managed settings (not --managed-settings), a stdio server other than a managed-mcp.json entry without ${VAR} loads only if the highest managed allowedMcpServers admits it."),
	"desktopMcpServersListScope":        stored(whyRemote),
	"allowAllClaudeAiMcps":              stored(whyAccount),
	"allowClaudeInChromeWithManagedMcp": stored(whyAccount),

	// Skills, hooks, tools.
	"skillOverrides":                  applied("Per user or project skill: name-only lists it without its description; user-invocable-only hides it from the model but keeps /name; off hides it from both (skills.list reports the override)."),
	"disableBundledSkills":            applied("true removes the bundled skills (dataviz, update-config, verify, debug, simplify, batch, fewer-permission-prompts, loop, run, run-skill-generator, code-review, artifact-design, artifact-diagramming, design-sync) from the \"/\" menu and the model's listing; /doctor stays, /security-review stays typable but hidden from the model. CLAUDE_CODE_DISABLE_BUNDLED_SKILLS does the same."),
	"disableDirectMcpSkills":          applied("true in the managed settings lists and loads no skill of an MCP server and reads none of a connected one; each server keeps its tools. sxh has no plans, so these skills are on unless the managed settings set it. In a user, project or local settings file it has no effect."),
	"disableMcpEvents":                applied("true in the managed settings refuses McpEvents (listing and subscribing) and stops every running MCP event subscription with a notice. sxh has no plans, so MCP events are on unless the managed settings set it."),
	"hooks":                           applied("Hooks by event (command, http, prompt, agent and mcp_tool handlers); the hooks of every source run."),
	"disableAllHooks":                 applied("true in the managed settings runs no hook; true in another file runs only the managed settings' hooks (hooks.list lists the hooks that run). The TUI's status line command does not honour it yet."),
	"allowManagedHooksOnly":           applied("In the managed settings: only the managed settings' hooks run; user, project, local, daemon-config and plugin hooks are ignored."),
	"allowedHttpHookUrls":             applied("URL patterns (* is a wildcard) an http hook may call; when set, an http hook whose URL matches none is not sent. The lists of every settings file merge; a managed hook follows the managed list only."),
	"httpHookAllowedEnvVars":          applied("The environment variables http hook headers may read ($VAR): a hook's allowedEnvVars are cut down to this list. The lists of every settings file merge."),
	"allowManagedPermissionRulesOnly": applied("Only managed settings add allow rules: allow rules of the other settings files, --allowedTools, grants and the daemon config are listed with not_in_effect; prompts offer only once."),
	"worktree":                        applied("baseRef picks the branch point, sparsePaths runs a cone-mode sparse checkout (Claude Code's error and cleanup on failure), symlinkDirectories links folders from the main checkout: for -w, EnterWorktree and agent isolation; bgIsolation blocks writes to the shared checkout in background sessions."),
	"worktree.location":               stored("Read only by Claude Code Desktop for SSH-session worktrees; the CLI, like sxh, does not read it."),
	"disableReplyCheck":               stored("sxh has no reply check."),
	"disableAgentView":                applied("The TUI keeps the hub closed (/hub, ←) and `sxh agents` and --bg exit with the reason; SXH_DISABLE_AGENT_VIEW does the same."),
	"disableRemoteControl":            stored(whyRemote),
	"disableWorkflows":                applied("true removes the Workflow tool, /workflows commands and the authoring skill (managed scope: \"disabled by managed settings\")."),
	"enableWorkflows":                 applied("false removes the Workflow tool, /workflows commands and the authoring skill (default true)."),
	"workflowSizeGuideline":           applied("The size guideline at the end of the Workflow tool's description: small, medium (default), large or unrestricted."),
	"workflowKeywordTriggerEnabled":   applied("false: the ultracode keyword adds no workflow reminder."),
	"skipWorkflowUsageWarning":        stored("sxh's auto mode has no multi-agent workflow usage warning to skip: a workflow call goes through the auto-mode classifier like other writes."),
	"disableArtifact":                 applied("true turns the Artifact tool off."),
	"enableArtifact":                  applied("false turns the Artifact tool off; it is offered when the daemon's HTTP server is on or artifacts.publishDir is set."),
	"disableSkillShellExecution":      applied("Shell expansions of skills and custom commands are not run; each becomes [shell command execution disabled by policy]."),
	"disableWindowsBashCommandSplit":  stored("sxh does not run on Windows."),
	"defaultShell":                    stored("sxh's shell tool runs bash; it has no PowerShell tool."),
	"bashEditDiffEnabled":             applied("After a Bash call the files it changed are diffed and attached as bashEditDiff (also in the PostToolUse tool_response); default on only in auto and bypassPermissions modes; only user, flag or managed settings turn it on elsewhere; CLAUDE_CODE_BASH_EDIT_DIFF wins."),
	"bashOutputMaxChars":              applied("The output a successful shell command sends inline, for the model's Bash tool and the user's ! commands (clamped to 4000-128000; default 30000, or the daemon's tools.shell_output_limit); above it the output is saved and the model gets a preview."),
	"taskOutputMaxChars":              stored("Deprecated in Claude Code 2.1.337, which ignores it too (its TaskOutput tool was removed)."),
	"respondToBashCommands":           applied(byTUI),
	"skipWebFetchPreflight":           applied("true skips the domain safety check before WebFetch, as the daemon's web.fetch.skip_preflight does."),
	"strictPluginOnlyCustomization":   applied("Locks MCP to plugin, managed and enterprise servers when the managed settings set true or a list with \"mcp\"; \"skills\", \"agents\" and \"hooks\" lock those surfaces the same way: the user's, the project's and the local ones do not load."),

	// Status line and display.
	"statusLine":                       applied(byTUI),
	"subagentStatusLine":               applied("The TUI runs the command for the agent panel's rows (JSON on stdin, {id, content} lines back) and shows Claude Code's deprecation notice."),
	"prUrlTemplate":                    applied("The TUI's pull request badge in the footer (gh pr view) links to the template ({host} {owner} {repo} {number} {url})."),
	"footerLinksRegexes":               applied("The TUI adds a footer badge for each match in the turn's output (managed, flag, user and daemon settings only; at most 5; /clear removes them)."),
	"outputStyle":                      applied("Output style of sessions that have none set."),
	"viewMode":                         applied(byTUI),
	"language":                         applied("The language of the replies: Claude Code's \"# Language\" section is added to the system prompt."),
	"feedbackSurveyRate":               stored(whyAccount),
	"feedbackDrafts":                   stored(whyAccount),
	"spinnerTipsEnabled":               applied(byTUI),
	"clawdFileProgressEnabled":         stored("Animates files moving to or from claude.ai connectors; sxh has no claude.ai connectors."),
	"spinnerVerbs":                     applied(byTUI),
	"spinnerTipsOverride":              applied(byTUI),
	"syntaxHighlightingDisabled":       applied(byTUI),
	"maxProseWidth":                    applied(byTUI),
	"spellcheck":                       applied("The TUI underlines misspelled prompt words with aspell, hunspell or ispell (managed, flag, user and daemon settings only)."),
	"terminalTitleFromRename":          applied(byTUI),
	"promptSuggestionEnabled":          applied("The TUI suggests the next prompt after a turn (session.side_query purpose prompt_suggestion)."),
	"emojiCompletionEnabled":           applied(byTUI),
	"awaySummaryEnabled":               applied("The TUI adds a \"※ recap\" when you come back to an idle session (session.side_query purpose away_summary)."),
	"responseComparisonEnabled":        stored(whyAccount),
	"showClearContextOnPlanAccept":     applied("The TUI's plan pane offers \"Yes, clear context and …\": the plan is implemented in a new session in that mode."),
	"askUserQuestionTimeout":           applied(byTUI),
	"dialogExpiry":                     stored("Shown and written by /config (Dialog expiry). It times out dialogs parked for a remote client, which sxh does not have; sxh-daemon's own deadline is daemon.permissions.interactionTimeout."),
	"agent":                            applied("The named agent runs the main thread: its prompt replaces the system prompt, and its model (unless the session set one), effort, memory, tools and disallowedTools apply."),
	"modelProposedGoals":               applied("SetGoal, GetGoal and PauseGoal are offered in interactive main sessions: auto sets the goal directly, alwaysAsk asks the user first (forced when project or local settings set the key), disabled withholds the tools."),
	"companyAnnouncements":             applied(byTUI),
	"tui":                              applied("Both values map to the TUI's alternate-screen renderer: sxh has no main-screen renderer (plan A5, owner decision); the linear layout is --linear or axScreenReader."),
	"prefersReducedMotion":             applied(byTUI),
	"timeFormat":                       applied(byTUI),
	"timeZone":                         applied(byTUI),
	"doneMeansMerged":                  applied("true adds a system-prompt section: a task is done only once its change is merged, a resume is armed, or a self-contained next step is handed over."),
	"totalTokensReminder":              applied("Adds <total_tokens>N tokens left</total_tokens> to the system prompt and after tool results and user prompts (off, infinite, fixed, countdown, padded-countdown); default padded-countdown for the models with Claude Code's total_tokens_reminder capability (not claude-sonnet-5-5 and -5-6, claude-opus-5-5 and -5-6, claude-fable-5-2, claude-mythos-5-2), off for others."),
	"totalTokensReminderBudget":        applied("The padded countdown's budget (default 15000000); CLAUDE_CODE_TOTAL_TOKENS_REMINDER_BUDGET wins."),
	"totalTokensReminderAfterUserTurn": applied("The reminder also follows each regular user prompt and restarts the padded countdown (default true)."),
	"showThinkingSummaries":            applied("false asks the model for its reasoning without the summary (Anthropic thinking.display omitted); the TUI then shows \"∴ Thinking\" without text."),
	"theme":                            applied(byTUI),
	"editorMode":                       applied(byTUI),
	"keybindingFlavor":                 stored("Deprecated in Claude Code 2.1.337 and without effect there: the prompt's word-editing keys always follow readline, as in sxh."),
	"vimInsertModeRemaps":              applied(byTUI),
	"verbose":                          applied(byTUI),
	"preferredNotifChannel":            applied(byTUI),
	"autoScrollEnabled":                applied(byTUI),
	"wheelScrollAccelerationEnabled":   applied("For clients: the TUI ramps the mouse-wheel scroll speed during fast scrolls in fullscreen. Unset, it is on, except in Terminal.app, Ghostty and Rex, where it is off; true turns it on there too, false turns it off everywhere (the daemon serves it with settings.get)."),
	"showTurnDuration":                 applied(byTUI),
	"showMessageTimestamps":            applied(byTUI),
	"terminalProgressBarEnabled":       applied(byTUI),
	"teammateMode":                     applied("For clients: the TUI shows each agent-team teammate in a tmux or iTerm2 pane running `sxh attach` (tmux, iterm2, or auto inside one of them), or in the lead's session (in-process, the default); --teammate-mode wins for the process. sxh-daemon runs the teammate either way (agent teams: CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS, docs/protocol/agents.md §7.3)."),
	"defaultView":                      applied("\"chat\": the TUI runs its sessions in brief mode (session config brief, as --brief) and shows the chat view: \"You\" and \"Claude\" messages without tool calls; ctrl+o shows everything. \"transcript\" is the full view."),
	"axScreenReader":                   applied("The TUI's linear (screen-reader) layout, from the managed, flag, user and daemon settings only."),

	// Plugins and marketplaces.
	"enabledPlugins":               applied("Turns marketplace plugins on or off per scope (internal/plugins/market, /plugin); the cc-plugin-agents-md entry turns that built-in plugin's AGENTS.md loading on or off."),
	"prependPlugins":               applied("Managed: the mods (plugins with a hooks module) seated first, outermost, in the listed order (internal/application/mods_host.go)."),
	"appendPlugins":                applied("Managed: the mods seated after the user's, in the listed order (internal/application/mods_host.go)."),
	"extraKnownMarketplaces":       applied("Marketplaces known in addition to the ones added with /plugin; written by /plugin when a marketplace is added to a settings scope."),
	"additionalMarketplaces":       applied("Alias of extraKnownMarketplaces; a file that sets both keeps extraKnownMarketplaces and gets a warning."),
	"strictKnownMarketplaces":      applied("Managed: only marketplace sources matching an entry may be added or used."),
	"allowedMarketplaces":          applied("Alias of strictKnownMarketplaces."),
	"blockedMarketplaces":          applied("Managed: marketplace sources matching an entry may not be added or used."),
	"pluginRedirects":              applied("Managed: moves users from one plugin id to another once the new marketplace is declared by managed settings, allowed, and lists the plugin."),
	"disableCommandPluginSources":  stored("sxh installs no plugin from a `command` source, with or without this key."),
	"disableSideloadFlags":         applied("Managed: a session refuses --plugin-dir, --plugin-dir-no-mcp, --plugin-url, --agents and a --mcp-config that brings a server."),
	"pluginSuggestionMarketplaces": stored("sxh shows no plugin suggestions from marketplaces."),
	"pluginConfigs":                applied("The options of cc-plugin-agents-md (instructionFiles, projectInstructions) choose which AGENTS.md files load; managed options of cc-plugin-sec-default@builtin (allowManagedModsOnly, allowModsToOverrideDenyRules) set the organization's guard; a mod reads its own options; other plugins' options are stored."),
	"pluginTrustMessage":           applied("Managed: text added to the trust warning /plugin shows before a plugin is installed."),
	"channelsEnabled":              stored(whyAccount),
	"allowedChannelPlugins":        stored(whyAccount),

	// Sign-in and organization.
	"forceLoginMethod":                      stored(whyAccount),
	"forceLoginGatewayUrl":                  stored(whyAccount),
	"gatewayInternalNetworks":               stored(whyAccount),
	"inferenceIdpOidc":                      applied("Daemon-level, managed settings only: with ANTHROPIC_BASE_URL in the same managed env, `sxh auth login` signs in to the identity provider (OIDC, PKCE, http://127.0.0.1:<port>/gateway-sign-in/callback), and the token is the only credential sxh-daemon sends to that gateway (internal/gatewayidp)."),
	"forceLoginOrgUUID":                     stored(whyAccount),
	"allowNestedModelAccessUnderForceLogin": stored(whyAccount),
	"allowedAdminConsoleOrgUUIDs":           stored(whyAccount),
	"forceRemoteSettingsRefresh":            stored(whyAccount),

	// Sandbox.
	"sandbox": applied("Per session, from the merged settings of every scope (Claude Code's precedence; lists add up) over the daemon configuration, with Claude Code's rules on which files may set which key (docs/protocol/sandbox.md). Every member is applied except windows, ripgrep, socatPath and allowNewRepositories (a macOS switch of Claude Code's sandbox: sxh's sandbox already lets a command clone or create a repository inside the project, and protects only the .git/hooks and .git/config of the session's own roots; bwrapPath counts from the managed settings only; credentials.preset \"standard\", the default, hides the known credential stores in the home folder); network.tlsTerminate has no effect, and a credentials entry of mode mask hides the credential as deny does (sxh has no credential masking)."),

	// Compaction, memory, checkpoints.
	"autoCompactEnabled":          applied("false turns off automatic compaction (the session's auto_compact wins); /compact still works."),
	"precomputeCompactionEnabled": applied("When true, from 80% of the effective window the summary is written in the background and used at the threshold (auto-compact on, configured window of at least 200000). Not set: no background summary, as Claude Code 2.1.358 starts none when no feature flag service answers."),
	"precomputeArmTokens":         stored(whyHostOnly),
	"autoCompactRaisedForLoad":    applied("Read and no longer needed (OWN-051; Claude Code 2.1.358, live): the window of a 1M model that nobody configured (400000 tokens) is raised to twice what loads with every request plus the compaction buffer and the answer's room, when that load is over half of its threshold, whatever this key says and in any session; a window set with autoCompactWindow or CLAUDE_CODE_AUTO_COMPACT_WINDOW is never raised. /context shows the raise."),
	"autoCompactOfferAnswer":      stored(whyHostOnly),
	"idleCompaction":              applied("An idle interactive session of at least 200000 tokens is compacted at 90% of a 1-hour prompt cache's lifetime; false turns it off. Claude Code's resume-from-summary path needs a claude.ai subscription and never fires with an API key."),
	"switchModelsOnFlag":          stored(whyAccount),
	"autoContinueAtUsageLimit":    stored(whyAccount),
	"fileCheckpointingEnabled":    applied("false: no file pre-images, so rewind cannot restore files; a non-interactive session honours only the managed value."),
	"todoFeatureEnabled":          applied("false: the terminal client does not draw the task panel; the model keeps its tools."),
	"autoMemoryEnabled":           applied("false at any scope withholds the memory tools and the memory system-prompt section."),
	"autoMemoryDirectory":         applied("The auto-memory directory (~ expanded); ignored in project settings; relative and UNC paths are rejected."),
	"autoDreamEnabled":            applied("true turns on background memory consolidation (auto-dream; off by default): after a turn, 24 hours and 5 sessions after the last consolidation, a background fork consolidates the memory directory; a permission rule that refuses or asks for memory writes skips it, with Claude Code's notice."),
	"plansDirectory":              applied("Plan files go to this folder of the workspace; a value outside it (also through symlinks), with a backslash or naming a reserved folder logs Claude Code's error and keeps the default."),
	"claudeMd":                    applied("The managed text loads as organization-managed instructions, after the managed instruction file and before the managed rules."),
	"claudeMdExcludes":            applied("picomatch globs (dot, ! negation) on the absolute and resolved path skip user, project and local instruction files; managed files are never excluded."),

	// Remote, updates, voice, auto mode.
	"remote":                            stored(whyRemote),
	"autoUpdatesChannel":                applied("sxh update and sxh install follow the channel (latest or stable); sxh publishes one release line, so both name the latest release."),
	"minimumVersion":                    applied("sxh update skips a release below it."),
	"requiredMinimumVersion":            applied("Managed: sxh refuses to start below it, except update, install and doctor."),
	"requiredMaximumVersion":            applied("Managed: sxh update skips a release above it and sxh refuses to start above it."),
	"downloadsMirrorUrl":                applied("Managed: an https URL that replaces the release site of sxh install and sxh update."),
	"voice":                             stored(whyVoice),
	"voiceEnabled":                      stored(whyVoice),
	"skipDangerousModePermissionPrompt": applied("The TUI skips the bypassPermissions warning; in bypassPermissions mode the daemon approves the pending .mcp.json servers without asking (user and managed settings)."),
	"disableAutoMode":                   applied("Same as permissions.disableAutoMode, which Claude Code reads as well."),
	"skipAutoPermissionPrompt":          applied("The TUI leaves out the one-time auto-mode notice (managed, flag, user and daemon settings only)."),
	"useAutoModeDuringPlan":             applied("false in any source stops plan mode from sending what it would ask about to the auto mode classifier."),
	"autoMode":                          applied("The auto mode classifier's rules (allow, soft_deny, hard_deny, environment; \"$defaults\" keeps the built-in entries) and classifyAllShell. Read from the user, flag and managed settings only."),
	"remoteTools":                       stored(whyRemote),
	"sshConfigs":                        stored(whyRemote),
	"sshHostCommands":                   stored(whyRemote),
	"remoteControlAtStartup":            stored(whyRemote),
	"remoteControl":                     stored(whyRemote),
	"isolatePeerMachines":               stored(whyRemote),
	"daemonColdStart":                   stored("Names Claude Code's own background daemon; sxh-daemon is started by its service or by the client."),
	"crossSessionInbound":               applied("Messages from the user's other sessions (SendMessage; not the session's own agents): refuse turns them away, hold queues them without waking the model (they are read at the next turn the user starts), accept and unset deliver them."),
	"remoteMessageReceipts":             stored("Shown and written by /config (Delivery notices to and from cloud and Remote Control sessions). It governs notices about cloud and Remote Control sessions, which sxh does not have."),
	"autoUploadSessions":                stored(whyAccount),
	"inputNeededNotifEnabled":           applied("A waiting approval or question is pushed to the pushNotifications channels when the user is away from the terminal."),
	"agentPushNotifEnabled":             applied("PushNotification sends to the pushNotifications channels (ntfy, a webhook); off, it answers that push is disabled in /config."),
	"disableDeepLinkRegistration":       applied("`disable` stops sxh from registering its sxh-cli:// deep link handler with the operating system at an interactive start (cmd/sxh)."),

	// sxh's own keys.
	KeyDefaultProf: applied("Profile of new sessions whose client names none (user and managed settings)."),
	KeyProviders:   applied(whyDaemon),
	KeyDaemon:      applied(whyDaemon),
	KeyPush:        applied("PushNotification and input-needed pushes go to these channels."),
	KeyTUI:         applied("The terminal's sxh-only preferences (screen reader layout, autostart, …), read and written by the TUI (/config)."),
	KeyArtifacts:   applied("The Artifact tool's static publish directory and its URL."),
	KeyDesignSync:  applied("Turns on DesignSync and names its local design store."),
}

// applyStatus fills Status and Note of a key that was registered without
// them, from the table: the key's own entry, else its nearest ancestor's.
func applyStatus(k *Key) {
	if k.Status != "" {
		return
	}
	name := k.Name
	for {
		if st, ok := statusTable[name]; ok {
			k.Status = st.status
			if k.Note == "" {
				k.Note = st.note
			}
			return
		}
		i := strings.LastIndexByte(name, '.')
		if i < 0 {
			break
		}
		name = name[:i]
	}
	k.Status = StatusStored
	if k.Note == "" {
		k.Note = whyUnlisted
	}
}
