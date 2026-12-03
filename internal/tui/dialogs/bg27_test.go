package dialogs

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// BG-27: the Background dialog lists the session's schedules under
// `Scheduled` (prompt, timing in words) and its goal under `Goal`
// (condition, active/paused/waiting), with Claude Code's headings;
// x on either asks "Stop this scheduled task?" / "Stop the goal?" with
// "No, keep running" focused before anything is stopped.
func TestTasksScheduledAndGoalSections(t *testing.T) {
	s := bgSession(t)
	raw, _ := json.Marshal(map[string]any{"condition": "all tests pass", "set_at": now.Add(-time.Minute)})
	s.Apply(state.Event{Envelope: events.Envelope{Type: "goal.set", Sequence: 8, SessionID: "ses-1", OccurredAt: now.Add(-time.Minute), Payload: raw}})
	e := env(s, "process_logs")
	d := NewTasks()
	for _, sz := range tui5Sizes {
		checkWidth(t, d.View(e, sz[0], sz[1]), sz[0])
	}
	out := plain(d.View(e, 100, 30))
	for _, want := range []string{
		"6 background tasks", "Background agents", "Scheduled", "check the deploy and report", "every 10 minutes",
		"nightly summary", "paused", "Goal", "all tests pass", "waiting",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\n    Agents") {
		t.Errorf("old Agents heading:\n%s", out)
	}
	// Select the first schedule row and press x: a confirmation, no stop.
	for i := 0; i < 20; i++ {
		if r, ok := d.current(e); ok && r.kind == TaskScheduled {
			break
		}
		act(t, e, d, key("down"))
	}
	if m := act(t, e, d, key("x")); m != nil {
		t.Fatalf("x stopped at once: %#v", m)
	}
	out = plain(d.View(e, 80, 24))
	for _, want := range []string{"Stop this scheduled task?", "check the deploy and report", "❯ No, keep running", "Yes, stop"} {
		if !strings.Contains(out, want) {
			t.Fatalf("confirmation lacks %q:\n%s", want, out)
		}
	}
	// Enter on the default keeps it running.
	if m := act(t, e, d, key("enter")); m != nil {
		t.Fatalf("keep running emitted %#v", m)
	}
	act(t, e, d, key("x"))
	act(t, e, d, key("down"))
	m, ok := act(t, e, d, key("enter")).(TaskStopIntent)
	if !ok || m.Kind != TaskScheduled || m.ID != "s1" {
		t.Fatalf("Yes, stop = %#v", m)
	}
	// The goal: "Stop the goal?".
	for i := 0; i < 20; i++ {
		if r, ok := d.current(e); ok && r.kind == TaskGoal {
			break
		}
		act(t, e, d, key("down"))
	}
	act(t, e, d, key("x"))
	if out := plain(d.View(e, 80, 24)); !strings.Contains(out, "Stop the goal?") || !strings.Contains(out, "all tests pass") {
		t.Fatalf("goal confirmation:\n%s", out)
	}
	act(t, e, d, key("esc")) // back to the list
	if out := plain(d.View(e, 80, 24)); !strings.Contains(out, "Background") || strings.Contains(out, "Stop the goal?") {
		t.Fatalf("esc did not go back:\n%s", out)
	}
}

func TestScheduleWhen(t *testing.T) {
	next := now.Add(5 * time.Minute)
	for _, c := range []struct {
		sc   state.Schedule
		want string
	}{
		{state.Schedule{Enabled: true, Cron: "*/5 * * * *"}, "every 5 minutes"},
		{state.Schedule{Enabled: true, Cron: "0 9 * * 1-5"}, "weekdays at 9:00 AM"},
		{state.Schedule{Enabled: true, IntervalMS: 3600000}, "every hour"},
		{state.Schedule{Enabled: true, NextRunAt: &next}, "runs once in 5m"},
		{state.Schedule{Enabled: false, Cron: "* * * * *"}, "paused"},
	} {
		if got := scheduleWhen(&c.sc, now); got != c.want {
			t.Errorf("%+v: %q, want %q", c.sc, got, c.want)
		}
	}
}
