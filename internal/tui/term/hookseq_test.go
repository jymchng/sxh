package term

import "testing"

// 05:92: only OSC 0/1/2/9/99/777 and BEL pass (Claude Code's rule for a
// hook's terminalSequence).
func TestHookSequence(t *testing.T) {
	for _, c := range []struct {
		name, in string
		tmux     bool
		want     string
	}{
		{"title", "\x1b]0;my title\a", false, "\x1b]0;my title\a"},
		{"title ST", "\x1b]2;t\x1b\\", false, "\x1b]2;t\a"},
		{"notify 9", "\x1b]9;done\a", false, "\x1b]9;done\a"},
		{"notify 777", "\x1b]777;notify;a;b\x1b\\", false, "\x1b]777;notify;a;b\a"},
		{"kitty 99", "\x1b]99;i=1;hello\a", false, "\x1b]99;i=1;hello\a"},
		{"bell", "\a", false, "\a"},
		{"two", "\x1b]0;t\a\x1b]9;n\a\a", false, "\x1b]0;t\a\x1b]9;n\a\a"},
		{"tmux wraps notifications only", "\x1b]0;t\a\x1b]9;n\a", true, "\x1b]0;t\a\x1bPtmux;\x1b\x1b]9;n\a\x1b\\"},
		{"clipboard", "\x1b]52;c;aGk=\a", false, ""},
		{"hyperlink", "\x1b]8;;http://x\a", false, ""},
		{"csi", "\x1b[2J", false, ""},
		{"text", "hello", false, ""},
		{"allowed then csi", "\x1b]0;t\a\x1b[2J", false, ""},
		{"unterminated", "\x1b]0;t", false, ""},
		{"escape inside", "\x1b]0;a\x1b[2Jb\a", false, ""},
		{"control stripped", "\x1b]0;a\x01b\a", false, "\x1b]0;ab\a"},
		{"empty", "", false, ""},
	} {
		if got := HookSequence(c.in, c.tmux); got != c.want {
			t.Errorf("%s: HookSequence(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
	if HookSequence("\x1b]0;"+string(make([]byte, 5000))+"\a", false) != "" {
		t.Error("an oversized sequence is refused")
	}
}
