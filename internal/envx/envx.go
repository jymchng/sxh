// Package envx is the one place where sxh resolves the environment
// variables it shares with Claude Code. Every variable whose Claude Code
// name starts with CLAUDE_CODE_, CLAUDE_ or ANTHROPIC_ has an SXH_
// equivalent with identical behaviour (Aliases):
//
//	CLAUDE_CODE_X  ->  SXH_X
//	CLAUDE_X       ->  SXH_X
//	ANTHROPIC_X    ->  SXH_ANTHROPIC_X
//
// When both names are set in the same place, the SXH_ name wins (a name
// set to the empty string counts as unset when the other has a value). Readers
// ask for either name through Lookup, Get or Aliased and receive the
// pair's value; writers of child-process environments use Pair so the
// child sees both names.
//
// Layered resolves a pair layer by layer (highest layer first): the
// first layer that sets either name decides, so a project settings file
// that sets CLAUDE_CODE_MAX_RETRIES overrides SXH_MAX_RETRIES from the
// daemon's launch environment.
package envx

import (
	"os"
	"strings"
)

// Kind says how sxh uses a variable.
type Kind string

const (
	// Read: sxh reads the variable.
	Read Kind = "read"
	// Set: sxh sets the variable for the processes it starts (hooks,
	// MCP servers, monitors, shell commands).
	Set Kind = "set"
)

// Alias is one pair of equivalent names.
type Alias struct {
	SXH    string
	Claude string
	Kind   Kind
	// Note is the one-line meaning (docs/daemon-settings.md lists them).
	Note string
}

