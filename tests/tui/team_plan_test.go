package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// AGENT-16 (Claude Code 2.1.337's teammate plan approval; docs/protocol/
// agents.md "Teammate plan approval"): a lead in plan mode spawns a
// teammate that must plan first. The teammate's ExitPlanMode opens no
// plan dialog anywhere: the lead's transcript shows the `Plan Approval
// Request from <name>` panel, the lead's side approves, and the
// teammate's own transcript shows `Plan submitted for team lead
// approval`, the plan file, `Waiting for team lead approval…` and then
// the lead's answer.
func TestTeammatePlanApproval(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal, "--agent-teams")
	id := f.sessionID()
	term.Send(harness.KeyShiftTab)
	term.WaitFor(modeAcceptEdits)
	term.Send(harness.KeyShiftTab)
	term.WaitFor(modePlan)
	f.expectDaemonMode(id, "plan")

	submit(term, "e2e team-plan")
	term.WaitFor("Plan Approval Request from planner")
	s := term.WaitFor(harness.All("Team-plan-title-marker", "Team-plan-step-marker", "Plan file: "))
	term.Checkpoint("lead-request")
	if s.Contains("Here is sxh's plan") || s.Contains("plan_approval_request") {
		t.Fatalf("the lead shows a plan dialog or the raw frame:\n%s", s.Framed())
	}

	// The teammate left plan mode (the lead's mode, plan read as
	// default) while the lead still plans.
	var mate string
	eventually(t, "the teammate session", func() bool {
		for _, c := range list(f.do("session.list", map[string]any{"parent_session_id": id})["sessions"]) {
			mate, _ = c["id"].(string)
		}
		return mate != ""
	})
	eventually(t, "the teammate to read the lead's answer", func() bool {
		return strings.Contains(f.historyJSON(mate), "Teammate-plan-verdict-read-marker.")
	})
	h := f.historyJSON(mate)
	for _, want := range []string{"Your plan has been submitted to the team lead for approval.", "Request ID: plan_approval-", "[Plan Approved] You can now proceed with implementation"} {
		if !strings.Contains(h, want) {
			t.Fatalf("the teammate's conversation lacks %q:\n%s", want, h)
		}
	}
	if m := findString(f.do("session.get", map[string]any{"session_id": mate}), "permission_mode"); m != "default" {
		t.Fatalf("teammate permission_mode %q after the approval, want default", m)
	}
	if got := f.eventsJSON(mate, "interaction.requested"); strings.Contains(got, `"kind":"plan"`) {
		t.Fatalf("the teammate's plan raised an interaction: %s", got)
	}
	term.WaitFor(modePlan)

	// The teammate's own transcript.
	second := f.openLabelled("mate", normal, resumeArgs(mate)...)
	waitReady(second)
	s = second.WaitFor(harness.All("Message from @team-lead (ctrl+o to expand)", "Plan submitted for team lead approval", "Plan file: ", "Waiting for team lead approval", "Plan approved by team-lead"))
	second.Checkpoint("teammate")
	if s.Contains("Your plan has been submitted") || s.Contains("[Plan Approved]") {
		t.Fatalf("the teammate's transcript shows the model-facing texts:\n%s", s.Framed())
	}
	// The opening task is mail from the lead (Claude Code's collapsed
	// row), never the raw <teammate-message> block.
	if s.Contains("teammate-message") || s.Contains("teammate_id") || s.Contains("e2e teammate-plan go") {
		t.Fatalf("the teammate's opening task is drawn raw:\n%s", s.Framed())
	}
	if task, row := s.Row("Message from @team-lead"), s.Row("Plan submitted for team lead approval"); task < 0 || task >= row {
		t.Fatalf("the opening task (row %d) must come before the submitted rows (row %d):\n%s", task, row, s.Framed())
	}
	if row, ans := s.Row("Plan submitted for team lead approval"), s.Row("Plan approved by team-lead"); row < 0 || ans <= row {
		t.Fatalf("the answer (row %d) must follow the submitted rows (row %d):\n%s", ans, row, s.Framed())
	}

	// ctrl+o shows the mail: the sender's row with the summary, the text
	// under it.
	second.Send(harness.KeyCtrlO)
	s = second.WaitFor(harness.All("@ team-lead❯ plan-teammate task", "e2e teammate-plan go"))
	second.Checkpoint("teammate-detailed")
	if s.Contains("teammate-message") {
		t.Fatalf("the detailed opening task is drawn raw:\n%s", s.Framed())
	}
}
