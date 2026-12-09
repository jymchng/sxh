package hub

import (
	"strings"
	"testing"
	"time"
)

func noteHub() *Hub {
	return New(Options{Intent: true})
}

func overviewOf(h *Hub, at time.Time, es ...Entry) []Notification {
	h.SetOverview(es, "", at, false)
	return h.TakeNotifications()
}

// The agents view's notifications follow Claude Code 2.1.337's `yR`:
// nothing for a session seen for the first time; "<label> needs your
// input: <needs>" when it starts to wait; "<label> finished" or
// "<label> failed" when it ends; nothing for a stopped run, a shell job
// or a session that only waits for its first prompt.
func TestAgentViewNotifications(t *testing.T) {
	h := noteHub()
	now := time.Now()
	run := Entry{SessionID: "s1", Name: "fix the tests", NameSource: "user", Status: StatusRunning, TurnID: "t1", Intent: "fix the tests"}
	if n := overviewOf(h, now, run); len(n) != 0 {
		t.Fatalf("first sight notified: %+v", n)
	}
	if n := overviewOf(h, now, run); len(n) != 0 {
		t.Fatalf("same band notified: %+v", n)
	}
	wait := run
	wait.Status, wait.NeedsInput, wait.PendingApprovals, wait.Activity = StatusNeedsInput, true, 1, "approve Bash: for i in 1 2 3; do echo step; done"
	n := overviewOf(h, now, wait)
	if len(n) != 1 || n[0].Type != NotifyNeedsInput || n[0].SessionID != "s1" ||
		n[0].Message != "fix the tests needs your input: approve Bash: for i in 1 2 3; do echo step; done" {
		t.Fatalf("needs input: %+v", n)
	}
	if n := overviewOf(h, now, wait); len(n) != 0 {
		t.Fatalf("still waiting notified again: %+v", n)
	}
	if n := overviewOf(h, now, run); len(n) != 0 {
		t.Fatalf("back to work notified: %+v", n)
	}
	done := run
	done.Status, done.TurnStatus = StatusIdle, "COMPLETED"
	n = overviewOf(h, now, done)
	if len(n) != 1 || n[0].Type != NotifyCompleted || n[0].Message != "fix the tests finished" {
		t.Fatalf("finished: %+v", n)
	}
	// A failure.
	overviewOf(h, now, run)
	failed := run
	failed.Status = StatusFailed
	n = overviewOf(h, now, failed)
	if len(n) != 1 || n[0].Type != NotifyCompleted || n[0].Message != "fix the tests failed" {
		t.Fatalf("failed: %+v", n)
	}
	// A run the user stopped says nothing.
	overviewOf(h, now, run)
	stop := run
	stop.Status = StatusStopped
	if n := overviewOf(h, now, stop); len(n) != 0 {
		t.Fatalf("stopped notified: %+v", n)
	}
	// A need without text, and one longer than 120 characters.
	overviewOf(h, now, run)
	bare := run
	bare.Status, bare.NeedsInput = StatusNeedsInput, true
	if n := overviewOf(h, now, bare); len(n) != 1 || n[0].Message != "fix the tests needs your input" {
		t.Fatalf("bare need: %+v", n)
	}
	overviewOf(h, now, run)
	long := bare
	long.Activity = strings.Repeat("x", 200)
	n = overviewOf(h, now, long)
	want := "fix the tests needs your input: " + strings.Repeat("x", 119) + "…"
	if len(n) != 1 || n[0].Message != want {
		t.Fatalf("long need: %+v", n)
	}
}

// A session that waits for its first prompt (`send a prompt to start`)
// raises nothing, and nothing when its first run then ends well; a
// shell job raises nothing.
func TestAgentViewNotificationsSeedAndShell(t *testing.T) {
	h := noteHub()
	now := time.Now()
	fresh := Entry{SessionID: "s2", Name: "ws", Status: StatusIdle}
	if n := overviewOf(h, now, fresh); len(n) != 0 {
		t.Fatalf("fresh: %+v", n)
	}
	done := Entry{SessionID: "s2", Name: "ws", Status: StatusIdle, TurnID: "t1", TurnStatus: "COMPLETED", Intent: "say pong"}
	if n := overviewOf(h, now, done); len(n) != 0 {
		t.Fatalf("seed to success notified: %+v", n)
	}
	job := Entry{SessionID: "s3", Name: "job", ShellJob: true, Shell: &Shell{State: ShellRunning, Command: "sleep 1"}, Status: StatusRunning}
	overviewOf(h, now, done, job)
	job.Status, job.Shell = StatusIdle, &Shell{State: "done", Command: "sleep 1"}
	if n := overviewOf(h, now, done, job); len(n) != 0 {
		t.Fatalf("shell job notified: %+v", n)
	}
}

// A conversation command typed in the agents view gets Claude Code's
// hint; /config names the setting while the view opens by default.
func TestUnavailableCommandHint(t *testing.T) {
	known := func(name string) bool { return name == "config" || name == "compact" }
	h := New(Options{SessionCommand: known})
	if got := h.unavailableCommand("compact"); got != "/compact isn't available in agent view. Open a session and run it there" {
		t.Errorf("compact: %q", got)
	}
	if got := h.unavailableCommand("config"); got != "/config isn't available in agent view. Open a session and run it there" {
		t.Errorf("config: %q", got)
	}
	h = New(Options{SessionCommand: known, DefaultToAgents: true})
	if got := h.unavailableCommand("config"); got != "Run /config in a session. /config defaultToAgentsView=false stops opening here" {
		t.Errorf("config with defaultToAgentsView: %q", got)
	}
	if got := h.unavailableCommand("nope"); !strings.Contains(got, "is not a hub command") {
		t.Errorf("unknown: %q", got)
	}
}
