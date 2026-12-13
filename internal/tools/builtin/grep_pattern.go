package builtin

import (
	"regexp"
	"regexp/syntax"
	"strings"
)

// Claude Code's texts for a pattern its search refuses (2.1.346, live:
// docs/cc-parity/captures/cc-2.1.346/gap-wave-p4/NOTES.md "Grep
// patterns"). Claude Code searches with ripgrep and shows its error; sxh
// searches with Go's regexp, whose syntax has the same limits (no
// backreference, no look-around), and words the refusal the same way.
const (
	grepRejected  = "Search failed — ripgrep rejected the pattern, glob, or file type without searching:\n"
	grepNoPCRE2   = "\n\nPCRE2 cannot be turned on here: write the pattern without backreferences and look-around."
	grepNoNUL     = "\n\nGrep takes no pattern that asks for a NUL byte."
	grepNULInText = "Grep pattern cannot contain null bytes (\\0). Remove the null byte and try again."
)

// compileGrepPattern compiles pattern under flags (such as "(?m)"). A
// refusal comes back as the text of the tool's result.
func compileGrepPattern(flags, pattern string) (*regexp.Regexp, string) {
	if strings.ContainsRune(pattern, 0) {
		return nil, grepNULInText
	}
	if at, n, msg := unsupportedSyntax(pattern); n > 0 {
		return nil, grepRejected + grepParseError(pattern, at, n, msg) + grepNoPCRE2
	}
	re, err := regexp.Compile(flags + pattern)
	if err != nil {
		msg := strings.TrimPrefix(err.Error(), "error parsing regexp: ")
		at, n := 0, 1
		if se, ok := err.(*syntax.Error); ok {
			msg = string(se.Code)
			if i := strings.LastIndex(pattern, se.Expr); se.Expr != "" && i >= 0 {
				at, n = i, len([]rune(se.Expr))
			}
			if se.Code == syntax.ErrMissingParen {
				// ripgrep wraps the pattern in a group, and that
				// group is the one left open.
				return nil, grepRejected + grepParseError(pattern, -3, 1, "unclosed group")
			}
		}
		return nil, grepRejected + grepParseError(pattern, len([]rune(pattern[:at])), n, msg)
	}
	if tree, perr := syntax.Parse(flags+pattern, syntax.Perl); perr == nil && asksForNUL(tree) {
		return nil, grepRejected + `rg: pattern contains "\0" but it is impossible to match` + grepNoNUL
	}
	return re, ""
}

// grepParseError draws ripgrep's parse error: the pattern as ripgrep
// wraps it, n carets under the rune at index at, and the message.
func grepParseError(pattern string, at, n int, msg string) string {
	return "rg: regex parse error:\n    (?:" + pattern + ")\n    " + strings.Repeat(" ", at+3) + strings.Repeat("^", n) + "\nerror: " + msg
}

// unsupportedSyntax finds the first backreference (`\1`, also `\0`) or
// look-around group in pattern: its rune index, its length in runes and
// ripgrep's message. n is 0 when there is none.
func unsupportedSyntax(pattern string) (at, n int, msg string) {
	rs := []rune(pattern)
	inClass := false
	for i := 0; i < len(rs); i++ {
		switch c := rs[i]; {
		case c == '\\':
			if i+1 < len(rs) && rs[i+1] >= '0' && rs[i+1] <= '9' && !inClass {
				return i, 2, "backreferences are not supported"
			}
			i++
		case inClass:
			if c == ']' {
				inClass = false
			}
		case c == '[':
			inClass = true
			if i+1 < len(rs) && rs[i+1] == '^' {
				i++
			}
			if i+1 < len(rs) && rs[i+1] == ']' {
				i++
			}
		case c == '(' && i+2 < len(rs) && rs[i+1] == '?':
			look := 0
			if rs[i+2] == '=' || rs[i+2] == '!' {
				look = 3
			} else if rs[i+2] == '<' && i+3 < len(rs) && (rs[i+3] == '=' || rs[i+3] == '!') {
				look = 4
			}
			if look > 0 {
				return i, look, "look-around, including look-ahead and look-behind, is not supported"
			}
		}
	}
	return 0, 0, ""
}

// asksForNUL reports whether the pattern needs a NUL byte in the text: a
// literal NUL outside a larger character class.
func asksForNUL(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpLiteral:
		for _, r := range re.Rune {
			if r == 0 {
				return true
			}
		}
	case syntax.OpCharClass:
		return len(re.Rune) == 2 && re.Rune[0] == 0 && re.Rune[1] == 0
	}
	for _, sub := range re.Sub {
		if asksForNUL(sub) {
			return true
		}
	}
	return false
}
