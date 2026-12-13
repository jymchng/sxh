package hub

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// The lead's screens in Claude Code 2.1.339's teams capture (parity
// scenario teams.tui):
//
//	● Agent(Look around)
//
//	● Teammate started.
//
//
//	● Teammate @mate finished
//	  Mate report: all quiet.
//
//	  ● main
//	  ◯ mate  Look around                                     idle
func TestTeammateRowsAsClaudeCode(t *testing.T) {
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.item("u", "t1", state.ItemUser, map[string]any{"text": "start a teammate"})
	f.item("c", "t1", state.ItemToolCall, map[string]any{"call_id": "k1", "name": "Agent",
		"arguments": map[string]any{"description": "Look around", "name": "mate", "prompt": "look"}})
	f.ev("subagent.started", map[string]any{"child_session_id": "ch", "call_id": "k1", "turn_id": "t1", "description": "Look around",
		"background": true, "teammate": true, "name": "mate", "team_name": "session-1", "color": "blue", "model": "claude-opus-5-5"}, nil, nil)
	f.item("r", "t1", state.ItemToolResult, map[string]any{"call_id": "k1", "output": map[string]any{"output": "Spawned successfully.",
		"data": map[string]any{"teammate": true, "name": "mate", "status": "running"}}})
	f.item("a", "t1", state.ItemAssistant, map[string]any{"text": "Teammate started."})
	f.turn("t1", nil, state.TurnCompleted)
	f.ev("subagent.completed", map[string]any{"child_session_id": "ch", "call_id": "k1", "status": "completed"}, nil, nil)

	mail := `Another Claude session sent a message:
<teammate-message teammate_id="mate" color="blue">
{"type":"idle_notification","from":"mate","timestamp":"2026-12-10T10:00:00.000Z","idleReason":"available","result":"Mate report: all quiet.\nSecond line."}
</teammate-message>`
	meta := map[string]string{"source": "message", "trigger": "teammate_message", "from": "mate"}
	f.turn("t2", meta, state.TurnRunning)
	f.item("u2", "t2", state.ItemUser, map[string]any{"text": mail})
	f.item("a2", "t2", state.ItemAssistant, map[string]any{"text": "Lead saw the teammate go idle."})
	f.turn("t2", meta, state.TurnCompleted)

	out := f.render(100, false)
	for _, bad := range []string{"Backgrounded agent", "claude-opus-5-5", "Another Claude session", "Waiting for", "✻"} {
		if strings.Contains(out, bad) {
			t.Errorf("shows %q:\n%s", bad, out)
		}
	}
	// Two blank rows above the mail (the message's margin and the
	// block's), one under it: harness-report.md, teams.tui.
	if !strings.Contains(out, "● Agent(Look around)\n") || !strings.Contains(out, "● Teammate started.\n\n\n● Teammate @mate finished\n  Mate report: all quiet.…\n\n● Lead saw the teammate go idle.\n") {
		t.Fatalf("teammate rows:\n%s", out)
	}
	if d := f.render(100, true); !strings.Contains(d, "  Mate report: all quiet.\n  Second line.") {
		t.Fatalf("detailed mail:\n%s", d)
	}
	rows := panelAt(f, 0, 100, 5, "", -1)
	if len(rows) != 2 || !strings.HasPrefix(rows[1], "  ◯ mate  Look around") || !strings.HasSuffix(rows[1], "idle") {
		t.Fatalf("panel rows:\n%s", strings.Join(rows, "\n"))
	}
}

