package hooks

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxHookText is Claude Code's cap (Cve) on a hook text that reaches the
// model or the user (additionalContext, systemMessage,
// initialUserMessage, plain stdout): 10,000 characters. A longer text is
// saved to a file and replaced by a <persisted-output> block with a
// preview of its first 2,000 characters.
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

// capText applies the 10,000-character cap to one field of a hook's
// answer: a longer text is stored through Runner.Overflow and replaced
// by Claude Code's <persisted-output> block.
func (r *Runner) capText(p Payload, field, s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= MaxHookText {
		return s
	}
	var path string
	err := fmt.Errorf("no session directory")
	if r != nil && r.Overflow != nil {
		path, err = r.Overflow(p.SessionID, hookID(p), field, s)
	}
	if err != nil || path == "" {
		return string([]rune(s)[:MaxHookText]) + "\n\n[Hook " + field + " truncated at 10000 chars — persist-to-disk failed: " + err.Error() + "]"
	}
	return PersistedOutput(s, path)
}

// hookID names a hook answer's overflow file: <tool use id>-<event>.
func hookID(p Payload) string {
	if p.ToolUseID != "" {
		return p.ToolUseID + "-" + p.HookEventName
	}
	return p.HookEventName
}

// PersistedOutput is the block that replaces a hook text over the cap.
func PersistedOutput(s, path string) string {
	preview, more := previewOf(s)
	out := "<persisted-output>\nOutput too large (" + FormatSize(int64(len(s))) + "). Full output saved to: " + path +
		"\n\nPreview (first 2KB):\n" + preview
	if more {
		out += "\n..."
	}
	return out + "\n</persisted-output>"
}

// previewOf is the first 2,000 characters, cut at the last line end when
// that keeps more than half.
func previewOf(s string) (string, bool) {
	rs := []rune(s)
	if len(rs) <= previewChars {
		return s, false
	}
	head := string(rs[:previewChars])
	if i := strings.LastIndexByte(head, '\n'); i >= 0 && utf8.RuneCountInString(head[:i]) > previewChars/2 {
		return head[:i], true
	}
	return head, true
}

// FormatSize is Claude Code's byte formatter: "1023 bytes", "106.3KB".
func FormatSize(n int64) string {
	fixed := func(v float64) string { return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0") }
	round1 := func(v float64) float64 { f, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 1, 64), 64); return f }
	kb := float64(n) / 1024
	if kb < 1 {
		return fmt.Sprintf("%d bytes", n)
	}
	if round1(kb) < 1024 {
		return fixed(kb) + "KB"
	}
	mb := kb / 1024
	if round1(mb) < 1024 {
		return fixed(mb) + "MB"
	}
	return fixed(mb/1024) + "GB"
}

// PreCompactText is a PreCompact hook's stdout as compaction
// instructions: over 10,000 characters it is cut, with Claude Code's
// note.
func PreCompactText(h Hook, stdout string) string {
	s := strings.TrimSpace(stdout)
	if n := utf8.RuneCountInString(s); n > MaxHookText {
		s = string([]rune(s)[:MaxHookText]) + "\n\n[PreCompact hook [" + h.Label() + "] output cut: " + strconv.Itoa(n) + " characters is over the 10000-character limit]"
	}
	return s
}

// oscItem is one OSC sequence: ESC ] Ps [; Pt] ended by BEL or ST.
var oscItem = regexp.MustCompile("^\x1b\\]([0-9]+)(?:;([^\x07\x1b]*))?(?:\x07|\x1b\\\\)")

// allowedOSC are the OSC numbers a hook may write.
var allowedOSC = map[string]bool{"0": true, "1": true, "2": true, "9": true, "99": true, "777": true}

var (
	osc9Progress = regexp.MustCompile(`^4;[0-4](;(100|\d{1,2})?)?$`)
	osc9Digit    = regexp.MustCompile(`^[\s\x{180e}\x{200b}]*[+-]?\p{Nd}`)
)

// TerminalSequence validates a hook's terminalSequence as Claude Code
// 2.1.337 does: at most 4096 bytes of BEL and OSC 0/1/2/9/99/777 items
// (ended by BEL or ESC \), control characters removed from the payload,
// an OSC 9 body not starting with a digit unless it is the 9;4 progress
// form. It returns the sequence re-encoded (ended by BEL), or "" when
// any part is refused.
func TerminalSequence(s string) string {
	if s == "" || len(s) > 4096 {
		return ""
	}
	var out strings.Builder
	for s != "" {
		if s[0] == '\x07' {
			out.WriteByte('\x07')
			s = s[1:]
			continue
		}
		m := oscItem.FindStringSubmatch(s)
		if m == nil || !allowedOSC[m[1]] {
			return ""
		}
		payload := strings.Map(func(r rune) rune {
			if r < 32 || r == 127 || r >= 128 && r <= 159 {
				return -1
			}
			return r
		}, m[2])
		if m[1] == "9" && !osc9Progress.MatchString(payload) && osc9Digit.MatchString(payload) {
			return ""
		}
		out.WriteString("\x1b]" + m[1])
		if strings.Contains(m[0], ";") {
			out.WriteString(";" + payload)
		}
		out.WriteByte('\x07')
		s = s[len(m[0]):]
	}
	return out.String()
}
