package builtin

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// How Claude Code 2.1.337's Edit finds old_string when the model's text
// differs from the file only in the form of some characters (bundle
// QCt, xxa, Ht):
//
//   - curly quotes: the model writes straight quotes where the file has
//     ‘ ’ “ ” (or the reverse). The file's text is matched with quotes
//     of both kinds read as straight ones, and new_string takes the
//     file's curly style;
//   - \uXXXX escapes: old_string spells a character as \uXXXX where the
//     file has the character, or has the character where the file (a
//     JSON file, say) spells it \uXXXX. new_string follows the file.

var uniEscapeRE = regexp.MustCompile(`\\u[0-9a-fA-F]{4}`)

// straightQuotes reads curly quotes as straight ones.
var straightQuotes = strings.NewReplacer("\u2018", "'", "\u2019", "'", "\u201c", `"`, "\u201d", `"`)

func hasNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

// unescapeUnicode turns \uXXXX into its character (a doubled backslash
// stays as it is).
func unescapeUnicode(s string) string {
	re := regexp.MustCompile(`(\\\\)|\\u([0-9a-fA-F]{4})`)
	var units []uint16
	flush := func(b *strings.Builder) {
		if len(units) > 0 {
			b.WriteString(string(utf16.Decode(units)))
			units = units[:0]
		}
	}
	var b strings.Builder
	last := 0
	for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
		if m[2] >= 0 { // \\
			continue
		}
		if m[0] != last {
			flush(&b)
			b.WriteString(s[last:m[0]])
		}
		n, _ := strconv.ParseUint(s[m[4]:m[5]], 16, 16)
		units = append(units, uint16(n))
		last = m[1]
	}
	flush(&b)
	b.WriteString(s[last:])
	return b.String()
}

// escapedPattern matches old with each non-ASCII UTF-16 unit spelled
// \uXXXX (hex digits of either case).
func escapedPattern(old string) string {
	var b strings.Builder
	for _, r := range old {
		if r < 0x80 {
			b.WriteString(regexp.QuoteMeta(string(r)))
			continue
		}
		for _, u := range utf16.Encode([]rune{r}) {
			b.WriteString(`\\u`)
			for _, c := range strconv.FormatUint(0x10000|uint64(u), 16)[1:] {
				if c >= 'a' {
					b.WriteString("[" + string(c) + strings.ToUpper(string(c)) + "]")
				} else {
					b.WriteRune(c)
				}
			}
		}
	}
	return b.String()
}

// trailingBackslashes counts the backslashes just before s[at].
func trailingBackslashes(s string, at int) int {
	n := 0
	for at-1-n >= 0 && s[at-1-n] == '\\' {
		n++
	}
	return n
}

