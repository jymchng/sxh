package agents

import "testing"

// HUB-03 (hubstate, Claude Code 2.1.351's agents view, probed
// 2026-12-18, docs/cc-parity/captures/cc-2.1.351/hubstate): a session is
// grouped by its worker (a turn, background agents or teammates: busy;
// a prompt or a question: waiting) and then by the job state its
// end-of-turn classifier wrote.
func TestOverviewStatusFollowsClaudeCodesJobState(t *testing.T) {
	ended := func(turnStatus string, j *JobFacts) Facts {
		return Facts{SessionID: "s", Kind: "primary", SessionStatus: "IDLE", TurnID: "t", TurnStatus: turnStatus, Job: j, Result: "last answer"}
	}
	for _, tc := range []struct {
		name     string
		f        Facts
		status   string
		activity string
	}{
		{"done with a result", ended("COMPLETED", &JobFacts{State: "done", Tempo: "idle", Detail: "said hi", Result: "pong"}), OverviewIdle, "pong"},
		{"done without a result reads the detail", ended("COMPLETED", &JobFacts{State: "done", Tempo: "idle", Detail: "said hello back"}), OverviewIdle, "said hello back"},
		{"working (the classifier could not tell)", ended("COMPLETED", &JobFacts{State: "working", Tempo: "idle", Detail: "OK."}), OverviewWorking, "OK."},
		{"working on something external", ended("COMPLETED", &JobFacts{State: "working", Tempo: "idle", Detail: "waiting on the deploy"}), OverviewWorking, "waiting on the deploy"},
		{"classification asked for", ended("COMPLETED", &JobFacts{State: "working", Tempo: "active", Detail: "say pong"}), OverviewWorking, "say pong"},
		{"blocked on the user", ended("COMPLETED", &JobFacts{State: "blocked", Tempo: "blocked", Needs: "pick eu or us", Detail: "asked for a region"}), OverviewNeedsInput, "pick eu or us"},
		{"failed", ended("COMPLETED", &JobFacts{State: "failed", Tempo: "idle", Detail: "no such repo"}), OverviewFailed, "no such repo"},
		{"API error the user can fix", ended("FAILED", &JobFacts{State: "blocked", Tempo: "blocked", Needs: "API unavailable — retry · API Error: 529 Overloaded.", Detail: "API Error: 529 Overloaded."}),
			OverviewNeedsInput, "API unavailable — retry · API Error: 529 Overloaded."},
		{"API error that failed", ended("FAILED", &JobFacts{State: "failed", Tempo: "idle", Detail: "API Error: 400 something odd"}), OverviewFailed, "API Error: 400 something odd"},
		{"Esc on a working session", ended("CANCELLED", &JobFacts{State: "working", Tempo: "idle", Detail: "count to 100"}), OverviewWorking, "count to 100"},
		{"Esc on a finished session", ended("CANCELLED", &JobFacts{State: "done", Tempo: "idle", Detail: "count to 100"}), OverviewIdle, "count to 100"},
		{"stopped", ended("CANCELLED", &JobFacts{State: "stopped", Tempo: "idle", Detail: "stopped"}), OverviewStopped, "stopped"},
	} {
		if got := tc.f.OverviewStatus(); got != tc.status {
			t.Errorf("%s: status %q, want %q", tc.name, got, tc.status)
		}
		if got := tc.f.Activity(); got != tc.activity {
			t.Errorf("%s: activity %q, want %q", tc.name, got, tc.activity)
		}
	}
}

// A finished job that keeps a schedule (a /loop, a pending wake-up) works
// on (Claude Code's wLe); a failed one does not.
func TestOverviewLoopKeepsAFinishedSessionWorking(t *testing.T) {
	f := Facts{SessionID: "s", SessionStatus: "IDLE", TurnID: "t", TurnStatus: "COMPLETED", Loop: true,
		Job: &JobFacts{State: "done", Tempo: "idle", Result: "the sleep finished"}}
	if f.OverviewStatus() != OverviewWorking || f.Activity() != "the sleep finished" {
		t.Fatalf("loop: %q %q", f.OverviewStatus(), f.Activity())
	}
	f.Job = nil // no job state (no classifier): the same rule
	if f.OverviewStatus() != OverviewWorking {
		t.Fatalf("loop without a job state: %q", f.OverviewStatus())
	}
	f.Job = &JobFacts{State: "failed", Tempo: "idle"}
	if f.OverviewStatus() != OverviewFailed {
		t.Fatalf("failed loop: %q", f.OverviewStatus())
	}
}

// Background agents or teammates at work keep a session busy, whatever
// its last turn concluded; a pending prompt still wins.
func TestOverviewBusySessionWorks(t *testing.T) {
	f := Facts{SessionID: "s", SessionStatus: "IDLE", TurnID: "t", TurnStatus: "COMPLETED", Busy: 1,
		Job: &JobFacts{State: "done", Tempo: "idle", Result: "started a helper"}}
	if f.OverviewStatus() != OverviewWorking {
		t.Fatalf("busy: %q", f.OverviewStatus())
	}
	e := BuildOverview([]Facts{f})[0]
	if !e.Busy || e.Status != OverviewWorking {
		t.Fatalf("entry %+v", e)
	}
	f.PendingApprovals, f.Needs = 1, "approve Bash: ls"
	if f.OverviewStatus() != OverviewNeedsInput || f.Activity() != "approve Bash: ls" {
		t.Fatalf("busy with a prompt: %q %q", f.OverviewStatus(), f.Activity())
	}
}

