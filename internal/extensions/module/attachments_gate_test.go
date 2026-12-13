package extmodule

import (
	"slices"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
)

// OWN-022: the notices of this module that
// CLAUDE_CODE_DISABLE_ATTACHMENTS and simple mode leave out are known to
// the gate by their kinds (internal/application/attachments_gate.go);
// the subagent's preloaded skills and the hook context are not gated.
func TestAttachmentGatedKinds(t *testing.T) {
	gated := application.AttachmentGatedKinds()
	m := &Module{}
	kinds := map[string]bool{}
	for _, n := range m.loopHooks().Notices {
		kinds[n.Kind] = true
	}
	for _, k := range []string{deferredSectionKind, noticeMCPInstructions, noticeUnavailableMCPTools, "skills", "async_hook_response"} {
		if !slices.Contains(gated, k) {
			t.Errorf("notice kind %q is not gated", k)
		}
	}
	for _, k := range []string{NoticeAgentSkills, noticeHookStart, noticeSubagentStart, noticeHookPrompt, "hook_notes", "invoked_skills", "unloaded_tools"} {
		if slices.Contains(gated, k) {
			t.Errorf("notice kind %q is gated", k)
		}
	}
	for _, k := range []string{"skills", "async_hook_response", "hook_notes"} {
		if !kinds[k] {
			t.Errorf("no notice of kind %q is registered", k)
		}
	}
}