// Aliases is the table of equivalent names. docs/daemon-settings.md
// ("Environment variables shared with Claude Code") reproduces it; a test
// fails when a Claude Code name in the source has no entry.
var Aliases = []Alias{
	// Settings, MCP and terminal.
	{"SXH_CUSTOM_HEADERS_HELPER_TTL_MS", "CLAUDE_CODE_CUSTOM_HEADERS_HELPER_TTL_MS", Read, "how long the headers printed by customHeadersHelper are kept, milliseconds (default 300000)"},
	{"SXH_DISABLE_ACCOUNT_DIALOG", "CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG", Read, "1 lets -p --resume go on with a session that began with another API key (as --allow-account-switch)"},
	{"SXH_API_KEY_HELPER_TTL_MS", "CLAUDE_CODE_API_KEY_HELPER_TTL_MS", Read, "how long a key printed by apiKeyHelper is kept, milliseconds (default 300000); a provider's apiKeyHelperTtl wins"},
	{"SXH_RESUME_TOKEN_THRESHOLD", "CLAUDE_CODE_RESUME_TOKEN_THRESHOLD", Read, "conversation size in tokens from which resuming an idle session asks first (default 100000)"},
	{"SXH_RESUME_THRESHOLD_MINUTES", "CLAUDE_CODE_RESUME_THRESHOLD_MINUTES", Read, "idle minutes before the resume size notice applies, when longer than the prompt cache lifetime"},
	{"SXH_BASH_EDIT_DIFF", "CLAUDE_CODE_BASH_EDIT_DIFF", Read, "diff the files a shell command changes for PostToolUse hooks (wins over the bashEditDiffEnabled setting)"},
	{"SXH_MCP_SERVER_NAME", "CLAUDE_CODE_MCP_SERVER_NAME", Set, "name of the MCP server a headersHelper command runs for"},
	{"SXH_MCP_SERVER_URL", "CLAUDE_CODE_MCP_SERVER_URL", Set, "URL of the MCP server a headersHelper command runs for"},
	{"SXH_TMUX_TRUECOLOR", "CLAUDE_CODE_TMUX_TRUECOLOR", Read, "keep 24-bit colour in sxh mcp output inside tmux or screen"},
	{"SXH_EXTRA_METADATA", "CLAUDE_CODE_EXTRA_METADATA", Read, "a JSON object that becomes the \"metadata\" of every request of an anthropic provider (anything else is ignored with a warning; best guess)"},
	{"SXH_STREAM_FIRST_BYTE_TIMEOUT_MS", "CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS", Read, "milliseconds a model request waits for its response headers when shorter than API_TIMEOUT_MS; the attempt then fails as a timeout and is retried (best guess)"},
	{"SXH_SLOW_FIRST_BYTE_MS", "CLAUDE_SLOW_FIRST_BYTE_MS", Read, "milliseconds without response headers after which the daemon logs that the model response is slow (best guess)"},
	{"SXH_ENABLE_STREAM_WATCHDOG", "CLAUDE_ENABLE_STREAM_WATCHDOG", Read, "1 or true: a streamed model response must deliver an event other than a ping within the stream idle timeout (best guess; off by default)"},
	{"SXH_ENABLE_BYTE_WATCHDOG", "CLAUDE_ENABLE_BYTE_WATCHDOG", Read, "0 or false turns the byte idle timeout of model responses off (best guess; on by default)"},
	{"SXH_EXPERIMENTAL_CODE_MODE", "CLAUDE_CODE_EXPERIMENTAL_CODE_MODE", Read, "1 turns on Code Mode (experimental): the model's one tool is REPL, whose JavaScript calls the other tools; 0 anywhere (shell, user, --settings or managed settings) keeps it off; project and local settings can't set it"},
	{"SXH_AUTO_MODE_MODEL", "CLAUDE_CODE_AUTO_MODE_MODEL", Read, "model of the auto mode classifier (an alias, a model id or provider/model), over auto_mode.model"},
	{"SXH_HOOK_HEARTBEAT_INTERVAL_MS", "CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS", Read, "milliseconds between hook.progress heartbeats (heartbeat, elapsed_ms) while an event's hooks run; unset: none (best guess)"},
	{"SXH_ENABLE_PROXY_AUTH_HELPER", "CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER", Read, "run the proxyAuthHelper of the user, flag or managed settings: its output is the Proxy-Authorization of requests through the proxy (best guess)"},
	{"SXH_PROXY_AUTH_HELPER_TTL_MS", "CLAUDE_CODE_PROXY_AUTH_HELPER_TTL_MS", Read, "how long a value printed by proxyAuthHelper is kept, milliseconds (default 300000)"},
	{"SXH_ANTHROPIC_DEFAULT_OPUS_MODEL_SUPPORTED_CAPABILITIES", "ANTHROPIC_DEFAULT_OPUS_MODEL_SUPPORTED_CAPABILITIES", Read, "comma-separated capabilities (effort, xhigh_effort, max_effort, thinking, adaptive_thinking, interleaved_thinking) of the model ANTHROPIC_DEFAULT_OPUS_MODEL pins on an anthropic provider, in place of sxh's guess (best guess)"},
	{"SXH_ANTHROPIC_DEFAULT_SONNET_MODEL_SUPPORTED_CAPABILITIES", "ANTHROPIC_DEFAULT_SONNET_MODEL_SUPPORTED_CAPABILITIES", Read, "comma-separated capabilities (effort, xhigh_effort, max_effort, thinking, adaptive_thinking, interleaved_thinking) of the model ANTHROPIC_DEFAULT_SONNET_MODEL pins on an anthropic provider, in place of sxh's guess (best guess)"},
	{"SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL_SUPPORTED_CAPABILITIES", "ANTHROPIC_DEFAULT_HAIKU_MODEL_SUPPORTED_CAPABILITIES", Read, "comma-separated capabilities (effort, xhigh_effort, max_effort, thinking, adaptive_thinking, interleaved_thinking) of the model ANTHROPIC_DEFAULT_HAIKU_MODEL pins on an anthropic provider, in place of sxh's guess (best guess)"},
	{"SXH_ANTHROPIC_DEFAULT_FABLE_MODEL_SUPPORTED_CAPABILITIES", "ANTHROPIC_DEFAULT_FABLE_MODEL_SUPPORTED_CAPABILITIES", Read, "comma-separated capabilities (effort, xhigh_effort, max_effort, thinking, adaptive_thinking, interleaved_thinking) of the model ANTHROPIC_DEFAULT_FABLE_MODEL pins on an anthropic provider, in place of sxh's guess (best guess)"},
	{"SXH_ANTHROPIC_CUSTOM_MODEL_OPTION", "ANTHROPIC_CUSTOM_MODEL_OPTION", Read, "a model id; read only for ANTHROPIC_CUSTOM_MODEL_OPTION_SUPPORTED_CAPABILITIES (sxh's model picker lists the provider's models)"},
	{"SXH_ANTHROPIC_CUSTOM_MODEL_OPTION_SUPPORTED_CAPABILITIES", "ANTHROPIC_CUSTOM_MODEL_OPTION_SUPPORTED_CAPABILITIES", Read, "the same for the model ANTHROPIC_CUSTOM_MODEL_OPTION names"},
	{"SXH_MANAGED_SETTINGS_PATH", "CLAUDE_CODE_MANAGED_SETTINGS_PATH", Read, "folder of the managed settings (managed-settings.json, managed-settings.d, managed-mcp.json, .claude/skills, .claude/agents) in place of the machine's policy folder, or a managed .json file; read only from the environment of sxh-daemon and of the sxh command, never from settings files or a client's launch environment (best guess, docs/differences-from-cc.md)"},
	// Model API (Anthropic provider).
	{"SXH_ANTHROPIC_API_KEY", "ANTHROPIC_API_KEY", Read, "API key of the anthropic provider (discovered provider, or an anthropic provider without api_key_env)"},
	{"SXH_ANTHROPIC_BASE_URL", "ANTHROPIC_BASE_URL", Read, "base URL of an anthropic provider that configures none"},
	{"SXH_ANTHROPIC_CUSTOM_HEADERS", "ANTHROPIC_CUSTOM_HEADERS", Read, "extra request headers (\"Name: Value\" lines) of an anthropic provider that configures none"},
	// Model request behaviour.
	{"SXH_MAX_OUTPUT_TOKENS", "CLAUDE_CODE_MAX_OUTPUT_TOKENS", Read, "max_tokens of every model call (default: the model's default output limit; capped at the model's upper limit)"},
	{"SXH_MAX_RETRIES", "CLAUDE_CODE_MAX_RETRIES", Read, "retries of a failed model request (default 10, at most 15)"},
	{"SXH_DISABLE_NONSTREAMING_FALLBACK", "CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK", Read, "a model response stream that fails is retried as a stream, not sent again without streaming (Anthropic providers)"},
	{"SXH_OVERLOADED_RETRY_BASE_DELAY_MS", "CLAUDE_CODE_OVERLOADED_RETRY_BASE_DELAY_MS", Read, "base backoff of overloaded (529/503) retries, milliseconds"},
	{"SXH_OVERLOADED_RETRY_MAX_DELAY_MS", "CLAUDE_CODE_OVERLOADED_RETRY_MAX_DELAY_MS", Read, "backoff cap of overloaded retries, milliseconds"},
	{"SXH_STREAM_IDLE_TIMEOUT_MS", "CLAUDE_STREAM_IDLE_TIMEOUT_MS", Read, "stream idle timeout in milliseconds (raised to 5 min, no upper limit); SXH_STREAM_IDLE_TIMEOUT (a duration, taken as is) wins over both"},
	{"SXH_DISABLE_RESPONSE_COMPRESSION", "CLAUDE_CODE_DISABLE_RESPONSE_COMPRESSION", Read, "ask servers for uncompressed responses"},
	{"SXH_DISABLE_FEATURE_FLAGS", "CLAUDE_CODE_DISABLE_FEATURE_FLAGS", Read, "true: Claude Code's flag-gated features take their off state; in sxh it turns off the holdsTools early send (OWN-046)"},
	{"SXH_CUSTOM_OAUTH_URL", "CLAUDE_CODE_CUSTOM_OAUTH_URL", Read, "any value turns off the holdsTools early send, as in Claude Code (sxh has no Anthropic account sign-in)"},
	{"SXH_USE_BEDROCK", "CLAUDE_CODE_USE_BEDROCK", Read, "true turns off the holdsTools early send, as for a non-first-party provider in Claude Code (sxh picks providers in its config)"},
	{"SXH_USE_VERTEX", "CLAUDE_CODE_USE_VERTEX", Read, "true turns off the holdsTools early send, as for a non-first-party provider in Claude Code"},
	{"SXH_USE_FOUNDRY", "CLAUDE_CODE_USE_FOUNDRY", Read, "true turns off the holdsTools early send, as for a non-first-party provider in Claude Code"},
	{"SXH_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_AWS", Read, "true turns off the holdsTools early send, as for a non-first-party provider in Claude Code"},
	{"SXH_USE_ANTHROPIC_GOOGLE_CLOUD", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", Read, "true turns off the holdsTools early send, as for a non-first-party provider in Claude Code"},
	{"SXH_USE_MANTLE", "CLAUDE_CODE_USE_MANTLE", Read, "true turns off the holdsTools early send, as for a non-first-party provider in Claude Code"},
	{"SXH_DISABLE_NONESSENTIAL_TRAFFIC", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", Read, "any value turns the auto-updater and the holdsTools early send off (sxh sends no telemetry); a true value turns /feedback and /bug off, as Claude Code 2.1.351; plugin installs leave the plugin's dependencies out, as Claude Code does"},
	{"SXH_PLUGIN_CACHE_DIR", "CLAUDE_CODE_PLUGIN_CACHE_DIR", Read, "the user's plugins folder (installed_plugins.json, known_marketplaces.json, cache/, marketplaces/, data/) instead of <user dir>/plugins"},
	{"SXH_PLUGIN_MCPB_DIR", "CLAUDE_CODE_PLUGIN_MCPB_DIR", Read, "the folder plugins' MCPB (.mcpb, .dxt) server bundles are unpacked in, instead of <plugins folder>/mcpb"},
	// Proxy and TLS.
	{"SXH_HTTPS_PROXY", "CLAUDE_CODE_HTTPS_PROXY", Read, "last-resort HTTPS proxy of the proxy variables derived for shell commands (npm, Yarn, JVM, ...)"},
	{"SXH_HTTP_PROXY", "CLAUDE_CODE_HTTP_PROXY", Read, "last-resort HTTP proxy of the proxy variables derived for shell commands"},
	{"SXH_CERT_STORE", "CLAUDE_CODE_CERT_STORE", Read, "trust sources (\"bundled\", \"system\"); both mean the system store"},
	{"SXH_CLIENT_CERT", "CLAUDE_CODE_CLIENT_CERT", Read, "client certificate (PEM) for mutual TLS"},
	{"SXH_CLIENT_KEY", "CLAUDE_CODE_CLIENT_KEY", Read, "client key (PEM) for mutual TLS"},
	{"SXH_CLIENT_KEY_PASSPHRASE", "CLAUDE_CODE_CLIENT_KEY_PASSPHRASE", Read, "passphrase of an encrypted client key"},
	// Agents and hooks.
	{"SXH_STOP_HOOK_BLOCK_CAP", "CLAUDE_CODE_STOP_HOOK_BLOCK_CAP", Read, "consecutive Stop-hook blocks honoured (default 8)"},
	{"SXH_SUBAGENT_EFFORT", "CLAUDE_CODE_SUBAGENT_EFFORT", Read, "default effort of subagents (agents.subagent_effort)"},
	{"SXH_SUBAGENT_MODEL", "CLAUDE_CODE_SUBAGENT_MODEL", Read, "default model of subagents (agents.subagent_model): an alias sonnet, opus, haiku or fable, a model id, or inherit"},
	{"SXH_SUBAGENT_NO_SMALL_MODELS", "CLAUDE_CODE_SUBAGENT_NO_SMALL_MODELS", Read, "no subagent runs on a sonnet or haiku model: the provider's opus, else the parent's model, else the subagent is not started (agents.subagent_no_small_models; every provider in sxh)"},
	{"SXH_SUBAGENT_MODEL_FORCE", "CLAUDE_CODE_SUBAGENT_MODEL_FORCE", Read, "the default subagent model wins over the Agent call's model and the agent definition's (agents.subagent_model_force)"},
	{"SXH_MAX_SUBAGENT_SPAWN_DEPTH", "CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH", Read, "how many levels of subagents may nest below the main session (agents.max_depth, default 3; 1 disables nesting; digits only)"},
	{"SXH_MAX_CONCURRENT_SUBAGENTS", "CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS", Read, "running subagents of one session tree (agents.max_parallel, default 64, 32 with 4 GB of memory or less; digits only)"},
	{"SXH_EXPERIMENTAL_AGENT_TEAMS", "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS", Read, "1 turns agent teams on for interactive sessions (agents.agent_teams; also read from the session's settings env, and the client's --agent-teams): the Agent tool's name spawns a teammate, team files under ~/.sxh/teams and ~/.sxh/tasks; never in -p"},
	{"SXH_FORK_SUBAGENT", "CLAUDE_CODE_FORK_SUBAGENT", Read, "0 turns fork mode off: the model cannot start a fork and an interactive session offers run_in_background (agents.disable_fork); /subtask still forks"},
	{"SXH_TMUX_SESSION", "CLAUDE_CODE_TMUX_SESSION", Set, "the tmux session `sxh -w --tmux` opened this client in; the client shows `tmux session: <name> · detach with <prefix> d` at start"},
	{"SXH_TMUX_PREFIX", "CLAUDE_CODE_TMUX_PREFIX", Set, "the tmux prefix key of that session (`C-b`), named in the start notice"},
	{"SXH_TMUX_PREFIX_CONFLICTS", "CLAUDE_CODE_TMUX_PREFIX_CONFLICTS", Set, "1 when the tmux prefix is a key the prompt uses too: the notice says to press the prefix twice"},
	{"SXH_DISABLE_BACKGROUND_TASKS", "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS", Read, "nothing runs in the background: subagents run in the foreground, Bash has no run_in_background, Ctrl+B (tool.background) answers \"Background tasks are disabled in this session.\", and no command or MCP call is moved (agents.disable_background_tasks; also read from the session's settings env)"},
	{"SXH_MAX_TOOL_USE_CONCURRENCY", "CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY", Read, "how many tool calls of one turn run at the same time (1 to 10, default 10)"},
	{"SXH_MCP_AUTO_BACKGROUND_MS", "CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS", Read, "milliseconds after which a running MCP tool call of the main conversation or a fork moves to the background (0 = never; default 120000; wins over mcp.auto_background)"},
	{"SXH_DISABLE_MCP_TASKS", "CLAUDE_CODE_DISABLE_MCP_TASKS", Read, "1 keeps every MCP tool call in the foreground: none moves to the background as an MCP task (also read from the session's settings env)"},
	{"SXH_AUTO_BACKGROUND_TASKS", "CLAUDE_AUTO_BACKGROUND_TASKS", Read, "lets MCP tool calls move to the background in a session nobody watches (-p, the SDK), where they otherwise never do"},
	{"SXH_DISABLE_ATTACHMENTS", "CLAUDE_CODE_DISABLE_ATTACHMENTS", Read, "any value turns attachments off, as bare mode does: an @ mention in a prompt is sent as the text typed, not read, and the SendMessage tool moves nothing a running background subagent is running; of the per-turn notices only the agent types, environment, model, output style and language are sent (no deferred tools, skill listing, MCP instructions, plan mode, task or token reminders)"},
	{"SXH_DISABLE_ENVIRONMENT_INFO", "CLAUDE_CODE_DISABLE_ENVIRONMENT_INFO", Read, "1 leaves the `# Environment` block (working directory, git, platform, shell, OS) and the model line out of what the model is sent (Claude Code 2.1.353)"},
	{"SXH_DISABLE_CURRENT_DATE", "CLAUDE_CODE_DISABLE_CURRENT_DATE", Read, "1 leaves the date (\"Today's date is …\", and the notice when the day changes) out of what the model is sent (Claude Code 2.1.353)"},
	{"SXH_DISABLE_CRON", "CLAUDE_CODE_DISABLE_CRON", Read, "scheduled tasks are off: CronCreate is not offered, no schedule or wake-up of the session fires, CronList says so and CronDelete can still remove jobs"},
	{"SXH_NEW_INIT", "CLAUDE_CODE_NEW_INIT", Read, "1 makes /init Claude Code's interactive variant: it asks what to set up (AGENTS.md, CLAUDE.local.md, skills, hooks) and proposes before writing (read by sxh-daemon)"},
	{"SXH_DISABLE_EXPLORE_PLAN_AGENTS", "CLAUDE_CODE_DISABLE_EXPLORE_PLAN_AGENTS", Read, "leave out the built-in Explore and Plan agents (agents.disable_explore_plan)"},
	{"SXH_AGENT_SDK_DISABLE_BUILTIN_AGENTS", "CLAUDE_AGENT_SDK_DISABLE_BUILTIN_AGENTS", Read, "leave out every built-in agent in a non-interactive session (agents.disable_builtin)"},
	{"SXH_WEB_FETCH_AGENT", "CLAUDE_CODE_WEB_FETCH_AGENT", Read, "add the built-in web-fetch agent (agents.web_fetch_agent); off with SXH_SIMPLE or SXH_DISABLE_WEB_FETCH"},
	{"SXH_REPORT_FINDINGS", "CLAUDE_CODE_REPORT_FINDINGS", Read, "/code-review runs in the conversation and reports with the ReportFindings tool instead of a forked subagent's reply"},
	// Compaction and context (internal/history, internal/application).
	{"SXH_AUTO_COMPACT_WINDOW", "CLAUDE_CODE_AUTO_COMPACT_WINDOW", Read, "auto-compact window in tokens (\"400k\", \"1m\"; at least 100000); wins over the autoCompactWindow settings"},
	{"SXH_DISABLE_COMPACT", "DISABLE_COMPACT", Read, "turn automatic and manual compaction off (session.compact answers compact_disabled)"},
	{"SXH_DISABLE_AUTO_COMPACT", "DISABLE_AUTO_COMPACT", Read, "turn automatic compaction off"},
	{"SXH_AUTOCOMPACT_PCT_OVERRIDE", "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE", Read, "auto-compact threshold as a percent of the effective window (1-100; never above the effective window minus 13000)"},
	{"SXH_BLOCKING_LIMIT_OVERRIDE", "CLAUDE_CODE_BLOCKING_LIMIT_OVERRIDE", Read, "context size at which a request is not sent, tokens (default: window minus the answer room minus 3000)"},
	{"SXH_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT", "CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT", Read, "an unknown model's window waits for the provider's refusal instead of compacting at the threshold"},
	{"SXH_IDLE_COMPACT_MIN_TOKENS", "CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS", Read, "smallest conversation idle compaction handles, tokens (default 200000, at least 100000)"},
	{"SXH_TOTAL_TOKENS_REMINDER", "CLAUDE_CODE_TOTAL_TOKENS_REMINDER", Read, "mode of the <total_tokens> reminder (off, infinite, fixed, countdown, padded-countdown); wins over totalTokensReminder"},
	{"SXH_TOTAL_TOKENS_REMINDER_BUDGET", "CLAUDE_CODE_TOTAL_TOKENS_REMINDER_BUDGET", Read, "starting budget of the padded-countdown reminder, tokens (default 15000000); wins over totalTokensReminderBudget"},
	{"SXH_TOTAL_TOKENS_REMINDER_AFTER_USER_TURN", "CLAUDE_CODE_TOTAL_TOKENS_REMINDER_AFTER_USER_TURN", Read, "reminder after each user prompt and re-anchored padded countdown (default on); wins over totalTokensReminderAfterUserTurn"},
	{"SXH_DISABLE_REFUSAL_RETRY", "CLAUDE_CODE_DISABLE_REFUSAL_RETRY", Read, "a turn ends at the first response the model's safeguards stop; by default the model is asked once to go on"},
	{"SXH_SKIP_PROMPT_HISTORY", "CLAUDE_CODE_SKIP_PROMPT_HISTORY", Read, "1: neither the prompts nor the new sessions of this sxh are saved, in the terminal and with -p"},
	{"SXH_DISABLE_FAST_MODE", "CLAUDE_CODE_DISABLE_FAST_MODE", Read, "no fast mode: /fast is refused and requests never ask for fast output"},
	{"SXH_ENABLE_PROMPT_SUGGESTION", "CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION", Read, "prompt suggestions in the terminal: true turns them on, false off, when promptSuggestionEnabled is not set (default off)"},
	// Thinking (internal/usage/thinking.go, the terminal's Alt+T).
	{"SXH_EFFORT_LEVEL", "CLAUDE_CODE_EFFORT_LEVEL", Read, "effort of every model call of the session, over the session's /effort and the settings (auto or unset: the model's default), clamped by maxEffortLevel; a per-turn effort (ultrathink) still wins; --effort does not set it"},
	{"SXH_MAX_THINKING_TOKENS", "MAX_THINKING_TOKENS", Read, "thinking budget of models that take one (above 0 turns thinking on, 0 turns it off); --thinking and the session's Alt+T switch win, it wins over alwaysThinkingEnabled; --max-thinking-tokens sets it"},
	{"SXH_DISABLE_THINKING", "CLAUDE_CODE_DISABLE_THINKING", Read, "no thinking in any model request, over every other thinking control"},
	{"SXH_DISABLE_ADAPTIVE_THINKING", "CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING", Read, "the 4.6 models (opus-4-6, sonnet-4-6) take a thinking budget instead of adaptive thinking"},
	{"SXH_DISABLE_CLAUDE_API_SKILL", "CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL", Read, "no built-in claude-api skill"},
	{"SXH_DISABLE_SUBAGENT_HANDBACK", "CLAUDE_CODE_DISABLE_SUBAGENT_HANDBACK", Read, "subagents report with their final text, not through SubagentHandback (also agents.disable_subagent_handback)"},
	{"SXH_FORWARD_SUBAGENT_TEXT", "CLAUDE_CODE_FORWARD_SUBAGENT_TEXT", Read, "sxh -p with stream-json: every text and thinking block of the subagents, as --forward-subagent-text"},
	{"SXH_DISABLE_ULTRATHINK", "CLAUDE_CODE_DISABLE_ULTRATHINK", Read, "the ultrathink keyword no longer raises a turn's effort (and is not coloured)"},
	// Dynamic workflows (docs/protocol/workflows.md).
	{"SXH_DISABLE_BUNDLED_SKILLS", "CLAUDE_CODE_DISABLE_BUNDLED_SKILLS", Read, "no bundled skills (but /doctor; /security-review stays typable but is hidden from the model) or built-in workflows (deep-research, the workflow-authoring skill), as the disableBundledSkills setting"},
	{"SXH_DISABLE_ARTIFACT", "CLAUDE_CODE_DISABLE_ARTIFACT", Read, "turns the Artifact tool off"},
	{"SXH_DISABLE_NOTIFICATION_PRESENCE_CHECK", "CLAUDE_CODE_DISABLE_NOTIFICATION_PRESENCE_CHECK", Read, "PushNotification skips the terminal focus and recent-keypress check"},
	{"SXH_AUTO_CONNECT_IDE", "CLAUDE_CODE_AUTO_CONNECT_IDE", Read, "connect to the editor at startup (true) or never (false), over the global autoConnectIde"},
	{"SXH_SSE_PORT", "CLAUDE_CODE_SSE_PORT", Read, "port of the editor's extension that launched sxh in its terminal: sxh connects to it at startup"},
	{"SXH_IDE_SKIP_VALID_CHECK", "CLAUDE_CODE_IDE_SKIP_VALID_CHECK", Read, "every running editor counts as valid for /ide, whatever its workspace"},
	{"SXH_IDE_SKIP_AUTO_INSTALL", "CLAUDE_CODE_IDE_SKIP_AUTO_INSTALL", Read, "/ide never installs the editor extension (as autoInstallIdeExtension false)"},
	{"SXH_DISABLE_UNCHECKED_ACTIONS_ERROR", "CLAUDE_CODE_DISABLE_UNCHECKED_ACTIONS_ERROR", Read, "-p: calls auto mode could not check do not make the result an error (exit 0)"},
	{"SXH_ANTHROPIC_UNIX_SOCKET", "ANTHROPIC_UNIX_SOCKET", Read, "sxh self-hosted-runner: refused together with --nested-model-access, as in Claude Code (sxh sends no model calls through it)"},
	{"SXH_DISABLE_WORKFLOWS", "CLAUDE_CODE_DISABLE_WORKFLOWS", Read, "remove the Workflow tool and /workflows (settings.disableWorkflows)"},
	{"SXH_WORKFLOWS", "CLAUDE_CODE_WORKFLOWS", Read, "0 or false turns dynamic workflows off"},
	{"SXH_WORKFLOW_MAX_CONCURRENT_AGENTS", "CLAUDE_CODE_WORKFLOW_MAX_CONCURRENT_AGENTS", Read, "agents a workflow runs at once (1 to 256; default min(16, max(2, CPUs-2)))"},
	{"SXH_WORKFLOW_PREFIX_STAGGER_MS", "CLAUDE_CODE_WORKFLOW_PREFIX_STAGGER_MS", Read, "how long a workflow's agents wait at most for the first response of the agent that shares their prompt prefix, in milliseconds (default 5000; 0: they do not wait)"},
	{"SXH_WORKFLOW_SUBAGENT_MODEL", "CLAUDE_CODE_WORKFLOW_SUBAGENT_MODEL", Read, "model of workflow agents that name none"},
	{"SXH_WORKFLOW_SIZE_WARNING_AGENTS", "CLAUDE_CODE_WORKFLOW_SIZE_WARNING_AGENTS", Read, "agents a workflow may schedule before the TUI warns `Large workflow · /workflows to stop` (default: the size guideline's 5, 10 or 50, else 25)"},
	{"SXH_WORKFLOW_SIZE_WARNING_TOKENS", "CLAUDE_CODE_WORKFLOW_SIZE_WARNING_TOKENS", Read, "tokens, spent or projected, before the TUI warns about a large workflow (default 1500000)"},
	{"SXH_REMOTE", "CLAUDE_CODE_REMOTE", Read, "the session is remote: the MCP sign-in tool asks the user to paste the redirect URL (as over SSH), and GitHub marketplaces (owner/repo) are cloned over HTTPS only"},
	{"SXH_DISABLE_AGENT_PROGRESS_SUMMARIES", "CLAUDE_CODE_DISABLE_AGENT_PROGRESS_SUMMARIES", Read, "no progress labels for background subagents (the 3-5 word label asked of a running child every 30 s)"},
	// Terminal client.
	{"SXH_SCROLL_SPEED", "CLAUDE_CODE_SCROLL_SPEED", Read, "lines one mouse-wheel notch scrolls (above 0, at most 20; /scroll-speed saves it in the env of the user settings)"},
	// Web tools (WebFetch, WebSearch).
	{"SXH_DISABLE_WEB_FETCH", "CLAUDE_CODE_DISABLE_WEB_FETCH", Read, "remove the WebFetch tool"},
	{"SXH_WEBFETCH_CACHE_TTL_MS", "CLAUDE_CODE_WEBFETCH_CACHE_TTL_MS", Read, "how long WebFetch reuses a fetched page, milliseconds (default 900000)"},
	{"SXH_WEBFETCH_DEADLINE_MS", "CLAUDE_CODE_WEBFETCH_DEADLINE_MS", Read, "deadline of one WebFetch download, redirects included, milliseconds (default 300000)"},
	{"SXH_MAX_WEB_SEARCHES_PER_SESSION", "CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION", Read, "WebSearch calls a session may make (default 200)"},
	{"SXH_WEB_SEARCH_REFILLS_PER_HOUR", "CLAUDE_CODE_WEB_SEARCH_REFILLS_PER_HOUR", Read, "WebSearch calls that come back each hour (default 100 in an interactive session, 0 otherwise; 0 turns refilling off)"},
	{"SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", Read, "the model of Claude Code's haiku alias on an anthropic provider (haiku, haiku[1m]; default claude-haiku-5-5); Claude Code's small, fast model there too (session titles, plan names, WebFetch reading, used when ANTHROPIC_SMALL_FAST_MODEL is unset; default claude-haiku-5-5 on api.anthropic.com and behind ANTHROPIC_BASE_URL alike); the haiku model DISABLE_PROMPT_CACHING_HAIKU names"},
	{"SXH_ANTHROPIC_SMALL_FAST_MODEL", "ANTHROPIC_SMALL_FAST_MODEL", Read, "small, fast model of the helper requests on an anthropic provider (session titles, plan names, WebFetch reading); wins over ANTHROPIC_DEFAULT_HAIKU_MODEL"},
	// Prompt caching (anthropic provider, docs/cc-parity/prompt-caching.md).
	{"SXH_PROMPT_CACHE_TTL", "CLAUDE_CODE_PROMPT_CACHE_TTL", Read, "prompt cache lifetime (5m or 1h) of the main conversation's requests on an anthropic provider; wins over the promptCacheTtl setting"},
	{"SXH_SUBAGENT_PROMPT_CACHE_TTL", "CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL", Read, "prompt cache lifetime (5m or 1h) of subagents' requests; wins over subagentPromptCacheTtl and the agent's experimental.cacheTtl"},
	{"SXH_MESSAGES_PROMPT_CACHE_TTL", "CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL", Read, "5m keeps the message cache breakpoints at five minutes under a one-hour lifetime"},
	{"SXH_DISABLE_EXPERIMENTAL_BETAS", "CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS", Read, "only the claude-code, interleaved-thinking and effort betas are sent: no extended-cache-ttl, prompt-caching-scope or cache-diagnosis beta header (the 1h lifetime is still written), no thinking.display, no context management, no global-scope system breakpoint, one message cache breakpoint instead of two and none on a trailing system message"},
	{"SXH_THINKING_DISPLAY_UPDATES", "CLAUDE_CODE_THINKING_DISPLAY_UPDATES", Read, "false: an anthropic provider never asks for thinking.display \"updates\" (and sends no thinking-display-updates beta)"},
	{"SXH_INLINE_TOOLS", "CLAUDE_CODE_INLINE_TOOLS", Read, "false: an anthropic provider sends no inline-tools beta"},
	{"SXH_ASSUME_FIRST_PARTY_BASE_URL", "_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL", Read, "treat the anthropic base URL as first party: global-scope cache breakpoint on the static system prompt, prompt-caching-scope and cache-diagnosis betas"},
	{"SXH_FORCE_MID_CONVERSATION_SYSTEM", "CLAUDE_CODE_FORCE_MID_CONVERSATION_SYSTEM", Read, "send the environment, model, deferred-tool, skill and date notices as mid-conversation system messages to every anthropic model, also those before claude-opus-4-8 (which otherwise get them as <system-reminder> text)"},
	{"SXH_ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", Read, "the model of Claude Code's sonnet alias on an anthropic provider (sonnet, sonnet[1m], opusplan outside plan mode, haiku in plan mode; default claude-sonnet-5-6); the sonnet model DISABLE_PROMPT_CACHING_SONNET names"},
	{"SXH_ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", Read, "the model of Claude Code's opus alias on an anthropic provider (opus, opus[1m], best, default, opusplan in plan mode; default claude-opus-5-6), also the default model of the provider sxh sets up from the environment; the opus model DISABLE_PROMPT_CACHING_OPUS names"},
	{"SXH_ANTHROPIC_DEFAULT_FABLE_MODEL", "ANTHROPIC_DEFAULT_FABLE_MODEL", Read, "the model of Claude Code's fable alias on an anthropic provider (fable, fable[1m]; default claude-fable-5-2); the fable model DISABLE_PROMPT_CACHING_FABLE names (any claude-fable- model counts too)"},
	// Task list (TaskCreate, TaskGet, TaskList, TaskUpdate; TodoWrite).
	{"SXH_ENABLE_TODO_TOOLS", "CLAUDE_CODE_ENABLE_TODO_TOOLS", Read, "offer the task list tools (TaskCreate, TaskGet, TaskList, TaskUpdate) to every model; by default only to Claude models before claude-opus-4-8, background sessions and sessions whose tools.opt_in names one of them"},
	{"SXH_ENABLE_TASKS", "CLAUDE_CODE_ENABLE_TASKS", Read, "false offers TodoWrite in place of the task list tools (when they are offered)"},
	{"SXH_TASK_LIST_ID", "CLAUDE_CODE_TASK_LIST_ID", Read, "the task list a session works on (the directory under ~/.sxh/tasks/); by default the id of its main session, shared with its subagents"},
	{"SXH_TODO_REMINDER_MODE", "CLAUDE_CODE_TODO_REMINDER_MODE", Read, "off stops the reminder to use the task tools (or TodoWrite) after 10 assistant messages without them"},
	// Permissions (sxh-daemon).
	{"SXH_IS_SANDBOX", "IS_SANDBOX", Read, "1 says the machine is a sandbox: the superuser may use --dangerously-skip-permissions"},
	{"SXH_SESSIONEND_HOOKS_TIMEOUT_MS", "CLAUDE_CODE_SESSIONEND_HOOKS_TIMEOUT_MS", Read, "time budget of SessionEnd hooks in milliseconds (default 1.5 s, or the largest hook timeout up to 60 s; at most an hour)"},
	{"SXH_BUBBLEWRAP", "CLAUDE_CODE_BUBBLEWRAP", Read, "set (any value) inside a bubblewrap sandbox: the superuser may use --dangerously-skip-permissions"},
	{"SXH_DISABLE_DANGEROUS_RM_TIMEOUT", "CLAUDE_CODE_DISABLE_DANGEROUS_RM_TIMEOUT", Read, "the confirmation of a critical removal waits for an answer in auto and bypass mode, instead of blocking the request after 2 minutes"},
	{"SXH_AUTOMOUNT_ROOTS", "CLAUDE_CODE_AUTOMOUNT_ROOTS", Read, "folders separated as PATH (absolute ones only) that are automount map roots: the search for project folders (skills, commands, agents, output styles) going up from the working directory never reads them, as in Claude Code"},
	// Terminal client (sxh).
	{"SXH_AFK_TIMEOUT_MS", "CLAUDE_AFK_TIMEOUT_MS", Read, "idle time, milliseconds, before a question in the terminal continues with the answers selected so far; wins over askUserQuestionTimeout in tui.json"},
	{"SXH_AFK_COUNTDOWN_MS", "CLAUDE_AFK_COUNTDOWN_MS", Read, "how long before that the countdown line shows, milliseconds (default 20000, at most the timeout)"},
	{"SXH_SIMPLE", "CLAUDE_CODE_SIMPLE", Read, "bare mode for the sessions sxh starts, as --bare: no hooks, auto memory, background commands, installed plugins or instruction files (unless --instruction-dirs names directories, which then load alone); only the MCP servers of --mcp-config; tools Bash, Edit and Read; Claude Code's bare system prompt (the identity line, CWD and Date) and no per-turn notices"},
	{"SXH_SAFE_MODE", "CLAUDE_CODE_SAFE_MODE", Read, "safe mode for the sessions sxh starts, as --safe-mode: every customization off (instruction files, skills, plugins, hooks, MCP servers, custom commands, agents, output styles, themes, keybindings, status line, auto memory)"},
	{"SXH_RESTRICTED", "CLAUDE_CODE_RESTRICTED", Read, "restricted mode for the sessions sxh starts, as --restricted: no code-running tools or WebFetch, no user, project or local settings, file tools confined to the working directories, no bypassPermissions"},
	{"SXH_FILE_READ_MAX_OUTPUT_TOKENS", "CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS", Read, "most tokens a Read call returns without allow_large (default 25000)"},
	{"SXH_BASH_MAINTAIN_PROJECT_WORKING_DIR", "CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR", Read, "put the working directory back to the project after every Bash command"},
	{"SXH_DISABLE_AGENT_VIEW", "CLAUDE_CODE_DISABLE_AGENT_VIEW", Read, "turn the agent view off (sxh agents, --bg, /hub), as the disableAgentView setting"},
	{"SXH_AX_SCREEN_READER", "CLAUDE_AX_SCREEN_READER", Read, "screen-reader output (the linear mode), over the axScreenReader setting; SXH_TUI_SCREEN_READER does the same"},
	{"SXH_ACCESSIBILITY", "CLAUDE_CODE_ACCESSIBILITY", Read, "screen-reader output (the linear mode)"},
	{"SXH_WEB_SEARCH_MODEL", "CLAUDE_CODE_WEB_SEARCH_MODEL", Read, "the model that runs web searches; the daemon's web.search.model wins"},
	{"SXH_RESTORE_CONFIG_FROM_BACKUP", "CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP", Read, "sxh -p restores a damaged ~/.sxh.json from its newest good backup"},
	{"SXH_SYNTAX_HIGHLIGHT", "CLAUDE_CODE_SYNTAX_HIGHLIGHT", Read, "0, false, no or off turns code highlighting off; the theme picker then reads Syntax highlighting disabled (via NAME=value) and Ctrl+T does nothing"},
	{"SXH_IGNORE_PERSISTED_TRUST", "CLAUDE_CODE_IGNORE_PERSISTED_TRUST", Read, "ignore the stored workspace trust, as --ignore-persisted-trust"},
	{"SXH_DISABLE_TERMINAL_TITLE", "CLAUDE_CODE_DISABLE_TERMINAL_TITLE", Read, "leave the terminal title alone and make no title request"},
	{"SXH_SUBPROCESS_ENV_SCRUB", "CLAUDE_CODE_SUBPROCESS_ENV_SCRUB", Read, "strip the model and cloud provider credentials (and the providers api_key_env variables) from the environment of shell commands, hooks and MCP servers"},
	{"SXH_SHELL", "CLAUDE_CODE_SHELL", Read, "the shell of Bash commands; CLAUDE_CODE_SHELL takes only bash or zsh, SXH_SHELL any shell"},
	{"SXH_TMPDIR", "CLAUDE_CODE_TMPDIR", Read, "temporary directory of sxh and of the processes it starts (becomes TMPDIR)"},
	{"SXH_DISABLE_REPLAYED_THINKING_PROBE", "CLAUDE_CODE_DISABLE_REPLAYED_THINKING_PROBE", Read, "truthy: an endpoint other than Anthropic's API that refuses a request sending earlier thinking back with an unexplained 400 or 422 is not sent it again and then without the thinking; only a refusal that names a thinking block strips it"},
	{"SXH_DISABLE_STRUCTURED_OUTPUTS", "CLAUDE_CODE_DISABLE_STRUCTURED_OUTPUTS", Read, "any value: no structured outputs: a request with an output schema (session title and name, memory recall, prompt hooks) goes out without output_config.format and its beta, for a gateway that refuses them; CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS does the same"},
	{"SXH_DISABLE_LEGACY_MODEL_REMAP", "CLAUDE_CODE_DISABLE_LEGACY_MODEL_REMAP", Read, "truthy: claude-opus-4-0, claude-opus-4-<date> and claude-opus-4-1 are sent as asked; otherwise a provider that speaks the Anthropic API runs them as the latest Opus, and -p says so on stderr"},
	{"SXH_RETRY_GROUP_HEADER", "CLAUDE_CODE_RETRY_GROUP_HEADER", Read, "truthy: requests of a provider that speaks the Anthropic API carry the header anthropic-retry-group-id, a UUID that the retries of one request share; off by default"},
	{"SXH_ENABLE_CHAPTERS", "CLAUDE_CODE_ENABLE_CHAPTERS", Read, "truthy: the main conversation is offered the MarkChapter tool; off by default"},
	{"SXH_ARGS_FROM_ENV", "CLAUDE_CODE_ARGS_FROM_ENV", Read, "a JSON list of strings: the command-line arguments of sxh when its first argument is --args-from-env (for a program that starts sxh); the arguments after the flag follow the list"},
	{"SXH_SANDBOX_TMPDIR", "CLAUDE_TMPDIR", Read, "folder for the private temporary folders of sandboxed commands when CLAUDE_CODE_TMPDIR is not set (an absolute path); a sandboxed command gets CLAUDE_TMPDIR set to its own temporary folder"},
	{"SXH_DEBUG_LOGS_DIR", "CLAUDE_CODE_DEBUG_LOGS_DIR", Read, "path of the --debug log file, despite the name; a folder that exists gets the log inside it (default <config dir>/debug/<time>-<pid>.txt)"},
	{"SXH_PLUGIN_PREFER_HTTPS", "CLAUDE_CODE_PLUGIN_PREFER_HTTPS", Read, "clone GitHub marketplaces (owner/repo) over HTTPS without trying SSH first"},
	{"SXH_PLUGIN_DIRS", "CLAUDE_CODE_PLUGIN_DIRS", Read, "more plugin folders for the session, as --plugin-dir (PATH-style list)"},
	{"SXH_RESTRICT_PERSONAL_CONFIG", "CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", Read, "1, true, yes or on: the person's own files may not widen a session's permissions: the allowed-tools of the user's own commands and skills are ignored, the user's own agents cannot widen their permission mode or define MCP servers, cloud agents are refused, plugin folders of the user's skills directory load as skills only, and CLAUDE_CODE_PLUGIN_DIRS and processWrapper of the user settings are not read; from the daemon's or the launching shell's environment or a settings env, and never turned off by another of them"},
	{"SXH_PERSONAL_CONFIG_FIX", "CLAUDE_CODE_PERSONAL_CONFIG_FIX", Read, "with RESTRICT_PERSONAL_CONFIG: what the program that started the session tells the person to do about their own settings and hooks (at most 300 characters); ends the messages of the load check of the user settings"},
	{"SXH_PERSONAL_HOOKS_OFF", "CLAUDE_CODE_PERSONAL_HOOKS_OFF", Read, "with RESTRICT_PERSONAL_CONFIG: retry, fix, launch or another word: the program that started the session kept the person's own hooks out, and why; the session says so once"},
	{"SXH_PROCESS_WRAPPER", "CLAUDE_CODE_PROCESS_WRAPPER", Read, "corporate launcher: an argv prefix (words, or a JSON array) for the processes sxh starts of itself (sxh-daemon, its restart, the pull-request watcher, teammate panes); wins over the processWrapper setting"},
	{"SXH_PLUGIN_DIR_WATCH", "CLAUDE_CODE_PLUGIN_DIR_WATCH", Read, "1: a long-lived headless session watches its --plugin-dir folders and reloads their hooks modules"},
	{"SXH_HOOKS_SAME_THREAD", "CLAUDE_CODE_HOOKS_SAME_THREAD", Read, "accepted for parity: hooks modules always run on their own goroutine (Claude Code's hooks worker)"},
	{"SXH_DISABLE_FILE_CHECKPOINTING", "CLAUDE_CODE_DISABLE_FILE_CHECKPOINTING", Read, "no file pre-images, so rewind cannot restore files"},
	{"SXH_ANTHROPIC_MODEL", "ANTHROPIC_MODEL", Read, "model of sessions that name none, over the model setting (an alias, a model id or provider/model)"},
	{"SXH_ANTHROPIC_DEFAULT_MODEL", "ANTHROPIC_DEFAULT_MODEL", Read, "model of sessions that name none, below the model setting"},
	{"SXH_MAX_CONTEXT_TOKENS", "CLAUDE_CODE_MAX_CONTEXT_TOKENS", Read, "context window of the session model in tokens, over the catalog (for a model sxh does not know)"},
	{"SXH_DISABLE_1M_CONTEXT", "CLAUDE_CODE_DISABLE_1M_CONTEXT", Read, "hold a context window above 200000 tokens to 200000"},
	{"SXH_PRINT_BG_WAIT_CEILING_MS", "CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS", Read, "`sxh -p`: milliseconds the run waits, idle, for its background work after the last turn (default 600000; 0: no limit)"},
	{"SXH_EXIT_AFTER_STOP_DELAY", "CLAUDE_CODE_EXIT_AFTER_STOP_DELAY", Read, "`-p --input-format stream-json`: milliseconds without a new message after a finished turn before the run ends"},
	{"SXH_ALT_SCREEN_FULL_REPAINT", "CLAUDE_CODE_ALT_SCREEN_FULL_REPAINT", Read, "TUI: draw the whole screen again after every key and every new output (for terminals that lose lines)"},
	{"SXH_HORIZONTAL_SCROLL", "CLAUDE_CODE_HORIZONTAL_SCROLL", Read, "TUI: 0 wraps wide tables and code blocks instead of scrolling them sideways with the mouse (sessions on api.anthropic.com)"},
	{"SXH_IMAGE_THUMBNAILS", "CLAUDE_CODE_IMAGE_THUMBNAILS", Read, "TUI: 0 draws no image thumbnails in iTerm2, 1 draws them with every provider"},
	{"SXH_EXTRA_BODY", "CLAUDE_CODE_EXTRA_BODY", Read, "A JSON object whose members are added to the body of every model request (over the members sxh writes)"},
	{"SXH_ANTHROPIC_DEFAULT_OPUS_MODEL_NAME", "ANTHROPIC_DEFAULT_OPUS_MODEL_NAME", Read, "name of the model ANTHROPIC_DEFAULT_OPUS_MODEL pins, in the model picker"},
	{"SXH_ANTHROPIC_DEFAULT_OPUS_MODEL_DESCRIPTION", "ANTHROPIC_DEFAULT_OPUS_MODEL_DESCRIPTION", Read, "description of the model ANTHROPIC_DEFAULT_OPUS_MODEL pins, in the model picker"},
	{"SXH_ANTHROPIC_DEFAULT_SONNET_MODEL_NAME", "ANTHROPIC_DEFAULT_SONNET_MODEL_NAME", Read, "name of the model ANTHROPIC_DEFAULT_SONNET_MODEL pins, in the model picker"},
	{"SXH_ANTHROPIC_DEFAULT_SONNET_MODEL_DESCRIPTION", "ANTHROPIC_DEFAULT_SONNET_MODEL_DESCRIPTION", Read, "description of the model ANTHROPIC_DEFAULT_SONNET_MODEL pins, in the model picker"},
	{"SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL_NAME", "ANTHROPIC_DEFAULT_HAIKU_MODEL_NAME", Read, "name of the model ANTHROPIC_DEFAULT_HAIKU_MODEL pins, in the model picker"},
	{"SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL_DESCRIPTION", "ANTHROPIC_DEFAULT_HAIKU_MODEL_DESCRIPTION", Read, "description of the model ANTHROPIC_DEFAULT_HAIKU_MODEL pins, in the model picker"},
	{"SXH_ANTHROPIC_DEFAULT_FABLE_MODEL_NAME", "ANTHROPIC_DEFAULT_FABLE_MODEL_NAME", Read, "name of the model ANTHROPIC_DEFAULT_FABLE_MODEL pins, in the model picker"},
	{"SXH_ANTHROPIC_DEFAULT_FABLE_MODEL_DESCRIPTION", "ANTHROPIC_DEFAULT_FABLE_MODEL_DESCRIPTION", Read, "description of the model ANTHROPIC_DEFAULT_FABLE_MODEL pins, in the model picker"},
	// Set for child processes.
	{"SXH_GOAL_CHECKIN_MINUTES", "CLAUDE_CODE_GOAL_CHECKIN_MINUTES", Read, "minutes before the first Goal check-in while a goal's evaluation waits for background work (0-10080; 0 turns check-ins off); read from the session's environment, wins over daemon.goals.checkinInterval"},
	{"SXH_ASYNC_AGENT_STALL_TIMEOUT_MS", "CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS", Read, "milliseconds without progress after which a background agent is stopped and its run fails as stalled (1-2147483647; default the stream idle time, at least 300000, plus 300000)"},
	{"SXH_PROJECT_DIR_NAME", "CLAUDE_CODE_PROJECT_DIR_NAME", Read, "folder name of the session's project under projects/ (transcripts, side files, memory) in place of the name made from its path; 1-64 letters, digits, _ or -; read from the session's environment, and only when SXH_CONFIG_DIR or CLAUDE_CONFIG_DIR is set there, as Claude Code"},
	{"SXH_PROJECT_DIR", "CLAUDE_PROJECT_DIR", Set, "workspace root, in hook, stdio MCP server, statusLine and monitor environments (not in shell commands)"},
	{"SXH_PLUGIN_ROOT", "CLAUDE_PLUGIN_ROOT", Set, "plugin directory, in plugin hook and monitor environments and ${...} substitution"},
	{"SXH_PLUGIN_OPTION_<KEY>", "CLAUDE_PLUGIN_OPTION_<KEY>", Set, "a plugin's saved userConfig option KEY (upper case), in its hooks' environment"},
	{"SXH_PLUGIN_DATA", "CLAUDE_PLUGIN_DATA", Set, "a plugin's data directory (<user dir>/plugins/data/<id>), in ${...} substitution of its skills and commands"},
	{"SXH_SKILL_DIR", "CLAUDE_SKILL_DIR", Set, "the directory of a skill, in ${...} substitution of its text"},
	{"SXH_ENV_FILE", "CLAUDE_ENV_FILE", Set, "file a SessionStart hook writes export statements to; the session's later shell commands run with what it exports"},
	{"SXH_EFFORT", "CLAUDE_EFFORT", Set, "the session's effective effort level, in shell command, statusLine and hook environments (hooks: when the event carries effort)"},
	{"SXH_SESSION_ID", "CLAUDE_CODE_SESSION_ID", Set, "the session id, in shell command, hook, stdio MCP server and statusLine environments"},
	{"SXH_ENTRYPOINT", "CLAUDE_CODE_ENTRYPOINT", Set, "how the session is driven: cli (interactive) or sdk-cli (-p, SDK), in shell command, hook, stdio MCP server and statusLine environments"},
	{"SXH_EXECPATH", "CLAUDE_CODE_EXECPATH", Set, "the sxh binary (beside sxh-daemon, else sxh-daemon itself), in shell command environments"},
	{"SXH_LAUNCHED_BY_SESSION_IDS", "CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS", Set, "the session that started a stdio MCP server (one process per session), in its environment"},
	{"SXH_CHILD_SESSION", "CLAUDE_CODE_CHILD_SESSION", Set, "1 in shell command, hook and statusLine environments: the process runs inside a session"},
	{"SXH_SCRATCHPAD_DIR", "CLAUDE_CODE_SCRATCHPAD_DIR", Read, "the session's scratchpad directory (absolute): hook inputs carry it as `scratchpad_dir`; without it a session has no scratchpad and the key is absent"},
	{"SXH_SESSION_ATTENDED", "CLAUDE_CODE_SESSION_ATTENDED", Set, "1 when a person drives the session (interactive), 0 for print mode and background sessions, in shell command, hook and statusLine environments"},
	{"SXH_PID", "CLAUDE_PID", Set, "the process id of sxh-daemon, in shell command, hook and statusLine environments"},
	{"SXH_SHELL_PREFIX", "CLAUDE_CODE_SHELL_PREFIX", Read, "a command that wraps every command hook and the start of every stdio MCP server: it runs as <prefix> '<command>'"},
	{"SXH_MCP_ALLOWLIST_ENV", "CLAUDE_CODE_MCP_ALLOWLIST_ENV", Read, "1: a stdio MCP server starts with a baseline environment (HOME, LOGNAME, PATH, SHELL, TERM, USER) and its own env, not the daemon's whole environment"},
	{"SXH_MCP_TOOL_IDLE_TIMEOUT", "CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT", Read, "milliseconds an MCP tool call may stay without a response or a progress notification (0 disables; default 5 minutes for a remote server, 30 for a stdio one; a server's own timeout wins)"},
	{"SXH_MAX_MCP_DESCRIPTION_LENGTH", "CLAUDE_CODE_MAX_MCP_DESCRIPTION_LENGTH", Read, "the longest MCP tool description sent to the model, in characters (default 4096 upfront and 16384 through tool search)"},
	{"SXH_MAX_EFFORT_REMINDER", "CLAUDE_CODE_MAX_EFFORT_REMINDER", Read, "any value: while the effort is max the terminal UI keeps the notice \"Max effort · May use excessive tokens … · /effort to change\" on the notifications row"},
	{"SXH_ALWAYS_ENABLE_EFFORT", "CLAUDE_CODE_ALWAYS_ENABLE_EFFORT", Read, "any value: effort is sent to a model the catalogue does not know to take it (a gateway's own model name); Claude models that take none (claude-3-*, Opus 4.0/4.1, Sonnet 4.0/4.5, Haiku 4.5) and models the configuration declares without effort are left alone"},
	{"SXH_IS_DEMO", "IS_DEMO", Read, "demo mode (any value, 0 included): the launch asks for folder trust as usual and skips the start-up steps after it: the Bypass Permissions warning and the approval of a project's new MCP servers (they stay unapproved; /mcp approves them)"},
	{"SXH_API_KEY_FILE_DESCRIPTOR", "CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR", Read, "number of an open file descriptor to read the Anthropic API key from at start, when ANTHROPIC_API_KEY is not set"},
	{"SXH_ATTRIBUTION_HEADER", "CLAUDE_CODE_ATTRIBUTION_HEADER", Read, "0 leaves cc_entrypoint out of the metadata.user_id sent through an LLM gateway"},
	{"SXH_ANTHROPIC_BETAS", "ANTHROPIC_BETAS", Read, "comma-separated beta names added to the anthropic-beta header of every request of an anthropic provider, after context-management"},
	{"SXH_ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_AUTH_TOKEN", Read, "a token sent as \"Authorization: Bearer <token>\" by an anthropic provider that uses the environment's key or none (beside x-api-key when ANTHROPIC_API_KEY is set too); alone it selects the anthropic provider when none is configured"},
	{"SXH_DISABLE_PROACTIVITY", "CLAUDE_CODE_DISABLE_PROACTIVITY", Read, "1: proactivity levels stay off: --proactivity sends no level to the model and chooses no permission mode (--proactivity ask then starts the session in manual mode)"},
	{"SXH_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION", "CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION", Read, "1: the client certificate and key (CLAUDE_CODE_CLIENT_CERT, CLAUDE_CODE_CLIENT_KEY) are read once and not again when the files change"},
	{"SXH_DISABLE_PROXY_SCHEME_REPAIR", "CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR", Read, "1: a proxy variable written as host:port is not read as http://host:port; requests that would go through it are refused, as for any proxy that is not an http or https URL"},
	{"SXH_GLOB_TIMEOUT_SECONDS", "CLAUDE_CODE_GLOB_TIMEOUT_SECONDS", Read, "Grep's and Glob's time limit in seconds (default 20, 60 under WSL; at most 600)"},
	// Instruction files and auto memory.
	{"SXH_DISABLE_CLAUDE_MDS", "CLAUDE_CODE_DISABLE_CLAUDE_MDS", Read, "load no instruction file (AGENTS.md, CLAUDE.md, rules) for the session"},
	{"SXH_DISABLE_AUTO_MEMORY", "CLAUDE_CODE_DISABLE_AUTO_MEMORY", Read, "1 turns auto memory off; 0 forces it on, over --bare and the autoMemoryEnabled setting"},
}

var index = func() map[string]Alias {
	m := make(map[string]Alias, 2*len(Aliases))
	for _, a := range Aliases {
		m[a.SXH], m[a.Claude] = a, a
	}
	return m
}()

// Counterparts are Claude Code variables that have a counterpart in sxh
// instead of an alias: the two names mean two different things, and each
// program reads its own. The key is the Claude Code name.
//
// CLAUDE_CONFIG_DIR is Claude Code's directory (~/.claude); sxh keeps
// its own data in the same layout under SXH_CONFIG_DIR (~/.sxh), and
// reads CLAUDE_CONFIG_DIR only to find Claude Code's settings.json env.
var Counterparts = map[string]Counterpart{
	"CLAUDECODE":        {SXH: "SXHCODE", Note: "1 in shell command, hook, stdio MCP server and statusLine environments; sxh mcp add reads either one (or SXH_SESSION_ID) to tell that it runs inside a session"},
	"CLAUDE_SESSION_ID": {SXH: "SXH_SKILL_SESSION_ID", Note: "the session id in ${...} substitution of a skill's or command's text (SXH_SESSION_ID is taken: it is the alias of CLAUDE_CODE_SESSION_ID, the session id in child process environments)"},
	"CLAUDE_CONFIG_DIR": {SXH: "SXH_CONFIG_DIR", Note: "sxh's own directory (default ~/.sxh, with ~/.sxh.json beside it), laid out as Claude Code's ~/.claude; CLAUDE_CONFIG_DIR stays Claude Code's directory, read only for its settings.json env"},
}

// Counterpart is the sxh variable that plays the role of a Claude Code
// variable without being its alias.
type Counterpart struct {
	SXH  string
	Note string
}

// Find returns the pair a name belongs to.
func Find(name string) (Alias, bool) {
	a, ok := index[name]
	return a, ok
}

// Names returns the names to consult for name, highest precedence first:
// the SXH_ name then the Claude Code name for an aliased variable, else
// name alone.
func Names(name string) []string {
	if a, ok := index[name]; ok {
		return []string{a.SXH, a.Claude}
	}
	return []string{name}
}

// Source reads one environment variable (os.LookupEnv, a map, ...).
type Source func(string) (string, bool)

// Aliased resolves aliases over src: asking for either name of a pair
// returns the SXH_ name's value when it is set (and not empty), else the
// Claude Code name's. A nil src is the process environment.
func Aliased(src Source) Source {
	if src == nil {
		src = os.LookupEnv
	}
	return func(name string) (string, bool) { return pick(src, Names(name)) }
}

// pick returns the first non-empty value of names in src; a name set to
// the empty string counts as set only when no other name has a value.
func pick(src Source, names []string) (string, bool) {
	set := false
	for _, n := range names {
		if v, ok := src(n); ok {
			if v != "" {
				return v, true
			}
			set = true
		}
	}
	return "", set
}

// Lookup reads a variable of the process environment, resolving aliases.
func Lookup(name string) (string, bool) { return Aliased(os.LookupEnv)(name) }

// Get is Lookup without the presence flag.
func Get(name string) string {
	v, _ := Lookup(name)
	return v
}

// TruthyValue is Claude Code's truthy test of a switch variable's
// value: 1, true, yes or on, in any case.
func TruthyValue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// Truthy reports a switch variable of the process environment that is
// on (TruthyValue), under either of its names.
func Truthy(name string) bool { return TruthyValue(Get(name)) }

// Map is a Source over a map.
func Map(m map[string]string) Source {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

// Layered combines sources, highest precedence first. A pair is resolved
// per layer: the first layer that sets either name of it decides (and
// within that layer the SXH_ name wins). nil layers are skipped.
func Layered(layers ...Source) Source {
	var ls []Source
	for _, l := range layers {
		if l != nil {
			ls = append(ls, l)
		}
	}
	return func(name string) (string, bool) {
		names := Names(name)
		for _, l := range ls {
			if v, ok := pick(l, names); ok {
				return v, true
			}
		}
		return "", false
	}
}

// Pair returns KEY=VALUE entries for name and its alias (both names of
// the pair, SXH_ first), for the environment of a child process.
func Pair(name, value string) []string {
	out := make([]string, 0, 2)
	for _, n := range Names(name) {
		out = append(out, n+"="+value)
	}
	return out
}
