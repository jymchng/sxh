package builtin

import (
	"context"
	"strings"
	"testing"
)

// BG-36: schedule_wakeup carries Claude Code's paragraph on background
// work and refuses only a short wake-up while subagents run.
func TestScheduleWakeupBackgroundWork(t *testing.T) {
	w := &scheduleWakeup{sessionID: "ses_1", agents: func(context.Context, string) int { return 1 }}
	d := w.Definition().Description
	if !strings.Contains(d, "Do NOT schedule a short-interval wakeup to poll for background work you started — when harness-tracked work finishes, you are re-invoked automatically, so polling is wasted. Instead schedule a long fallback (1200s+)") {
		t.Fatalf("description:\n%s", d)
	}
	res, err := w.Execute(context.Background(), []byte(`{"delay_seconds":60,"prompt":"check"}`))
	if err != nil || !res.IsError || !strings.Contains(res.Output, "Not scheduled: 1 background subagent") {
		t.Fatalf("short wake-up: %+v %v", res, err)
	}
}
