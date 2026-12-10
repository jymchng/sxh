package parity

// Findings are the observations of the harness runs that the request
// comparison does not express on its own (or that need a decision),
// written by hand after the run of 2026-12-09 (Claude Code 2.1.339,
// sxh 0.1.69) and checked again on the run of 2026-12-10 (Claude Code
// 2.1.341).
const Findings = "\n## Findings that need the owner or a decision\n\n" +
	"1. **The claude-code beta on api.anthropic.com.** In the proxy runs\n" +
	"   (`plain/api`, `errors/credit-api`) Claude Code 2.1.341, with a plain\n" +
	"   `ANTHROPIC_API_KEY` and no login, sends `anthropic-beta:\n" +
	"   claude-code-20250219,…` to api.anthropic.com itself, with\n" +
	"   `x-app: cli`, `x-claude-code-session-id`, `x-claude-code-request-class:\n" +
	"   main`, `metadata.user_id`, and a first system block\n" +
	"   `x-anthropic-billing-header: cc_version=2.1.341.<build>;\n" +
	"   cc_entrypoint=sdk-cli;`. So the beta alone is not what Claude Code\n" +
	"   avoids. sxh since v0.1.67 sends the beta only to other base URLs and\n" +
	"   never sends the billing block, the identification headers or\n" +
	"   metadata. A plausible reading of the owner's report (unverifiable\n" +
	"   offline) is that Anthropic accepts the claude-code beta on an API key\n" +
	"   when the request also carries Claude Code's billing attribution, and\n" +
	"   refuses it without; sxh's current choice (no beta, no attribution) is\n" +
	"   the safe one. Owner decision 2026-12-10, recorded in\n" +
	"   differences-from-cc.md (known entries `b-claude-code-beta-api`,\n" +
	"   `a-identity-headers`, `b-billing`).\n" +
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
	"3. **The workspace trust is not read from `~/.sxh.json`.** Claude Code\n" +
	"   skips its trust dialog when `projects[<dir>].hasTrustDialogAccepted`\n" +
	"   is true in its global file; sxh keeps trust in sxh-daemon's database,\n" +
	"   writes the flag to `~/.sxh.json` as a mirror and never reads it back,\n" +
	"   so a seeded or copied global file still shows the dialog\n" +
	"   (internal/homestore/sidefiles.go writes it; the trust module,\n" +
	"   internal/server/routes_trust.go, does not read it). Class a.\n" +
	"4. **sxh-daemon's 5 second start limit.** On the loaded machine one\n" +
	"   interactive and one print run failed with \"sxh-daemon did not become\n" +
	"   healthy within 5s\" (internal/tui/daemonlink/autostart.go:151); Claude Code has no\n" +
	"   such failure. A longer limit, or waiting while the daemon's process is\n" +
	"   alive, would avoid it. Class a.\n" +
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
