package app

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
)

// BG-27: a confirmed stop of a scheduled task deletes the schedule; of the
// goal clears it, and goal.cleared (reason user) prints
// `Goal cleared: <condition>` in the transcript.
func TestStopScheduledTaskAndGoal(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{"schedule.delete": okv(map[string]any{"deleted": true}), "session.goal.clear": okv(map[string]any{"cleared": true})})
	startTurn(f, "turn-1", "set things up", 1)
	f.run(f.m.stopTask(dialogs.TaskStopIntent{Kind: dialogs.TaskScheduled, ID: "sch_1", Label: "check the deploy"}), 0)
	if p := f.lastCall("schedule.delete"); p["schedule_id"] != "sch_1" {
		t.Fatalf("schedule.delete %+v", p)
	}
	f.run(f.m.stopTask(dialogs.TaskStopIntent{Kind: dialogs.TaskGoal, ID: "__goal__", Label: "all tests pass"}), 0)
	if p := f.lastCall("session.goal.clear"); p["session_id"] != "ses-1" {
		t.Fatalf("session.goal.clear %+v", p)
	}
	f.emit(f.ev("goal.set", map[string]any{"condition": "all tests pass"}))
	f.emit(f.ev("goal.cleared", map[string]any{"condition": "all tests pass", "reason": "user"}))
	completeTurn(f, "turn-1") // marks show under the finished turn
	f.advance(10 * time.Millisecond)
	f.has("Goal cleared: all tests pass")
}
