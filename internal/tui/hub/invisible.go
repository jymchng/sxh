package hub

// Invisible characters spelled out, as Claude Code does in the detailed
// view of team mail (the 2.1.337 bundle's `db` with a range list, `rOi`
// and `Q3`): a character that draws nothing (a control, a zero-width or
// bidi mark, a variation selector, a tag character) becomes `\u{HEX}`,
// unless the text around it gives it a job: a joiner inside an emoji or
// between letters of a script that shapes with it, a variation selector
// after an emoji, a direction mark on a right-to-left line.

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// invisibleRanges is Claude Code's QUi; C0 and C1 controls (but tab and
// newline) and the line and paragraph separators count too.
var invisibleRanges = [][2]rune{
	{173, 173}, {847, 847}, {1564, 1564}, {4447, 4448}, {6068, 6069}, {6155, 6159}, {8203, 8207}, {8234, 8238},
	{8288, 8303}, {12644, 12644}, {65024, 65039}, {65279, 65279}, {65440, 65440}, {65520, 65531}, {69759, 69759},
	{78896, 78911}, {94180, 94180}, {113824, 113827}, {119155, 119162}, {917504, 921599},
}

func isInvisible(r rune) bool {
	if r < 160 {
		return r < 32 && r != 9 && r != 10 || r >= 127
	}
	if r == 0x2028 || r == 0x2029 {
		return true
	}
	for _, p := range invisibleRanges {
		if r >= p[0] && r <= p[1] {
			return true
		}
	}
	return false
}

// isLineBreak is Claude Code's Qn.
func isLineBreak(r rune) bool {
	return r >= 10 && r <= 13 || r == 133 || r == 0x2028 || r == 0x2029
}

// scriptSet tells the letters of some scripts and the marks that go
// with them. Claude Code reads the marks from Script_Extensions; Go has
// no such table, so a mark of the Inherited script goes with any set.
type scriptSet struct{ base, mark func(rune) bool }

func scripts(names ...string) scriptSet {
	var tabs []*unicode.RangeTable
	for _, n := range names {
		if t := unicode.Scripts[n]; t != nil {
			tabs = append(tabs, t)
		}
	}
	base := func(r rune) bool { return unicode.In(r, tabs...) }
	return scriptSet{base, func(r rune) bool { return base(r) || unicode.Is(unicode.Inherited, r) }}
}

func sameSet(f func(rune) bool) scriptSet { return scriptSet{f, f} }

var (
	indic = []string{"Devanagari", "Bengali", "Gurmukhi", "Gujarati", "Oriya", "Tamil", "Telugu", "Kannada", "Malayalam", "Sinhala", "Myanmar", "Khmer", "Tibetan"}
	// Claude Code's Ha, Vd, zd: the scripts a ZWNJ, a ZWJ shapes, and
	// those a ZWJ may precede.
	zwnjScripts  = scripts(append([]string{"Arabic", "Syriac", "Nko", "Mongolian"}, indic...)...)
	zwjScripts   = scripts(append(append([]string{}, indic...), "Arabic", "Syriac", "Tifinagh")...)
	zwjBefore    = scripts("Arabic", "Syriac", "Mongolian", "Nko")
	rtlScripts   = scripts("Arabic", "Hebrew", "Syriac", "Thaana", "Nko", "Samaritan", "Mandaic", "Adlam", "Hanifi_Rohingya", "Yezidi").base
	almScripts   = scripts("Arabic", "Syriac", "Thaana", "Hanifi_Rohingya").base
	seaScripts   = scripts("Khmer", "Thai", "Lao", "Myanmar").base
	mongolian    = sameSet(scripts("Mongolian").base)
	khmer        = sameSet(scripts("Khmer").base)
	hieroglyphs  = sameSet(scripts("Egyptian_Hieroglyphs").base)
	duployan     = sameSet(scripts("Duployan").base)
	brahmi       = scripts("Brahmi").base
	vs1Scripts   = scripts("Myanmar", "Phags_Pa", "Manichaean").base
	isMark       = unicode.IsMark
	isLetter     = unicode.IsLetter
	isDigit      = func(r rune) bool { return unicode.Is(unicode.Nd, r) }
	isWhiteSpace = func(r rune) bool { return unicode.Is(unicode.White_Space, r) }
	isASCIIDigit = func(r rune) bool { return r >= '0' && r <= '9' }
)

