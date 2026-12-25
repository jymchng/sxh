package application

import (
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// OWN-022: what CLAUDE_CODE_DISABLE_ATTACHMENTS and simple mode leave of
// the notices of a model call (Claude Code 2.1.337 oVi under f3r; live
// 2.1.341, captures cc-2.1.341/disable-attachments).
func TestGateNotice(t *testing.T) {
	type n struct {
		kind  string
		order int
	}
	all := []n{
		{"hook_session_start", agent.NoticeOrderHookStart},
		{NoticeEnvironment, agent.NoticeOrderEnvironment},
		{NoticeModel, agent.NoticeOrderModel},
		{NoticeOutputStyle, agent.NoticeOrderOutputStyle},
		{NoticeLanguage, agent.NoticeOrderLanguage},
		{"post_compact_files", agent.NoticeOrderRestoredFiles},
		{NoticePlanReference, agent.NoticeOrderPlanReference},
		{"invoked_skills", agent.NoticeOrderInvokedSkills},
		{"unloaded_tools", agent.NoticeOrderUnloadedTools},
		{noticeKindDeferredTools, agent.NoticeOrderDeferred},
		{NoticeAgentTypes, agent.NoticeOrderAgents},
		{noticeKindMCPInstructions, agent.NoticeOrderMCPInstructions},
		{NoticeNestedMemory, agent.NoticeOrderNestedMemory},
		{NoticeChangedFiles, agent.NoticeOrderNestedMemory - 1},
		{noticeKindUnavailableMCPTools, agent.NoticeOrderUnavailableMCPTools},
		{noticeKindSkills, agent.NoticeOrderSkills},
		{"agent_skills", agent.NoticeOrderSkills},
		{NoticePlanMode, agent.NoticeOrderPlanMode},
		{NoticeTaskReminder, agent.NoticeOrderPlanMode + 5},
		{NoticeStyleReminder, agent.NoticeOrderStyleReminder},
		{NoticeIDEDiagnostics, agent.NoticeOrderStyleReminder + 2}, // the editor's new problems: skipped as Claude Code's diagnostics
		{NoticePastedContent, agent.NoticeOrderHookPrompt - 1},
		{"hook_user_prompt_submit", agent.NoticeOrderHookPrompt},
		{noticeKindAsyncHookResponse, agent.NoticeOrderHookPrompt},
		{ContextSourceTokensReminder, agent.NoticeOrderTotalTokens},
		{NoticeDate, agent.NoticeOrderDate},
	}
	sent := func(mode attachMode, post bool) string {
		var kept []n
		for _, x := range all {
			if order, ok := gateNotice(mode, post, x.kind, x.order); ok {
				kept = append(kept, n{x.kind, order})
			}
		}
		sort.SliceStable(kept, func(i, j int) bool { return kept[i].order < kept[j].order })
		var out []string
		for _, x := range kept {
			out = append(out, x.kind)
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		name string
		mode attachMode
		post bool
		want string
	}{
		{"CLAUDE_CODE_DISABLE_ATTACHMENTS", attachReduced, false,
			"hook_session_start agent_types environment model output_style language post_compact_files plan_file_reference invoked_skills unloaded_tools agent_skills pasted_content_note hook_user_prompt_submit date"},
		{"CLAUDE_CODE_DISABLE_ATTACHMENTS after a compaction", attachReduced, true,
			"hook_session_start environment model output_style language post_compact_files plan_file_reference invoked_skills unloaded_tools deferred_tools agent_types mcp_instructions mcp_unavailable_tools agent_skills pasted_content_note hook_user_prompt_submit date"},
		{"simple mode", attachSimple, false,
			"hook_session_start post_compact_files plan_file_reference invoked_skills unloaded_tools agent_skills pasted_content_note hook_user_prompt_submit"},
		{"simple mode after a compaction", attachSimple, true,
			"hook_session_start post_compact_files plan_file_reference invoked_skills unloaded_tools deferred_tools agent_types mcp_instructions mcp_unavailable_tools agent_skills pasted_content_note hook_user_prompt_submit"},
	} {
		if got := sent(c.mode, c.post); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
	for _, k := range AttachmentGatedKinds() {
		found := false
		for _, x := range all {
			found = found || x.kind == k
		}
		if !found {
			t.Errorf("gated kind %q is not covered by this test", k)
		}
	}
}
