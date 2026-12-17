package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// PERF-BOOT-13: the pull request check (gh pr view, a process of its
// own) is not started by the attach: it waits for the first frame, and
// the next frame starts it once.
func TestPRCheckWaitsForTheFirstFrame(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	_ = f.m.runAttachHooks() // Init
	st := footLinks(f.m)
	if !st.prDue || st.prBusy || !st.prAt.IsZero() {
		t.Fatalf("after the attach: due %v busy %v at %v, want due and not started", st.prDue, st.prBusy, st.prAt)
	}
	asked := false
	for _, fn := range deadlineHooks {
		if d := fn(f.m); !d.IsZero() && !d.After(f.m.now) {
			asked = true
		}
	}
	if !asked {
		t.Fatal("no frame asked for the check")
	}
	_ = f.m.runFrameHooks()
	if st.prDue {
		t.Fatal("the frame did not take the check")
	}
	_ = f.m.runFrameHooks()
	if st.prDue {
		t.Fatal("the check came back")
	}
}

// StartupReads asks only for reads (the daemon refuses anything else as
// a read) and StartupSteps for the calls that are not reads.
func TestStartupReadsAreReads(t *testing.T) {
	features := []string{string(daemonlink.GateAgentDefinitions), string(daemonlink.GateArtifactPages), string(daemonlink.GateCommands), string(daemonlink.GateContext), string(daemonlink.GateGoals), string(daemonlink.GateInteractions), string(daemonlink.GateModelSwitch), string(daemonlink.GateMods), string(daemonlink.GateMonitors), string(daemonlink.GateProcesses), string(daemonlink.GatePush), string(daemonlink.GateSchedules), string(daemonlink.GateSessionMessages), string(daemonlink.GateSessionTree), string(daemonlink.GateSettings), string(daemonlink.GateTasks), string(daemonlink.GateTodos), "model_fallback", string(GateWorkflows), string(GateSandbox)}
	caps := daemonlink.CapabilitiesFrom("0", []string{"runtime.keys", "sandbox.status", "workflow.list"}, features)
	if len(StartupReads(caps, daemonlink.RoleApprover, true)) < 15 || len(StartupSteps(caps)) != 3 {
		t.Fatalf("the gates did not open: %d reads, %d steps", len(StartupReads(caps, daemonlink.RoleApprover, true)), len(StartupSteps(caps)))
	}
	for _, c := range StartupReads(caps, daemonlink.RoleApprover, true) {
		if !daemonlink.IsRead(c.Method) {
			t.Errorf("%s is listed as a start-up read but is no read", c.Method)
		}
	}
	for _, c := range StartupSteps(caps) {
		if daemonlink.IsRead(c.Method) && c.Method != "session.tasks" && c.Method != "session.messages" {
			t.Errorf("%s is a read: list it in StartupReads", c.Method)
		}
		if !c.Optional {
			t.Errorf("%s: a hook's start-up step must not end the open's steps", c.Method)
		}
	}
}
