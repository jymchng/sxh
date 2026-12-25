package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// PERF-BOOT-13, OWN-121: the pull request check (gh pr view, a process
// of its own) is not started by the attach: it waits for the first
// frame and the first keys (prStartDelay), and the first frame after
// that starts it once.
func TestPRCheckWaitsForTheFirstFrame(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	_ = f.m.runAttachHooks() // Init
	st := footLinks(f.m)
	if !st.prDue || st.prBusy || !st.prAt.IsZero() {
		t.Fatalf("after the attach: due %v busy %v at %v, want due and not started", st.prDue, st.prBusy, st.prAt)
	}
	asked := false
	for _, fn := range deadlineHooks {
		if d := fn(f.m); d.Equal(f.m.now.Add(prStartDelay)) {
			asked = true
		}
	}
	if !asked {
		t.Fatal("no frame is asked for at the time of the check")
	}
	// The frames of the start leave it alone.
	_ = f.m.runFrameHooks()
	if !st.prDue {
		t.Fatal("a frame of the start took the check")
	}
	f.m.now = f.m.now.Add(prStartDelay)
	_ = f.m.runFrameHooks()
	if st.prDue {
		t.Fatal("the frame did not take the check")
	}
	_ = f.m.runFrameHooks()
	if st.prDue {
		t.Fatal("the check came back")
	}
}

// Outside a git work tree gh is not started: it has no pull request to
// find there.
func TestPRCheckNeedsARepository(t *testing.T) {
	none := func(string) string { return "" }
	dir := t.TempDir()
	sub := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if inGitWorkTree(sub, none) {
		t.Skip("the temporary directory is inside a git work tree")
	}
	if !inGitWorkTree(sub, func(k string) string { return map[string]string{"GIT_DIR": "/x/.git"}[k] }) {
		t.Fatal("GIT_DIR names a repository")
	}
	// A linked work tree's .git is a file.
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: /x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !inGitWorkTree(sub, none) || !inGitWorkTree(dir, none) {
		t.Fatal("a directory under a .git entry is in a work tree")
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
