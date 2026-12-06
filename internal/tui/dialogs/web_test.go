package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// TOOL-14, TOOL-17: web_fetch and web_search ask as Claude Code's
// WebFetch and WebSearch do: the URL (query), "sxh wants to fetch
// content from <host>" in place of the daemon's rule text, and WebFetch's
// question.
func TestPermissionWebPrompts(t *testing.T) {
	for _, c := range []struct {
		tool string
		args map[string]any
		a    state.Approval
		want []string
	}{
		{"web_fetch", map[string]any{"url": "https://example.com/a", "prompt": "Title?"},
			state.Approval{Resource: "https://example.com/a", Summary: "https://example.com/a",
				ApprovalPrompt: state.ApprovalPrompt{Title: "Fetch", Reason: "matched config rule for network-effect tools", GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"},
					{Scope: "workspace", Label: "Yes, and don't ask again for example.com"}}}},
			[]string{"Fetch", "╌", "https://example.com/a", "╌", "sxh wants to fetch content from example.com",
				"Do you want to allow sxh to fetch this content?", "❯ 1. Yes", "2. Yes, and don't ask again for example.com", "3. No"}},
		{"web_search", map[string]any{"query": "go 1.27"},
			state.Approval{Resource: "go 1.27", Summary: "search the web for: go 1.27",
				ApprovalPrompt: state.ApprovalPrompt{Title: "Web Search", GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"}}}},
			[]string{"Web Search", "╌", "go 1.27", "╌", "sxh wants to search the web for: go 1.27", "Do you want to proceed?", "❯ 1. Yes"}},
	} {
		s := richSession(t, c.tool, c.args, c.a)
		e := env(s, GateGrantScopes)
		p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
		lines := strings.Split(plain(p.View(e, 100, 30)), "\n")
		var got []string
		for _, l := range lines {
			if t := strings.TrimSpace(l); t != "" {
				got = append(got, t)
			}
		}
		i := 0
		for _, l := range got {
			if i < len(c.want) && strings.HasPrefix(l, c.want[i]) {
				i++
			}
		}
		all := strings.Join(got, "\n")
		if i != len(c.want) || strings.Contains(all, "matched config rule") || strings.Contains(all, "search the web for: go 1.27\ngo 1.27") {
			t.Fatalf("%s prompt: matched %d of %d (next %q):\n%s", c.tool, i, len(c.want), c.want[min(i, len(c.want)-1)], strings.Join(lines, "\n"))
		}
	}
}
