package composer

import (
	"strings"
	"testing"
)

// ccMenu is Claude Code 2.1.337's third-party "/" menu (live capture,
// 2026-12-08) in its index order: bundled and built-in prompt commands
// first, then the built-ins in the command table's order.
func ccMenu() []MenuItem {
	skills := "batch claude-api code-review dataviz debug deep-research doctor fewer-permission-prompts loop plugin-authoring run run-skill-generator simplify update-config verify workflow-authoring"
	builtins := "add-dir auto-mode-setup autocompact fork subtask branch btw cd clear color compact config output-style copy context diff background effort exit fast focus help ide init keybindings mcp memory mobile model plugin release-notes reload-plugins reload-skills rename resume skills status statusline stickers theme tui feedback bug rewind security-review terminal-setup scroll-speed usage insights list-agents recap workflows permissions plan powerup goal hooks export sandbox login logout tasks team-onboarding radio"
	aliases := map[string][]string{
		"clear": {"reset", "new"}, "config": {"settings"}, "exit": {"quit"}, "usage": {"cost", "stats"},
		"rewind": {"checkpoint", "undo"}, "resume": {"continue"}, "rename": {"name"}, "plugin": {"plugins", "marketplace"},
		"permissions": {"allowed-tools"}, "tasks": {"bashes"}, "bug": {"share"}, "background": {"bg"},
		"list-agents": {"peers"}, "mobile": {"ios", "android"}, "doctor": {"checkup"}, "loop": {"proactive"},
	}
	var out []MenuItem
	for _, n := range strings.Fields(skills) {
		out = append(out, MenuItem{Name: n, Scope: "bundled", Source: "skill"})
	}
	for _, n := range strings.Fields(builtins) {
		prompt := strings.Contains(" init insights security-review statusline team-onboarding ", " "+n+" ")
		out = append(out, MenuItem{Name: n, Aliases: aliases[n], Prompt: prompt})
	}
	return out
}

func names(ms []slashMatch, n int) string {
	var s []string
	for i, m := range ms {
		if i == n {
			break
		}
		l := "/" + m.item.Name
		if m.alias != "" {
			l += " (" + m.alias + ")"
		}
		s = append(s, l)
	}
	return strings.Join(s, " ")
}

// TestRankSlashCC checks the order against Claude Code 2.1.337's menu as
// captured live.
func TestRankSlashCC(t *testing.T) {
	cases := map[string]string{
		"c":  "/cd /copy /clear /color /config",
		"cl": "/clear /claude-api",
		"s":  "/skills /status /subtask /sandbox /simplify /stickers /statusline /scroll-speed /security-review /usage (stats)",
		"de": "/debug /deep-research /code-review /ide",
		"qu": "/exit (quit)",
	}
	for q, want := range cases {
		got := names(rankSlash(q, ccMenu()), len(strings.Fields(strings.ReplaceAll(want, " (", "_("))))
		if got != want {
			t.Errorf("/%s:\n got %s\nwant %s", q, got, want)
		}
	}
}

func TestUnfilteredOrderCC(t *testing.T) {
	got := unfilteredOrder(ccMenu())
	if got[0].Name != "add-dir" || got[len(got)-1].Name != "workflow-authoring" {
		t.Fatalf("first %s last %s", got[0].Name, got[len(got)-1].Name)
	}
	// Built-ins (by name) end with /workflows; the prompt commands follow.
	for i, it := range got {
		if it.Name == "workflows" && got[i+1].Name != "batch" {
			t.Fatalf("after /workflows: %s", got[i+1].Name)
		}
	}
}

func TestSelectsFirst(t *testing.T) {
	if !selectsFirst("review", MenuItem{Name: "code-review"}) || selectsFirst("cmpact", MenuItem{Name: "compact"}) {
		t.Fatal("selectsFirst")
	}
}
