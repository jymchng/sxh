package main

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The command line of sxh is Claude Code 2.1.337's (docs/cli.md; study:
// docs/cc-parity/source-notes/configuration-2.1.337.md sections 1 and
// 2): the same option names, value syntax, validation messages and exit
// codes, plus sxh's own options (marked sxhOnly below).

// permissionModes are --permission-mode's choices, in Claude Code's
// order. "manual" is the flag's name of the mode the settings and the
// daemon call "default".
var permissionModes = []string{"acceptEdits", "auto", "bypassPermissions", "manual", "dontAsk", "plan"}

// effortLevels are --effort's levels.
var effortLevels = []string{"low", "medium", "high", "xhigh", "max"}

var boolWords = []string{"true", "false", "1", "0", "yes", "no", "on", "off"}

// truthy reads one of boolWords.
func truthy(s string) bool {
	switch s {
	case "false", "0", "no", "off":
		return false
	}
	return true
}

// numberArg is Claude Code's "must be a number" parser (--max-turns).
func numberArg(v string) error {
	if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err != nil || math.IsNaN(f) || strings.TrimSpace(v) == "" {
		return errors.New("must be a number")
	}
	return nil
}

// taskBudgetArg is Claude Code's check of --task-budget.
func taskBudgetArg(v string) error {
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err != nil || n <= 0 {
		return errors.New("--task-budget must be a positive integer")
	}
	return nil
}

func budgetArg(v string) error {
	if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err != nil || math.IsNaN(f) || f <= 0 {
		return errors.New("--max-budget-usd must be a number greater than 0")
	}
	return nil
}

// effortWarnings is where effortArg warns (stderr; tests replace it).
var effortWarnings io.Writer = os.Stderr

// effortArg is Claude Code's reading of --effort: an unknown level is a
// warning printed as the option is read, and the session keeps its
// default effort.
func effortArg(v string) error {
	if !contains(effortLevels, effortLevel(v)) {
		fmt.Fprintf(effortWarnings, "Warning: Unknown --effort value '%s' — ignoring it and using the default effort. Valid values: %s.\n", v, strings.Join(effortLevels, ", "))
	}
	return nil
}