// pictographic is Unicode's Extended_Pictographic (emoji-data 15).
var pictographic = &unicode.RangeTable{
	R16: []unicode.Range16{
		{0xA9, 0xA9, 1}, {0xAE, 0xAE, 1}, {0x203C, 0x203C, 1}, {0x2049, 0x2049, 1}, {0x2122, 0x2122, 1}, {0x2139, 0x2139, 1},
		{0x2194, 0x2199, 1}, {0x21A9, 0x21AA, 1}, {0x231A, 0x231B, 1}, {0x2328, 0x2328, 1}, {0x2388, 0x2388, 1}, {0x23CF, 0x23CF, 1},
		{0x23E9, 0x23F3, 1}, {0x23F8, 0x23FA, 1}, {0x24C2, 0x24C2, 1}, {0x25AA, 0x25AB, 1}, {0x25B6, 0x25B6, 1}, {0x25C0, 0x25C0, 1},
		{0x25FB, 0x25FE, 1}, {0x2600, 0x2605, 1}, {0x2607, 0x2612, 1}, {0x2614, 0x2685, 1}, {0x2690, 0x2705, 1}, {0x2708, 0x2712, 1},
		{0x2714, 0x2714, 1}, {0x2716, 0x2716, 1}, {0x271D, 0x271D, 1}, {0x2721, 0x2721, 1}, {0x2728, 0x2728, 1}, {0x2733, 0x2734, 1},
		{0x2744, 0x2744, 1}, {0x2747, 0x2747, 1}, {0x274C, 0x274C, 1}, {0x274E, 0x274E, 1}, {0x2753, 0x2755, 1}, {0x2757, 0x2757, 1},
		{0x2763, 0x2767, 1}, {0x2795, 0x2797, 1}, {0x27A1, 0x27A1, 1}, {0x27B0, 0x27B0, 1}, {0x27BF, 0x27BF, 1}, {0x2934, 0x2935, 1},
		{0x2B05, 0x2B07, 1}, {0x2B1B, 0x2B1C, 1}, {0x2B50, 0x2B50, 1}, {0x2B55, 0x2B55, 1}, {0x3030, 0x3030, 1}, {0x303D, 0x303D, 1},
		{0x3297, 0x3297, 1}, {0x3299, 0x3299, 1},
	},
	R32: []unicode.Range32{
		{0x1F000, 0x1F0FF, 1}, {0x1F10D, 0x1F10F, 1}, {0x1F12F, 0x1F12F, 1}, {0x1F16C, 0x1F171, 1}, {0x1F17E, 0x1F17F, 1},
		{0x1F18E, 0x1F18E, 1}, {0x1F191, 0x1F19A, 1}, {0x1F1AD, 0x1F1E5, 1}, {0x1F201, 0x1F20F, 1}, {0x1F21A, 0x1F21A, 1},
		{0x1F22F, 0x1F22F, 1}, {0x1F232, 0x1F23A, 1}, {0x1F23C, 0x1F23F, 1}, {0x1F249, 0x1F3FA, 1}, {0x1F400, 0x1F53D, 1},
		{0x1F546, 0x1F64F, 1}, {0x1F680, 0x1F6FF, 1}, {0x1F774, 0x1F77F, 1}, {0x1F7D5, 0x1F7FF, 1}, {0x1F80C, 0x1F80F, 1},
		{0x1F848, 0x1F84F, 1}, {0x1F85A, 0x1F85F, 1}, {0x1F888, 0x1F88F, 1}, {0x1F8AE, 0x1F8FF, 1}, {0x1F90C, 0x1F93A, 1},
		{0x1F93C, 0x1F945, 1}, {0x1F947, 0x1FAFF, 1}, {0x1FC00, 0x1FFFD, 1},
	},
	LatinOffset: 2,
}

func isPictographic(r rune) bool { return unicode.Is(pictographic, r) }

// isEmoji is \p{Emoji} or Extended_Pictographic above U+00A8: the
// pictographs, the regional indicators and the skin tones.
func isEmoji(r rune) bool {
	return isPictographic(r) || r >= 0x1F1E6 && r <= 0x1F1FF || isSkinTone(r)
}

func isSkinTone(r rune) bool { return r >= 0x1F3FB && r <= 0x1F3FF }

// shownRing is the last characters kept, newest first by at(0).
type shownRing struct {
	ring       [16]rune
	next, size int
	lastHidden bool // the newest one is an invisible character that was kept
}

