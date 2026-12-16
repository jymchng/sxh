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
	dirty   bool // the content may have changed: check every block
	// streamDirty: only the live stream moved since the last refresh;
	// the matches above its block stand (PERF-TUI-05).
	streamDirty bool
	byRow       map[[2]int][]int // (block, line) → match indexes
	// index keeps, per block key, the block's plain text and its matches
	// for the query they were found for, so a refresh re-reads only
	// the blocks whose rendering changed, and a query that grows only
	// re-checks the lines that matched the shorter one.
	index map[string]*searchEntry
}

// searchEntry is one block's searchable text and matches.
type searchEntry struct {
	src   []string // the rendered lines the text is from
	plain []string // the lines without escape sequences
	lower []string // plain, lower-cased (made on the first folded query)
	// asc[li]: 0 not known yet, 1 printable ASCII only, 2 other
	asc  []uint8
	q    string // the query ms are for
	fold bool
	ms   []lineMatch
}

// lineMatch is a match in a block: line li, cells lo to hi.
type lineMatch struct{ li, lo, hi int }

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
// Per block it reuses what the index holds while the block's rendering
// is the same; after a change of the live stream alone it re-reads only
// the stream's block and those below it.
func (m *Model) refreshSearch() {
	s := &m.search
	if !s.dirty && !s.streamDirty {
		return
	}
	full := s.dirty
	s.dirty, s.streamDirty = false, false
	prev := match{i: -1}
	if s.cur < len(s.matches) {
		prev = s.matches[s.cur]
	}
	q := s.query
	if q == "" || m.s == nil || m.w <= 0 {
		s.matches, s.byRow, s.index = s.matches[:0], nil, nil
		return
	}
	defer m.beginMemo()()
	from := 0
	if !full {
		from = len(m.blocks)
		if t := m.s.ActiveTurn(); t != nil {
			if i, ok := m.index["stream:"+t.ID]; ok {
				from = i
			}
		}
		k := 0
		for k < len(s.matches) && s.matches[k].i < from {
			k++
		}
		s.matches = s.matches[:k]
	} else {
		s.matches = s.matches[:0]
	}
	if s.index == nil {
		s.index = map[string]*searchEntry{}
	}
	fold := !hasUpper(q)
	if fold {
		q = strings.ToLower(q)
	}
	for i := from; i < len(m.blocks); i++ {
		ms := m.blockMatches(i, q, fold)
		if len(ms) == 0 {
			continue
		}
		gap := m.gapBefore(i)
		for _, lm := range ms {
			s.matches = append(s.matches, match{i: i, off: gap + lm.li, lo: lm.lo, hi: lm.hi})
		}
	}
	if full && len(s.index) > 2*len(m.blocks)+16 {
		for k := range s.index {
			if _, ok := m.index[k]; !ok {
				delete(s.index, k)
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

// blockMatches returns block i's matches of q (lower-cased when fold),
// from the index when the block's rendering did not change.
func (m *Model) blockMatches(i int, q string, fold bool) []lineMatch {
	b := &m.blocks[i]
	ls := m.lines(i)
	e := m.search.index[b.key]
	if e == nil || b.kind == blockStream || !sameLines(e.src, ls) {
		// The live stream's lines are rebuilt in place: never trusted.
		e = &searchEntry{src: ls, plain: make([]string, len(ls))}
		for li, l := range ls {
			e.plain[li] = ansi.Strip(l)
		}
		m.search.index[b.key] = e
	} else if e.q == q && e.fold == fold {
		return e.ms
	}
	if fold && e.lower == nil {
		e.lower = make([]string, len(e.plain))
		for li, p := range e.plain {
			e.lower[li] = strings.ToLower(p)
		}
	}
	// A query that grows can only match where the shorter one did
	// (a case-sensitive match is also a folded one).
	refine := e.q != "" && strings.Contains(q, e.q) && (e.fold || !fold) && e.ms != nil
	var lines []int
	if refine {
		for k, lm := range e.ms {
			if k == 0 || lm.li != e.ms[k-1].li {
				lines = append(lines, lm.li)
			}
		}
	}
	ms := []lineMatch{} // non-nil: "searched, none" can refine too
	scan := func(li int) {
		plain := e.plain[li]
		hay := plain
		if fold {
			hay = e.lower[li]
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
			if e.ascii(li) {
				// One cell per byte: no need to measure the prefix.
				ms = append(ms, lineMatch{li: li, lo: a, hi: b})
			} else {
				ms = append(ms, lineMatch{li: li, lo: term.Width(plain[:a]), hi: term.Width(plain[:b])})
			}
			from = from + k + max(len(q), 1)
		}
	}
	if refine {
		for _, li := range lines {
			scan(li)
		}
	} else {
		for li := range e.plain {
			scan(li)
		}
	}
	e.q, e.fold, e.ms = q, fold, ms
	return ms
}

// ascii reports whether plain line li is printable ASCII only (its
// width in cells is its length in bytes).
func (e *searchEntry) ascii(li int) bool {
	if e.asc == nil {
		e.asc = make([]uint8, len(e.plain))
	}
	if e.asc[li] == 0 {
		e.asc[li] = 1
		for i := 0; i < len(e.plain[li]); i++ {
			if c := e.plain[li][i]; c < 0x20 || c >= 0x7f {
				e.asc[li] = 2
				break
			}
		}
	}
	return e.asc[li] == 1
}

// sameLines reports whether two renders are the same cached slice.
func sameLines(a, b []string) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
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
