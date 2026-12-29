package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// TOOL-14, TOOL-17: WebFetch and WebSearch ask as Claude Code 2.1.339's
// do: "Fetch" / "sxh wants to fetch content from <host>" / url and prompt
// / WebFetch's question, its long No and "enter to confirm"; "Tool use" /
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
				"3. No, and tell sxh what to do differently", "enter to confirm · esc to cancel"}},
		{"WebSearch", map[string]any{"query": "go 1.27"},
			state.Approval{Resource: "go 1.27", Summary: "search the web for: go 1.27",
				ApprovalPrompt: state.ApprovalPrompt{Title: "Web Search", GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"},
					{Scope: "local", Label: "Yes, and don't ask again for Web Search commands in /w"}}}},
			[]string{"Tool use", "│ sxh wants to search the web for: go 1.27", "╌", `Web Search("go 1.27")`, "╌", "Do you want to proceed?", "❯ 1. Yes",
				"2. Yes, and don't ask again for Web Search commands in /w", "3. No", "tab to amend · esc to cancel"}},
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

// D347-42 (Claude Code 2.1.347; live 2.1.351 at 30-110 columns): the
// WebSearch prompt has no blank row before its question; when the "don't
// ask again for Web Search commands in <dir>" option has fewer than 14
// columns to spare, it reads "… for this tool in this project" and a
// "│ This tool: Web Search" line goes above the question.
func TestPermissionWebSearchNarrow(t *testing.T) {
	long := "Yes, and don't ask again for Web Search commands in /var/tmp/r2p/cc14/ws" // 72 columns
	s := richSession(t, "WebSearch", map[string]any{"query": "golang release notes"},
		state.Approval{Resource: "golang release notes", Summary: "search the web for: golang release notes",
			ApprovalPrompt: state.ApprovalPrompt{Title: "Web Search", GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"},
				{Scope: "local", Label: long}}}})
	e := env(s, GateGrantScopes)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	tail := func(w int) string {
		lines := strings.Split(plain(p.View(e, w, 40)), "\n")
		for i, l := range lines {
			if strings.HasPrefix(l, " Web Search(") {
				var out []string
				for _, l := range lines[i+2:] {
					out = append(out, strings.TrimRight(l, " "))
				}
				return strings.Join(out, "\n")
			}
		}
		return strings.Join(lines, "\n")
	}
	wide := " Do you want to proceed?\n ❯ 1. Yes\n   2. " + long + "\n   3. No\n\n tab to amend · esc to cancel"
	if got := tail(86); !strings.HasPrefix(got, wide) {
		t.Fatalf("86 columns:\n%s", got)
	}
	narrow := " │ This tool: Web Search\n Do you want to proceed?\n ❯ 1. Yes\n   2. Yes, and don't ask again for this tool in this project\n   3. No"
	if got := tail(85); !strings.HasPrefix(got, narrow) {
		t.Fatalf("85 columns:\n%s", got)
	}
	narrow40 := " │ This tool: Web Search\n Do you want to proceed?\n ❯ 1. Yes\n   2. Yes, and don't ask again for this\n      tool in this project\n   3. No"
	if got := tail(40); !strings.HasPrefix(got, narrow40) {
		t.Fatalf("40 columns:\n%s", got)
	}
}

// The fetch prompt has an empty row under the host on a screen of 28
// rows or more, and none on a smaller one (Claude Code 2.1.358, live:
// there at 120x40 and 200x50, absent at 80x24 and 60x20).
func TestFetchPromptRowUnderTheHost(t *testing.T) {
	for rows, want := range map[int]bool{40: true, 24: false} {
		s := richSession(t, "WebFetch", map[string]any{"url": "https://example.com/a", "prompt": "Title?"},
			state.Approval{Resource: "https://example.com/a", ApprovalPrompt: state.ApprovalPrompt{Title: "Fetch",
				GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"}}}})
		e := env(s, GateGrantScopes)
		e.Rows = rows
		p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
		lines := strings.Split(plain(p.View(e, 100, rows)), "\n")
		for i, l := range lines {
			if strings.Contains(l, "wants to fetch content from example.com") {
				if got := strings.TrimSpace(lines[i+1]) == ""; got != want {
					t.Errorf("%d rows: empty row under the host = %v, want %v:\n%s", rows, got, want, strings.Join(lines, "\n"))
				}
			}
		}
	}
}
