package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// planDecided raises a plan (planRequested) and ends it: answer nil is a
// plan nobody decided (st is then the interaction state).
func planDecided(f *fixture, plan string, answer map[string]any, st string, isErr bool) {
	f.link.CallFn = func(method string, params, result any) error { return nil }
	payload := map[string]any{"plan": plan, "plan_path": "/home/dev/.local/share/sxh/plans/ses-1.md"}
	call := f.ev("message.created", map[string]any{"item_id": "it-p", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("it-p", "turn-1", state.ItemToolCall, 10, map[string]any{"call_id": "cp", "name": "ExitPlanMode", "arguments": map[string]any{}})
	content := map[string]any{"interaction_id": "int-1", "call_id": "cp", "kind": "plan", "state": "PENDING", "plan": plan, "plan_path": payload["plan_path"]}
	pi := f.ev("message.created", map[string]any{"item_id": "it-pi", "turn_id": "turn-1", "type": state.ItemPlan})
	pi.Item = item("it-pi", "turn-1", state.ItemPlan, 11, content)
	req := f.ev("interaction.requested", map[string]any{"interaction_id": "int-1", "session_id": "ses-1", "turn_id": "turn-1",
		"call_id": "cp", "kind": "plan", "item_id": "it-pi", "state": "PENDING", "payload": payload, "required_role": "approver"})
	f.emit(call, pi, req)
	if s := f.screen(); strings.Contains(s, "● Plan") || strings.Contains(s, "sxh's plan:\n") && strings.Contains(s, "Rejected") {
		t := f.t
		t.Fatalf("the pending call draws a row (Claude Code draws none):\n%s", s)
	}
	done := map[string]any{"interaction_id": "int-1", "call_id": "cp", "kind": "plan", "state": st, "plan": plan, "plan_path": payload["plan_path"]}
	ev := map[string]any{"interaction_id": "int-1", "kind": "plan", "state": st}
	name := "interaction.cancelled"
	switch {
	case answer != nil:
		done["answer"], done["answered_by"] = answer, f.link.ClientID()
		ev["answer"], ev["answered_by"] = answer, f.link.ClientID()
		name = "interaction.answered"
	default:
		done["answered_by"], ev["answered_by"] = "system", "system"
	}
	upd := f.ev("message.updated", map[string]any{"item_id": "it-pi", "turn_id": "turn-1", "type": state.ItemPlan})
	upd.Item = item("it-pi", "turn-1", state.ItemPlan, 11, done)
	res := f.ev("message.created", map[string]any{"item_id": "it-pr", "turn_id": "turn-1", "type": state.ItemToolResult})
	res.Item = item("it-pr", "turn-1", state.ItemToolResult, 12, map[string]any{"call_id": "cp", "is_error": false,
		"output":         "Your plan has been submitted to the team lead for approval.\n\nPlan file: /home/dev/.sxh/plans/fix-a.md\n\nRequest ID: plan_approval-1@mate@session-1",
		"plan_submitted": map[string]any{"request_id": "plan_approval-1@mate@session-1", "plan_path": "/home/dev/.sxh/plans/fix-a.md"}})
	f.emit(res)
	s := f.screen()
	want := "● Plan submitted for team lead approval\n  ⎿  Plan file: ~/.sxh/plans/fix-a.md\n     Waiting for team lead approval…\n"
	if !strings.Contains(s, want) || strings.Contains(s, "Request ID") || strings.Contains(s, "has been submitted") {
		t.Fatalf("submitted rows:\n%s", s)
	}
	if strings.Contains(s, "Here is sxh's plan") {
		t.Fatalf("a plan dialog opened:\n%s", s)
	}
	lines, _ := f.m.Render(f.m.w, f.m.h)
	raw := strings.Join(lines, "\n")
	if !strings.Contains(raw, f.m.th.Render(theme.ModePlan, "●")+" Plan submitted for team lead approval") ||
		!strings.Contains(raw, f.m.th.Render(theme.Subtle, "  ⎿  Plan file: ~/.sxh/plans/fix-a.md")) ||
		!strings.Contains(raw, f.m.th.Render(theme.Subtle, "     Waiting for team lead approval…")) {
		t.Fatalf("submitted colours:\n%q", raw)
	}
}
