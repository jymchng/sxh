package agents

import (
	"testing"
	"time"
)

func TestBuildOverviewAggregatesTrees(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	facts := []Facts{
		{SessionID: "root", Kind: "primary", SessionStatus: "IDLE", TurnStatus: "COMPLETED", UpdatedAt: t0,
			Usage: &Usage{InputTokens: 10}},
		{SessionID: "kid1", Kind: "subagent", ParentSessionID: "root", SessionStatus: "ACTIVE", ActiveTurn: true,
			TurnStatus: "WAITING_FOR_APPROVAL", PendingApprovals: 1, ApprovalTool: "execute_shell", UpdatedAt: t0.Add(time.Minute),
			Usage: &Usage{InputTokens: 5}},
		{SessionID: "kid2", Kind: "subagent", ParentSessionID: "root", SessionStatus: "ACTIVE", ActiveTurn: true,
			TurnStatus: "RUNNING", LiveActivity: "running read_file", UpdatedAt: t0.Add(2 * time.Minute)},
		{SessionID: "grand", Kind: "subagent", ParentSessionID: "kid2", SessionStatus: "IDLE", TurnStatus: "FAILED",
			UpdatedAt: t0, Usage: &Usage{OutputTokens: 2}},
		{SessionID: "lone", Kind: "primary", SessionStatus: "IDLE", QueuedTurns: 1, UpdatedAt: t0.Add(-time.Hour)},
		{SessionID: "fork", Kind: "fork", ParentSessionID: "root", SessionStatus: "ARCHIVED", UpdatedAt: t0},
	}
	out := BuildOverview(facts)
	by := map[string]OverviewEntry{}
	for _, e := range out {
		by[e.SessionID] = e
	}
	if len(out) != len(facts) || out[0].SessionID != "kid2" {
		t.Fatalf("order: %v", out)
	}
	r := by["root"]
	// Counts cover the whole subagent subtree (kid1, kid2, grand).
	if r.Children != 3 || r.ChildrenRunning != 2 || r.ChildrenNeedInput != 1 || r.Status != OverviewIdle ||
		r.SubtreeUsage == nil || r.SubtreeUsage.InputTokens != 15 || r.SubtreeUsage.OutputTokens != 2 {
		t.Fatalf("root %+v", r)
	}
	if k := by["kid1"]; k.Status != OverviewNeedsInput || !k.NeedsInput || k.RootSessionID != "root" || k.Depth != 1 ||
		k.Activity != "waiting for approval: execute_shell" {
		t.Fatalf("kid1 %+v", k)
	}
	if g := by["grand"]; g.Depth != 2 || g.RootSessionID != "root" || g.Status != OverviewFailed {
		t.Fatalf("grand %+v", g)
	}
	if l := by["lone"]; l.Status != OverviewQueued || l.Usage != nil || l.SubtreeUsage != nil {
		t.Fatalf("lone %+v", l)
	}
	// A fork is its own root: lineage through forks is not a subagent tree.
	if f := by["fork"]; f.RootSessionID != "fork" || f.Depth != 0 || f.Status != OverviewArchived {
		t.Fatalf("fork %+v", f)
	}
}

// HUB-26: a session whose latest turn the user stopped reads `stopped`
// (Claude Code's agents view), not idle; a turn that is active, queued or
// waiting for a decision still wins.
func TestOverviewStoppedSession(t *testing.T) {
	stopped := Facts{SessionID: "s", SessionStatus: "IDLE", TurnID: "t", TurnStatus: "CANCELLED"}
	if got := stopped.OverviewStatus(); got != OverviewStopped {
		t.Fatalf("status %q, want stopped", got)
	}
	if got := stopped.Activity(); got != "stopped" {
		t.Fatalf("activity %q, want stopped", got)
	}
	done := Facts{SessionID: "s", SessionStatus: "IDLE", TurnID: "t", TurnStatus: "COMPLETED"}
	if done.OverviewStatus() != OverviewIdle || done.Activity() != "" {
		t.Fatalf("completed: %q %q", done.OverviewStatus(), done.Activity())
	}
	queued := stopped
	queued.QueuedTurns = 1
	if queued.OverviewStatus() != OverviewQueued {
		t.Fatalf("queued after a stop: %q", queued.OverviewStatus())
	}
	e := BuildOverview([]Facts{stopped})[0]
	if e.Status != OverviewStopped || e.Activity != "stopped" {
		t.Fatalf("entry: %q %q", e.Status, e.Activity)
	}
}

// HUB-25: the row of a session whose latest run is a user shell command,
// in Claude Code's words.
func TestOverviewShellJob(t *testing.T) {
	for _, tc := range []struct {
		shell            ShellFacts
		status, activity string
	}{
		{ShellFacts{State: ShellRunning}, OverviewRunning, ""},
		{ShellFacts{State: ShellRunning, LastLine: "w1 4"}, OverviewRunning, "w1 4"},
		// HUB-35: a job that waits at a prompt needs input.
		{ShellFacts{State: ShellRunning, LastLine: "name?", Waiting: true}, OverviewNeedsInput, "name?"},
		{ShellFacts{State: ShellDone, LastLine: "end", Waiting: true}, OverviewIdle, "end"},
		{ShellFacts{State: ShellDone, LastLine: "w1 40"}, OverviewIdle, "w1 40"},
		{ShellFacts{State: ShellDone}, OverviewIdle, "(no output)"},
		{ShellFacts{State: ShellFailed, ExitCode: 3, LastLine: "bad"}, OverviewFailed, "exit 3 — bad"},
		{ShellFacts{State: ShellFailed, ExitCode: 2}, OverviewFailed, "exit 2"},
		{ShellFacts{State: ShellFailed, ExitCode: 137, Signal: "SIGKILL"}, OverviewFailed, "SIGKILL (137)"},
		{ShellFacts{State: ShellStopped, LastLine: "once"}, OverviewStopped, "stopped"},
	} {
		sh := tc.shell
		f := Facts{SessionID: "s", SessionStatus: "IDLE", Shell: &sh}
		e := BuildOverview([]Facts{f})[0]
		if e.Status != tc.status || e.Activity != tc.activity || e.Shell == nil {
			t.Errorf("%+v: status %q activity %q, want %q %q", tc.shell, e.Status, e.Activity, tc.status, tc.activity)
		}
		if tc.status == OverviewFailed && e.Error != tc.activity {
			t.Errorf("%+v: error %q", tc.shell, e.Error)
		}
	}
	// A pending approval or an active turn wins over the job.
	sh := ShellFacts{State: ShellDone, LastLine: "x"}
	f := Facts{SessionID: "s", SessionStatus: "ACTIVE", Shell: &sh, PendingApprovals: 1}
	if f.OverviewStatus() != OverviewNeedsInput || f.Activity() != "waiting for approval" {
		t.Fatalf("approval over a job: %q %q", f.OverviewStatus(), f.Activity())
	}
}
