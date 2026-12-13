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
	res.Item = item("it-pr", "turn-1", state.ItemToolResult, 12, map[string]any{"call_id": "cp", "output": map[string]any{
		"output": "MODEL-FACING RESULT TEXT", "is_error": isErr}})
	f.emit(upd, f.ev(name, ev), res)
}

const tenLinePlan = "# Plan: add a greeting\n\n1. Create `hello.txt` with one line.\n2. Add a test that reads it.\n3. Run the tests.\n4. Update the README with a usage note.\n5. Commit the change.\n6. Push the branch.\n\nThe change is small and has no risk."

// OWN-014 P1, REND-24: a rejected plan is Claude Code 2.1.341's dim
// `⎿  Rejected Claude's plan:` over the whole plan in a round box in the
// plan colour, as wide as its widest line, with no call row and no
// feedback row (capture cc-2.1.341/plan-rows/rejected.txt; "sxh" for
// "Claude").
func TestPlanRowsRejected(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.configChanged("plan")
	planDecided(f, tenLinePlan, map[string]any{"approved": false, "feedback": "make it shorter"}, "ANSWERED", true)
	s := f.screen()
	want := `  ⎿  Rejected sxh's plan:
     ╭─────────────────────────────────────────╮
     │ Plan: add a greeting                    │
     │                                         │
     │ 1. Create hello.txt with one line.      │
     │ 2. Add a test that reads it.            │
     │ 3. Run the tests.                       │
     │ 4. Update the README with a usage note. │
     │ 5. Commit the change.                   │
     │ 6. Push the branch.                     │
     │                                         │
     │ The change is small and has no risk.    │
     ╰─────────────────────────────────────────╯`
	if !strings.Contains(s, want) {
		t.Fatalf("rejected rows:\n%s", s)
	}
	for _, not := range []string{"● Plan", "MODEL-FACING", "make it shorter", "Plan rejected", "User rejected"} {
		if strings.Contains(s, not) {
			t.Fatalf("%q shown:\n%s", not, s)
		}
	}
	// The title row is dim and the box has the plan colour.
	lines, _ := f.m.Render(f.m.w, f.m.h)
	raw := strings.Join(lines, "\n")
	if !strings.Contains(raw, f.m.th.Render(theme.Subtle, "  ⎿  Rejected sxh's plan:")) {
		t.Fatalf("the title row is not dim:\n%q", raw)
	}
	if !strings.Contains(raw, f.m.th.Render(theme.ModePlan, "╭"+strings.Repeat("─", 41)+"╮")) {
		t.Fatalf("the box is not in the plan colour:\n%q", raw)
	}
}

// A rejected call that had no plan shows `No plan found` in a box as
// wide as the title row (capture plan-rows/none-rejected.txt).
func TestPlanRowsRejectedNoPlan(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.configChanged("plan")
	planDecided(f, "", map[string]any{"approved": false}, "ANSWERED", true)
	want := "  ⎿  Rejected sxh's plan:\n     ╭──────────────────╮\n     │ No plan found    │\n     ╰──────────────────╯"
	if s := f.screen(); !strings.Contains(s, want) {
		t.Fatalf("no-plan rows:\n%s", s)
	}
}

// A plan nobody decided (the turn was cancelled, the approval expired)
// reads `Interrupted · no decision saved on sxh's plan:` over the box.
func TestPlanRowsInterrupted(t *testing.T) {
	for _, st := range []string{"CANCELLED", "EXPIRED"} {
		f := newFixture(t, daemonlink.RoleApprover)
		withCaps(f, tui3Features...)
		f.configChanged("plan")
		planDecided(f, "Do the thing.", nil, st, true)
		want := "  ⎿  Interrupted · no decision saved on sxh's plan:\n     ╭────────────────────────────────────────────╮\n     │ Do the thing.                              │\n     ╰────────────────────────────────────────────╯"
		if s := f.screen(); !strings.Contains(s, want) {
			t.Fatalf("%s rows:\n%s", st, s)
		}
	}
}

