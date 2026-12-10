package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// The sandbox proxy's question about a host off the allow list, as
// Claude Code 2.1.337 draws it: the title, "Host: <host>", "Do you want
// to allow this connection?" and its three answers, without the dashed
// rules of a tool call.
func TestPermissionSandboxNetworkPrompt(t *testing.T) {
	a := state.Approval{Resource: "example.com", Summary: "example.com",
		ApprovalPrompt: state.ApprovalPrompt{Title: "Network request outside of sandbox", Reason: "Network request outside of sandbox",
			GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"}, {Scope: "local", Label: "Yes, and don't ask again for example.com"}}}}
	s := richSession(t, "SandboxNetworkAccess", map[string]any{"host": "example.com", "port": 443}, a)
	e := env(s, GateGrantScopes)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	var got []string
	for _, l := range strings.Split(plain(p.View(e, 100, 30)), "\n") {
		if t := strings.TrimSpace(l); t != "" {
			got = append(got, t)
		}
	}
	all := strings.Join(got, "\n")
	want := []string{"Network request outside of sandbox", "Host: example.com", "Do you want to allow this connection?", "❯ 1. Yes",
		"2. Yes, and don't ask again for example.com", "3. No, and tell sxh what to do differently (esc)"}
	i := 0
	for _, l := range got {
		if i < len(want) && strings.HasPrefix(l, want[i]) {
			i++
		}
	}
	if i != len(want) || strings.Contains(all, "╌") || strings.Contains(all, "SandboxNetworkAccess") || strings.Count(all, "Network request outside of sandbox") != 1 {
		t.Fatalf("matched %d of %d:\n%s", i, len(want), all)
	}
}

// Refusing a host refuses the connection only: neither "No" nor Esc
// stops the turn (the command goes on with the connection refused), and
// the prompt takes no comment, as Claude Code's.
func TestPermissionSandboxNetworkRefusalKeepsTurn(t *testing.T) {
	a := state.Approval{Resource: "example.com", Summary: "example.com",
		ApprovalPrompt: state.ApprovalPrompt{Title: "Network request outside of sandbox"}}
	for _, keys := range [][]string{{"esc"}, {"tab", "2"}} {
		s := richSession(t, "SandboxNetworkAccess", map[string]any{"host": "example.com", "port": 443}, a)
		e := env(s, GateGrantScopes)
		p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
		if v := plain(p.View(e, 100, 30)); strings.Contains(v, "tab to amend") || !strings.Contains(v, "enter to confirm · esc to cancel") {
			t.Fatalf("the prompt offers a comment:\n%s", v)
		}
		var msg any
		for _, k := range keys {
			msg = act(t, e, p, key(k))
		}
		d, ok := msg.(DecideIntent)
		if !ok || d.Approve || d.CancelTurn || d.Note == "x" {
			t.Fatalf("%v = %#v", keys, msg)
		}
	}
}
