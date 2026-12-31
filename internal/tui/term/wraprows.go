package term

import (
	"strings"
	"unicode"
)

// WrapRows wraps text into rows of at most cols cells as Claude Code does
// (wrap-ansi's hard wrap without trimming): at spaces, never at hyphens;
// a word longer than a row inside it, from where it stands unless
// starting on the next row saves one. A space that finds its row full
// goes to the next row, where it takes a cell but is not in the range
// returned; spaces at the text's own ends stay.
func WrapRows(rs []rune, cols int) [][2]int {
	cols = max(cols, 1)
	var rows [][2]int
	for from := 0; ; {
		end := from
		for end < len(rs) && rs[end] != '\n' {
			end++
		}
		start, width, first := from, 0, true
		flush := func(at int) {
			a, b := start, at
			if !first && a < b && rs[a] == ' ' {
				a++
			}
			rows = append(rows, [2]int{a, b})
			start, width, first = at, 0, false
		}
		for at := from; at < end; {
			if rs[at] == ' ' {
				if width >= cols {
					flush(at)
				}
				width++
				at++
				continue
			}
			to, w := at, 0
			for to < end && rs[to] != ' ' {
				w += Width(string(rs[to]))
				to++
			}
			switch {
			case w > cols:
				if width > 0 && (w-1)/cols < 1+max(w-(cols-width)-1, 0)/cols {
					flush(at)
				}
				for ; at < to; at++ {
					cw := Width(string(rs[at]))
					if width > 0 && width+cw > cols {
						flush(at)
					}
					width += cw
				}
			case width > 0 && width+w > cols:
				flush(at)
				width = w
			default:
				width += w
			}
			at = to
		}
		flush(end)
		if end == len(rs) {
			return rows
		}
		from = end + 1
	}
}

// WrapText wraps plain text (no styling) with WrapRows. Text with wide or
// combining characters goes to Wrap, which keeps their clusters whole.
func WrapText(s string, w int) []string {
	rs := []rune(s)
	for _, r := range rs {
		if r >= 0x1100 || unicode.In(r, unicode.Mn, unicode.Me) {
			if r < 0x2000 || r > 0x2bff || Width(string(r)) != 1 {
				return Wrap(s, w)
			}
		}
	}
	var out []string
	for _, r := range WrapRows(rs, w) {
		out = append(out, strings.TrimRight(string(rs[r[0]:r[1]]), " "))
	}
	return out
}
