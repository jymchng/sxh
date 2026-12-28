package history

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// TestContextCalledMCPToolIsLoaded: an MCP tool the conversation called
// while deferred is listed as loaded and counted in "MCP tools"; the
// others stay available (Claude Code 2.1.358, live: after one call
// "Loaded └ mcp__labsrv__picture: 154 tokens" and three under
// "Available").
func TestContextCalledMCPToolIsLoaded(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{}}`)
	p := &agent.Preview{
		Tools: []providers.ToolDef{{Name: "Read", Description: "Reads a file", InputSchema: schema}},
		Messages: []providers.Message{
			{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "a picture, please"}}},
			{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.ToolUseBlock{CallID: "c1", Name: "mcp__labsrv__picture", Input: json.RawMessage(`{}`)}}},
			{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: "c1", Content: "a picture"}}},
		},
	}
	deferred := []tools.Definition{
		{Name: "mcp__labsrv__echo", Description: "Echo the text back.", InputSchema: schema},
		{Name: "mcp__labsrv__picture", Description: "Return a small picture.", InputSchema: schema},
	}
	b := breakdownOf(p)
	var mcp []ContextTool
	var ags []ContextAgent
	var sks []ContextSkill
	categorize(p, deferred, map[string]agents.Definition{}, &b, &mcp, &ags, &sks)
	if len(mcp) != 2 || mcp[0].Name != "mcp__labsrv__picture" || !mcp[0].Loaded || mcp[1].Name != "mcp__labsrv__echo" || mcp[1].Loaded {
		t.Fatalf("mcp tools: %+v", mcp)
	}
	if b.MCPTools != mcp[0].Tokens || b.MCPTools <= 0 || b.MCPToolsDeferred != mcp[1].Tokens {
		t.Fatalf("breakdown: %+v (tools %+v)", b, mcp)
	}
}

// TestContextToolShares: each MCP tool's tokens are its share of the one
// count of them all, by the size of its definition. Claude Code 2.1.358,
// live: the stub counted 1147 for the four tools of the test server;
// /context read "mcp__labsrv__picture: 154 tokens" and, once echo was
// called too, "MCP tools: 354".
func TestContextToolShares(t *testing.T) {
	obj := json.RawMessage(`{"type":"object","properties":{}}`)
	defs := []providers.ToolDef{
		{Name: "mcp__labsrv__echo", Description: "Echo the text back.", InputSchema: json.RawMessage(`{"type": "object", "properties": {"text": {"type": "string"}}, "required": ["text"]}`)},
		{Name: "mcp__labsrv__fail", Description: "Always fails.", InputSchema: obj},
		{Name: "mcp__labsrv__long_output", Description: "Return many lines.", InputSchema: obj},
		{Name: "mcp__labsrv__picture", Description: "Return a small picture.", InputSchema: obj},
	}
	got := toolShares(defs, 1147-toolCountOverhead)
	if got["mcp__labsrv__picture"] != 154 || got["mcp__labsrv__echo"] != 200 {
		t.Fatalf("shares: %v", got)
	}
	if len(toolShares(nil, 100)) != 0 {
		t.Fatal("shares of no tools")
	}
}

// TestContextInstructionBlocksAndTail: the text counted for the MCP
// servers' instructions is their "## <server>" blocks alone (live:
// "## labsrv\nUse echo to repeat text."), and what follows the last
// response is what a second /context adds to Messages.
func TestContextInstructionBlocksAndTail(t *testing.T) {
	notice := func(kind, text string) conversation.Item {
		c, _ := json.Marshal(map[string]any{"kind": kind, "text": text})
		return conversation.Item{Type: conversation.APISystem, Content: c}
	}
	items := []conversation.Item{
		notice("skills", "- a: b"),
		notice("mcp_instructions", "# MCP Server Instructions\n\nThe following MCP servers have provided instructions for how to use their tools and resources:\n\n## labsrv\nUse echo to repeat text.\n\n## other\nBe brief."),
		notice("mcp_instructions", "The following MCP servers have disconnected. Their instructions above no longer apply:\nother"),
	}
	if got := mcpInstructionBlocks(items); got != "## labsrv\nUse echo to repeat text.\n\n## other\nBe brief." {
		t.Fatalf("blocks: %q", got)
	}
	if got := mcpInstructionBlocks(items[:1]); got != "" {
		t.Fatalf("no instructions: %q", got)
	}
	user := func(text string) providers.Message {
		return providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}}
	}
	answer := providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "Done."}}}
	if got := sinceLastResponse([]providers.Message{user("hello"), answer}); got != "" {
		t.Fatalf("nothing after the response: %q", got)
	}
	if got := sinceLastResponse([]providers.Message{user("hello"), answer, user("first output"), user("second output")}); got != "first output\n\nsecond output" {
		t.Fatalf("after the response: %q", got)
	}
	if got := sinceLastResponse([]providers.Message{user("hello")}); got != "" {
		t.Fatalf("no response yet: %q", got)
	}
}
