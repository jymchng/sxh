package ccprompt

import (
	_ "embed"
	"strings"
)

// Claude Code 2.1.337's claude, claude-code-guide and statusline-setup
// built-in agents (agents_cc.go), their slots filled for sxh. The
// adaptations:
//
//   - claude-code-guide answers about Claude Code, its Agent SDK, the
//     Claude API, Claude Tag, and `claude plugin eval` and /skill-doctor
//     from the same documentation and embedded reference Claude Code
//     2.1.351 gives it (sxh follows Claude Code); local files are
//     CLAUDE.md and .sxh/ (Claude Code: .claude/); settings values are
//     in sxh's user settings file; the issues page is sxh's.
//   - statusline-setup writes sxh's user settings (~/.sxh, or
//     $SXH_CONFIG_DIR) instead of ~/.claude; "Claude Code" names sxh.

// Built-in agent names.
const (
	ClaudeAgentName     = "claude"
	GuideAgentName      = "claude-code-guide"
	StatuslineAgentName = "statusline-setup"
)

// Descriptions of the three agents.
const (
	ClaudeAgentDescription = ccClaudeAgentDescription
	StatuslineDescription  = "Use this agent to configure the user's " + Product + " status line setting."
)

// ClaudeAgentPrompt is the claude agent's text, appended to the main
// system prompt (appendSystemPrompt).
var ClaudeAgentPrompt = strings.ReplaceAll(ccClaudeAgentPrompt, "${_t}", "Agent")

// GuideDescription is claude-code-guide's description, with its five
// domains (the fifth, `claude plugin eval` and /skill-doctor, since
// Claude Code 2.1.351; harness a-attribution); withSendMessage adds
// Claude Code's note on continuing a guide agent (when SendMessage is
// offered).
func GuideDescription(withSendMessage bool) string {
	d := ccGuideDescription
	if withSendMessage {
		d += strings.ReplaceAll(ccGuideDescriptionContinue, "${kn}", "SendMessage")
	}
	return d
}

// guidePluginEvalReference is the "Plugin eval and /skill-doctor"
// reference Claude Code 2.1.351 embeds at the end of the guide's prompt
// (captured live from its request, parity scenario guide.tui,
// docs/cc-parity/captures/cc-2.1.351/attrib). Its "In THIS session"
// line is the one Claude Code writes without feature settings: plugin
// eval available, /skill-doctor not (sxh: `sxh plugin eval` is always
// there and /skill-doctor always says it is unavailable).
//
//go:embed guide_plugin_eval.md
var guidePluginEvalReference string

// GuideContext is what claude-code-guide's prompt lists of the user's
// setup (Claude Code's getSystemPrompt of v7n).
type GuideContext struct {
	// SearchTools: Glob and Grep are offered (else find and grep).
	SearchTools bool
	// Skills are the prompt commands and skills ("- /name: description";
	// MCP prompts without one).
	Skills []GuideCommand
	// Agents are the custom agent types (name, description).
	Agents [][2]string
	// MCPServers are the configured MCP servers' names.
	MCPServers []string
	// PluginSkills are the plugins' commands and skills.
	PluginSkills []GuideCommand
	// SettingsKeys are the configured settings keys, sorted.
	SettingsKeys []string
	// SettingsFile is the user settings file as shown (~/.sxh/settings.json).
	SettingsFile string
	// FeedbackOff: /feedback is switched off (DISABLE_FEEDBACK_COMMAND,
	// DISABLE_BUG_COMMAND, CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC), so
	// the last guideline names the issues page.
	FeedbackOff bool
}

// The guide's last guideline (Claude Code 2.1.351: two literals of its
// string table; the parity harness, whose runs set
// CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC, sees the second). The issues
// page is sxh's (docs/differences-from-cc.md "Prompt adaptations").
const (
	guideFeedbackLine = "- When you cannot find an answer or the feature doesn't exist, direct the user to use /feedback to report a feature request or bug"
	guideIssuesLine   = "- When you cannot find an answer or the feature doesn't exist, direct the user to report the issue at https://github.com/jymchng/sxh/issues"
)

// GuideCommand is one command or skill of GuideContext.
type GuideCommand struct {
	Name, Description string
	MCP               bool
}

