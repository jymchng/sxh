package builtin

import (
	"strings"
	"testing"
)

// PROMPT: a -p session gets Claude Code's sdk-cli Agent text and its
// run_in_background parameter (capture 142).
func TestHeadlessAgentDefinition(t *testing.T) {
	def := NewTaskTool(AgentDescription(true), nil).Definition()
	h := HeadlessAgentDefinition(def)
	if strings.Contains(h.Description, "A fork runs in the background") ||
		!strings.Contains(h.Description, "\nA fork keeps its tool output out of your context. If you are the fork, execute directly — don't re-delegate.\n") ||
		!strings.Contains(h.Description, "(auto-cleaned if unchanged).\n- Subagents run in the background by default;") {
		t.Fatalf("description:\n%s", h.Description)
	}
	if s := string(h.InputSchema); !strings.Contains(s, `"run_in_background":{"description":"Agents run in the background by default;`) ||
		strings.Index(s, `"run_in_background"`) > strings.Index(s, `"isolation"`) {
		t.Fatalf("schema: %s", s)
	}
	if !strings.Contains(def.Description, "frontmatter or SDK `agents`)") {
		t.Fatalf("interactive description lost Claude Code's SDK agents: %s", def.Description)
	}
}
