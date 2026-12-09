package application

import (
	"context"
	"testing"
)

// COMP-19: Esc can reach the daemon before session.shell has started the
// command; the cancel waits and stops the command once it is tracked.
func TestShellCancelBeforeStart(t *testing.T) {
	m := &workspaceModule{}
	if m.cancelShell("ses_1", "", "key-1") {
		t.Fatal("nothing runs yet: no command was found")
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	r := &shellRun{sessionID: "ses_1", idemKey: "key-1", cancel: stop}
	m.trackShell("shl_1", r)
	if ctx.Err() == nil || !r.cancelled {
		t.Fatal("the early cancel did not stop the command")
	}
	if !m.untrackShell("shl_1") {
		t.Fatal("the command is not reported as cancelled")
	}

	// Another session's command with the same key is not stopped, and a
	// running command is stopped directly.
	m.cancelShell("ses_2", "", "key-2")
	ctx2, stop2 := context.WithCancel(context.Background())
	defer stop2()
	m.trackShell("shl_2", &shellRun{sessionID: "ses_1", idemKey: "key-2", cancel: stop2})
	if ctx2.Err() != nil {
		t.Fatal("a cancel of another session stopped the command")
	}
	if !m.cancelShell("ses_1", "", "key-2") || ctx2.Err() == nil {
		t.Fatal("the running command was not stopped")
	}
}
