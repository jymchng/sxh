package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// D353-35 (Claude Code 2.1.353): the workflow prompt shows why auto
// mode asks; a prompt that is not auto mode's keeps the dialog's own
// text.
func TestWorkflowPromptShowsWhyAutoModeAsks(t *testing.T) {
	args := map[string]any{"script": "export const meta = {description: 'Ship it'}\n"}
	view := func(reason string) string {
		s := richSession(t, "Workflow", args, state.Approval{ApprovalPrompt: state.ApprovalPrompt{Reason: reason}})
		e := env(s)
		p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
		return plain(p.View(e, 120, 40))
	}
	reason := "Auto mode needs your confirmation for this workflow.\n3 consecutive actions were blocked. Please review the transcript before continuing.\n\nLatest blocked action: [Canned] no"
	got := view(reason)
	for _, want := range []string{"Run a dynamic workflow?", "│ Auto mode needs your confirmation for this workflow.", "│ Latest blocked action: [Canned] no"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if got := view("matched rule Workflow"); strings.Contains(got, "matched rule") || !strings.Contains(got, "Run a dynamic workflow?") {
		t.Fatalf("another reason:\n%s", got)
	}
}
