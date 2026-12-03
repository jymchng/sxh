package transcript

import (
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// SelectWord selects the word under p (double click, TERM-06).
func (m *Model) SelectWord(p Point) {
	i, ok := m.index[p.Key]
	if !ok || p.Line >= m.slot(i) {
		return
	}
	plain := ansi.Strip(m.slotLine(i, p.Line))
	var runes []rune
	var starts []int // cell start of each rune
	col := 0
	for _, r := range plain {
		starts = append(starts, col)
		runes = append(runes, r)
		col += term.Width(string(r))
	}
	k := -1
	for j := range runes {
		if starts[j] <= p.Col {
			k = j
		}
	}
	if k < 0 || !wordRune(runes[k]) {
		return
	}
	a, b := k, k
	for a > 0 && wordRune(runes[a-1]) {
		a--
	}
	for b < len(runes)-1 && wordRune(runes[b+1]) {
		b++
	}
	end := col
	if b+1 < len(starts) {
		end = starts[b+1]
	}
	m.SetSelection(Point{Key: p.Key, Line: p.Line, Col: starts[a]}, Point{Key: p.Key, Line: p.Line, Col: end})
}

// SelectLine selects the whole row under p (triple click).
func (m *Model) SelectLine(p Point) {
	i, ok := m.index[p.Key]
	if !ok || p.Line >= m.slot(i) {
		return
	}
	w := term.Width(ansi.Strip(m.slotLine(i, p.Line)))
	m.SetSelection(Point{Key: p.Key, Line: p.Line}, Point{Key: p.Key, Line: p.Line, Col: w})
}

func wordRune(r rune) bool {
	return r == '_' || r == '-' || r == '.' || r == '/' || unicode.IsLetter(r) || unicode.IsDigit(r)
}
