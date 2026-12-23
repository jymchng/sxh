package builtin

import (
	"fmt"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Claude Code searches with ripgrep, whose patterns are those of Rust's
// regex crate; sxh searches with Go's regexp. rustPattern reads a
// pattern as the regex crate does (regex-syntax's parser): it refuses
// what that refuses, with its message and carets, and rewrites what Go
// writes otherwise: nested classes and class operators, `a**`, `\u0041`,
// `\<`, counts above 1000, the flags u and x.
// Measured on 2.1.354 (docs/cc-parity/captures/cc-2.1.354/told/zgi.txt).

// rustError is a refusal: the message, and the runes of the pattern it
// points at. A negative at is the group ripgrep puts around the pattern.
type rustError struct {
	at, n   int
	msg     string
	also    int // a second place, one caret (a group name used twice); 0: none
	noPCRE2 bool
}

func (e *rustError) text(pattern string) string {
	marks := strings.Repeat(" ", e.at+3) + strings.Repeat("^", max(e.n, 1))
	if e.also > 0 {
		marks = strings.Repeat(" ", e.also+3) + "^" + strings.Repeat(" ", e.at-e.also-1) + "^"
	}
	out := "rg: regex parse error:\n    (?:" + pattern + ")\n    " + marks + "\nerror: " + e.msg
	if e.noPCRE2 {
		out += grepNoPCRE2
	}
	return out
}

type rustParser struct {
	in  []rune // the pattern and the ")" of ripgrep's own group
	i   int
	out strings.Builder
	err *rustError
	// The groups open: where they start in the pattern and in the output.
	groups []rustGroup
	names  map[string]int
	// The last expression, which an operator repeats: where it starts in
	// the output (-1: none), and whether it is repeated already.
	atom     int
	repeated bool
	extended bool // (?x)
}

type rustGroup struct {
	at, out  int
	extended bool
}

// rustPattern returns pattern as Go's regexp takes it.
func rustPattern(pattern string) (string, *rustError) {
	p := &rustParser{in: append([]rune(pattern), ')'), names: map[string]int{}, atom: -1, groups: []rustGroup{{at: -3}}}
	for p.i < len(p.in)-1 && p.err == nil {
		p.step()
	}
	if p.err == nil && p.i >= len(p.in) {
		// An escape took ripgrep's own ")".
		p.fail(p.groups[len(p.groups)-1].at, 1, "unclosed group")
	}
	if p.err == nil {
		switch n := len(p.groups); {
		case n == 0:
			p.fail(len(p.in)-1, 1, "unopened group")
		case n > 1:
			p.fail(p.groups[n-2].at, 1, "unclosed group")
		}
	}
	if p.err != nil {
		return "", p.err
	}
	return p.out.String(), nil
}

func (p *rustParser) fail(at, n int, msg string) {
	if p.err == nil {
		p.err = &rustError{at: at, n: n, msg: msg}
	}
}

// peek is the rune n places on, 0 behind the end.
func (p *rustParser) peek(n int) rune {
	if p.i+n < len(p.in) {
		return p.in[p.i+n]
	}
	return 0
}

// put writes one expression an operator can repeat.
func (p *rustParser) put(s string) {
	p.atom, p.repeated = p.out.Len(), false
	p.out.WriteString(s)
}

func (p *rustParser) step() {
	switch c := p.in[p.i]; c {
	case '\\':
		p.escape()
	case '[':
		if set := p.class(); p.err == nil {
			p.put(set.text())
		}
	case '(':
		p.open()
	case ')':
		if len(p.groups) == 0 {
			p.fail(p.i, 1, "unopened group")
			return
		}
		g := p.groups[len(p.groups)-1]
		p.groups = p.groups[:len(p.groups)-1]
		if len(p.groups) == 0 {
			// It closes ripgrep's own group.
			p.i++
			return
		}
		p.out.WriteByte(')')
		p.atom, p.repeated, p.extended = g.out, false, g.extended
		p.i++
	case '|':
		p.out.WriteByte('|')
		p.atom = -1
		p.i++
	case '*', '+', '?':
		if p.atom < 0 {
			p.fail(p.i, 1, "repetition operator missing expression")
			return
		}
		p.i++
		p.repeat(string(c))
	case '{':
		p.counted()
	case '^', '$', '.':
		p.i++
		p.put(string(c))
	default:
		p.i++
		if p.extended {
			if unicode.IsSpace(c) {
				return
			}
			if c == '#' {
				for p.i < len(p.in)-1 && p.in[p.i] != '\n' {
					p.i++
				}
				return
			}
		}
		p.put(syntaxQuote(c))
	}
}

// syntaxQuote writes one character for Go, in or out of a class.
func syntaxQuote(c rune) string {
	if c < unicode.MaxASCII && (c < ' ' || strings.ContainsRune(`\.+*?()|[]{}^$-`, c)) {
		return fmt.Sprintf(`\x%02x`, c)
	}
	return string(c)
}

// repeat applies an operator to the last expression, with the "?" of a
// lazy one.
func (p *rustParser) repeat(op string) {
	if p.peek(0) == '?' {
		op += "?"
		p.i++
	}
	if p.repeated {
		s := p.out.String()
		p.out.Reset()
		p.out.WriteString(s[:p.atom] + "(?:" + s[p.atom:] + ")")
	}
	p.out.WriteString(op)
	p.repeated = true
}

// counted reads "{n}", "{n,}" or "{n,m}".
func (p *rustParser) counted() {
	start := p.i
	if p.atom < 0 {
		p.fail(start, 1, "repetition operator missing expression")
		return
	}
	p.i++
	least, ok := p.decimal()
	if !ok {
		return
	}
	most, open := least, false
	if p.peek(0) == ',' {
		p.i++
		if p.peek(0) == '}' {
			open = true
		} else if most, ok = p.decimal(); !ok {
			return
		}
	}
	if p.peek(0) != '}' {
		p.fail(start, p.i-start, "unclosed counted repetition")
		return
	}
	p.i++
	if !open && least > most {
		p.fail(start, p.i-start, "invalid repetition count range, the start must be <= the end")
		return
	}
	// Go counts to 1000 at most: the rest is repeated beside it.
	const goMost = 1000
	if least <= goMost && most <= goMost {
		switch {
		case open:
			p.repeat(fmt.Sprintf("{%d,}", least))
		case least == most:
			p.repeat(fmt.Sprintf("{%d}", least))
		default:
			p.repeat(fmt.Sprintf("{%d,%d}", least, most))
		}
		return
	}
	lazy := ""
	if p.peek(0) == '?' {
		lazy = "?"
		p.i++
	}
	s := p.out.String()
	atom := "(?:" + s[p.atom:] + ")"
	var b strings.Builder
	b.WriteString(s[:p.atom] + "(?:")
	for n := least; n > 0; n -= goMost {
		fmt.Fprintf(&b, "%s{%d}%s", atom, min(n, goMost), lazy)
	}
	if open {
		b.WriteString(atom + "*" + lazy)
	}
	for n := most - least; n > 0; n -= goMost {
		fmt.Fprintf(&b, "%s{0,%d}%s", atom, min(n, goMost), lazy)
	}
	b.WriteString(")")
	p.out.Reset()
	p.out.WriteString(b.String())
	p.repeated = false
}

// decimal reads a count, with white space around it.
func (p *rustParser) decimal() (int, bool) {
	for unicode.IsSpace(p.peek(0)) {
		p.i++
	}
	start := p.i
	for c := p.peek(0); c >= '0' && c <= '9'; c = p.peek(0) {
		p.i++
	}
	if p.i == start {
		p.fail(start, 1, "repetition quantifier expects a valid decimal")
		return 0, false
	}
	n, err := strconv.ParseUint(string(p.in[start:p.i]), 10, 32)
	if err != nil {
		p.fail(start, p.i-start, "decimal literal invalid")
		return 0, false
	}
	for unicode.IsSpace(p.peek(0)) {
		p.i++
	}
	return int(n), true
}

// open reads "(" with what follows "?".
func (p *rustParser) open() {
	start := p.i
	group := rustGroup{at: start, out: p.out.Len(), extended: p.extended}
	enter := func(s string) {
		p.groups = append(p.groups, group)
		p.out.WriteString(s)
		p.atom = -1
	}
	p.i++
	if p.peek(0) != '?' {
		enter("(")
		return
	}
	p.i++
	look := 0
	switch c := p.peek(0); {
	case c == '=' || c == '!':
		look = 3
	case c == '<' && (p.peek(1) == '=' || p.peek(1) == '!'):
		look = 4
	}
	if look > 0 {
		p.fail(start, look, "look-around, including look-ahead and look-behind, is not supported")
		p.err.noPCRE2 = true
		return
	}
	if p.peek(0) == '<' || p.peek(0) == 'P' && p.peek(1) == '<' {
		if p.peek(0) == 'P' {
			p.i++
		}
		p.i++
		from := p.i
		for ; p.peek(0) != '>'; p.i++ {
			c := p.peek(0)
			if c != '_' && !unicode.IsLetter(c) && (p.i == from || !unicode.IsDigit(c) && !strings.ContainsRune(".[]", c)) {
				p.fail(p.i, 1, "invalid capture group character")
				return
			}
		}
		if p.i == from {
			p.fail(p.i, 1, "empty capture group name")
			return
		}
		name := string(p.in[from:p.i])
		p.i++
		if at, ok := p.names[name]; ok {
			p.err = &rustError{at: from, n: 1, also: at, msg: "duplicate capture group name"}
			return
		}
		p.names[name] = from
		enter("(") // no search uses the name, and Go takes fewer
		return
	}
	// Flags: "(?i)" for the rest of the group, "(?i:…)" for one of its own.
	from := p.i
	flags, off := "", false
	for ; p.peek(0) != ')' && p.peek(0) != ':'; p.i++ {
		switch c := p.peek(0); c {
		case '-':
			if !off {
				flags += "-"
			}
			off = true
		case 'i', 'm', 's', 'U':
			flags += string(c)
		case 'x':
			p.extended = !off
		case 'u', 'R':
		default:
			p.fail(p.i, 1, "unrecognized flag")
			return
		}
	}
	if p.i == from && p.peek(0) == ')' {
		p.fail(start+1, 1, "repetition operator missing expression")
		return
	}
	flags = strings.TrimSuffix(flags, "-")
	if p.peek(0) == ':' {
		p.i++
		enter("(?" + flags + ":")
		return
	}
	if p.i == len(p.in)-1 {
		// "(?i" with ripgrep's own ")": its group stays open.
		p.i++
		return
	}
	p.i++
	if flags != "" {
		p.out.WriteString("(?" + flags + ")")
	}
	p.atom = -1
}

// escape reads "\" and what follows it, outside a class.
func (p *rustParser) escape() {
	switch c := p.peek(1); c {
	case '<', '>':
		// Go has no start or end of a word, only its border: the text
		// beside it says which one it is.
		p.i += 2
		p.put(`\b`)
	case 'A', 'z', 'b', 'B':
		p.i += 2
		p.put(`\` + string(c))
	case 'd', 'D', 's', 'S', 'w', 'W':
		p.i += 2
		p.put(`\` + string(c))
	case 'p', 'P':
		if s := p.property(); p.err == nil {
			p.put(s)
		}
	default:
		if r := p.literal(); p.err == nil {
			p.put(syntaxQuote(r))
		}
	}
}

// property reads `\pL`, `\p{Greek}` or their negation.
func (p *rustParser) property() string {
	start := p.i
	p.i += 2
	if p.i >= len(p.in)-1 {
		p.i = len(p.in)
		p.fail(p.groups[len(p.groups)-1].at, 1, "unclosed group")
		return ""
	}
	if p.peek(0) == '{' {
		for p.i < len(p.in)-1 && p.in[p.i] != '}' {
			p.i++
		}
	}
	p.i++
	s := string(p.in[start:p.i])
	if _, err := syntax.Parse(s, syntax.Perl); err != nil {
		p.fail(start, p.i-start, "Unicode property not found")
	}
	return s
}

// literal reads the escapes that stand for one character.
func (p *rustParser) literal() rune {
	start := p.i
	c := p.peek(1)
	p.i += 2
	switch c {
	case 'a':
		return '\a'
	case 'f':
		return '\f'
	case 't':
		return '\t'
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 'v':
		return '\v'
	case 'x', 'u', 'U':
		return p.hex(map[rune]int{'x': 2, 'u': 4, 'U': 8}[c])
	}
	switch {
	case c >= '0' && c <= '9':
		p.fail(start, 2, "backreferences are not supported")
		p.err.noPCRE2 = true
	case c > unicode.MaxASCII || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '<' || c == '>':
		p.fail(start, 2, "unrecognized escape sequence")
	}
	return c
}

// hex reads the digits of `\x41`, `\u0041`, `\U00000041` or `\x{41}`.
func (p *rustParser) hex(digits int) rune {
	braces := p.peek(0) == '{'
	from := p.i
	if braces {
		p.i++
		from, digits = p.i, 8
	}
	for ; p.i-from < digits && !(braces && p.peek(0) == '}'); p.i++ {
		if !strings.ContainsRune("0123456789abcdefABCDEF", p.peek(0)) || p.peek(0) == 0 {
			p.fail(p.i, 1, "invalid hexadecimal digit")
			return 0
		}
	}
	if p.i == from {
		p.fail(from-1, 2, "hexadecimal literal empty")
		return 0
	}
	n, err := strconv.ParseUint(string(p.in[from:p.i]), 16, 32)
	if err != nil || n > unicode.MaxRune || n >= 0xD800 && n < 0xE000 {
		p.fail(from, p.i-from, "hexadecimal literal is not a Unicode scalar value")
		return 0
	}
	if braces {
		p.i++
	}
	return rune(n)
}

// runeSet is a class: pairs of first and last character, in order,
// merged.
type runeSet []rune

func (s runeSet) text() string {
	if len(s) == 0 {
		return `[^\x00-\x{10FFFF}]`
	}
	var b strings.Builder
	b.WriteByte('[')
	for i := 0; i < len(s); i += 2 {
		b.WriteString(fmt.Sprintf(`\x{%x}`, s[i]))
		if s[i] != s[i+1] {
			b.WriteString(fmt.Sprintf(`-\x{%x}`, s[i+1]))
		}
	}
	b.WriteByte(']')
	return b.String()
}

func (s runeSet) merged() runeSet {
	type span struct{ lo, hi rune }
	var spans []span
	for i := 0; i < len(s); i += 2 {
		spans = append(spans, span{s[i], s[i+1]})
	}
	slices.SortFunc(spans, func(a, b span) int { return int(a.lo) - int(b.lo) })
	var out runeSet
	for _, x := range spans {
		if n := len(out); n > 0 && x.lo <= out[n-1]+1 {
			out[n-1] = max(out[n-1], x.hi)
			continue
		}
		out = append(out, x.lo, x.hi)
	}
	return out
}

func (s runeSet) negated() runeSet {
	var out runeSet
	next := rune(0)
	for i := 0; i < len(s); i += 2 {
		if s[i] > next {
			out = append(out, next, s[i]-1)
		}
		next = s[i+1] + 1
	}
	if next <= unicode.MaxRune {
		out = append(out, next, unicode.MaxRune)
	}
	return out
}

func (s runeSet) and(t runeSet) runeSet {
	return append(slices.Clone(s.negated()), t.negated()...).merged().negated()
}

func (s runeSet) or(t runeSet) runeSet { return append(slices.Clone(s), t...).merged() }

// goClass is the set of a class Go writes the same way.
func goClass(src string) (runeSet, bool) {
	re, err := syntax.Parse("["+src+"]", syntax.Perl)
	if err != nil {
		return nil, false
	}
	switch re.Op {
	case syntax.OpCharClass:
		return slices.Clone(re.Rune), true
	case syntax.OpLiteral:
		return runeSet{re.Rune[0], re.Rune[0]}, true
	case syntax.OpAnyChar:
		return runeSet{0, unicode.MaxRune}, true
	}
	return nil, false
}

// class reads "[…]" with nested classes and the operators "&&", "--" and
// "~~".
func (p *rustParser) class() runeSet {
	start := p.i
	p.i++
	negate := p.peek(0) == '^'
	if negate {
		p.i++
	}
	var left, set runeSet
	op := ""
	apply := func() {
		switch op {
		case "":
			left = set
		case "&&":
			left = left.and(set)
		case "--":
			left = left.and(set.negated())
		case "~~":
			left = left.and(set.negated()).or(set.and(left.negated()))
		}
		set = nil
	}
	add := func(s runeSet) { set = set.or(s) }
	for p.peek(0) == '-' {
		add(runeSet{'-', '-'})
		p.i++
	}
	if len(set) == 0 && p.peek(0) == ']' {
		add(runeSet{']', ']'})
		p.i++
	}
	open := p.i - start // what an unclosed class points at
	for {
		if p.err != nil {
			return nil
		}
		if p.i >= len(p.in) {
			p.fail(start, open, "unclosed character class")
			return nil
		}
		c := p.in[p.i]
		if c == ']' {
			p.i++
			break
		}
		if (c == '&' || c == '-' || c == '~') && p.peek(1) == c {
			apply()
			op = string([]rune{c, c})
			p.i += 2
			continue
		}
		if c == '[' {
			if s, n := asciiClass(p.in[p.i:]); n > 0 {
				p.i += n
				add(s)
				continue
			}
			add(p.class())
			continue
		}
		if p.extended && unicode.IsSpace(c) {
			p.i++
			continue
		}
		from := p.i
		lo, s := p.classItem()
		if p.err != nil {
			return nil
		}
		if p.peek(0) != '-' || p.peek(1) == ']' || p.peek(1) == '-' {
			add(s)
			continue
		}
		// A range.
		if lo < 0 {
			p.fail(from, p.i-from, "invalid range boundary, must be a literal")
			return nil
		}
		p.i++
		if p.i >= len(p.in) {
			p.fail(start, open, "unclosed character class")
			return nil
		}
		at := p.i
		hi, _ := p.classItem()
		if p.err != nil {
			return nil
		}
		if hi < 0 {
			p.fail(at, p.i-at, "invalid range boundary, must be a literal")
			return nil
		}
		if lo > hi {
			p.fail(from, p.i-from, "invalid character class range, the start must be <= the end")
			return nil
		}
		add(runeSet{lo, hi})
	}
	apply()
	if negate {
		return left.negated()
	}
	return left
}

// classItem reads one character of a class (char -1 for one that is a
// class itself, such as `\d`).
func (p *rustParser) classItem() (char rune, set runeSet) {
	start := p.i
	c := p.in[p.i]
	if c != '\\' {
		p.i++
		return c, runeSet{c, c}
	}
	switch c := p.peek(1); c {
	case 'd', 'D', 's', 'S', 'w', 'W':
		p.i += 2
		s, _ := goClass(`\` + string(c))
		return -1, s
	case 'p', 'P':
		src := p.property()
		if p.err != nil {
			return -1, nil
		}
		s, _ := goClass(src)
		return -1, s
	case 'A', 'z', 'b', 'B', '<', '>':
		p.fail(start, 2, "invalid escape sequence found in character class")
		return -1, nil
	}
	r := p.literal()
	return r, runeSet{r, r}
}

// asciiClass reads "[:alpha:]" or "[:^alpha:]" at the start of in: its
// set and length, 0 when there is none.
func asciiClass(in []rune) (runeSet, int) {
	if len(in) < 4 || in[1] != ':' {
		return nil, 0
	}
	for n := 2; n+1 < len(in) && n < 12; n++ {
		if in[n] == ':' && in[n+1] == ']' {
			if s, ok := goClass(string(in[:n+2])); ok {
				return s, n + 2
			}
			return nil, 0
		}
	}
	return nil, 0
}
