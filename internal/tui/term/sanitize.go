// Package term holds terminal-level helpers shared by every sxh
// package: the capability probe, the untrusted-text sanitiser, grapheme-
// aware width/truncate/wrap helpers, glyph sets, clipboard and title
// helpers, and panic-safe goroutines. It imports nothing else from
// internal/tui (design §7.1 dependency rule).
package term

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// SanitizeContext selects how untrusted text is neutralised (design §6.4).
type SanitizeContext uint8

const (
	// Prose is model text and Markdown: escape sequences and invisible
	// format characters are removed, C0 controls become caret notation.
	Prose SanitizeContext = iota
	// ToolOutput is command output: like Prose, but carriage returns and
	// backspaces are simulated per line so progress bars collapse to
	// their final state, and tabs expand to 8-column stops.
	ToolOutput
	// Subject is text a human approves (a shell command, a path): nothing
	// is removed, every hidden or control character is shown escaped so
	// the approver sees exactly what will run.
	Subject
	// Inline is a single-line label (session name, client id, title):
	// like Prose, and newlines and tabs become single spaces.
	Inline
	// Markdown is Prose for text drawn as Markdown: its tabs stay, because
	// they mean something in a list (the renderer expands them), and C0
	// controls are removed, as Claude Code does (2.1.358, live).
	Markdown
)

// Sanitize neutralises untrusted text before it reaches layout. The result
// never contains ESC, C1 controls, bidi overrides or (outside Subject)
// zero-width characters, and is valid UTF-8. Tabs become spaces, but in
// Markdown.
func Sanitize(s string, ctx SanitizeContext) string {
	if s == "" {
		return s
	}
	if isPlainASCII(s) && (ctx != Inline || !strings.Contains(s, "\n")) {
		return s
	}
	if ctx == ToolOutput && strings.ContainsAny(s, "\r\b") {
		// Escape sequences are dropped below anyway; remove them first so
		// the overwrite simulation counts only visible runes (otherwise
		// "\e[33mprogress\rdone" leaks the CSI's "m" into the result).
		s = simulateCR(stripEscapes(s))
	}
	var b strings.Builder
	b.Grow(len(s))
	col := 0 // display column within the current line, for tab expansion
	// Tab stops are measured in cells, so a wide (CJK) character before a
	// tab counts 2: columns of tab-separated output line up on screen.
	tabs := strings.IndexByte(s, '\t') >= 0
	rs := decodeRunes(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		// Escape sequences: 7-bit ESC introducers and 8-bit C1 introducers.
		if r == 0x1b || r == 0x9b || r == 0x9d || r == 0x90 || r == 0x98 || r == 0x9e || r == 0x9f {
			end := skipEscape(rs, i)
			if ctx == Subject {
				esc := escapeRunes(rs[i:end])
				b.WriteString(esc)
				col += len(esc)
			}
			i = end - 1
			continue
		}
		switch {
		case r == '\n':
			if ctx == Inline {
				b.WriteByte(' ')
				col++
				continue
			}
			b.WriteByte('\n')
			col = 0
		case r == '\t':
			if ctx == Inline {
				b.WriteByte(' ')
				col++
				continue
			}
			if ctx == Markdown {
				b.WriteByte('\t')
				continue
			}
			stop := 4
			if ctx == ToolOutput || ctx == Subject {
				stop = 8
			}
			n := stop - col%stop
			b.WriteString(strings.Repeat(" ", n))
			col += n
		case r == '\r':
			if ctx == Subject {
				b.WriteString(`\r`)
				col += 2
				continue
			}
			// CRLF and lone CR become LF (ToolOutput CR is handled by
			// collapseCR before this loop runs).
			if i+1 < len(rs) && rs[i+1] == '\n' {
				continue
			}
			if ctx == Inline {
				b.WriteByte(' ')
				col++
				continue
			}
			b.WriteByte('\n')
			col = 0
		case r < 0x20 || r == 0x7f:
			if ctx == Subject {
				esc := fmt.Sprintf(`\x%02x`, r)
				b.WriteString(esc)
				col += len(esc)
				continue
			}
			if ctx == Markdown {
				continue
			}
			b.WriteByte('^')
			if r == 0x7f {
				b.WriteByte('?')
			} else {
				b.WriteRune(r + 0x40)
			}
			col += 2
		case r >= 0x80 && r <= 0x9f: // remaining C1 controls
			if ctx == Subject {
				esc := fmt.Sprintf(`\u{%04X}`, r)
				b.WriteString(esc)
				col += len(esc)
			}
		case IsBidiControl(r):
			if ctx == Subject {
				esc := fmt.Sprintf(`<U+%04X>`, r) // as Claude Code 2.1.358 (live)
				b.WriteString(esc)
				col += len(esc)
			}
		case IsZeroWidth(r):
			if r == 0x200d && ctx != Subject && i > 0 && i+1 < len(rs) && isEmojiish(rs[i-1]) && isEmojiish(rs[i+1]) {
				b.WriteRune(r) // ZWJ inside an emoji sequence
				continue
			}
			if ctx == Subject {
				esc := fmt.Sprintf(`<U+%04X>`, r)
				b.WriteString(esc)
				col += len(esc)
			}
		case ctx == Subject && (r == 0xad || r == 0x2028 || r == 0x2029):
			b.WriteString(fmt.Sprintf(`<U+%04X>`, r))
			col += 8
		default:
			b.WriteRune(r)
			if tabs {
				col += runeCells(r)
			}
		}
	}
	out := b.String()
	if ctx == ToolOutput {
		out = collapseOverwrites(out)
	}
	return out
}

