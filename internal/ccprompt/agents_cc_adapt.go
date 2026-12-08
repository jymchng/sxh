package ccprompt

import "strings"

// Claude Code 2.1.337's claude, claude-code-guide and statusline-setup
// built-in agents (agents_cc.go), their slots filled for sxh. The
// adaptations:
//
//   - claude-code-guide answers about Claude Code, its Agent SDK, the
//     Claude API and Claude Tag from the same documentation Claude Code
//     fetches (sxh follows Claude Code). Its fifth domain, `claude plugin
//     eval` and /skill-doctor, is left out with the embedded reference it
//     reads (sxh has neither); local files are CLAUDE.md, .sxh/ and
//     .claude/; settings values are in sxh's user settings file.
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

// guideFifthDomain is the plugin eval part of the guide's description.
const guideFifthDomain = "; (5) `claude plugin eval` (writing and running plugin eval suites, its JSON/report, sandbox, CI) and the `/skill-doctor` report."

// GuideDescription is claude-code-guide's description; withSendMessage
// adds Claude Code's note on continuing a guide agent (when SendMessage
// is offered).
func GuideDescription(withSendMessage bool) string {
	d := strings.Replace(ccGuideDescription, guideFifthDomain, ".", 1)
	if withSendMessage {
		d += strings.ReplaceAll(ccGuideDescriptionContinue, "${kn}", "SendMessage")
	}
	return d
}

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
}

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
		"${exs}", "https://platform.claude.com/llms.txt",
		"${txs}", "https://claude.com/docs/llms.txt",
		"${nxs}", "https://claude.com/docs/claude-tag/overview.md",
		"${jn}", "WebFetch", "${bd}", "WebSearch", "${o}", tools,
	).Replace(ccGuidePrompt)
	p = strings.NewReplacer(
		"**Your expertise spans five domains:**", "**Your expertise spans four domains:**",
		"\n\n5. **Plugin evaluation and skill diagnostics**: the `claude plugin eval` / `claude plugin eval init` CLI harness (writing eval cases and graders, running suites, the results JSON and HTML report, the eval sandbox, CI use, availability) and the `/skill-doctor` skill usage report. There is no public docs page for these yet: answer them from the \"Plugin eval and /skill-doctor\" reference embedded at the end of this prompt, not from memory and not from a guessed URL.\n", "\n",
		"- `claude plugin eval` and `/skill-doctor` (both generally available) are newer than your training data. Answer them from the embedded reference below; if it says plugin eval is switched off in this session, lead with that rather than saying the command does not exist.\n", "",
		"(CLAUDE.md, .claude/ directory)", "(CLAUDE.md, .sxh/ and .claude/ directories)",
	).Replace(p)
	z := p + "\n- When you cannot find an answer or the feature doesn't exist, direct the user to use /feedback to report a feature request or bug"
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
