package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// A Bash prompt's command box as Claude Code 2.1.346's (live probes,
// 2026-12-15, OWN-066, docs/cc-parity/captures/permission-modes/
// claude-code/skill-script-*.txt): the "│" gutter for a command of
// several lines or over 80 columns, whatever the width; a shorter
// command that wraps on a narrow terminal has none; rows wrap two
// columns short of the pane (four with the gutter), between words, the
// break's space starting the next row; a long word is cut.
func TestShellBoxAsClaudeCode(t *testing.T) {
	box := func(cmd string, w int) []string {
		t.Helper()
		s := richSession(t, "Bash", map[string]any{"command": cmd, "description": "Probe"}, state.Approval{Resource: cmd, ApprovalPrompt: state.ApprovalPrompt{
			Title: "Bash command", GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"}},
		}})
		e := env(s, GateGrantScopes)
		p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
		lines := strings.Split(plain(p.View(e, w, 40)), "\n")
		var out []string
		in := 0
		for _, l := range lines {
			if strings.HasPrefix(l, "╌") {
				in++
				continue
			}
			if in == 1 {
				out = append(out, strings.TrimRight(l, " "))
			}
		}
		return out
	}
	a := func(n int) string { return strings.Repeat("a", n) }
	skill := "SK=/var/tmp/skp/cc/home/.claude/skills/page-check && node $SK/scripts/start.mjs css --page software"
	for _, tc := range []struct {
		cmd  string
		w    int
		want []string
	}{
		{"node " + a(75), 120, []string{" node " + a(75)}},
		{"node " + a(76), 120, []string{" │ node " + a(76)}},
		{skill, 120, []string{" │ " + skill}},
		{"node a\nnode b", 120, []string{" │ node a", " │ node b"}},
		{"node " + a(54), 60, []string{" node", "  " + a(54)}},
		{"node " + a(60), 60, []string{" node " + a(53), " " + a(7)}},
		{"node aaaa bbbb cccc dddd eeee ffff gggg hhhh iiii jjjj kkkk llll", 60,
			[]string{" node aaaa bbbb cccc dddd eeee ffff gggg hhhh iiii jjjj", "  kkkk llll"}},
		{"node " + a(80), 80, []string{" │ node " + a(71), " │ " + a(9)}},
		{"node aaaa bbbb cccc dddd eeee ffff gggg hhhh iiii jjjj kkkk llll mmmm nnnn oooo pppp qqqq", 80,
			[]string{" │ node aaaa bbbb cccc dddd eeee ffff gggg hhhh iiii jjjj kkkk llll mmmm nnnn", " │  oooo pppp qqqq"}},
	} {
		if got := box(tc.cmd, tc.w); strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
			t.Errorf("%q at %d:\n%s\n--- want\n%s", tc.cmd, tc.w, strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
		}
	}
}

// The path line of a file prompt is relative to the working directory,
// as Claude Code 2.1.346 shows it (protected-paths/prompt-*.txt).
func TestFileIntentRelativeToCwd(t *testing.T) {
	for _, c := range [][3]string{
		{"/h/ws/.git/hooks/pre-commit", "/h/ws", ".git/hooks/pre-commit"},
		{"/h/.claude/skills/usk/new.md", "/h/ws", "../.claude/skills/usk/new.md"},
		{"/h/other.txt", "/h/ws", "../other.txt"},
		{"/h/ws/plain.txt", "/h/ws", "plain.txt"},
		{"plain.txt", "/h/ws", "plain.txt"},
		{"/h/ws/a.txt", "", "/h/ws/a.txt"},
	} {
		if got := fileIntent(c[0], c[1]); got != c[2] {
			t.Errorf("fileIntent(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
