package transcript

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Styled text is built as spans and wrapped on its plain projection, then
// every output line is rendered on its own: each span opens its full style
// and resets at its end, so no style (or hyperlink) leaks across lines and
// nested styles (bold inside a quote, a word inside a diff band) merge
// instead of resetting each other.

// span is a run of text with one style. text holds no escape sequences;
// it may hold "\n" (a hard line break) before wrapping.
type span struct {
	text string
	sp   theme.Spec
	link string    // OSC 8 target ("" = none); already validated
	raw  bool      // text is pre-rendered (may hold SGR): written as is
	hit  NetChoice // a choice of the sandbox's question, for the mouse
	// scope is the syntax class of highlighted code (hlscope.go): a diff
	// row takes its colour from it instead of sp.
	scope hlScope
}

// sline is one output line as spans (no newlines).
type sline []span

func (l sline) plain() string {
	var b strings.Builder
	for _, s := range l {
		b.WriteString(s.text)
	}
	return b.String()
}

func (l sline) width() int { return term.Width(l.plain()) }

// render styles the line; base is merged under every span (span colours
// win, attributes add up).
func (l sline) render(base theme.Spec) string {
	var b strings.Builder
	for i := 0; i < len(l); i++ {
		s := l[i]
		txt := s.text
		// Coalesce neighbours with the same style and link.
		if s.raw {
			b.WriteString(txt)
			continue
		}
		for i+1 < len(l) && !l[i+1].raw && l[i+1].sp == s.sp && l[i+1].link == s.link {
			i++
			txt += l[i].text
		}
		if txt == "" {
			continue
		}
		sp := base.Merge(s.sp)
		if !sp.IsZero() {
			txt = sp.Style().Styled(txt)
		}
		if s.link != "" {
			txt = ansi.SetHyperlink(s.link) + txt + ansi.ResetHyperlink()
		}
		b.WriteString(txt)
	}
	return b.String()
}

// pad appends a plain span so the line is w cells wide.
func (l sline) pad(w int) sline {
	if lw := l.width(); lw < w {
		return append(l[:len(l):len(l)], span{text: strings.Repeat(" ", w-lw)})
	}
	return l
}

// prefixed returns a new line with p in front.
func (l sline) prefixed(p ...span) sline {
	out := make(sline, 0, len(p)+len(l))
	out = append(out, p...)
	return append(out, l...)
}

func plainSpan(s string) span { return span{text: s} }

func tokSpan(th *theme.Theme, t theme.Token, s string) span { return span{text: s, sp: th.Spec(t)} }

func itoa(n int) string { return strconv.Itoa(n) }

// renderLines renders slines with a base style.
func renderLines(ls []sline, base theme.Spec) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.render(base)
	}
	return out
}

// ---- wrapping ----

// wrapSpans word-wraps spans into lines: the first line holds at most w0
// cells, later ones w. "\n" in span text is a hard break. Spaces at soft
// breaks are dropped; a paragraph's leading indentation is kept.
func wrapSpans(spans []span, w0, w int) []sline {
	return cutSpans(spans, func(p string, first bool) [][2]int {
		f := w
		if first {
			f = w0
		}
		return wrapRanges(p, f, w)
	})
}

// wrapSpansFill is wrapSpans with wrapRangesFill's rule for a word longer
// than a line.
func wrapSpansFill(spans []span, w0, w int) []sline {
	return cutSpans(spans, func(p string, first bool) [][2]int {
		f := w
		if first {
			f = w0
		}
		return wrapRangesFill(p, f, w, true)
	})
}

// hardWrapSpans cuts spans into lines of at most w cells at grapheme
// boundaries (code, diffs, tool output): no word breaking, spaces kept.
func hardWrapSpans(spans []span, w int) []sline {
	return cutSpans(spans, func(p string, _ bool) [][2]int { return hardRanges(p, w) })
}