func (l *shownRing) push(r rune, hidden bool) {
	l.ring[l.next] = r
	l.next = (l.next + 1) % len(l.ring)
	if l.size < len(l.ring) {
		l.size++
	}
	l.lastHidden = hidden
}

func (l *shownRing) at(n int) (rune, bool) {
	if n >= l.size {
		return 0, false
	}
	return l.ring[(l.next-1-n+2*len(l.ring))%len(l.ring)], true
}

// lastIs: the newest character is a visible one that f accepts.
func (l *shownRing) lastIs(f func(rune) bool) bool {
	r, ok := l.at(0)
	return ok && !l.lastHidden && f(r)
}

// after: the newest character that is no mark is of the set (a letter of
// it, or with any any character of it), the marks between being its.
func (l *shownRing) after(s scriptSet, any bool) bool {
	if l.lastHidden {
		return false
	}
	for i := 0; i < l.size; i++ {
		r, _ := l.at(i)
		if isMark(r) {
			if !s.mark(r) {
				return false
			}
			continue
		}
		return s.base(r) && (any || isLetter(r))
	}
	return false
}

// sameRun is Claude Code's Qd: the character after a direction mark
// continues the run before it (letters of one direction, or digits), so
// the mark changes nothing that shows.
func (l *shownRing) sameRun(next rune, hasNext bool) bool {
	letter := hasNext && isLetter(next)
	if !letter && !(hasNext && isDigit(next)) {
		return false
	}
	rtl := func(r rune) bool { return r == 0x640 || rtlScripts(r) }
	for i := 0; i < l.size; i++ {
		r, _ := l.at(i)
		if isInvisible(r) {
			return true
		}
		if isMark(r) {
			continue
		}
		if letter {
			return isLetter(r) && rtl(r) == rtl(next)
		}
		return isDigit(r)
	}
	return l.size >= len(l.ring)
}

// lineHas reports a letter that f accepts on the line from i, in the
// blocks of right-to-left scripts.
func lineHas(f func(rune) bool, s string, i int) bool {
	for _, r := range s[i:] {
		if isLineBreak(r) {
			return false
		}
		if (r >= 1424 && r <= 2303 || r >= 64285 && r <= 65023 || r >= 65136 && r <= 65279 || r >= 67584 && r <= 69631 || r >= 124928 && r <= 126975) && isLetter(r) && f(r) {
			return true
		}
	}
	return false
}

