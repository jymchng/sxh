package term

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Width is the display width of s in terminal cells. It is grapheme-aware
// and ignores ANSI escape sequences. Every layout computation in sxh
// uses this one function so layout and renderer agree (design §3.4).
func Width(s string) int { return ansi.StringWidth(s) }

// Truncate cuts s to at most w cells, ending in "…" when it was cut. ANSI
// styling is preserved; grapheme clusters are never split.
func Truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if Width(s) <= w {
		return s
	}
	return ansi.Truncate(s, w, "…")
}

// TruncateWith is Truncate with a custom tail (for example "..." in the
// ASCII glyph set).
func TruncateWith(s string, w int, tail string) string {
	if w <= 0 {
		return ""
	}
	if Width(s) <= w {
		return s
	}
	if Width(tail) > w {
		return ansi.Truncate(s, w, "")
	}
	return ansi.Truncate(s, w, tail)
}

// Wrap word-wraps s to lines of at most w cells. It breaks at spaces and
// hyphens, hard-breaks words longer than the line, never splits grapheme
// clusters and keeps ANSI styling. Hard newlines are kept.
func Wrap(s string, w int) []string {
	if w <= 0 {
		w = 1
	}
	if s == "" {
		return []string{""}
	}
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		wrapped := strings.Split(ansi.Wrap(para, w, ""), "\n")
		// ansi.Wrap can break between an ASCII base and the combining
		// marks after it ("e" | U+0301); move the marks back so the
		// cluster stays whole (they are zero-width, so widths hold).
		for i, l := range wrapped {
			if n := leadingMarks(l); i > 0 && n > 0 {
				lines[len(lines)-1] += l[:n]
				if l = l[n:]; l == "" {
					continue
				}
			}
			lines = append(lines, l)
		}
	}
	for i, l := range lines {
		// ansi.Wrap keeps trailing spaces at soft breaks; trim them.
		lines[i] = strings.TrimRight(l, " ")
		if Width(lines[i]) > w { // defensive: hard-cut anything still too wide
			lines[i] = ansi.Truncate(lines[i], w, "")
		}
	}
	return lines
}

// WrapWords is Wrap breaking at spaces only, as Claude Code's wrap-ansi
// does: a hyphenated word ("/home/sxh-user1", a session id) moves to the
// next line whole instead of breaking after a hyphen.
func WrapWords(s string, w int) []string {
	const keep = "\u2011" // non-breaking hyphen, one cell like "-"
	if !strings.Contains(s, "-") || strings.Contains(s, keep) {
		return Wrap(s, w)
	}
	lines := Wrap(strings.ReplaceAll(s, "-", keep), w)
	for i, l := range lines {
		lines[i] = strings.ReplaceAll(l, keep, "-")
	}
	return lines
}

// leadingMarks returns the byte length of the zero-width combining marks
// and variation selectors at the start of s.
func leadingMarks(s string) int {
	n := 0
	for n < len(s) {
		r, size := utf8.DecodeRuneInString(s[n:])
		if !unicode.In(r, unicode.Mn, unicode.Me) && !(r >= 0xfe00 && r <= 0xfe0f) {
			break
		}
		n += size
	}
	return n
}

// WrapIndent wraps s into lines of at most w cells where the first line is
// prefixed by first and continuation lines by cont. The prefixes count
// towards the width.
func WrapIndent(s string, w int, first, cont string) []string {
	fw, cw := Width(first), Width(cont)
	avail := w - fw
	if cw > fw {
		avail = w - cw
	}
	if avail < 1 {
		avail = 1
	}
	var out []string
	for pi, para := range strings.Split(s, "\n") {
		for li, l := range Wrap(para, avail) {
			if pi == 0 && li == 0 {
				out = append(out, first+l)
			} else {
				out = append(out, cont+l)
			}
		}
	}
	return out
}

// PadRight pads s with spaces to exactly w cells (truncating when wider).
func PadRight(s string, w int) string {
	sw := Width(s)
	if sw > w {
		return Truncate(s, w)
	}
	return s + strings.Repeat(" ", w-sw)
}

// PadLeft right-aligns s in w cells.
func PadLeft(s string, w int) string {
	sw := Width(s)
	if sw >= w {
		return s
	}
	return strings.Repeat(" ", w-sw) + s
}

// HomeRel replaces a leading home directory with "~".
func HomeRel(p, home string) string {
	if home == "" || p == "" {
		return p
	}
	home = strings.TrimRight(home, "/")
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}

// ElidePath shortens a path to w cells by dropping whole middle segments
// (keeping a leading "~" or "/" root and the last segment): "~/…/sandbox".
// If the last segment alone does not fit it is truncated with "…".
func ElidePath(p string, w int) string {
	if Width(p) <= w {
		return p
	}
	if w <= 0 {
		return ""
	}
	clean := filepath.ToSlash(p)
	parts := strings.Split(clean, "/")
	last := parts[len(parts)-1]
	head := ""
	switch {
	case strings.HasPrefix(clean, "~/"):
		head = "~/"
		parts = parts[1:]
	case strings.HasPrefix(clean, "/"):
		head = "/"
		parts = parts[1:]
	}
	// Drop middle segments from the front until it fits.
	for k := 1; k < len(parts); k++ {
		cand := head + "…/" + strings.Join(parts[k:], "/")
		if Width(cand) <= w {
			return cand
		}
	}
	cand := head + "…/" + last
	if Width(cand) <= w {
		return cand
	}
	return Truncate(last, w)
}

// Lines splits s on newlines (an empty string is one empty line).
func Lines(s string) []string { return strings.Split(s, "\n") }

// StripANSI removes escape sequences (for plain-text projections).
func StripANSI(s string) string { return ansi.Strip(s) }

// WrapHard wraps plain text as Claude Code's wrap-ansi with hard set:
// at spaces, and a word longer than the line is cut to fill lines. Such
// a word starts on the current line when that takes no more lines than
// starting on the next ("Code v2" / ".1.341"), else on the next.
func WrapHard(text string, w int) []string {
	if w < 1 {
		return []string{text}
	}
	var out []string
	line := ""
	fill := func(rest []rune) {
		for _, r := range rest {
			if Width(line+string(r)) > w {
				out = append(out, line)
				line = ""
			}
			line += string(r)
		}
	}
	for _, word := range strings.Fields(text) {
		n := Width(word)
		switch {
		case line == "" && n <= w:
			line = word
		case line == "":
			fill([]rune(word))
		case n <= w && Width(line)+1+n <= w:
			line += " " + word
		case n <= w:
			out = append(out, line)
			line = word
		default:
			remaining := w - Width(line) - 1
			if 1+(n-remaining-1)/w > (n-1)/w || remaining < 1 {
				out = append(out, line)
				line = ""
			} else {
				line += " "
			}
			fill([]rune(word))
		}
	}
	return append(out, line)
}