// cutSpans splits the plain projection of spans into paragraphs at "\n",
// asks ranges for each paragraph's line ranges and slices the spans.
func cutSpans(spans []span, ranges func(p string, first bool) [][2]int) []sline {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.text)
	}
	plain := b.String()
	starts := make([]int, len(spans)+1)
	off := 0
	for i, s := range spans {
		starts[i] = off
		off += len(s.text)
	}
	starts[len(spans)] = off

	var out []sline
	pstart := 0
	first := true
	for {
		nl := strings.IndexByte(plain[pstart:], '\n')
		pend := len(plain)
		if nl >= 0 {
			pend = pstart + nl
		}
		for _, r := range ranges(plain[pstart:pend], first) {
			out = append(out, sliceSpans(spans, starts, pstart+r[0], pstart+r[1]))
		}
		first = false
		if nl < 0 {
			break
		}
		pstart = pend + 1
	}
	return out
}

// sliceSpans returns the spans covering plain bytes [a, b).
func sliceSpans(spans []span, starts []int, a, b int) sline {
	var l sline
	for i, s := range spans {
		s0, s1 := starts[i], starts[i+1]
		if s1 <= a || s0 >= b {
			continue
		}
		lo, hi := max(a, s0)-s0, min(b, s1)-s0
		piece := s
		piece.text = s.text[lo:hi]
		if piece.text != "" {
			l = append(l, piece)
		}
	}
	if l == nil {
		l = sline{}
	}
	return l
}

// wrapRanges word-wraps one paragraph (no "\n"): byte ranges of the lines;
// the first line holds w0 cells, the rest w. Lines break at spaces; a word
// longer than a line is hard-broken at grapheme boundaries, and text with
// wide (CJK) characters may break between characters to fill a line. The
// line after an exactly full one holds a cell less (see below).
func wrapRanges(s string, w0, w int) [][2]int { return wrapRangesFill(s, w0, w, false) }

// wrapRangesFill is wrapRanges; with fill, a word longer than a line
// starts in the room left on the current line unless starting on the
// next line saves a line (Claude Code 2.1.358, live: `[Image: source:
// <long path>]` keeps the path's start on the first row; the rule of its
// wrapping for a word that must be cut anyway).
func wrapRangesFill(s string, w0, w int, fill bool) [][2]int {
	w0, w = max(w0, 1), max(w, 1)
	var out [][2]int
	limit := w0
	start, end, cw := 0, 0, 0
	has := false // the current line holds a word
	emit := func(a, b int) {
		out = append(out, [2]int{a, b})
		limit, cw, has = w, 0, false
	}
	pos := 0
	for pos < len(s) {
		spEnd := pos
		for spEnd < len(s) && s[spEnd] == ' ' {
			spEnd++
		}
		wEnd := spEnd
		for wEnd < len(s) && s[wEnd] != ' ' {
			wEnd++
		}
		nsp := spEnd - pos
		word := s[spEnd:wEnd]
		pos = wEnd
		if word == "" { // trailing spaces
			break
		}
		ww := term.Width(word)
		if has && cw+nsp+ww <= limit {
			end, cw = wEnd, cw+nsp+ww
			continue
		}
		ws := spEnd // where the part of the word still to place starts
		switch {
		case has:
			room := limit - cw - nsp
			fits := fill && room > 0 && ww > w && 1+(ww-room-1)/w <= (ww-1)/w
			if room > 0 && (fits || hasWide(word)) {
				if cut := len(ansi.Truncate(word, room, "")); cut > 0 {
					end, ws = spEnd+cut, spEnd+cut
				}
			}
			// A line that is exactly full leaves the next one a cell
			// less (Claude Code 2.1.358, live: after a line of 98 of
			// 98 cells, words of 97 cells stay on one line and words
			// of 98 do not; its wrapping keeps the space of the break
			// at the start of the next line and counts it).
			full := cw >= limit && ws == spEnd
			emit(start, end)
			if full && w > 2 {
				limit = w - 1
			}
			start = ws
		case len(out) == 0 && nsp > 0 && nsp < limit:
			cw = nsp // leading indentation of the paragraph's first line
		default:
			start = ws
		}
		rest := s[ws:wEnd]
		for rest != "" {
			cut, _, all := fitPrefix(rest, limit-cw)
			if all {
				break
			}
			if cut == 0 {
				if cw > 0 { // only indentation on the line: break before the word
					emit(start, ws)
					start = ws
					continue
				}
				cut = firstCluster(rest)
			}
			emit(start, ws+cut)
			ws += cut
			rest = rest[cut:]
			start = ws
		}
		if rest != "" {
			end = wEnd
			cw += term.Width(rest)
			has = true
		}
	}
	if has {
		emit(start, end)
	}
	if len(out) == 0 {
		out = append(out, [2]int{0, 0})
	}
	return out
}

