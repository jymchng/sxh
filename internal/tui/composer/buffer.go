package composer

import (
	"regexp"
	"strconv"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// The draft is a []rune with a cursor expressed as a rune index. Every
// cursor movement and deletion steps by grapheme cluster (an emoji with a
// skin tone, a flag or a combining sequence is one step), so the caret
// never lands inside a cluster.

// graphemeBounds returns the rune indices of every grapheme boundary in rs,
// including 0 and len(rs).
func graphemeBounds(rs []rune) []int {
	out := make([]int, 0, len(rs)+1)
	out = append(out, 0)
	if len(rs) == 0 {
		return out
	}
	s := string(rs)
	state, pos := -1, 0
	for s != "" {
		var cluster string
		cluster, s, _, state = uniseg.FirstGraphemeClusterInString(s, state)
		pos += utf8.RuneCountInString(cluster)
		out = append(out, pos)
	}
	if out[len(out)-1] != len(rs) { // defensive
		out = append(out, len(rs))
	}
	return out
}

// prevBound returns the grapheme boundary strictly before i (0 at start).
func prevBound(bounds []int, i int) int {
	for k := len(bounds) - 1; k >= 0; k-- {
		if bounds[k] < i {
			return bounds[k]
		}
	}
	return 0
}

// nextBound returns the grapheme boundary strictly after i (len at end).
func nextBound(bounds []int, i int) int {
	for _, b := range bounds {
		if b > i {
			return b
		}
	}
	return bounds[len(bounds)-1]
}

// snapBound returns the nearest boundary at or before i.
func snapBound(bounds []int, i int) int {
	best := 0
	for _, b := range bounds {
		if b <= i {
			best = b
		}
	}
	return best
}

// isWordRune classifies a rune for word motions: letters, digits, marks,
// underscore, CJK ideographs and symbols such as emoji are word runes;
// whitespace and ASCII punctuation separate words.
func isWordRune(r rune) bool {
	switch {
	case r == '_':
		return true
	case unicode.IsSpace(r):
		return false
	case r < 0x80:
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	case unicode.IsPunct(r):
		return false
	}
	return true
}

// lineStart returns the index of the first rune of the line containing i.
func lineStart(rs []rune, i int) int {
	for i > 0 && rs[i-1] != '\n' {
		i--
	}
	return i
}

// lineEnd returns the index of the '\n' ending the line containing i (or len).
func lineEnd(rs []rune, i int) int {
	for i < len(rs) && rs[i] != '\n' {
		i++
	}
	return i
}

// placeholderRE matches a collapsed paste token.
var placeholderRE = regexp.MustCompile(`\[Pasted text #(\d+) \+(\d+) lines?\]`)

// span is a half-open rune range [start, end).
type span struct{ start, end, n int }

// placeholderSpans finds the paste placeholders in rs whose number is
// known (text that merely looks like a placeholder is ordinary text).
func placeholderSpans(rs []rune, known map[int]string) []span {
	if len(known) == 0 {
		return nil
	}
	s := string(rs)
	locs := placeholderRE.FindAllStringSubmatchIndex(s, -1)
	if len(locs) == 0 {
		return nil
	}
	// Byte offset → rune index.
	byteToRune := make(map[int]int, len(rs)+1)
	b := 0
	for i, r := range rs {
		byteToRune[b] = i
		b += len(string(r))
	}
	byteToRune[b] = len(rs)
	var out []span
	for _, l := range locs {
		n, err := strconv.Atoi(s[l[2]:l[3]])
		if err != nil {
			continue
		}
		if _, ok := known[n]; !ok {
			continue
		}
		out = append(out, span{start: byteToRune[l[0]], end: byteToRune[l[1]], n: n})
	}
	return out
}

// displayCol is the display width of rs[from:to].
func displayCol(rs []rune, from, to int) int {
	if to <= from {
		return 0
	}
	return term.Width(string(rs[from:to]))
}

// indexAtCol returns the rune index in [from, to) whose display column is
// the largest not exceeding col, stepping by grapheme.
func indexAtCol(rs []rune, from, to, col int) int {
	seg := rs[from:to]
	bounds := graphemeBounds(seg)
	best := 0
	for _, b := range bounds {
		if term.Width(string(seg[:b])) <= col {
			best = b
		} else {
			break
		}
	}
	return from + best
}
