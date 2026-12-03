package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// PERM-05: ctrl+e in the permission prompt edits the command; Enter
// approves the amended command, which the daemon re-checks and runs. The
// approval keeps the original input and records the amended one; the
// tool row shows what ran.
func TestToolApprovalAmend(t *testing.T) {
	f := newFixture(t)
	if !f.hasFeature("permission_amend") {
		t.Fatal("daemon does not advertise permission_amend")
	}
	term := f.start(normal)
	s := askShell(t, term)
	if !s.ContainsFlat("ctrl+e to edit") {
		t.Fatalf("no ctrl+e hint:\n%s", s.Framed())
	}
	id := f.sessionID()
	f.pendingApproval(id)

	term.Send(harness.Ctrl('e'))
	term.Type("-amended")
	term.WaitFlat("echo sxh-e2e-shell-ok-amended")
	term.Send(harness.KeyEnter)
	term.WaitFlat("Approved-follow-up-marker.")
	waitIdle(term)

	f.waitApprovalState(id, "APPROVED")
	as := f.approvals(id, "APPROVED")
	applied, _ := as[0]["applied"].(map[string]any)
	in, _ := applied["amended_input"].(map[string]any)
	if in["command"] != "echo sxh-e2e-shell-ok-amended" {
		t.Fatalf("applied = %+v", as[0]["applied"])
	}
	if orig, _ := as[0]["input"].(map[string]any); orig["command"] != "echo sxh-e2e-shell-ok" {
		t.Fatalf("original input = %+v", as[0]["input"])
	}

	term.Send(harness.Ctrl('o'))
	s = term.WaitFor(func(s harness.Screen) bool { return s.Count("sxh-e2e-shell-ok-amended") >= 2 })
	s = term.WaitStable(300 * time.Millisecond)
	if !strings.Contains(s.Flat(), "sxh-e2e-shell-ok-amended") {
		t.Fatalf("amended command not shown:\n%s", s.Framed())
	}
}