// hasWide reports a double-width character (CJK text breaks anywhere).
func hasWide(s string) bool {
	for _, r := range s {
		if r >= 0x1100 && ansi.StringWidth(string(r)) == 2 {
			return true
		}
	}
	return false
}

// hardRanges cuts s into ranges of at most w cells.
func hardRanges(s string, w int) [][2]int {
	w = max(w, 1)
	if s == "" {
		return [][2]int{{0, 0}}
	}
	var out [][2]int
	pos := 0
	for pos < len(s) {
		rest := s[pos:]
		cut, _, all := fitPrefix(rest, w)
		if all {
			out = append(out, [2]int{pos, len(s)})
			break
		}
		if cut == 0 {
			cut = firstCluster(rest)
		}
		out = append(out, [2]int{pos, pos + cut})
		pos += cut
	}
	return out
}

// fitPrefix returns the byte length and width of the longest prefix of s
// (sanitised text: no escape sequences) that fits in w cells, and whether
// that is all of s. It stops at the first cluster that does not fit, so
// cutting a 1 MB line into rows costs O(row), not O(line) per row (both
// term.Width and ansi.Truncate scan the whole string).
func fitPrefix(s string, w int) (n, cells int, all bool) {
	for n < len(s) {
		cw, size := 1, 1
		switch {
		case s[n] == 0x1b:
			// An escape sequence (styled text from an item override) has
			// no width, as in ansi.StringWidth: skip all of it, not just
			// the ESC byte.
			cw, size = 0, escapeLen(s[n:])
		case s[n] < 0x20 || s[n] == 0x7f:
			cw = 0 // as ansi.StringWidth counts C0 controls (a tab)
		case s[n] >= 0x80 || (n+1 < len(s) && s[n+1] >= 0x80):
			// Non-ASCII, or ASCII followed by a combining mark: measure
			// the whole grapheme cluster.
			cl, width := ansi.FirstGraphemeCluster(s[n:], ansi.GraphemeWidth)
			cw, size = width, max(len(cl), 1)
		}
		if cells+cw > w {
			return n, cells, false
		}
		cells += cw
		n += size
	}
	return n, cells, true
}

// escapeLen is the byte length of the escape sequence at the start of s
// (which begins with ESC): CSI up to its final byte; OSC, DCS, SOS, PM and
// APC up to BEL or ST; any other ESC with the byte after it.
func escapeLen(s string) int {
	if len(s) < 2 {
		return len(s)
	}
	switch s[1] {
	case '[':
		for i := 2; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] <= 0x7e {
				return i + 1
			}
		}
		return len(s)
	case ']', 'P', 'X', '^', '_':
		for i := 2; i < len(s); i++ {
			if s[i] == 0x07 {
				return i + 1
			}
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
		}
		return len(s)
	}
	return 2
}

// firstCluster is the byte length of the first grapheme cluster of s (used
// only when a single cluster is wider than the line).
func firstCluster(s string) int {
	if c := ansi.Truncate(s, 2, ""); c != "" {
		return len(c)
	}
	_, n := utf8.DecodeRuneInString(s)
	return max(n, 1)
}

// truncSpans cuts a line to w cells, ending in tail when cut.
func truncSpans(l sline, w int, tail string) sline {
	// Only the first w+1 cells are measured: a 1 MB line costs as much
	// as a short one (sline.width would scan all of it).
	fits, used := true, 0
	for _, s := range l {
		_, n, all := fitPrefix(s.text, w-used)
		used += n
		if !all {
			fits = false
			break
		}
	}
	if fits {
		return l
	}
	tw := term.Width(tail)
	room := w - tw
	if room < 0 {
		room, tail = w, ""
	}
	var out sline
	used = 0
	for _, s := range l {
		n, cells, all := fitPrefix(s.text, room-used)
		if all {
			out = append(out, s)
			used += cells
			continue
		}
		if n > 0 {
			p := s
			p.text = s.text[:n]
			out = append(out, p)
		}
		break
	}
	if tail != "" {
		out = append(out, span{text: tail})
	}
	return out
}
