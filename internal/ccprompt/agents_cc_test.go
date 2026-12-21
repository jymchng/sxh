package ccprompt

import (
	"strings"
	"testing"
)

// PROMPT-28: the claude, claude-code-guide and statusline-setup agents
// carry Claude Code's texts with sxh's slots and adaptations.
func TestBuiltinAgentTextsAsClaudeCode(t *testing.T) {
	if strings.Contains(ClaudeAgentPrompt, "${") || !strings.Contains(ClaudeAgentPrompt, "spawn a subagent when you have the Agent tool") {
		t.Fatalf("claude prompt:\n%s", ClaudeAgentPrompt)
	}
	d := GuideDescription(true)
	if !strings.HasSuffix(d, "`/install-slack-app`; (5) `claude plugin eval` (writing and running plugin eval suites, its JSON/report, sandbox, CI) and the `/skill-doctor` report; (6) Claude Ship (Code Review, PR Steward, Claude Approvals for GitHub PRs) - what it is, setup, settings. **IMPORTANT:** Before spawning a new agent, check if there is already a running or recently completed claude-code-guide agent that you can continue via SendMessage.") {
		t.Fatalf("guide description: %s", d)
	}
	p := GuidePrompt(GuideContext{
		Skills: []GuideCommand{{Name: "deploy", Description: "Ship it"}, {Name: "mcp__s__p", MCP: true}},
		Agents: [][2]string{{"reviewer", "Reviews code"}}, MCPServers: []string{"github"},
		SettingsKeys: []string{"model", "theme"}, SettingsFile: "~/.sxh/settings.json",
	})
	for _, want := range []string{
		"**Your expertise spans six domains:**",
		"\n\n6. **Claude Ship**: hosted agents for an organization's GitHub pull requests.",
		"- **Claude Ship docs** (https://code.claude.com/docs/en/claude-ship.md): Fetch this for questions about Claude Ship or its agents",
		"- Claude Ship is newer than your training data. Fetch the Claude Ship docs above before answering questions about it.\n",
		"\n\n5. **Plugin evaluation and skill diagnostics**: the `claude plugin eval` / `claude plugin eval init` CLI harness",
		"- **Claude API docs** (https://platform.claude.com/docs/llms.txt): Fetch this",
		"- `claude plugin eval` and `/skill-doctor` (both generally available) are newer than your training data.",
		"7. Reference local project files (CLAUDE.md, .sxh/ directory) when relevant using Read, `find`, and `grep`\n",
		"\n- When you cannot find an answer or the feature doesn't exist, direct the user to use /feedback to report a feature request or bug\n\n---\n\n# Plugin eval and /skill-doctor (embedded offline reference)\n\nIn THIS session: `claude plugin eval` is available in this session",
		"`/skill-doctor` is NOT available in this session.",
		"\n\n**Style.** Verify availability first; give exact commands and keys; there is no docs URL to link yet - say so and suggest `/feedback` for gaps (or the public issues page when `/feedback` is disabled for the user).\n\n\n---\n\n# User's Current Configuration",
		"**Available custom skills in this project:**\n- /deploy: Ship it\n- /mcp__s__p\n\n**Available custom agents configured:**\n- reviewer: Reviews code\n\n**Configured MCP servers:**\n- github",
		"**Settings keys configured (values omitted):** model, theme. To see values, the user can run the in-session `/config` command or open `~/.sxh/settings.json`.",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("guide prompt lacks %q:\n%s", want, p)
		}
	}
	// /feedback switched off: the issues page (Claude Code 2.1.351, with
	// sxh's address).
	off := GuidePrompt(GuideContext{FeedbackOff: true})
	if !strings.Contains(off, "\n- When you cannot find an answer or the feature doesn't exist, direct the user to report the issue at https://github.com/jymchng/sxh/issues\n\n---\n\n# Plugin eval") ||
		strings.Contains(off, "direct the user to use /feedback") {
		t.Fatalf("guide prompt without /feedback:\n%s", off)
	}
	if strings.Contains(p, "${") {
		t.Fatalf("guide prompt:\n%s", p)
	}
	s := StatuslinePrompt("~/.sxh")
	for _, want := range []string{
		"You are a status line setup agent for sxh. Your job is to create or update the statusLine command in the user's sxh settings.",
		"3. Update the user's ~/.sxh/settings.json with:",
		"~/.sxh/statusline-command.sh",
		`"pending_approvals": number`,
		"   - $(cat | jq -r '.sxh.permission_mode')\n\n   Or store it in a variable first:",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("statusline prompt lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "${") || strings.Contains(s, "~/.claude") || strings.Contains(s, "rate_limits") || strings.Contains(s, "Claude Code") {
		t.Fatalf("statusline prompt:\n%s", s)
	}
}