// findEscaped finds old in a file that spells its non-ASCII characters
// \uXXXX ("" when it is not there, or not at its first match).
func findEscaped(old, file string) string {
	if trailingBackslashes(old, len(old))%2 == 1 {
		return ""
	}
	re, err := regexp.Compile(escapedPattern(old))
	if err != nil {
		return ""
	}
	// Offsets, in the match, of the backslashes this search added (and
	// of a leading backslash of old): none may be itself escaped.
	var marks []int
	if strings.HasPrefix(old, `\`) {
		marks = append(marks, 0)
	}
	off := 0
	for _, r := range old {
		if r < 0x80 {
			off++
			continue
		}
		for range utf16.Encode([]rune{r}) {
			marks = append(marks, off)
			off += 6
		}
	}
	for from := 0; from <= len(file); {
		loc := re.FindStringIndex(file[from:])
		if loc == nil {
			return ""
		}
		at := from + loc[0]
		ok := true
		for _, m := range marks {
			if trailingBackslashes(file, at+m)%2 != 0 {
				ok = false
				break
			}
		}
		if ok {
			match := file[at : from+loc[1]]
			if strings.Index(file, match) == at {
				return match
			}
			return ""
		}
		from = at + 1
	}
	return ""
}

// findActualString returns the text of the file old_string stands for:
// old itself when the file has it, else its curly-quote or \uXXXX form
// ("" when the file has none).
func findActualString(file, old string) string {
	if strings.Contains(file, old) {
		return old
	}
	if i := strings.Index(straightQuotes.Replace(file), straightQuotes.Replace(old)); i >= 0 {
		// Quotes map one to one, so the match has old's length in
		// characters, from the same character on.
		start := utf8.RuneCountInString(straightQuotes.Replace(file)[:i])
		fr := []rune(file)
		return string(fr[start : start+utf8.RuneCountInString(old)])
	}
	if uniEscapeRE.MatchString(old) {
		if u := unescapeUnicode(old); u != old && strings.Contains(file, u) {
			return u
		}
	}
	if hasNonASCII(old) && strings.Contains(file, `\u`) {
		return findEscaped(old, file)
	}
	return ""
}

func opensQuote(rs []rune, i int) bool {
	if i == 0 {
		return true
	}
	switch rs[i-1] {
	case ' ', '\t', '\n', '\r', '(', '[', '{', '\u2014', '\u2013':
		return true
	}
	return false
}

// curlyDoubles and curlySingles give new_string the file's quote style.
func curlyDoubles(s string) string {
	rs := []rune(s)
	out := make([]rune, len(rs))
	for i, r := range rs {
		out[i] = r
		if r == '"' {
			out[i] = '\u201d'
			if opensQuote(rs, i) {
				out[i] = '\u201c'
			}
		}
	}
	return string(out)
}

func curlySingles(s string) string {
	rs := []rune(s)
	out := make([]rune, len(rs))
	for i, r := range rs {
		out[i] = r
		if r != '\'' {
			continue
		}
		out[i] = '\u2019'
		letters := i > 0 && unicode.IsLetter(rs[i-1]) && i < len(rs)-1 && unicode.IsLetter(rs[i+1])
		if !letters && opensQuote(rs, i) {
			out[i] = '\u2018'
		}
	}
	return string(out)
}

// adaptNewString writes new_string the way the file writes old_string:
// actual is the file's text old stands for.
func adaptNewString(old, actual, repl string) string {
	// Quote style.
	if old != actual && straightQuotes.Replace(old) == straightQuotes.Replace(actual) {
		if strings.ContainsAny(actual, "\u201c\u201d") {
			repl = curlyDoubles(repl)
		}
		if strings.ContainsAny(actual, "\u2018\u2019") {
			repl = curlySingles(repl)
		}
	}
	if old == actual {
		return repl
	}
	// The file spells old's non-ASCII characters \uXXXX: so does the
	// new text, with the file's hex digits for the characters it shares
	// and its prevailing case for the others.
	if hasNonASCII(old) && findEscaped(old, actual) == actual && actual != "" {
		seen := map[uint16]string{}
		upper, lower := 0, 0
		at := 0
		for _, r := range old {
			if r < 0x80 {
				at++
				continue
			}
			for _, u := range utf16.Encode([]rune{r}) {
				hex := actual[at+2 : at+6]
				seen[u] = hex
				for _, c := range hex {
					if c >= 'a' && c <= 'f' {
						lower++
					} else if c >= 'A' && c <= 'F' {
						upper++
					}
				}
				at += 6
			}
		}
		var b strings.Builder
		for _, r := range repl {
			if r < 0x80 {
				b.WriteRune(r)
				continue
			}
			for _, u := range utf16.Encode([]rune{r}) {
				hex, ok := seen[u]
				if !ok {
					hex = strconv.FormatUint(0x10000|uint64(u), 16)[1:]
					if upper > lower {
						hex = strings.ToUpper(hex)
					}
				}
				b.WriteString(`\u` + hex)
			}
		}
		return b.String()
	}
	if uniEscapeRE.MatchString(old) && unescapeUnicode(old) == actual {
		return unescapeUnicode(repl)
	}
	return repl
}
