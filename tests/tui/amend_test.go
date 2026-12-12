package tui

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// PERM-05 (OWN-014 P7): ctrl+e in the permission prompt edits the
// command, and the keys typed right after it are the field's text (not
// type-ahead for the composer); Enter approves the amended command,
// which the daemon re-checks and runs. The approval keeps the original
// input and records the amended one.
func TestToolApprovalAmend(t *testing.T) {
	f := newFixture(t)
	if !f.hasFeature("permission_amend") {
		t.Fatal("daemon does not advertise permission_amend")
	}
	term := f.start(normal)
	askShell(t, term)
	id := f.sessionID()
	f.pendingApproval(id)

	term.Send(harness.Ctrl('e'))
	term.Type("-amended")
	term.WaitFlat("echo sxh-e2e-shell-ok-amended")
	term.Send(harness.KeyEnter)
	term.WaitFlat("Approved-follow-up-marker.")
	s := waitIdle(term)
	if s.ContainsFlat("kept in the composer") {
		t.Fatalf("the edit field's text went to the composer:\n%s", s.Framed())
	}

	f.waitApprovalState(id, "APPROVED")
	as := f.approvals(id, "APPROVED")
	applied, _ := as[0]["applied"].(map[string]any)
	in, _ := applied["updated_input"].(map[string]any)
	if in["command"] != "env echo sxh-e2e-shell-ok-amended" {
		t.Fatalf("applied = %+v", as[0]["applied"])
	}
	if orig, _ := as[0]["input"].(map[string]any); orig["command"] != "env echo sxh-e2e-shell-ok" {
		t.Fatalf("original input = %+v", as[0]["input"])
	}

	// The command that ran is the amended one: its output says so. The
	// call row keeps what the model asked for, as Claude Code's does for
	// an input changed at the prompt.
	// (the finished call folds into "Ran 1 shell command"; ctrl+o opens it).
	term.Send(harness.Ctrl('o'))
	term.WaitFlat("sxh-e2e-shell-ok-amended")
	s = term.WaitStable(300 * time.Millisecond)
	if !s.ContainsFlat("sxh-e2e-shell-ok-amended") {
		t.Fatalf("amended command's output not shown:\n%s", s.Framed())
	}
}