// AGENT-16 (Claude Code 2.1.337 bundle `Z_`, `ox`, `Tx`, `Jh`): a
// teammate's plan approval request is a panel in the lead's transcript,
// and the lead's answer a panel in the teammate's.
func TestTeamPlanPanels(t *testing.T) {
	f := newFx(t)
	mail := messaging.PeerFrame(`<teammate-message teammate_id="mate" color="blue">
{"type":"plan_approval_request","from":"mate","timestamp":"2026-12-13T10:00:00.000Z","planFilePath":"/home/dev/.sxh/plans/fix-a.md","planContent":"# Fix the bug\n\n1. Read the code\n2. Write the fix","requestId":"plan_approval-1797122431290@mate@session-0868cf66"}
</teammate-message>

<teammate-message teammate_id="mate" color="blue">
{"type":"idle_notification","from":"mate","timestamp":"2026-12-13T10:00:01.000Z","idleReason":"available","result":"submitted"}
</teammate-message>`)
	meta := map[string]string{"source": "message", "trigger": "teammate_message", "from": "mate"}
	f.turn("t1", meta, state.TurnRunning)
	f.item("u1", "t1", state.ItemUser, map[string]any{"text": mail})
	f.turn("t1", meta, state.TurnCompleted)
	out := f.render(60, false)
	want := strings.Join([]string{
		"╭──────────────────────────────────────────────────────────╮",
		"│ Plan Approval Request from mate                          │",
		"│                                                          │",
		"│ ╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌ │",
		"│  Fix the bug                                             │",
		"│                                                          │",
		"│  1. Read the code                                        │",
		"│  2. Write the fix                                        │",
		"│ ╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌ │",
		"│                                                          │",
		"│ Plan file: /home/dev/.sxh/plans/fix-a.md                 │",
		"╰──────────────────────────────────────────────────────────╯",
		"",
		"",
		"● Teammate @mate finished",
	}, "\n")
	if !strings.Contains(out, want) {
		t.Fatalf("request panel:\n%s\nwant:\n%s", out, want)
	}
	if strings.Contains(out, "Request ID") || strings.Contains(out, "plan_approval_request") {
		t.Fatalf("the request panel shows the frame:\n%s", out)
	}
	if d := f.render(80, true); !strings.Contains(d, "╯\n\n  Request ID: \"plan_approval-1797122431290@mate@session-0868cf66\"\n\n● Teammate @mate finished\n") {
		t.Fatalf("detailed request panel:\n%s", d)
	}

	// The teammate's view of the answers.
	g := newFx(t)
	meta = map[string]string{"source": "message", "trigger": "teammate_message", "from": "team-lead"}
	g.turn("t1", meta, state.TurnRunning)
	g.item("u1", "t1", state.ItemUser, map[string]any{"text": "<teammate-message teammate_id=\"team-lead\">\n[Plan Rejected] add tests\n</teammate-message>"})
	g.turn("t1", meta, state.TurnCompleted)
	g.turn("t2", meta, state.TurnRunning)
	g.item("u2", "t2", state.ItemUser, map[string]any{"text": "<teammate-message teammate_id=\"team-lead\">\n[Plan Approved] You can now proceed with implementation\n</teammate-message>"})
	g.turn("t2", meta, state.TurnCompleted)
	out = g.render(60, false)
	rejected := strings.Join([]string{
		"╭──────────────────────────────────────────────────────────╮",
		"│ ✘ Plan rejected by team-lead                             │",
		"│                                                          │",
		"│ ╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌ │",
		"│  Feedback: add tests                                     │",
		"│ ╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌ │",
		"│                                                          │",
		"│ Please revise your plan based on the feedback and call   │",
		"│ ExitPlanMode again.                                      │",
		"╰──────────────────────────────────────────────────────────╯",
	}, "\n")
	approved := strings.Join([]string{
		"╭──────────────────────────────────────────────────────────╮",
		"│ ✔ Plan approved by team-lead                             │",
		"│                                                          │",
		"│ You can now proceed with implementation. Your plan mode  │",
		"│ restrictions have been lifted.                           │",
		"╰──────────────────────────────────────────────────────────╯",
	}, "\n")
	if !strings.Contains(out, rejected) || !strings.Contains(out, approved) {
		t.Fatalf("answer panels:\n%s", out)
	}
	// Colours: the request in the plan colour with a bold title, the
	// answers in success and error.
	th := theme.Default()
	rows, _ := teammateMailRows(mail, transcript.RenderCtx{S: f.s, W: 60, O: transcript.Options{Theme: th, Glyphs: term.Unicode, Now: t0}})
	raw := strings.Join(rows, "\n")
	bold := th.Spec(theme.ModePlan)
	bold.Bold = true
	if !strings.Contains(raw, th.Render(theme.ModePlan, "╭"+strings.Repeat("─", 58)+"╮")) || !strings.Contains(raw, bold.Render("Plan Approval Request from mate")) ||
		!strings.Contains(raw, th.Render(theme.Subtle, "Plan file: /home/dev/.sxh/plans/fix-a.md")) {
		t.Fatalf("request colours:\n%q", raw)
	}
}
