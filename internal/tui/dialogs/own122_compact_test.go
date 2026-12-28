package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Claude Code 2.1.358 (live, OWN-122; a Bash prompt of one and of four
// command lines, Write and Edit): a prompt that opens on a screen of
// fewer than 28 rows has no empty row under its description (or file
// path) and none above the question; on 28 rows or more it has both,
// under a file's path too. The choice is made when the prompt opens.
func TestPermissionCompactBelow28Rows(t *testing.T) {
	args := map[string]any{"description": "Create perm.txt", "command": "touch perm.txt"}
	s := richSession(t, "Bash", args, state.Approval{
		Operation: "execute", Resource: "touch perm.txt",
		ApprovalPrompt: state.ApprovalPrompt{Title: "Bash command",
			GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"}}},
	})
	e := env(s, GateGrantScopes)
	for _, tc := range []struct {
		rows int
		want string
	}{
		{27, " Bash command\n Create perm.txt\n╌"},
		{28, " Bash command\n Create perm.txt\n\n╌"},
		{0, " Bash command\n Create perm.txt\n\n╌"},
	} {
		e.Rows = tc.rows
		p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
		e.Rows = 40 // a resize does not change an open prompt
		v := plain(p.View(e, 100, 30))
		if !strings.Contains(v, tc.want) {
			t.Errorf("%d rows: want %q:\n%s", tc.rows, tc.want, v)
		}
		if compact := !strings.Contains(v, "╌\n\n Do you want to proceed?"); compact != (tc.rows == 27) {
			t.Errorf("%d rows: the row above the question:\n%s", tc.rows, v)
		}
	}

	wargs := map[string]any{"file_path": "/w/new.txt", "content": "line one\n"}
	ws := richSession(t, "Write", wargs, state.Approval{
		Operation: "write", Resource: "/w/new.txt",
		ApprovalPrompt: state.ApprovalPrompt{GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"}}},
	})
	we := env(ws, GateGrantScopes)
	for rows, want := range map[int]string{27: "new.txt\n╌", 28: "new.txt\n\n╌"} {
		we.Rows = rows
		v := plain(NewPermission(we, ws.PendingApprovals()[0], PermissionOptions{CanApprove: true}).View(we, 100, 30))
		if !strings.Contains(v, want) {
			t.Errorf("Write on %d rows: want %q:\n%s", rows, want, v)
		}
	}
}

// Claude Code 2.1.358 (live, OWN-122): a Bash call with no description
// reads `Run shell command` under the prompt's title. sxh had no row.
func TestPermissionBashWithoutDescription(t *testing.T) {
	args := map[string]any{"command": "touch nd.txt"}
	s := richSession(t, "Bash", args, state.Approval{
		Operation: "execute", Resource: "touch nd.txt",
		ApprovalPrompt: state.ApprovalPrompt{Title: "Bash command",
			GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"}}},
	})
	e := env(s, GateGrantScopes)
	e.Rows = 24
	v := plain(NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true}).View(e, 40, 24))
	if !strings.Contains(v, " Bash command\n Run shell command\n╌") {
		t.Fatalf("no `Run shell command` row:\n%s", v)
	}
}
