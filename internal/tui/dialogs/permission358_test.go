package dialogs

import (
	"strings"
	"testing"
)

func prompt358(t *testing.T, tool string, args map[string]any, reason string) (*Permission, Env) {
	t.Helper()
	s := session(t, tool, args, nil)
	s.Approval("ap-1").Reason = reason
	e := env(s)
	return NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: true}), e
}

// The prompts of Claude Code 2.1.358 at 120 columns (live,
// gen-oddscreen.py scrperm2 to scrperm5).
func TestPermissionLayout358(t *testing.T) {
	rule := strings.Repeat("╌", 120) + "\n"
	w := strings.Repeat
	lines := func(n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString("line\n")
		}
		return b.String()
	}
	for name, c := range map[string]struct {
		tool, reason string
		args         map[string]any
		want         []string
		not          string
	}{
		"description of two lines": {"Bash", "", map[string]any{"command": "touch x", "description": "one\ntwo"}, []string{" Bash command\n │ one\n │ two\n\n" + rule + " touch x\n"}, ""},
		"long description":         {"Bash", "", map[string]any{"command": "touch x", "description": w("w", 119)}, []string{" │ " + w("w", 116) + "\n │ www\n\n"}, ""},
		"short reason": {"Bash", "A nested command in this command can't be checked before it runs", map[string]any{"command": "touch $(date)"},
			[]string{rule + "\n A nested command in this command can't be checked before it runs\n\n Do you want to proceed?"}, ""},
		"reason over 80 cells": {"Bash", "A group in braces or double parentheses in this command can't be checked before it runs", map[string]any{"command": "{ touch x; }"},
			[]string{rule + "\n │ A group in braces or double parentheses in this command can't be checked before it runs\n\n Do you want to proceed?"}, ""},
		"reason of two rows": {"Bash", "This command changes directory before running a version-control command, which can pick up untrusted hooks or repository configuration from the target directory. Approve only if you trust it.", map[string]any{"command": "cd sub && git status"},
			[]string{"\n │ This command changes directory before running a version-control command, which can pick up untrusted hooks or\n │ repository configuration from the target directory. Approve only if you trust it.\n\n Do"}, ""},
		"fetch": {"WebFetch", "", map[string]any{"url": "http://e.invalid/", "prompt": "a\nb"}, []string{rule + " url: http://e.invalid/\n │ prompt: a\n │ b\n" + rule}, ""},
		"write": {"Write", "", map[string]any{"file_path": "w.txt", "content": lines(100)}, []string{"\n  100 line\n" + rule}, "… +"},
		"empty": {"Write", "", map[string]any{"file_path": "w.txt", "content": ""}, []string{rule + "  1 (No content)\n" + rule}, ""},
	} {
		p, e := prompt358(t, c.tool, c.args, c.reason)
		got := plain(p.View(e, 120, 1000))
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s:\n%s\nwant\n%s", name, got, want)
			}
		}
		if c.not != "" && strings.Contains(got, c.not) {
			t.Errorf("%s shows %q", name, c.not)
		}
	}
}

// The comment has a caret and the keys of a text field; Ctrl+E goes to
// its end, and opens the command's field only when none is typed.
func TestPermissionCommentKeys358(t *testing.T) {
	p, e := prompt358(t, "Bash", map[string]any{"command": "touch x"}, "")
	for _, k := range []struct{ key, want string }{
		{"tab", "Yes, and tell"}, {"h", "Yes, h"}, {"i", "Yes, hi"}, {"ctrl+a", "Yes, hi"}, {"y", "Yes, yhi"}, {"ctrl+e", "Yes, yhi"}, {"z", "Yes, yhiz"},
		{"left", "Yes, yhiz"}, {"backspace", "Yes, yhz"}, {"ctrl+u", "Yes, z"}, {"ctrl+k", "Yes, and tell"},
	} {
		act(t, e, p, key(k.key))
		got := plain(p.View(e, 120, 100))
		if !strings.Contains(got, "❯ 1. "+k.want) || strings.Contains(got, "edited command") {
			t.Fatalf("%s:\n%s\nwant %q", k.key, got, k.want)
		}
	}
	// A fetch takes no comment.
	p, e = prompt358(t, "WebFetch", map[string]any{"url": "http://e.invalid/", "prompt": "p"}, "")
	act(t, e, p, key("tab"))
	if got := plain(p.View(e, 120, 100)); !strings.Contains(got, "❯ 1. Yes\n") || !strings.Contains(got, "enter to confirm · esc to cancel") {
		t.Fatalf("fetch after tab:\n%s", got)
	}
}
