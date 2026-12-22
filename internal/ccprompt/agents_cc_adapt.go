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
// stdin JSON it documents is Claude Code's, which the status line
// command of sxh gets too (internal/tui/statusline.Input).
func StatuslinePrompt(dir string) string {
	return Brand(strings.NewReplacer("${o}", dir, "${uxs()}", "", "~/.claude", "~/.sxh").Replace(ccStatuslinePrompt))
}
