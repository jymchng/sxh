package application

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workflow"
)

// Claude Code 2.1.358 (live: --disable-slash-commands, --disallowedTools
// Skill, --tools without Skill): without a Skill tool the Workflow
// tool's text carries the authoring reference itself, in place of the
// paragraph that says to load the skill, and names the rule of the
// concurrency rather than this machine's figure.
func TestWorkflowTextCarriesTheReferenceWithoutSkillTool(t *testing.T) {
	desc := workflowDescription(workflow.SizeDefault, true)
	if !strings.Contains(desc, "\n\n"+workflow.AuthoringParagraph+"\n\nThis session has the default workflow size guideline") {
		t.Fatalf("the Workflow text has no paragraph about the skill: %q", desc[len(desc)-600:])
	}
	wf := tools.Definition{Name: workflow.ToolName, Description: desc}
	with := []tools.Definition{{Name: "Bash"}, wf, {Name: "Skill"}}
	if got := inlineWorkflowReference(context.Background(), agent.TurnInfo{}, with); got[1].Description != desc {
		t.Errorf("with the Skill tool the text changed")
	}
	without := []tools.Definition{{Name: "Bash"}, wf}
	got := inlineWorkflowReference(context.Background(), agent.TurnInfo{}, without)[1].Description
	if without[1].Description != desc {
		t.Errorf("the given definitions were changed")
	}
	for _, want := range []string{
		"agent(...)))\n\n# Workflow authoring reference\n\nA workflow structures work across many agents",
		"agent() calls that run on this machine are capped per workflow at min(16, max(2, available CPUs - 2)) at a time by default — excess calls queue",
		"hand-author a continuation script.\n\nThis session has the default workflow size guideline: medium",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the text without a Skill tool lacks %q", want)
		}
	}
	if strings.Contains(got, "load the `workflow-authoring` skill") || strings.Contains(got, "{{CONCURRENCY}}") {
		t.Errorf("the text still sends the model to the skill, or has a placeholder")
	}
}
