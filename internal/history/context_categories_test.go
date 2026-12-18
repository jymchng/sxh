package history

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// TestContextCategories (CMD-13): session.context splits the estimate
// into Claude Code's /context categories: MCP tools apart from the
// built-in tools, the deferred definitions outside the total, and the
// skills listing, the custom agent types and the MCP server instructions
// apart from Messages.
func TestContextCategories(t *testing.T) {
	notice := func(kind, text string) conversation.Item {
		c, _ := json.Marshal(map[string]any{"kind": kind, "text": text})
		return conversation.Item{Type: conversation.APISystem, Content: c}
	}
	skills := "The following skills are available:\n\n- review: Review the change\n- deploy: Ship it to production\n"
	types := "Available agent types for the Agent tool:\n- general-purpose: Catch-all\n- db-migrator: Writes and checks migrations\n"
	instr := "# MCP Server Instructions\n\n## github\nUse the search tool first."
	schema := json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`)
	p := &agent.Preview{
		Tools: []providers.ToolDef{
			{Name: "Read", Description: "Reads a file", InputSchema: schema},
			{Name: "mcp__github__search", Description: "Search issues", InputSchema: schema},
		},
		Items: []conversation.Item{notice("skills", skills), notice("agent_types", types), notice("mcp_instructions", instr)},
		Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{
			providers.TextBlock{Text: skills + "\n\n" + types + "\n\n" + instr + "\n\nhello there, please look at the failing test"}}}},
	}
	b := breakdownOf(p)
	before := b.Total()
	deferred := []tools.Definition{
		{Name: "mcp__linear__list", Description: "List issues", InputSchema: schema},
		{Name: "WebFetch", Description: "Fetch a page", InputSchema: schema},
		{Name: "mcp__github__search", Description: "Search issues", InputSchema: schema}, // loaded: not counted twice
	}
	custom := map[string]agents.Definition{"db-migrator": {Name: "db-migrator", Source: agents.SourceProject}}
	var mcp []ContextTool
	var ags []ContextAgent
	var sks []ContextSkill
	categorize(p, deferred, custom, &b, &mcp, &ags, &sks)

	if b.Total() != before {
		t.Fatalf("total changed: %d -> %d", before, b.Total())
	}
	// Claude Code 2.1.351: each skill's lines at three UTF-16 units a
	// token, rounded ("- review: Review the change" is 27: 9).
	if b.MCPTools <= 0 || b.Tools <= 0 || b.Skills != 9+10 || b.MCPInstructions != EstimateText(instr) ||
		b.CustomAgents != EstimateText("- db-migrator: Writes and checks migrations") || b.Messages <= 0 {
		t.Fatalf("breakdown: %+v", b)
	}
	if b.MCPToolsDeferred <= 0 || b.SystemToolsDeferred <= 0 {
		t.Fatalf("deferred: %+v", b)
	}
	if len(mcp) != 2 || mcp[0].Name != "mcp__github__search" || !mcp[0].Loaded || mcp[0].Server != "github" ||
		mcp[1].Name != "mcp__linear__list" || mcp[1].Loaded || mcp[1].Server != "linear" {
		t.Fatalf("mcp tools: %+v", mcp)
	}
	if len(ags) != 1 || ags[0].Name != "db-migrator" || ags[0].Source != agents.SourceProject || ags[0].Tokens != b.CustomAgents {
		t.Fatalf("agents: %+v", ags)
	}
	// In the listing's order (Claude Code 2.1.351's Skills table).
	if len(sks) != 2 || sks[0].Name != "review" || sks[1].Name != "deploy" || sks[0].Tokens != 9 {
		t.Fatalf("skills: %+v", sks)
	}
}

// Claude Code 2.1.351's /context per-skill figures (parity run
// slash/context-json): a skill's listing lines, its continuation lines
// included (claude-api's TRIGGER/SKIP), at three UTF-16 units a token.
func TestSkillLinesAsClaudeCode(t *testing.T) {
	listing := "The following skills are available for use with the Skill tool:\n\n" +
		"- init: Initialize a new CLAUDE.md file with codebase documentation\n" +
		"- claude-api: Reference.\nTRIGGER \u2014 read FIRST.\nSKIP only when.\n" +
		"- security-review: Complete a security review of the pending changes on the current branch"
	got := skillLines(listing)
	if got["init"] != 22 || got["security-review"] != 30 {
		t.Fatalf("figures: %v", got)
	}
	if want := int64(math.Round(float64(len("- claude-api: Reference.\nTRIGGER \u2014 read FIRST.\nSKIP only when.")-2) / 3)); got["claude-api"] != want {
		t.Fatalf("claude-api: %d, want %d", got["claude-api"], want)
	}
	var b Breakdown
	var sks []ContextSkill
	pendingSkills(listing, &b, &sks)
	if len(sks) != 3 || sks[0].Name != "init" || sks[2].Name != "security-review" || b.Skills != 22+30+got["claude-api"] {
		t.Fatalf("pending: %+v %d", sks, b.Skills)
	}
}