// GuidePrompt is claude-code-guide's system prompt.
func GuidePrompt(c GuideContext) string {
	tools := "Read, `find`, and `grep`"
	if c.SearchTools {
		tools = "Read, Glob, and Grep"
	}
	p := strings.NewReplacer(
		"${R7n}", "https://code.claude.com/docs/en/claude_code_docs_map.md",
		"${exs}", "https://platform.claude.com/docs/llms.txt",
		"${txs}", "https://claude.com/docs/llms.txt",
		"${nxs}", "https://claude.com/docs/claude-tag/overview.md",
		"${jn}", "WebFetch", "${bd}", "WebSearch", "${o}", tools,
	).Replace(ccGuidePrompt)
	p = strings.NewReplacer(
		"(CLAUDE.md, .claude/ directory)", "(CLAUDE.md, .sxh/ directory)",
	).Replace(p)
	last := guideFeedbackLine
	if c.FeedbackOff {
		last = guideIssuesLine
	}
	z := p + "\n" + last + "\n\n---\n\n" + guidePluginEvalReference
	var s []string
	if len(c.Skills) > 0 {
		var l []string
		for _, k := range c.Skills {
			if k.MCP {
				l = append(l, "- /"+k.Name)
			} else {
				l = append(l, "- /"+k.Name+": "+k.Description)
			}
		}
		s = append(s, "**Available custom skills in this project:**\n"+strings.Join(l, "\n"))
	}
	if len(c.Agents) > 0 {
		var l []string
		for _, a := range c.Agents {
			l = append(l, "- "+a[0]+": "+a[1])
		}
		s = append(s, "**Available custom agents configured:**\n"+strings.Join(l, "\n"))
	}
	if len(c.MCPServers) > 0 {
		s = append(s, "**Configured MCP servers:**\n- "+strings.Join(c.MCPServers, "\n- "))
	}
	if len(c.PluginSkills) > 0 {
		var l []string
		for _, k := range c.PluginSkills {
			l = append(l, "- /"+k.Name+": "+k.Description)
		}
		s = append(s, "**Available plugin skills:**\n"+strings.Join(l, "\n"))
	}
	if len(c.SettingsKeys) > 0 {
		s = append(s, "**Settings keys configured (values omitted):** "+strings.Join(c.SettingsKeys, ", ")+". To see values, the user can run the in-session `/config` command or open `"+c.SettingsFile+"`.")
	}
	if len(s) == 0 {
		return z
	}
	return z + "\n\n---\n\n# User's Current Configuration\n\nThe user has the following custom setup in their environment:\n\n" + strings.Join(s, "\n\n") +
		"\n\nWhen answering questions, consider these configured features and proactively suggest them when relevant."
}

// StatuslinePrompt is statusline-setup's system prompt; dir is sxh's
// user configuration folder as shown (~/.sxh, or $SXH_CONFIG_DIR). The
// stdin JSON it documents is sxh's (internal/tui/statusline.Input), and
// the examples keep to its fields.
func StatuslinePrompt(dir string) string {
	p := strings.NewReplacer("${o}", dir, "${uxs()}", "", "~/.claude", "~/.sxh").Replace(ccStatuslinePrompt)
	p = splice(p, "1. The statusLine command will receive the following JSON input via stdin:\n", "   \n   You can use this JSON data in your command like:", statuslineInput)
	p = splice(p, "   - $(cat | jq -r '.workspace.current_dir')\n", "\n\n   Or store it in a variable first:", "   - $(cat | jq -r '.sxh.permission_mode')")
	p = splice(p, "   To display context remaining percentage", "2. For longer commands", statuslineExamples)
	return Brand(p)
}

// splice replaces the text between from (kept) and to (kept) with text.
func splice(s, from, to, text string) string {
	i := strings.Index(s, from)
	if i < 0 {
		return s
	}
	i += len(from)
	j := strings.Index(s[i:], to)
	if j < 0 {
		return s
	}
	return s[:i] + text + s[i+j:]
}

// statuslineInput is sxh's status line input, in Claude Code's layout.
const statuslineInput = `   {
     "session_id": "string", // Unique session ID
     "session_name": "string", // Optional: Human-readable session name set via /rename
     "cwd": "string",         // Current working directory
     "model": {
       "id": "string",           // Model ID (e.g., "claude-sonnet-5-5")
       "display_name": "string", // Optional: Display name (e.g., "Sonnet 5.5")
       "provider": "string"      // Optional: Provider the model is served by (e.g., "anthropic")
     },
     "effort": {                  // Optional, only present when the session has an effort level
       "level": "low" | "medium" | "high" | "xhigh" | "max"  // Session effort level
     },
     "workspace": {
       "current_dir": "string",  // Current working directory path
       "project_dir": "string"   // Project root directory path
     },
     "version": "string",        // sxh app version (e.g., "0.1.0")
     "cost": {                   // Optional: the session's cost so far
       "total_cost_usd": number,         // Optional: cost in USD (absent for unpriced models)
       "total_api_duration_ms": number   // Time spent in model calls
     },
     "context_window": {         // Optional: present after the first model call
       "context_window_size": number,    // Context window size for current model (e.g., 200000)
       "used_percentage": number,        // Optional: % of the context window used (0-100)
       "total_input_tokens": number,     // Input tokens of the last model call
       "total_output_tokens": number     // Output tokens of the last model call
     },
     "sxh": {
       "session_state": "string",        // Optional: session state (e.g., "ACTIVE")
       "permission_mode": "string",      // Optional: permission mode (e.g., "default", "plan")
       "pending_approvals": number,      // Approvals waiting for an answer
       "connection": "string",           // Optional: connection to the daemon (e.g., "connected")
       "daemon_version": "string"        // Optional: daemon version
     }
   }
`

// statuslineExamples are Claude Code's further examples over sxh's
// fields.
const statuslineExamples = `   To display context used percentage:
   - input=$(cat); used=$(echo "$input" | jq -r '.context_window.used_percentage // empty'); [ -n "$used" ] && echo "Context: $used% used"

   To display the session's cost when it is known:
   - input=$(cat); cost=$(echo "$input" | jq -r '.cost.total_cost_usd // empty'); [ -n "$cost" ] && printf 'Cost: $%.2f' "$cost"

   To show waiting approvals:
   - input=$(cat); n=$(echo "$input" | jq -r '.sxh.pending_approvals // 0'); [ "$n" -gt 0 ] && echo "$n approval(s) waiting"

`