// runeCells is the display width of one rune (0 for combining marks).
func runeCells(r rune) int {
	if r < 0x300 {
		return 1
	}
	return ansi.StringWidth(string(r))
}

// HiddenChars reports the bidi, zero-width and control code points in s
// (excluding \n and \t) for the permission pane's Trojan-Source warning.
func HiddenChars(s string) []rune {
	var out []rune
	seen := map[rune]bool{}
	for _, r := range decodeRunes(s) {
		if r == '\n' || r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || IsBidiControl(r) || IsZeroWidth(r) {
			if !seen[r] {
				seen[r] = true
				out = append(out, r)
			}
		}
	}
	return out
}

// IsBidiControl reports Unicode bidirectional formatting characters.
func IsBidiControl(r rune) bool {
	switch {
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return true
	case r == 0x200e, r == 0x200f, r == 0x061c:
		return true
	}
	return false
}

// IsZeroWidth reports invisible zero-width format characters.
func IsZeroWidth(r rune) bool {
	switch r {
	case 0x200b, 0x200c, 0x200d, 0x2060, 0xfeff:
		return true
	}
	return false
}

func isEmojiish(r rune) bool {
	return r >= 0x1f000 || (r >= 0x2600 && r <= 0x27bf) || r == 0xfe0f || (r >= 0x1f3fb && r <= 0x1f3ff)
}

func isPlainASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x7f || (c < 0x20 && c != '\n') {
			return false
		}
	}
	return true
}

// decodeRunes decodes s, mapping invalid UTF-8 bytes to U+FFFD.
func decodeRunes(s string) []rune {
	out := make([]rune, 0, len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 {
			out = append(out, utf8.RuneError)
			i++
			continue
		}
		out = append(out, r)
		i += size
	}
	return out
}

// skipEscape returns the index just past the escape sequence starting at
// rs[i]. It understands CSI, OSC, DCS/SOS/PM/APC (string sequences ended by
// BEL or ST) and two-character escapes, in 7-bit and 8-bit forms.
func skipEscape(rs []rune, i int) int {
	n := len(rs)
	var kind rune
	j := i + 1
	switch rs[i] {
	case 0x9b:
		kind = '['
	case 0x9d:
		kind = ']'
	case 0x90:
		kind = 'P'
	case 0x98:
		kind = 'X'
	case 0x9e:
		kind = '^'
	case 0x9f:
		kind = '_'
	default: // ESC
		if j >= n {
			return n
		}
		kind = rs[j]
		j++
	}
	switch kind {
	case '[': // CSI: parameters/intermediates then a final byte 0x40–0x7e
		for j < n {
			c := rs[j]
			j++
			if c >= 0x40 && c <= 0x7e {
				return j
			}
			if c < 0x20 {
				// Malformed: stop before the control so it is handled.
				return j - 1
			}
		}
		return n
	case ']', 'P', 'X', '^', '_': // string sequences terminated by BEL or ST
		for j < n {
			c := rs[j]
			if c == 0x07 || c == 0x9c {
				return j + 1
			}
			if c == 0x1b {
				if j+1 < n && rs[j+1] == '\\' {
					return j + 2
				}
				return j + 1
			}
			j++
		}
		return n
	default:
		// ESC, optional intermediates 0x20–0x2f, then one final byte
		// (ESC 7, ESC c, ESC ( B …). j is already past the first byte.
		if kind >= 0x20 && kind <= 0x2f {
			for j < n && rs[j] >= 0x20 && rs[j] <= 0x2f {
				j++
			}
			if j < n {
				j++
			}
		}
		return j
	}
}

// stripEscapes removes every escape sequence from s (invalid UTF-8 becomes
// U+FFFD, as in Sanitize).
func stripEscapes(s string) string {
	rs := decodeRunes(s)
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(rs); i++ {
		switch rs[i] {
		case 0x1b, 0x9b, 0x9d, 0x90, 0x98, 0x9e, 0x9f:
			i = skipEscape(rs, i) - 1
			continue
		}
		b.WriteRune(rs[i])
	}
	return b.String()
}

// escapeRunes renders an escape sequence visibly (Subject context).
func escapeRunes(rs []rune) string {
	var b strings.Builder
	for _, r := range rs {
		switch {
		case r == 0x1b:
			b.WriteString(`\e`)
		case r == 0x07:
			b.WriteString(`\a`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r >= 0x80 && r <= 0x9f, IsBidiControl(r), IsZeroWidth(r):
			fmt.Fprintf(&b, `\u{%04X}`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// simulateCR applies carriage-return and backspace semantics per line:
// text after the last \r overwrites from column 0 and \b deletes the
// previous rune. CRLF is kept as a line break.
func simulateCR(s string) string {
	if !strings.ContainsAny(s, "\r\b") {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for li, line := range lines {
		if !strings.ContainsAny(line, "\r\b") {
			continue
		}
		var cur []rune
		pos := 0
		for _, r := range line {
			switch r {
			case '\r':
				pos = 0
			case '\b':
				if pos > 0 {
					pos--
				}
			default:
				if pos < len(cur) {
					cur[pos] = r
				} else {
					cur = append(cur, r)
				}
				pos++
			}
		}
		lines[li] = string(cur)
	}
	return strings.Join(lines, "\n")
}

// collapseOverwrites is a hook for post-processing tool output; today it
// trims trailing spaces left by overwritten progress lines.
func collapseOverwrites(s string) string {
	if !strings.Contains(s, " \n") {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return strings.Join(lines, "\n")
}
