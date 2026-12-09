package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// TOOL-14, TOOL-17: WebFetch and WebSearch ask as Claude Code 2.1.339's
// do: "Fetch" / "sxh wants to fetch content from <host>" / url and prompt
// / WebFetch's question, its long No and "Enter to confirm"; "Tool use" /
// "│ sxh wants to search the web for: <query>" / `Web Search("<query>")`.
func TestPermissionWebPrompts(t *testing.T) {
	for _, c := range []struct {
		tool string
		args map[string]any
		a    state.Approval
		want []string
	}{
		{"WebFetch", map[string]any{"url": "https://example.com/a", "prompt": "Title?"},
			state.Approval{Resource: "https://example.com/a", Summary: "https://example.com/a",
				ApprovalPrompt: state.ApprovalPrompt{Title: "Fetch", Reason: "matched config rule for network-effect tools", GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"},
					{Scope: "local", Label: "Yes, and don't ask again for example.com"}}}},
			[]string{"Fetch", "sxh wants to fetch content from example.com", "╌", "url: https://example.com/a", "prompt: Title?", "╌",
				"Do you want to allow sxh to fetch this content?", "❯ 1. Yes", "2. Yes, and don't ask again for example.com",
				"3. No, and tell sxh what to do differently", "Enter to confirm · Esc to cancel"}},
		{"WebSearch", map[string]any{"query": "go 1.27"},
			state.Approval{Resource: "go 1.27", Summary: "search the web for: go 1.27",
				ApprovalPrompt: state.ApprovalPrompt{Title: "Web Search", GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"},
					{Scope: "local", Label: "Yes, and don't ask again for Web Search commands in /w"}}}},
			[]string{"Tool use", "│ sxh wants to search the web for: go 1.27", "╌", `Web Search("go 1.27")`, "╌", "Do you want to proceed?", "❯ 1. Yes",
				"2. Yes, and don't ask again for Web Search commands in /w", "3. No", "Tab to amend · Esc to cancel"}},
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
		if i != len(c.want) || strings.Contains(all, "matched config rule") || strings.Contains(all, "Web Search\n") {
			t.Fatalf("%s prompt: matched %d of %d (next %q):\n%s", c.tool, i, len(c.want), c.want[min(i, len(c.want)-1)], strings.Join(lines, "\n"))
		}
	}
}
