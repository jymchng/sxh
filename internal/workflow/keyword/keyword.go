// Package keyword finds Claude Code's "ultracode" workflow keyword in a
// prompt. It has no dependencies, so the TUI can use it too.
package keyword

import "regexp"

var reUltracode = regexp.MustCompile(`(?i)\bultracode\b`)

// Has reports the "ultracode" keyword in a prompt (Claude Code's
// hFn: a whole word, not part of a path, flag or question).
func Has(text string) bool {
	for _, m := range reUltracode.FindAllStringIndex(text, -1) {
		before, after := byte(0), byte(0)
		if m[0] > 0 {
			before = text[m[0]-1]
		}
		if m[1] < len(text) {
			after = text[m[1]]
		}
		if before == '/' || before == '\\' || before == '-' {
			continue
		}
		if after == '/' || after == '\\' || after == '-' || after == '?' {
			continue
		}
		if after == '.' && m[1]+1 < len(text) && isWordByte(text[m[1]+1]) {
			continue
		}
		return true
	}
	return false
}

func isWordByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
