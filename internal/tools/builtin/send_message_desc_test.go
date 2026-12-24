package builtin

import (
	"strings"
	"testing"
)

// PROMPT-18 (Claude Code 2.1.337, bundle): SendMessage's description
// names teammates with or without agent teams: the table's "Teammate by
// name" row, the line on teammates' messages, and "a teammate name" in
// the `to` parameter. Only the inbox exception and the "Protocol
// responses (legacy)" section need agent teams
// (application.teamToolDefs adds those).
func TestSendMessageDescriptionNamesTeammates(t *testing.T) {
	def := NewSendMessageTool(nil).Definition()
	for _, want := range []string{
		"| `\"researcher\"` | Teammate by name |\n| `\"main\"` | The main conversation (background subagents only) |",
		"Messages from teammates are delivered automatically; you don't check an inbox.",
	} {
		if !strings.Contains(def.Description, want) {
			t.Errorf("description lacks %q:\n%s", want, def.Description)
		}
	}
	if strings.Contains(def.Description, "## Protocol responses (legacy)") {
		t.Errorf("the protocol section needs agent teams:\n%s", def.Description)
	}
	if !strings.Contains(string(def.InputSchema), ", a teammate name, ") {
		t.Errorf("`to` does not name teammates: %s", def.InputSchema)
	}
}
