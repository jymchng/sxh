package dialogs

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// D352-09, Claude Code 2.1.352 (live at 120 columns, captures
// cc-2.1.353/git-home-repo/02): the note of a git command below an
// untrusted repository top stands behind the dim bar, wrapped at w-5,
// between a blank row under the command's box and one above the
// question.
func TestPermissionGitTopUntrustedNote(t *testing.T) {
	const note = `The git repository this project is in isn't trusted. Its settings can make git run programs. If you trust it, run sxh --permission-mode manual in this project and accept the trust dialog, or name it with --add-dir at the start, which also loads its skills and commands. Its folder: "/var/tmp/cc353/t352/h352"`
	raw, _ := json.Marshal(map[string]any{"call_id": "c1", "name": "Bash", "arguments": map[string]any{"command": "git status", "description": "Show status"}})
	a := state.Approval{ID: "ap-1", SessionID: "ses-1", TurnID: "turn-1", Tool: "Bash", CallID: "c1", State: state.ApprovalPending, ExpiresAt: now.Add(10 * 60e9),
		ApprovalPrompt: state.ApprovalPrompt{Reason: note}}
	s := state.New()
	s.Load(state.Snapshot{
		Session:   state.SessionInfo{ID: "ses-1", WorkspacePath: "/var/tmp/proj"},
		Items:     []state.Item{{ID: "it-1", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemToolCall, Content: raw, Seq: 1}},
		Turns:     []state.Turn{{ID: "turn-1", Status: state.TurnWaitingForApproval}},
		Approvals: []state.Approval{a},
	})
	s.SetConn(state.Conn{State: state.ConnConnected})
	e := env(s)
	rows := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true}).View(e, 120, 45)
	styled := strings.Join(rows, "\n") // plain rewrites rows
	got := plain(rows)
	want := strings.Join([]string{
		" git status",
		strings.Repeat("╌", 120),
		"",
		" │ The git repository this project is in isn't trusted. Its settings can make git run programs. If you trust it, run",
		" │ sxh --permission-mode manual in this project and accept the trust dialog, or name it with --add-dir at the start,",
		` │ which also loads its skills and commands. Its folder: "/var/tmp/cc353/t352/h352"`,
		"",
		" Do you want to proceed?",
	}, "\n")
	if !strings.Contains(got, want) {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if bar := " " + (theme.Spec{Faint: true}).Render("│") + " The git repository"; !strings.Contains(styled, bar) {
		t.Fatalf("the note is not behind a dim bar in the text colour:\n%q", styled)
	}
}
