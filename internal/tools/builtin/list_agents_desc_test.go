package builtin

import (
	"strings"
	"testing"
)

// PROMPT-18: ListAgents is described with Claude Code 2.1.337's text,
// word for word (no sxh edits).
func TestListAgentsDescriptionIsClaudeCodes(t *testing.T) {
	d := NewListAgentsTool(nil).Definition().Description
	if d != ClaudeCodeDescription(ListAgentsToolName) {
		t.Fatalf("description = %q", d)
	}
	if !strings.HasPrefix(d, "Lists agents you can SendMessage to — in-process subagents you spawned, the teammates on your team, other local Claude sessions on this machine,") ||
		!strings.HasSuffix(d, "A long listing comes in pages: for the next one, pass the `cursor` its last line gives — not needed to message a session whose name you already know.") {
		t.Fatalf("description = %q", d)
	}
}
