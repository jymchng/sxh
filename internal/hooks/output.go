package hooks

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// MaxHookText is Claude Code's cap on a hook text that reaches the model
// or the user (additionalContext, systemMessage, initialUserMessage,
// plain stdout): 10,000 characters. A longer text is saved to a file and
// replaced by a preview of its first previewChars characters.
const (
	MaxHookText  = 10000
	previewChars = 2000
)

// maxMessage bounds the message of a block or a failure.
const maxMessage = MaxHookText

// clip trims s and keeps at most MaxHookText characters.
func clip(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxMessage {
		s = string([]rune(s)[:maxMessage]) + "… (truncated)"
	}
	return s
}

// capText applies the 10,000-character cap: a longer text is stored
// through Runner.Overflow and replaced by Claude Code's preview.
func (r *Runner) capText(sessionID, s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= MaxHookText {
		return s
	}
	path := ""
	if r != nil && r.Overflow != nil {
		path = r.Overflow(sessionID, s)
	}
	return OverflowPreview(s, path)
}

// OverflowPreview is the text that replaces a hook output over the cap:
// the first 2,000 characters and where the whole output went.
func OverflowPreview(s, path string) string {
	rs := []rune(s)
	head := string(rs[:min(len(rs), previewChars)])
	if path == "" {
		return head + "\n\n… [hook output truncated: " + itoa(len(rs)) + " characters, the first " + itoa(previewChars) + " shown]"
	}
	return "Hook output too large (" + itoa(len(rs)) + " characters). Full output saved to: " + path + "\n\nPreview (first " + itoa(previewChars) + " characters):\n" + head
}

func itoa(n int) string {
	var b [20]byte
	i := len(b)
	if n == 0 {
		return "0"
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// terminalOSC is one allowed OSC sequence: OSC 0, 1 or 2 (titles), 9
// (notification), 99 (kitty notification) or 777 (notify), ended by BEL
// or ST, with no other control character inside.
var terminalOSC = regexp.MustCompile("^\x1b\\]((?:0|1|2|9|99|777);[^\x00-\x08\x0a-\x1f\x7f]*)(?:\x07|\x1b\\\\)$")

// TerminalSequence returns s when it is a sequence Claude Code lets a hook
// write to the terminal (one OSC 0/1/2/9/99/777 sequence, or BEL alone),
// else "".
func TerminalSequence(s string) string {
	if s == "" {
		return ""
	}
	if s == "\x07" || terminalOSC.MatchString(s) {
		return s
	}
	return ""
}