// A user's stop from an agents view (turn.cancel {stop}) reads stopped,
// whatever the job state. A turn lost when sxh-daemon stopped reads
// stopped (Claude Code's `claude daemon stop` ends its background
// sessions: `stopped`); one a crash loop gave up is Completed in red
// with its detail (Claude Code's crashed worker); one that waits to be
// resumed after a crash reads `exit -1; respawning` under Working
// (hubfollow probes 2026-12-18).
func TestOverviewStopAndInterrupt(t *testing.T) {
	f := Facts{SessionID: "s", SessionStatus: "IDLE", TurnID: "t", TurnStatus: "CANCELLED", Stopped: true,
		Job: &JobFacts{State: "working", Tempo: "idle", Detail: "x"}}
	if f.OverviewStatus() != OverviewStopped || f.Activity() != "stopped" {
		t.Fatalf("stopped: %q %q", f.OverviewStatus(), f.Activity())
	}
	f = Facts{SessionID: "s", SessionStatus: "IDLE", TurnID: "t", TurnStatus: "INTERRUPTED", TurnError: InterruptedByShutdown, Job: &JobFacts{State: "working", Tempo: "idle", Detail: "x"}}
	if f.OverviewStatus() != OverviewStopped || f.Activity() != "stopped" {
		t.Fatalf("daemon stopped: %q %q", f.OverviewStatus(), f.Activity())
	}
	f = Facts{SessionID: "s", SessionStatus: "IDLE", TurnID: "t", TurnStatus: "INTERRUPTED", TurnError: "Interrupted · sxh-daemon stopped unexpectedly 20 times while this turn ran\nmore"}
	if f.OverviewStatus() != OverviewFailed || f.Activity() != "Interrupted · sxh-daemon stopped unexpectedly 20 times while this turn ran" {
		t.Fatalf("crash loop: %q %q", f.OverviewStatus(), f.Activity())
	}
	f = Facts{SessionID: "s", SessionStatus: "ACTIVE", TurnID: "t", TurnStatus: "RUNNING", ActiveTurn: true, Respawning: true, LiveActivity: "responding", Prompt: "go"}
	if f.OverviewStatus() != OverviewWorking || f.Activity() != RespawningText {
		t.Fatalf("respawning: %q %q", f.OverviewStatus(), f.Activity())
	}
}

// The needs of a pending prompt are Claude Code's; the newest queued
// prompt is the text of a session at work; a subagent's prompt is its
// parent's text.
func TestOverviewNeedsAndQueuedTexts(t *testing.T) {
	f := Facts{SessionID: "s", SessionStatus: "ACTIVE", ActiveTurn: true, TurnStatus: "WAITING_FOR_APPROVAL", PendingApprovals: 1, ApprovalTool: "Bash", Needs: "approve Bash: touch perm.txt"}
	if f.Activity() != "approve Bash: touch perm.txt" {
		t.Fatalf("needs %q", f.Activity())
	}
	f = Facts{SessionID: "s", SessionStatus: "ACTIVE", ActiveTurn: true, TurnStatus: "RUNNING", QueuedTurns: 1, Prompt: "more please"}
	if f.Activity() != "more please" {
		t.Fatalf("queued %q", f.Activity())
	}
	f = Facts{SessionID: "s", SessionStatus: "IDLE", QueuedTurns: 1, Prompt: "more please"}
	if f.OverviewStatus() != OverviewQueued || f.Activity() != "more please" {
		t.Fatalf("queued, not started: %q %q", f.OverviewStatus(), f.Activity())
	}
	out := BuildOverview([]Facts{
		{SessionID: "p", Kind: "primary", SessionStatus: "ACTIVE", ActiveTurn: true, TurnStatus: "RUNNING", LiveActivity: "running Agent"},
		{SessionID: "c", Kind: "subagent", ParentSessionID: "p", SessionStatus: "ACTIVE", ActiveTurn: true, TurnStatus: "WAITING_FOR_APPROVAL",
			PendingApprovals: 1, ApprovalTool: "Bash", Needs: "approve Bash: touch sub.txt"},
	})
	for _, e := range out {
		if e.SessionID == "p" && (e.Activity != "approve Bash: touch sub.txt" || e.ChildrenNeedInput != 1) {
			t.Fatalf("parent %+v", e)
		}
	}
}

// A slash command replied from an agents view waits for a client
// (feature hub_commands): the row reads it while the turn before it
// runs, and the session needs input once it is idle, as Claude Code
// 2.1.358's session waits with the command's panel open (live).
func TestOverviewPendingCommandNeedsInput(t *testing.T) {
	busy := Facts{SessionID: "s", Kind: "primary", SessionStatus: "ACTIVE", TurnID: "t", TurnStatus: "RUNNING", ActiveTurn: true, Prompt: "a slow task", PendingCommand: "/effort"}
	if st, a := busy.OverviewStatus(), busy.Activity(); st != OverviewRunning || a != "/effort" {
		t.Fatalf("while the turn runs: %q %q", st, a)
	}
	idle := Facts{SessionID: "s", Kind: "primary", SessionStatus: "IDLE", TurnID: "t", TurnStatus: "COMPLETED", Result: "slow done",
		Job: &JobFacts{State: "working", Tempo: "idle", Detail: "slow done"}, PendingCommand: "/effort"}
	if st, a := idle.OverviewStatus(), idle.Activity(); st != OverviewNeedsInput || a != "/effort" {
		t.Fatalf("idle: %q %q", st, a)
	}
	idle.PendingCommand = ""
	if st, a := idle.OverviewStatus(), idle.Activity(); st != OverviewWorking || a != "slow done" {
		t.Fatalf("after a client took it: %q %q", st, a)
	}
	// A permission prompt comes first.
	idle.PendingCommand, idle.PendingApprovals, idle.Needs = "/effort", 1, "approve Bash: ls"
	if a := idle.Activity(); a != "approve Bash: ls" {
		t.Fatalf("with a prompt pending: %q", a)
	}
}
