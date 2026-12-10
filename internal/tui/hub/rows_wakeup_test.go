package hub

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// A wake-up's turn is Claude Code 2.1.337's notice row
// `∷ Claude resuming /loop wakeup (Dec 7 10:34am)` (BG-32): no prompt
// (the owner's capture showed the model's own "(prc_…)" text in
// `● Scheduled wake-up · …`), in the detailed view either.
func TestRowsWakeupAsClaudeCode(t *testing.T) {
	f := newFx(t)
	f.ev("schedule.created", map[string]any{"schedule_id": "sch_1", "schedule": map[string]any{
		"id": "sch_1", "prompt": "Check /tmp/tui-tests.log (prc_ed035ad7870e)", "kind": "once", "created_by": "agent", "enabled": true}}, nil, nil)
	meta := map[string]string{"source": "schedule", "trigger": "ScheduleWakeup", "schedule_id": "sch_1"}
	f.turn("t1", meta, state.TurnRunning)
	f.item("u", "t1", state.ItemUser, map[string]any{"text": "[scheduled wake-up you set earlier] Check /tmp/tui-tests.log (prc_ed035ad7870e)"})
	f.item("a", "t1", state.ItemAssistant, map[string]any{"text": "The log says ok."})
	f.turn("t1", meta, state.TurnCompleted)
	want := "∷ Agent resuming /loop wakeup (" + t0.Add(-10e9).Local().Format("Jan 2 3:04pm") + ")"
	for _, detailed := range []bool{false, true} {
		out := f.render(100, detailed)
		if !strings.Contains(out, "\n"+want+"\n") && !strings.HasPrefix(out, want+"\n") {
			t.Fatalf("detailed=%v: wake-up row %q missing:\n%s", detailed, want, out)
		}
		for _, not := range []string{"Scheduled wake-up", "prc_ed035ad7870e", "scheduled wake-up you set earlier"} {
			if strings.Contains(out, not) {
				t.Fatalf("detailed=%v: %q shown:\n%s", detailed, not, out)
			}
		}
	}
	if got := wakeupTime(t0); strings.ContainsAny(got, "AP") || !strings.HasSuffix(got, "m") {
		t.Fatalf("wake-up time %q, want the form Dec 7 10:34am", got)
	}
}

// A scheduled task's run is Claude Code 2.1.339's scheduled_task_fire
// row `✻ Running scheduled task (Dec 7 10:34am)`, dim, without the
// prompt.
func TestRowsScheduledTaskAsClaudeCode(t *testing.T) {
	f := newFx(t)
	meta := map[string]string{"source": "schedule", "trigger": "schedule", "schedule_id": "sch_2"}
	f.turn("t1", meta, state.TurnRunning)
	f.item("u", "t1", state.ItemUser, map[string]any{"text": "check the deploy"})
	f.item("a", "t1", state.ItemAssistant, map[string]any{"text": "Deploy is green."})
	f.turn("t1", meta, state.TurnCompleted)
	want := "✻ Running scheduled task (" + t0.Add(-10e9).Local().Format("Jan 2 3:04pm") + ")"
	out := f.render(100, false)
	if !strings.Contains(out, want+"\n") || strings.Contains(out, "check the deploy") || strings.Contains(out, "Scheduled run") {
		t.Fatalf("scheduled run rows:\n%s", out)
	}
}
