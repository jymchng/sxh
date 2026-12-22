package parity

// Findings are the observations of the harness runs that the request
// comparison does not express on its own (or that need a decision),
// written by hand after the run of 2026-12-09 (Claude Code 2.1.339,
// sxh 0.1.69), checked again on the runs of 2026-12-10 (Claude Code
// 2.1.341) and 2026-12-17 (Claude Code 2.1.351, sxh 0.1.98; again
// with sxh 0.1.101 and the harness4 fixes).
const Findings = "\n## Findings that need the owner or a decision\n\n" +
	"1. **The claude-code beta on api.anthropic.com.** In the proxy runs\n" +
	"   (`plain/api`, `errors/credit-api`) Claude Code 2.1.351, with a plain\n" +
	"   `ANTHROPIC_API_KEY` and no login, sends `anthropic-beta:\n" +
	"   claude-code-20250219,…` to api.anthropic.com itself, with\n" +
	"   `x-app: cli`, `x-claude-code-session-id`, `x-claude-code-request-class:\n" +
	"   main`, `metadata.user_id`, and a first system block\n" +
	"   `x-anthropic-billing-header: cc_version=2.1.351.<build>;\n" +
	"   cc_entrypoint=sdk-cli;`. So the beta alone is not what Claude Code\n" +
	"   avoids. sxh since v0.1.67 sends the beta only to other base URLs and\n" +
	"   never sends the billing block, the identification headers or\n" +
	"   metadata. A plausible reading of the owner's report (unverifiable\n" +
	"   offline) is that Anthropic accepts the claude-code beta on an API key\n" +
	"   when the request also carries Claude Code's billing attribution, and\n" +
	"   refuses it without; sxh's current choice (no beta, no attribution) is\n" +
	"   the safe one. Owner decision 2026-12-10, recorded in\n" +
	"   differences-from-cc.md (known entries `b-claude-code-beta-api`,\n" +
	"   `b-identity-headers`, `b-billing`). New in 2.1.351: to that host only,\n" +
	"   Claude Code also sends `cyber-verification-status-2026-10-26`; sxh\n" +
	"   sends it too, in the same place of the list (owner decision\n" +
	"   2026-12-17).\n" +
	"2. **What Claude Code sends to Anthropic besides the model API.** Even\n" +
	"   with `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` and only an API key,\n" +
	"   Claude Code calls `api.anthropic.com/api/claude_code/settings` and\n" +
	"   `/api/claude_code/policy_limits` with the key at start. Without the\n" +
	"   variable it also calls GrowthBook (`/api/eval/sdk-…`),\n" +
	"   `/api/claude_cli/bootstrap`, `/api/directory/server-urls`,\n" +
	"   `/api/claude_code_penguin_mode`,\n" +
	"   `/api/claude_code/organizations/metrics_enabled` and\n" +
	"   `/api/event_logging/v2/batch`. None of these needs a claude.ai login.\n" +
	"   sxh calls none of them (owner decision: nothing but the model API goes\n" +
	"   to Anthropic). Every request sxh made went to `/v1/messages`, which\n" +
	"   Claude Code also calls with an API key; the harness has no claude.ai\n" +
	"   login to compare the logged-in requests with.\n" +
	"3. **Fixed since the 2026-12-10 report:** the workspace trust is read\n" +
	"   from `projects[<dir>].hasTrustDialogAccepted` of `~/.sxh.json`\n" +
	"   (internal/trust), and sxh-daemon's start waits longer while its\n" +
	"   process is alive (internal/tui/daemonlink/autostart.go). Fixed on\n" +
	"   the second run of 2026-12-17: modelUsage maxOutputTokens (the\n" +
	"   model's default output limit, session.usage default_max_tokens);\n" +
	"   stream-json thinking (system/thinking_tokens and the signed thinking\n" +
	"   message, from the item's thinking_replay); the -p start text of a\n" +
	"   background Bash command; the auto-mode classifier context's rules\n" +
	"   (cliArg source, each rule once, no bare Bash allow rule); no title\n" +
	"   request after a turn a task notification started.\n" +
	"4. **New in Claude Code 2.1.351, followed**: the deferred tool\n" +
	"   McpTaskCheck (MCP tasks, W-08); the title request sent a second\n" +
	"   time after the turn and Claude Code's auto-mode notice in place of\n" +
	"   sxh's own section (owner decisions 2026-12-17); since attrib\n" +
	"   (2026-12-18) the environment message as Claude Code writes it per\n" +
	"   model and mode: claude-code-guide's fifth domain (plugin eval,\n" +
	"   /skill-doctor) and its embedded reference, the code-review filter\n" +
	"   sentence in every terminal listing, the auto-mode notice's Bash\n" +
	"   paragraph for claude-opus-5-5 and 5-6 only (another for claude-fable-5-1\n" +
	"   and claude-mythos-5-1), \"Opus 4.6 (1M context)\", the plan model's\n" +
	"   prompt for opusplan and haiku in plan mode, and no skill listing\n" +
	"   for an agent without the Skill tool (finding a-attribution, now\n" +
	"   gone; init's AGENTS.md line is b-init-agents-md).\n" +
	"   Since close351 (2026-12-20) `b-attribution` and\n" +
	"   `b-product-adaptation` take only their own lines, and what they\n" +
	"   hid is fixed: a subagent's second system block has no newline at\n" +
	"   its start; in auto mode on claude-opus-5-5 the Bash text has no\n" +
	"   \"IMPORTANT: Avoid using this tool to run `cat` …\" bullet; the\n" +
	"   older Bash text is 2.1.351's; a local command's record (/model)\n" +
	"   and the prompt after it are one user message; the unknown slash\n" +
	"   command note; the guide's last guideline follows /feedback's\n" +
	"   switches and its skill list Claude Code's command order; a\n" +
	"   result written while the daemon runs the next turn counts no\n" +
	"   call of that turn, and a held result has the subagent_stats at\n" +
	"   writing (scenarios agent and agent/slow-sub make both orders\n" +
	"   certain).\n" +
	"   Probes beyond the scenarios (close351, 2026-12-20; captures\n" +
	"   cc-2.1.351/close351/models and after-tool-results.txt) gave\n" +
	"   claude-fable-5, claude-fable-5-1, claude-mythos-5-1 and\n" +
	"   claude-mythos-5-2 their prompt sections, claude-sonnet-5 its mix\n" +
	"   (system message with <system-reminder> tags, the older prompt and\n" +
	"   texts), claude-opus-4-8 its tool wording, claude-opus-5 its agent\n" +
	"   listing, per-turn-control only where Claude Code sends it, the\n" +
	"   total tokens reminder in the system message after tool results,\n" +
	"   and the request-only note of claude-fable-5-1 and\n" +
	"   claude-mythos-5-1. Two differences found there are open: read-only\n" +
	"   Bash calls of one response do not run side by side in sxh, and a\n" +
	"   Read that an allow rule names has reason_type \"mode\"\n" +
	"   (docs/cc-parity/knowledge/03-tools.md).\n" +
	"5. **Claude Code facts the harness measured** (for the remaining\n" +
	"   waves): default effort `medium` for the 5.5 models and `high` for\n" +
	"   claude-sonnet-4-6 (max_tokens 32000); thinking `adaptive` always,\n" +
	"   even with `alwaysThinkingEnabled: false` and `MAX_THINKING_TOKENS`;\n" +
	"   `display: updates` only with stream-json or interactively; 429 is\n" +
	"   retried 10 times with exponential delays capped near 32 s (the\n" +
	"   `retry-after: 1` header does not shorten them), 529 three times in\n" +
	"   `-p`; `x-stainless-retry-count` stays 0 (Claude Code retries above\n" +
	"   the SDK); the title request uses claude-haiku-5-5 and only\n" +
	"   interactively; `/context` in `-p` makes 25 `count_tokens` requests;\n" +
	"   the general-purpose subagent runs asynchronously in `-p` too.\n"
