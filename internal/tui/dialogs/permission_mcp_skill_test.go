package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// OWN-045: the prompt of a Skill call on an MCP server's skill is
// Claude Code's skill dialog: the title, "This skill can direct sxh to
// run code.", the server's text, the version and the server, then
// "Allow once", "Allow this version of <name> (saved in your user
// settings)" and "Deny". The version answer decides with the daemon's
// scope "user".
func TestPermissionMCPSkill(t *testing.T) {
	ver := "sha256:" + strings.Repeat("0123456789abcdef", 4)
	a := state.Approval{Resource: "docs:greet", Summary: "Skill(docs:greet)",
		ApprovalPrompt: state.ApprovalPrompt{Title: "Tool use",
			Reason:       `Load skill "docs:greet". It can direct sxh to run code. Its provider can change it at any time. Version sha256:01234567…, from the MCP server "docs".`,
			GrantOptions: []state.GrantOption{{Scope: "once", Label: "Allow once"}, {Scope: "user", Label: "Allow this version of docs:greet (saved in your user settings)"}},
			About:        &state.ToolAbout{Name: "docs:greet", MCPSkill: &state.MCPSkillAbout{Name: "docs:greet", Server: "docs", Version: ver, Files: 2, Description: "Greets the user."}}}}
	in := map[string]any{"skill": "docs:greet"}
	s := richSession(t, "Skill", in, a)
	e := env(s, GateGrantScopes)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	got := plain(p.View(e, 120, 40))
	want := " Use skill \"docs:greet\"?\n This skill can direct sxh to run code.\n Text from the server:\n  Greets the user.\n Version sha256:01234567… · Its provider can change it at any time.\n From the MCP server \"docs\"\n\n ❯ 1. Allow once\n   2. Allow this version of docs:greet (saved in your user settings)\n   3. Deny"
	if !strings.Contains(got, want) || strings.Contains(got, "Load skill") {
		t.Fatalf("got\n%s", got)
	}
	for _, c := range []struct {
		keys    []string
		approve bool
		scope   string
	}{{[]string{"enter"}, true, ""}, {[]string{"down", "enter"}, true, "user"}, {[]string{"down", "down", "enter"}, false, ""}} {
		s := richSession(t, "Skill", in, a)
		e := env(s, GateGrantScopes)
		p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
		var msg any
		for _, k := range c.keys {
			msg = act(t, e, p, key(k))
		}
		d, ok := msg.(DecideIntent)
		if !ok || d.Approve != c.approve || d.Scope != c.scope {
			t.Fatalf("%v = %#v", c.keys, msg)
		}
	}
	// A saved rule for another version, plan mode's reason, no text.
	a.About.MCPSkill.Changed, a.About.MCPSkill.Description = true, ""
	a.Reason = "Cannot call docs:greet while in plan mode."
	s = richSession(t, "Skill", in, a)
	e = env(s, GateGrantScopes)
	p = NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	got = plain(p.View(e, 120, 40))
	for _, w := range []string{"Skill changed. This skill can direct sxh to run code.", "The server gives no description of this skill.", "Cannot call docs:greet while in plan mode."} {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %q in\n%s", w, got)
		}
	}
	if lines := p.View(e, 40, 8); len(lines) > 8 || !strings.Contains(plain(lines), "Deny") {
		t.Fatalf("short:\n%s", plain(lines))
	}
}

// The prompt of a skill that brings more than text (Claude Code 2.1.354,
// live, zskt).
func TestPermissionSkill(t *testing.T) {
	a := state.Approval{Resource: "osk", Summary: "Skill(osk)",
		ApprovalPrompt: state.ApprovalPrompt{Title: "Tool use", Reason: "Execute skill: osk",
			GrantOptions: []state.GrantOption{{Scope: "local", Label: "Yes, and don't ask again for osk in /w"}},
			About:        &state.ToolAbout{Name: "osk", Skill: "osk", Description: "Own skill for all"}}}
	s := richSession(t, "Skill", map[string]any{"skill": "osk"}, a)
	e := env(s, GateGrantScopes)
	got := plain(NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true}).View(e, 100, 40))
	for _, w := range []string{"Use skill \"osk\"?", "sxh may use instructions, code, or files from this Skill.", "Own skill for all",
		"Do you want to proceed?", "1. Yes", "2. Yes, and don't ask again for osk in /w", "3. No"} {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %q in\n%s", w, got)
		}
	}
	if strings.Contains(got, "Execute skill") {
		t.Fatalf("the reason shows:\n%s", got)
	}
}