// Approving "Exit plan mode?" (no plan) is `● Exited plan mode`, the
// bullet in the plan colour (capture plan-rows/none-exited.txt).
func TestPlanRowsExitedAndApprovedColour(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.configChanged("plan")
	planDecided(f, "", map[string]any{"approved": true}, "ANSWERED", false)
	s := f.screen()
	if !strings.Contains(s, "● Exited plan mode") || strings.Contains(s, "⎿") || strings.Contains(s, "MODEL-FACING") {
		t.Fatalf("exited row:\n%s", s)
	}
	lines, _ := f.m.Render(f.m.w, f.m.h)
	if raw := strings.Join(lines, "\n"); !strings.Contains(raw, f.m.th.Render(theme.ModePlan, "●")+" Exited plan mode") {
		t.Fatalf("the bullet is not in the plan colour:\n%q", raw)
	}

	g := newFixture(t, daemonlink.RoleApprover)
	withCaps(g, tui3Features...)
	g.configChanged("plan")
	g.m.o.Term.Home = "/home/dev"
	planDecided(g, tenLinePlan, map[string]any{"approved": true, "next_mode": "default"}, "ANSWERED", false)
	s = g.screen()
	want := "● Approved sxh's plan\n  ⎿  Plan saved to: ~/.local/share/sxh/plans/ses-1.md · /plan to edit\n     Plan: add a greeting\n\n     1. Create hello.txt with one line.\n"
	if !strings.Contains(s, want) || !strings.Contains(s, "\n     The change is small and has no risk.\n") {
		t.Fatalf("approved rows:\n%s", s)
	}
	lines, _ = g.m.Render(g.m.w, g.m.h)
	raw := strings.Join(lines, "\n")
	if !strings.Contains(raw, g.m.th.Render(theme.ModePlan, "●")+" Approved sxh's plan") ||
		!strings.Contains(raw, g.m.th.Render(theme.Subtle, "  ⎿  Plan saved to: ~/.local/share/sxh/plans/ses-1.md · /plan to edit")) {
		t.Fatalf("approved colours:\n%q", raw)
	}
}

// AGENT-16, REND-24: a teammate's ExitPlanMode result is Claude Code's
// `Plan submitted for team lead approval` (the bullet in the plan
// colour) over the dim plan file (with `~`) and `Waiting for team lead
// approval…` (2.1.337 `dw`, awaitingLeaderApproval). No plan dialog is
// raised, and the model-facing text is not drawn.
func TestPlanRowsSubmittedToLead(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.configChanged("plan")
	f.m.o.Term.Home = "/home/dev"
	call := f.ev("message.created", map[string]any{"item_id": "it-p", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("it-p", "turn-1", state.ItemToolCall, 10, map[string]any{"call_id": "cp", "name": "ExitPlanMode", "arguments": map[string]any{}})
	f.emit(call)
	if s := f.screen(); strings.Contains(s, "Plan submitted") || strings.Contains(s, "● Plan") {
		t.Fatalf("the running call draws a row:\n%s", s)
	}
	res := f.ev("message.created", map[string]any{"item_id": "it-pr", "turn_id": "turn-1", "type": state.ItemToolResult})
	res.Item = item("it-pr", "turn-1", state.ItemToolResult, 12, map[string]any{"call_id": "cp", "output": map[string]any{
		"output": "Your plan has been submitted to the team lead for approval.\n\nPlan file: /home/dev/.sxh/plans/fix-a.md\n\nRequest ID: plan_approval-1@mate@session-1",
		"data": map[string]any{"awaiting_leader_approval": true, "request_id": "plan_approval-1@mate@session-1",
			"plan_path": "/home/dev/.sxh/plans/fix-a.md", "plan": "# Fix"}}})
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
