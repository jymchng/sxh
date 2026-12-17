package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// T6 (Claude Code 2.1.341, capture trust/enterwt-ask): EnterWorktree's
// question before it uses a worktree of an untrusted repository. "No,
// don't use it" is focused; No and Esc stop the turn; Yes approves; the
// prompt takes no comment.
func TestPermissionWorktreeTrust(t *testing.T) {
	a := state.Approval{Resource: "/w/r7/inner", Summary: "/w/r7/inner-wt",
		ApprovalPrompt: state.ApprovalPrompt{Title: "Use a worktree of an untrusted repository"}}
	in := map[string]any{"path": "/w/r7/inner-wt", "repository": "/w/r7/inner"}
	s := richSession(t, state.WorktreeTrustTool, in, a)
	e := env(s, GateGrantScopes)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	got := plain(p.View(e, 120, 40))
	want := " sxh wants to use a worktree of:\n\n /w/r7/inner-wt\n\n This directory is part of the repository at /w/r7/inner. Trusting it trusts that whole repository, including its other\n worktrees and subdirectories.\n\n You haven't trusted this repository. Is this a directory you created or one you trust?\n sxh'll be able to read, edit, and execute files here. Its settings, hooks, and git config can run commands. A Yes is\n saved for later sessions.\n\n Security guide: https://code.claude.com/docs/en/security\n\n ❯ No, don't use it\n   Yes, trust this repository"
	if !strings.Contains(got, want) || !strings.Contains(got, "enter to confirm · esc to cancel") || strings.Contains(got, state.WorktreeTrustTool) {
		t.Fatalf("got\n%s", got)
	}
	for _, c := range []struct {
		keys    []string
		approve bool
	}{{[]string{"enter"}, false}, {[]string{"esc"}, false}, {[]string{"down", "enter"}, true}, {[]string{"tab", "enter"}, false}} {
		s := richSession(t, state.WorktreeTrustTool, in, a)
		e := env(s, GateGrantScopes)
		p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
		var msg any
		for _, k := range c.keys {
			msg = act(t, e, p, key(k))
		}
		d, ok := msg.(DecideIntent)
		if !ok || d.Approve != c.approve || d.CancelTurn == c.approve || d.Scope != "" {
			t.Fatalf("%v = %#v", c.keys, msg)
		}
	}
	if lines := p.View(e, 40, 12); len(lines) > 12 || !strings.Contains(plain(lines), "Yes, trust this repository") {
		t.Fatalf("short:\n%s", plain(lines))
	}
}
