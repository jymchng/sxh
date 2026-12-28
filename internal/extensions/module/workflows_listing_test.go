package extmodule

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/workflow"
)

// Claude Code 2.1.358 lists a saved workflow among the skills as
// `- <name>: <description> - <whenToUse>` (auto-workflow-runs).
func TestSavedWorkflowListedWithWhenToUse(t *testing.T) {
	snap := &snapshot{commands: []extensions.Command{
		workflowCommand(workflow.Named{Source: "project", Name: "zsaved", Description: "A saved one", WhenToUse: "when asked for zsaved"}),
		workflowCommand(workflow.Named{Source: "project", Name: "zplain", Description: "No hint"}),
	}}
	listing, _ := extensions.SkillListing(commandSkills(snap), extensions.ListingOptions{})
	for _, want := range []string{"- zsaved: A saved one - when asked for zsaved", "- zplain: No hint"} {
		if !strings.Contains(listing+"\n", want+"\n") {
			t.Fatalf("the listing has no line %q:\n%s", want, listing)
		}
	}
}
