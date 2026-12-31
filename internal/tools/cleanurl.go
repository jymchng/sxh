package tools

import (
	"fmt"
	"strings"
)

// CleanURL is a URL as a browser's parser reads it: without control
// characters and spaces at its ends, tabs and line breaks inside dropped,
// other control characters percent-encoded.
func CleanURL(s string) string {
	s = strings.TrimFunc(s, func(r rune) bool { return r <= ' ' })
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
		case r < ' ' || r == 0x7f:
			fmt.Fprintf(&b, "%%%02X", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