// autocompactTokens reads --autocompact: "auto" (0, true), or a window
// of at least 100k tokens written 500k, 200000, or 200 as shorthand for
// 200k.
func autocompactTokens(v string) (tokens int, ok bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "auto" {
		return 0, true
	}
	mult := 1
	switch {
	case strings.HasSuffix(v, "k"):
		v, mult = strings.TrimSuffix(v, "k"), 1000
	case strings.HasSuffix(v, "m"):
		v, mult = strings.TrimSuffix(v, "m"), 1000000
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	tokens = int(n * float64(mult))
	if mult == 1 && tokens < 100000 {
		tokens *= 1000 // 200 means 200k
	}
	if tokens < 100000 {
		return 0, false
	}
	return tokens, true
}

func autocompactArg(v string) error {
	if _, ok := autocompactTokens(v); !ok {
		return errors.New("It must be 'auto', or at least 100k (e.g. 500k, 200000, or 200 as shorthand)")
	}
	return nil
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// opt, hidden and sxhOnly build option declarations.
func opt(flags, desc string) *cmdline.Option { return &cmdline.Option{Flags: flags, Desc: desc} }

// repeat marks an option whose values collect when it is repeated.
func repeat(o *cmdline.Option) *cmdline.Option { o.Repeat = true; return o }

func hidden(flags string) *cmdline.Option { return &cmdline.Option{Flags: flags, Hidden: true} }

func choice(flags, desc string, choices ...string) *cmdline.Option {
	return &cmdline.Option{Flags: flags, Desc: desc, Choices: choices}
}

// sxhOnly marks an option Claude Code does not have.
func sxhOnly(flags, desc string) *cmdline.Option {
	return &cmdline.Option{Flags: flags, Desc: desc + " (sxh only)"}
}

// rootOptions are the options of `sxh [options] [prompt]`: Claude
// Code's visible options (study 1.1) with Claude Code's descriptions in
// sxh's wording, sxh's own, then the hidden ones (study 1.5).
func rootOptions() []*cmdline.Option {
	visible := []*cmdline.Option{
		opt("--add-dir <directories...>", "More directories sxh can access"),
		opt("--agent <agent>", "Agent for the current session. Overrides the 'agent' setting."),
		opt("--agents <json-or-file>", `JSON object defining custom agents, or with --print the path to a file that holds one (e.g. '{"reviewer": {"description": "Reviews code", "prompt": "You are a code reviewer"}}')`),
		opt("--allow-account-switch", "When resuming, let your current API key continue a session that was started with another API key (only works with --print)"),
		opt("--allow-dangerously-skip-permissions", "Enable bypassing all permission checks as an option, without it being enabled by default. Recommended only for sandboxes with no internet access."),
		opt("--allowedTools, --allowed-tools <tools...>", `Comma or space-separated list of tool names to allow (e.g. "Bash(git *) Edit")`),
		opt("--append-system-prompt <prompt>", "Add text to the end of the default system prompt"),
		{Flags: "--autocompact <auto|tokens>", Desc: "Auto-compact window size (auto, or at least 100k tokens)", Check: autocompactArg},
		opt("--ax-screen-reader", "Render screen-reader friendly output (flat text, no decorative borders or animations)."),
		opt("--bg, --background", "Start the session in the background and return immediately. Prints the id that `sxh attach`, `logs`, `stop` and `rm` take; `sxh agents` lists them. With --resume <session-id>, continues that session in the background under the same ID"),
		opt("--bare", "Minimal mode: skip hooks (those defined in settings and by installed plugins), plugin sync, auto-memory, background commands, and CLAUDE.md auto-discovery. Sets SXH_SIMPLE=1. Only the MCP servers of --mcp-config connect, and the tools are Bash, Edit and Read unless --tools names others. Skills still resolve via /skill-name. Explicitly provide context via: --system-prompt[-file], --append-system-prompt[-file], --add-dir (CLAUDE.md dirs), --mcp-config, --settings, --agents, --plugin-dir."),
		opt("--betas <betas...>", "Beta headers to include in requests to Anthropic providers"),
		opt("--brief", "Turn on the SendUserMessage tool, which sxh uses to message you"),
		opt("--chrome", "Not available in sxh (there is no browser extension)"),
		opt("--cloud [description|session_id|url]", "Not available in sxh (there are no cloud sessions; sessions run in sxh-daemon)"),
		opt("-c, --continue", "Continue the most recent conversation in the current directory"),
		opt("--dangerously-skip-permissions", "Bypass all permission checks. Recommended only for sandboxes with no internet access."),
		opt("-d, --debug [filter]", "Enable debug mode with optional category filtering (e.g., --debug=hooks,mcp or --debug='!hooks,!mcp')"),
		opt("--debug-file <path>", "Write debug logs to a specific file path (implicitly enables debug mode)"),
		opt("--desktop", "Not available in sxh (there is no desktop app)"),
		opt("--disable-slash-commands", "Disable all skills and commands"),
		opt("--disallowedTools, --disallowed-tools <tools...>", `Comma or space-separated list of tool names to deny (e.g. "Bash(git *) Edit")`),
		{Flags: "--effort <level>", Desc: "Effort level for the current session (low, medium, high, xhigh, max)", Check: effortArg},
		opt("--environment <environment_id>", "Not available in sxh (there are no cloud sessions)"),
		opt("--exclude-dynamic-system-prompt-sections", "Move the per-user sections of the system prompt (workspace root, instruction files, auto-memory directories and index) into the first user message. Improves prompt-cache reuse across users, machines and folders. Only applies with the default system prompt (ignored with --system-prompt). (default: false)"),
		opt("--fallback-model <model>", "Models to fall back to when the main model is busy or unavailable (comma-separated, in order). The main model is tried again at the start of each turn."),
		opt("--file <specs...>", "Not available in sxh (there is no Files API; name files in the prompt or with --add-dir)"),
		opt("--fork-session", "When resuming, create a new session ID instead of reusing the original (use with --resume or --continue)"),
		opt("--forward-subagent-text", "Forward subagent text and thinking blocks as assistant/user messages with parent_tool_use_id set (only works with --print and --output-format=stream-json)"),
		opt("--from-pr [value]", "Resume a session linked to a PR by number or URL, or pick from a list (optionally with a search term)"),
		opt("--ide", "Automatically connect to IDE on startup if exactly one valid IDE is available"),
		opt("--include-hook-events", "Include all hook lifecycle events in the output stream (only works with --output-format=stream-json)"),
		opt("--include-sxh-events", "Include sxh-daemon's own session events in the output stream as {\"type\":\"event\"} lines, next to Claude Code's messages (only works with --print and --output-format=stream-json; sxh only)"),
		opt("--include-partial-messages", "Include partial message chunks as they arrive (only works with --print and --output-format=stream-json)"),
		choice("--input-format <format>", `Input format (only works with --print): "text" (default), or "stream-json" (realtime streaming input)`, "text", "stream-json"),
		opt("--json-schema <schema>", `JSON Schema for structured output validation (only works with --print). Example: {"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}`),
		{Flags: "--max-budget-usd <amount>", Desc: "Maximum dollar amount to spend on API calls (only works with --print)", Check: budgetArg},
		opt("--mcp-config <configs...>", "Load MCP servers from JSON files or strings (space-separated)"),
		opt("--model <model>", "Model for the current session: provider/model, an alias (e.g. 'fable', 'opus', or 'sonnet') or a model's full name."),
		opt("-n, --name <name>", "Set a display name for this session (shown in the prompt box, /resume picker, and terminal title)."),
		opt("--no-chrome", "Not available in sxh (there is no browser extension)"),
		opt("--no-session-persistence", "Don't keep the session; it can't be resumed (only works with --print)"),
		choice("--output-format <format>", `Output format (only works with --print): "text" (default), "json" (single result), or "stream-json" (realtime streaming)`, "text", "json", "stream-json"),
		{Flags: "--permission-mode <mode>", Desc: "Permission mode to use for the session", Choices: permissionModes, Accept: []string{"default"}},
		{Flags: "--permission-prompts <target>", Desc: `Who answers permission prompts with --print: "host" (another client of sxh-daemon or --permission-prompt-tool) or "none" (nobody: anything that would prompt is denied automatically; the permission mode still decides everything else)`,
			Choices: []string{"host", "none"}, Extra: `default: "host"`},
		repeat(opt("--plugin-dir <path>", "Load a plugin from a directory or .zip for this session only; a folder of plugins loads each child (repeatable: --plugin-dir A --plugin-dir B.zip) (default: [])")),
		repeat(opt("--plugin-url <url>", "Fetch a plugin .zip from a URL for this session only (repeatable: --plugin-url A --plugin-url B) (default: [])")),
		opt("-p, --print", "Print response and exit (useful for pipes). Note: The workspace trust dialog is skipped when sxh is run in non-interactive mode (via -p, or when stdout is not a TTY, e.g. piped or redirected output). Only use this in directories you trust. Settings files that fail validation are silently ignored in this mode (no error dialog is shown)."),
		{Flags: "--prompt-suggestions [value]", Desc: "Turn on prompt suggestions. In print/SDK mode, sends a prompt_suggestion message after each turn with a predicted next user prompt", Choices: boolWords, Extra: `preset: "true"`},
		opt("--remote-control [name]", "Not available in sxh (attach another terminal with `sxh attach <id>`, or another machine through sxh-daemon's HTTP transport)"),
		opt("--remote-control-session-name-prefix <prefix>", "Not available in sxh (see --remote-control)"),
		opt("--replay-user-messages", "Re-emit user messages from stdin back on stdout for acknowledgment (only works with --input-format=stream-json and --output-format=stream-json)"),
		opt("--restricted", "Restricted mode: removes the built-in tools that run commands or code (Bash and the other code-running tools) and WebFetch unless --tools names them, and ignores user, project and local settings files (managed settings and --settings still apply; add --strict-mcp-config to skip MCP servers too). Also confines the file tools to the working directories (--add-dir included) and refuses bypassPermissions."),
		opt("-r, --resume [value]", "Resume a conversation by session ID or name, or pick from a list (optionally with a search term)"),
		opt("--safe-mode", "Start with all customizations (CLAUDE.md, skills, installed plugins, hooks, MCP servers, custom commands and agents, output styles, custom themes, keybindings, and more) disabled — useful for troubleshooting a broken configuration. Admin-managed (policy) settings still apply. Auth, model selection, built-in tools and skills, and permissions work normally. Sets SXH_SAFE_MODE=1."),
		opt("--session-id <uuid>", "Use a specific session ID for the conversation (must be a valid UUID)"),
		opt("--setting-sources <sources>", "Comma-separated list of setting sources to load (user, project, local)."),
		opt("--settings <file-or-json>", "Settings file or JSON string to load more settings from"),
		opt("--strict-mcp-config", "Only use built-in MCP servers and those from --mcp-config, ignoring all other MCP configurations"),
		opt("--system-prompt <prompt>", "System prompt to use for the session"),
		choice("--system-prompt-snapshot <on|off>", "Record the system prompt once per conversation and reuse it verbatim on every request and resume. on (the default, except under --bare outside cloud and background sessions): the prompt is rendered on the conversation's first request — a --system-prompt or --append-system-prompt included — sent, and recorded; every later request and resume sends the record as-is, even when a later launch passes different text, until the conversation is compacted. off: never record; the prompt is rendered fresh every request (for iterating on prompt text).", "on", "off"),
		opt("--teleport [session]", "Not available in sxh (there are no teleport sessions to resume by session ID or link; resume with --resume)"),
		{Flags: "--tmux", Desc: "Create a tmux session for the worktree (requires --worktree); a new window when sxh runs inside tmux. --tmux=classic is accepted and does the same (sxh has no iTerm2 panes).", EqOnly: true, Accept: []string{"classic"}},
		opt("--tools <tools...>", `Built-in tools to make available: "" for none, "default" for the default set, or tool names (e.g. "Bash,Edit,Read")`),
		opt("--verbose", "Override the verbose setting"),
		{Flags: "-v, --version", Desc: "Output the version number", Immediate: true},
		opt("-w, --worktree [name]", "Create a git worktree for this session (optionally named)"),

		// sxh's own options.
		sxhOnly("--daemon-settings <file-or-json>", "Extra settings for sxh-daemon when sxh starts it: a settings JSON file or a JSON object (default: $"+config.EnvSettings+"). Before a command it applies to that command"),
		sxhOnly("--linear", "Append-only output for logs and pipes, the layout --ax-screen-reader selects"),
		choice("--motion <mode>", "Animation (also SXH_TUI_MOTION, settings sxhTui.motion) (sxh only)", "full", "reduced", "off"),
		sxhOnly("--no-autostart", "Do not start sxh-daemon when it is not running"),
		sxhOnly("--no-shell-env", "Do not pass this shell's PATH, virtualenv and similar variables to the session's commands"),
		sxhOnly("--profile <name>", "Settings profile for the session (also "+EnvProfile+" for new sessions; \"\" = none)"),
		sxhOnly("--reduced-motion", "Reduce animation (--motion reduced)"),
		choice("--role <role>", "Attach as observer (read only), controller (prompts, no approvals) or approver (sxh only)", "observer", "controller", "approver"),
		sxhOnly("--socket <path>", "sxh-daemon socket path. Before a command it applies to that command"),
		sxhOnly("--theme <name>", "Theme: "+strings.Join(theme.Names(), ", ")+" or a custom theme name"),
		sxhOnly("--workspace <directory>", "Workspace directory (default: the current directory)"),
	}
	for _, o := range visible {
		if o.Flags == "--role <role>" {
			o.Extra = `default: "approver"`
		}
	}

	// Hidden options (study 1.5): accepted and left out of --help.
	hiddenOpts := []*cmdline.Option{
		hidden("--advisor <model>"),
		hidden("--agent-color <color>"),
		hidden("--agent-id <id>"),
		hidden("--agent-name <name>"),
		hidden("--agent-type <type>"),
		hidden("--allow-other-models"),
		hidden("--append-subagent-system-prompt <prompt>"),
		hidden("--append-subagent-system-prompt-file <file>"),
		hidden("--append-system-prompt-file <file>"),
		hidden("--attach-serve <session_id>"),
		hidden("--await-claim"),
		hidden("--await-initialize"),
		hidden("--channels <servers...>"),
		hidden("--client-data-url <url>"),
		hidden("--correlation-id <id>"),
		hidden("--dangerously-load-development-channels <servers...>"),
		hidden("--deep-link-cwd-b64 <b64>"),
		hidden("--deep-link-last-fetch <ms>"),
		hidden("--deep-link-origin"),
		hidden("--deep-link-repo <slug>"),
		hidden("--enable-auth-status"),
		hidden("--enable-auto-mode"),
		{Flags: "--fast-mode <on|off>", Hidden: true},
		{Flags: "--forward-home-settings <true|false>", Hidden: true, Choices: []string{"true", "false", "1", "0"}},
		hidden("--hold-repository-while-parked"),
		// Claude Code 2.1.341's self-hosted runner options.
		hidden("--args-from-env"),
		hidden("--checkout-stand-in <checkout-and-folder...>"),
		hidden("--stand-in-rules-from-checkout"),
		hidden("--host-keeps-route"),
		hidden("--self-hosted-runner-wizard"),
		hidden("--host-auth-is-org-sign-in"),
		hidden("--include-unsupported-models"),
		hidden("--inherit-permission-mode <mode>"),
		hidden("--init"),
		hidden("--init-only"),
		hidden("--initialize-fields <names>"),
		hidden("--instruction-dirs <json>"),
		hidden("--launch-model-request <request>"),
		hidden("--lead-verify-key <time.key>"),
		hidden("--maintenance"),
		hidden("--managed-settings <json>"),
		hidden("--managed-settings-in-initialize"),
		{Flags: "--max-thinking-tokens <tokens>", Hidden: true, Check: numberArg},
		{Flags: "--max-turns <turns>", Hidden: true, Check: numberArg},
		hidden("--metadata <key=value>"),
		hidden("--on-branch <branch>"),
		hidden("--parent-session-id <id>"),
		hidden("--permission-prompt-tool <tool>"),
		hidden("--plan-mode-instructions <instructions>"),
		hidden("--plan-mode-required"),
		repeat(hidden("--plugin-dir-no-mcp <path>")),
		hidden("--pool <pool_id>"),
		hidden("--prefill <text>"),
		{Flags: "--proactivity <level>", Hidden: true, Choices: []string{"ask", "default", "proactive"}},
		hidden("--prefill-b64 <b64>"),
		hidden("--project-config-root <dir>"),
		// Claude Code scans these in argv (2.1.339, answers captured).
		// --agent-teams is sxh's (Claude Code 2.1.337 scanned it; 2.1.339
		// refuses it as unknown): it turns agent teams on.
		hidden("--agent-teams"),
		{Flags: "--teammate-mode <mode>", Hidden: true, Choices: []string{"auto", "tmux", "iterm2", "in-process"}},
		{Flags: "--task-budget <tokens>", Hidden: true, Check: taskBudgetArg},
		hidden("--messaging-socket-path <path>"),
		hidden("--tree-ready-file <path>"),
		hidden("--agents-view-if-allowed"),
		hidden("--handle-uri <uri>"),
		hidden("--rc [name]"),
		hidden("--ref <ref>"),
		hidden("--remote [description|session_id|url]"),
		hidden("--reply-on-resume"),
		hidden("--runner-declares <names>"),
		hidden("--resume-drops-turn <message id>"),
		hidden("--resume-session-at <message id>"),
		hidden("--rewind-files <user-message-id>"),
		hidden("--sdk-url <url>"),
		hidden("--session-began-as-copy <value>"),
		hidden("--session-mirror"),
		hidden("--system-prompt-file <file>"),
		hidden("--team-name <name>"),
		{Flags: "--thinking <mode>", Hidden: true, Choices: []string{"enabled", "adaptive", "disabled"}},
		{Flags: "--thinking-display <display>", Hidden: true, Choices: []string{"summarized", "omitted", "highlights"}},
		hidden("--watch-artifact <artifact>"),
		hidden("--watch-artifact-no-autoreact <artifact>"),
		hidden("--workload <tag>"),
		// Names Claude Code reads straight from the argument list.
		hidden("--debug-to-stderr"),
		hidden("--ignore-persisted-trust"),
		// sxh's (Claude Code 2.1.337 scanned it; 2.1.339 has it on
		// ultrareview only).
		hidden("--trust-workspace"),
		// sxh's earlier name of --linear.
		hidden("--screen-reader"),
		// config.json is gone (docs/daemon-settings.md): the old flag
		// answers with the new place.
		{Flags: "--config <file>", Hidden: true, Check: func(string) error { return errors.New(config.FormerFlagMessage) }},
	}
	return append(visible, hiddenOpts...)
}

// noService are the options of services sxh has no counterpart for:
// each is accepted and answers with one line (exit status 1). The text
// follows "sxh: --flag: ".
var noService = map[string]string{
	"chrome":                             "sxh has no browser extension",
	"no-chrome":                          "sxh has no browser extension",
	"cloud":                              "sxh has no cloud sessions; sessions run in sxh-daemon on this machine (start one in the background with --bg)",
	"remote":                             "sxh has no cloud sessions; sessions run in sxh-daemon on this machine (start one in the background with --bg)",
	"environment":                        "sxh has no cloud sessions or self-hosted environments",
	"pool":                               "sxh has no cloud sessions or self-hosted environments",
	"teleport":                           "sxh has no cloud sessions to teleport; resume a session with --resume",
	"desktop":                            "sxh has no desktop app; open the session in a terminal with `sxh attach <id>`",
	"file":                               "sxh has no Files API; name the files in the prompt or give their folder with --add-dir",
	"remote-control":                     "sxh has no Remote Control service; open the session from another terminal with `sxh attach <id>`, or from another machine through sxh-daemon's HTTP transport",
	"rc":                                 "sxh has no Remote Control service; open the session from another terminal with `sxh attach <id>`, or from another machine through sxh-daemon's HTTP transport",
	"remote-control-session-name-prefix": "sxh has no Remote Control service",
	"forward-home-settings":              "sxh has no cloud sessions",
	"on-branch":                          "sxh has no cloud sessions; use --worktree for a session on its own branch",
	"ref":                                "sxh has no cloud sessions; use --worktree for a session on its own branch",
	"metadata":                           "sxh has no cloud sessions or self-hosted environments",
	"correlation-id":                     "sxh has no cloud sessions or self-hosted environments",
	"attach-serve":                       "sxh has no cloud sessions",
	"watch-artifact":                     "sxh has no hosted artifacts",
	"watch-artifact-no-autoreact":        "sxh has no hosted artifacts",
	"runner-declares":                    "sxh has no cloud sessions or self-hosted environments",
	"launch-model-request":               "sxh has no SDK host process protocol; clients talk to sxh-daemon over its socket or HTTP transport (docs/protocol.md)",
	"host-auth-is-org-sign-in":           "sxh has no Anthropic organization sign-in",
	"enable-auth-status":                 "sxh has no account sign-in; `sxh auth status` prints each provider's key source",
	"client-data-url":                    "sxh has no signed client configuration documents; models are configured per provider in ~/.sxh/settings.json",
	"allow-other-models":                 "sxh has no signed client configuration documents; models are configured per provider in ~/.sxh/settings.json",
	"workload":                           "sxh sends no billing attribution header",
	"sdk-url":                            "sxh has no SDK host stream; clients talk to sxh-daemon over its socket or HTTP transport (docs/protocol.md)",
	"await-claim":                        "sxh has no SDK host process protocol; clients talk to sxh-daemon over its socket or HTTP transport (docs/protocol.md)",
	"await-initialize":                   "sxh has no SDK host process protocol; clients talk to sxh-daemon over its socket or HTTP transport (docs/protocol.md)",
	"initialize-fields":                  "sxh has no SDK host process protocol; clients talk to sxh-daemon over its socket or HTTP transport (docs/protocol.md)",
	"managed-settings-in-initialize":     "sxh has no SDK host process protocol; managed settings are /etc/sxh/managed-settings.json",
	"hold-repository-while-parked":       "sxh has no SDK host process protocol",
	"args-from-env":                      "--args-from-env counts only as the first argument (argsenv.go); here it does nothing",
	"checkout-stand-in":                  "sxh has no self-hosted runner",
	"stand-in-rules-from-checkout":       "sxh has no self-hosted runner",
	"host-keeps-route":                   "sxh has no self-hosted runner",
	"self-hosted-runner-wizard":          "sxh has no self-hosted runner",
	"session-mirror":                     "sxh has no SDK host process protocol; sxh-daemon keeps every session's event log (events.replay)",
	"session-began-as-copy":              "sxh has no SDK host process protocol; fork a session with --fork-session",
	"agent-id":                           teamFlagRefusal,
	"agent-name":                         teamFlagRefusal,
	"agent-color":                        teamFlagRefusal,
	"agent-type":                         teamFlagRefusal,
	"team-name":                          teamFlagRefusal,
	"lead-verify-key":                    teamFlagRefusal,
	"parent-session-id":                  "sxh records no analytics; a subagent's parent is set by sxh-daemon",
}

// teamFlagRefusal answers the hidden options Claude Code starts a
// teammate's process with. sxh has agent teams, but sxh-daemon makes and
// runs every teammate itself (a teammate's pane shows it with `sxh
// attach`), so no process becomes a teammate by its options; refusing
// them is an owner decision (docs/cc-parity/cli-flags.md).
const teamFlagRefusal = "sxh-daemon starts the teammates of an agent team itself, so no session becomes a teammate by this option; a teammate's pane runs `sxh attach`"

// refuseNoService prints the one line of the first option given that
// needs a service sxh does not have; it reports whether one was given.
func refuseNoService(p *cmdline.Parsed, stderr interface{ Write([]byte) (int, error) }) bool {
	for _, key := range p.Given() {
		if why, ok := noService[key]; ok {
			fmt.Fprintf(stderr, "sxh: --%s: %s\n", key, why)
			return true
		}
	}
	return false
}

// effortLevel is an --effort value as the session takes it: Claude Code
// 2.1.358 reads the level in any case (`--effort HIGH` sends
// output_config.effort "high" and warns of nothing; live, parity run
// oddcli2/effort-upper).
func effortLevel(v string) string { return strings.ToLower(v) }
