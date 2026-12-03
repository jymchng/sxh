package transcript

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// Transcript search (design §1.4.4, TERM-08): `/` in transcript mode.
// Matching is case-insensitive unless the query has an upper-case letter,
// runs over the sanitised plain text of every block as currently rendered
// (transcript mode renders everything expanded, so collapsed content is
// searched too), and highlights every match, the current one brighter.

type match struct {
	i, off  int // block and slot line
	lo, hi  int // cells
	current bool
}

type searchState struct {
	query   string
	matches []match
	cur     int
	dirty   bool
	byRow   map[[2]int][]int // (block, line) → match indexes
}

// Search sets the query (empty clears it) and moves to the first match at
// or after the top of the view. It returns the number of matches.
func (m *Model) Search(q string) int {
	m.search.query = q
	m.search.dirty = true
	m.search.cur = 0
	m.refreshSearch()
	if len(m.search.matches) == 0 {
		return 0
	}
	top := m.viewTop()
	for i, mt := range m.search.matches {
		if !(pos{mt.i, mt.off}).before(top) {
			m.search.cur = i
			break
		}
	}
	m.showMatch()
	return len(m.search.matches)
}

// Matches returns the current match number (1-based, 0 when none) and
// the total, for the footer counter `3/17`.
func (m *Model) Matches() (cur, total int) {
	m.refreshSearch()
	if len(m.search.matches) == 0 {
		return 0, 0
	}
	return m.search.cur + 1, len(m.search.matches)
}

// Query is the active search query.
func (m *Model) Query() string { return m.search.query }

// NextMatch moves to the next match (wrapping), n.
func (m *Model) NextMatch() bool { return m.stepMatch(1) }

// PrevMatch moves to the previous match (wrapping), N.
func (m *Model) PrevMatch() bool { return m.stepMatch(-1) }

func (m *Model) stepMatch(d int) bool {
	m.refreshSearch()
	n := len(m.search.matches)
	if n == 0 {
		return false
	}
	m.search.cur = ((m.search.cur+d)%n + n) % n
	m.showMatch()
	return true
}

// showMatch scrolls the current match into view, a third from the top.
func (m *Model) showMatch() {
	mt := m.search.matches[m.search.cur]
	p := pos{mt.i, mt.off}
	if m.h > 3 {
		p = m.move(p, -m.h/3)
	}
	m.jumpTo(p)
}

// refreshSearch recomputes matches after the content or width changed.
func (m *Model) refreshSearch() {
	s := &m.search
	if !s.dirty {
		return
	}
	s.dirty = false
	prev := match{i: -1}
	if s.cur < len(s.matches) {
		prev = s.matches[s.cur]
	}
	s.matches, s.byRow = s.matches[:0], nil
	q := s.query
	if q == "" || m.s == nil || m.w <= 0 {
		return
	}
	fold := !hasUpper(q)
	if fold {
		q = strings.ToLower(q)
	}
	for i := range m.blocks {
		ls := m.lines(i)
		gap := m.gapBefore(i)
		for li, l := range ls {
			plain := ansi.Strip(l)
			hay := plain
			if fold {
				hay = strings.ToLower(plain)
			}
			for from := 0; from <= len(hay); {
				k := strings.Index(hay[from:], q)
				if k < 0 {
					break
				}
				a := from + k
				b := a + len(q)
				if fold && len(hay) != len(plain) {
					// Lower-casing changed byte lengths: map by runes.
					a, b = foldedOffsets(plain, hay, a, b)
				}
				s.matches = append(s.matches, match{i: i, off: gap + li,
					lo: term.Width(plain[:a]), hi: term.Width(plain[:b])})
				from = from + k + max(len(q), 1)
			}
		}
	}
	s.cur = 0
	for k, mt := range s.matches {
		if mt.i == prev.i && mt.off == prev.off && mt.lo == prev.lo {
			s.cur = k
			break
		}
	}
	s.byRow = make(map[[2]int][]int, len(s.matches))
	for k, mt := range s.matches {
		key := [2]int{mt.i, mt.off}
		s.byRow[key] = append(s.byRow[key], k)
	}
}

// matchesAt returns the matches on one slot line.
func (s *searchState) matchesAt(i, off int) []match {
	ks := s.byRow[[2]int{i, off}]
	if len(ks) == 0 {
		return nil
	}
	out := make([]match, len(ks))
	for j, k := range ks {
		out[j] = s.matches[k]
		out[j].current = k == s.cur
	}
	return out
}

func hasUpper(s string) bool {
	for _, r := range s {
		if unicode.IsUpper(r) {
			return true
		}
	}
	return false
}

// foldedOffsets maps byte offsets in the lower-cased text back to the
// original by counting runes.
func foldedOffsets(plain, folded string, a, b int) (int, int) {
	ra, rb := len([]rune(folded[:a])), len([]rune(folded[:b]))
	pr := []rune(plain)
	ra, rb = min(ra, len(pr)), min(rb, len(pr))
	return len(string(pr[:ra])), len(string(pr[:rb]))
}
