package builtin

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/ccdefs"
)

// The older tool texts (Claude Code 2.1.339, parity harness model/id and
// model/id-tui) with sxh's edits carried over.
func TestLegacyDefinition(t *testing.T) {
	old, _ := ccdefs.LegacyDescription("Bash", true)
	bash := LegacyDefinition(tools.Definition{Name: "Bash", Description: "x default 1000, max 60000 for a foreground command\n\n# Sandbox\n- s", InputSchema: []byte(`{}`)}, true)
	for _, want := range []string{"(up to 60000ms / 1 minute for a foreground command). By default, your command will timeout after 1000ms (1 second).",
		"Create the commit with a message.\n", "\n\n# Sandbox\n- s"} {
		if !strings.Contains(bash.Description, want) {
			t.Errorf("Bash text lacks %q", want)
		}
	}
	if strings.Contains(bash.Description, "attribution") || strings.Contains(bash.Description, "`run_in_background` parameter to run") || len(bash.Description) > len(old)+20 {
		t.Errorf("Bash text:\n%s", bash.Description)
	}
	read := LegacyDefinition(tools.Definition{Name: "Read", Description: "new"}, false)
	if !strings.Contains(read.Description, "allows sxh to read images") {
		t.Errorf("Read text: %s", read.Description)
	}
	skill := LegacyDefinition(tools.Definition{Name: "Skill", Description: "Available skills appear in a listing from the system with one-line descriptions."}, false)
	if skill.Description != "Available skills appear in a system-reminder listing with one-line descriptions." {
		t.Errorf("Skill text: %s", skill.Description)
	}
	agent := LegacyDefinition(tools.Definition{Name: TaskToolName, Description: "edited"}, true)
	if agent.Description != "edited" {
		t.Error("an Agent text sxh changed must stay")
	}
	cur := tools.Definition{Name: TaskToolName, Description: HeadlessAgentDefinition(NewTaskTool(AgentDescription(true), nil).Definition()).Description}
	if got, _ := ccdefs.LegacyDescription(TaskToolName, true); LegacyDefinition(cur, true).Description != got {
		t.Error("the headless Agent text is not the older one")
	}
}
