package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/commands"
)

// Group D commands as Claude Code 2.1.337 (docs/cc-parity/commands-audit.md).

// TestAgentsRemovedText: /agents is hidden in Claude Code 2.1.337 and
// prints where agents live, kept as a local command record.
func TestAgentsRemovedText(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/agents")
	want := "The /agents wizard has been removed.\n\nAsk the model to create or update subagents for you (e.g. \"create a code-reviewer subagent that ...\"),\nor edit the files directly:\n  • .sxh/agents/          (this project)\n  • ~/.sxh/agents/        (all projects)"
	wantRecord(t, f, "agents", "", want, "", false)
	if c, ok := commands.Lookup("agents"); !ok || !c.Hidden {
		t.Fatal("/agents is not hidden")
	}
}
