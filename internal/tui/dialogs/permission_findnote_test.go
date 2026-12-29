package dialogs

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Claude Code 2.1.358 (live at 120 columns, parity run
// oddguard/prompt-find): the reason of a find that runs commands or
// deletes stands behind the dim bar, between a blank row under the
// command's box and one above the question. "Parse error" has the
// blank rows and no bar.
func TestPermissionFindActionNote(t *testing.T) {
	const note = `find with '-delete' can run commands or change or delete files, so a general rule for find doesn't cover it`
	view := func(cmd, reason string) (string, string) {
		raw, _ := json.Marshal(map[string]any{"call_id": "c1", "name": "Bash", "arguments": map[string]any{"command": cmd}})
		a := state.Approval{ID: "ap-1", SessionID: "ses-1", TurnID: "turn-1", Tool: "Bash", CallID: "c1", State: state.ApprovalPending, ExpiresAt: now.Add(10 * 60e9),
			ApprovalPrompt: state.ApprovalPrompt{Reason: reason}}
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
		return plain(rows), styled
	}
	got, styled := view(`find . -name '*.nosuch' -delete`, note)
	want := strings.Join([]string{
		" find . -name '*.nosuch' -delete",
		strings.Repeat("╌", 120),
		"",
		" │ " + note,
		"",
		" Do you want to proceed?",
	}, "\n")
	if !strings.Contains(got, want) {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if bar := " " + (theme.Spec{Faint: true}).Render("│") + " find with"; !strings.Contains(styled, bar) {
		t.Fatalf("the note is not behind a dim bar in the text colour:\n%q", styled)
	}
	got, _ = view(`echo "unterminated`, "Parse error")
	want = strings.Join([]string{
		` echo "unterminated`,
		strings.Repeat("╌", 120),
		"",
		" Parse error",
		"",
		" Do you want to proceed?",
	}, "\n")
	if !strings.Contains(got, want) {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