// spellInvisible returns s with its invisible characters spelled
// `\u{HEX}` and their number. A CR before a newline stays.
func spellInvisible(s string) (string, int) {
	plainText := true
	for i := 0; i < len(s); i++ {
		if c := s[i]; c != '\t' && c != '\n' && (c < 0x20 || c > 0x7e) {
			plainText = false
			break
		}
	}
	if plainText {
		return s, 0
	}
	var b strings.Builder
	var l shownRing
	n, lineStart := 0, 0
	var rtlLine, almLine *bool
	lazy := func(p **bool, f func(rune) bool) bool {
		if *p == nil {
			v := lineHas(f, s, lineStart)
			*p = &v
		}
		return **p
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		end := i + size
		if !isInvisible(r) {
			switch {
			case r == '\n':
				lineStart, rtlLine, almLine = end, nil, nil
			case r == 0x1F3F4:
				// A flag of England, Scotland or Wales: its tag
				// characters belong to it.
				if tags := flagTags(s[end:]); tags > 0 {
					b.WriteString(s[i : end+tags])
					l.push(r, false)
					for _, t := range s[end : end+tags] {
						l.push(t, true)
					}
					i = end + tags
					continue
				}
			}
			b.WriteString(s[i:end])
			l.push(r, false)
			i = end
			continue
		}
		if isLineBreak(r) {
			if r == '\r' && strings.HasPrefix(s[end:], "\n") {
				b.WriteByte('\r')
			} else {
				b.WriteString(spelled(r))
				n++
				l.push('\n', false)
				lineStart, rtlLine, almLine = end, nil, nil
			}
			i = end
			continue
		}
		next, hasNext := rune(0), end < len(s)
		if hasNext {
			next, _ = utf8.DecodeRuneInString(s[end:])
		}
		prev, hasPrev := l.at(0)
		hid := l.lastHidden
		nextIs := func(f func(rune) bool) bool { return hasNext && !isInvisible(next) && f(next) }
		nextLetter := func(set scriptSet) bool { return nextIs(func(r rune) bool { return isLetter(r) && set.base(r) }) }
		keep := false
		switch {
		case r == 0x200C || r == 0x200D:
			if r == 0x200C {
				keep = l.after(zwnjScripts, false)
			} else {
				keep = l.after(zwjScripts, false)
			}
			if !keep && r == 0x200D {
				// Inside an emoji: a pictograph (a selector or a skin
				// tone may follow it), the joiner, a pictograph.
				y, ok := prev, hasPrev
				if ok && (y == 0xFE0F || isSkinTone(y)) {
					if y, ok = l.at(1); ok && (y == 0xFE0F || isSkinTone(y)) {
						y, ok = l.at(2)
					}
				}
				keep = hasPrev && prev != 0x200D && ok && isPictographic(y) && nextIs(isPictographic)
			}
			if !keep && hasPrev && !hid {
				if r == 0x200C {
					keep = nextLetter(zwnjScripts) && !isWhiteSpace(prev) && !isMark(prev)
				} else {
					keep = nextLetter(zwjBefore) && !isLetter(prev) && !isDigit(prev) && !isMark(prev)
				}
			}
		case r == 0x200B:
			before := l.after(sameSet(seaScripts), true)
			then := nextIs(seaScripts) && !isMark(next)
			keep = before && (then || nextIs(isASCIIDigit)) || then && l.lastIs(isASCIIDigit)
		case r == 0xFE0E || r == 0xFE0F:
			keep = hasPrev && !hid && (prev >= 169 && isEmoji(prev) || (isASCIIDigit(prev) || prev == '#' || prev == '*') && hasNext && next == 0x20E3)
		case r >= 0xFE00 && r <= 0xFE02:
			keep = hasPrev && !hid && (hieroglyphs.base(prev) || r == 0xFE00 && (prev >= 8704 && prev <= 11007 && unicode.Is(unicode.Sm, prev) || vs1Scripts(prev)))
		case r == 0x200E || r == 0x200F || r == 0x61C:
			if r == 0x61C {
				keep = lazy(&almLine, almScripts)
			} else {
				keep = lazy(&rtlLine, rtlScripts)
			}
			keep = keep && !hid && (!hasNext || isLineBreak(next) || !isInvisible(next) && !isMark(next)) && !l.sameRun(next, hasNext)
		case r == 0x34F:
			keep = l.lastIs(isMark) || !hid && nextIs(isMark)
		case r == 0x17B4 || r == 0x17B5:
			keep = l.after(khmer, false)
		case r >= 0x180B && r <= 0x180F:
			keep = l.after(mongolian, false) || !hid && nextLetter(mongolian)
		case r == 0x1107F:
			keep = l.lastIs(brahmi) && nextIs(brahmi)
		case r >= 0x13430 && r <= 0x1343F:
			keep = l.after(hieroglyphs, false) || !hid && nextLetter(hieroglyphs)
		case r >= 0x1BCA0 && r <= 0x1BCA3:
			keep = l.after(duployan, false) || !hid && nextLetter(duployan)
		}
		if keep {
			b.WriteString(s[i:end])
			l.push(r, true)
		} else {
			b.WriteString(spelled(r))
			n++
		}
		i = end
	}
	return b.String(), n
}

func spelled(r rune) string { return `\u{` + strings.ToUpper(strconv.FormatInt(int64(r), 16)) + "}" }

// flagTags is the length of the tag characters of a subdivision flag
// (gbeng, gbsct, gbwls and the cancel tag) at the start of s; 0 when
// there is none.
func flagTags(s string) int {
	name := ""
	for i, r := range s {
		switch {
		case r == 0xE007F:
			if name == "gbeng" || name == "gbsct" || name == "gbwls" {
				return i + utf8.RuneLen(r)
			}
			return 0
		case r < 0xE0061 || r > 0xE007A || len(name) >= 5:
			return 0
		}
		name += string(r - 0xE0000)
	}
	return 0
}

// invisibleNote is Claude Code's line under a body with spelled
// characters.
func invisibleNote(n int) string {
	if n == 1 {
		return `This message's body has 1 invisible character shown as \u{…}. The model reads it.`
	}
	return "This message's body has " + itoa(n) + ` invisible characters shown as \u{…}. The model reads them.`
}
