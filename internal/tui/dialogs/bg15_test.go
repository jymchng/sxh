package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// BG-15: a Monitor command asks like Claude Code: "Monitor", the
// description, the command between dashed rules, "This command requires
// approval", then the shell options (the daemon's grant options) and No.
func TestPermissionMonitorPrompt(t *testing.T) {
	args := map[string]any{"description": "dev server errors", "command": "tail -f /tmp/dev.log | grep --line-buffered ERROR"}
	s := richSession(t, "Bash", args, state.Approval{
		Operation: "monitor", Resource: "tail -f /tmp/dev.log | grep --line-buffered ERROR",
		Summary: "Monitor: dev server errors\ntail -f /tmp/dev.log | grep --line-buffered ERROR",
		ApprovalPrompt: state.ApprovalPrompt{
			Title: "Bash command", // an older daemon: the dialog still says Monitor
			GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"},
				{Scope: "session", Label: "Yes, and don't ask again this session for this exact command"}},
		},
	})
	e := env(s, GateGrantScopes)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	lines := strings.Split(plain(p.View(e, 100, 30)), "\n")
	var got []string
	for _, l := range lines {
		if t := strings.TrimSpace(l); t != "" {
			got = append(got, t)
		}
	}
	want := []string{
		"Monitor",
		"dev server errors",
		"╌",
		"tail -f /tmp/dev.log | grep --line-buffered ERROR",
		"╌",
		"Do you want to proceed?",
		"❯ 1. Yes",
		"2. Yes, and don't ask again this session for this exact command",
		"3. No",
	}
	i := 0
	for _, l := range got {
		if i < len(want) && strings.HasPrefix(l, want[i]) {
			i++
		}
	}
	if i != len(want) {
		t.Fatalf("Monitor prompt: matched %d of %d lines (next %q):\n%s", i, len(want), want[min(i, len(want)-1)], strings.Join(lines, "\n"))
	}
	if strings.Contains(strings.Join(got, "\n"), "Bash command") {
		t.Fatalf("Monitor prompt titled as Bash:\n%s", strings.Join(lines, "\n"))
	}
}

// Claude Code 2.1.339 (live capture, tui7 2026-12-10): "Bash command",
// the description, a blank row, then the command between dashed rules.
func TestPermissionBashDescriptionThenBlankRow(t *testing.T) {
	args := map[string]any{"description": "Create the marker file", "command": "touch m.txt && echo created"}
	s := richSession(t, "Bash", args, state.Approval{
		Operation: "execute", Resource: "touch m.txt && echo created",
		ApprovalPrompt: state.ApprovalPrompt{Title: "Bash command",
			GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"}}},
	})
	e := env(s, GateGrantScopes)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	v := plain(p.View(e, 100, 30))
	if !strings.Contains(v, " Bash command\n Create the marker file\n\n╌") {
		t.Fatalf("no blank row between the description and the command:\n%s", v)
	}
}
