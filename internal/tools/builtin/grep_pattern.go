package builtin

import (
	"regexp"
	"regexp/syntax"
	"strings"
)

// Claude Code's texts for a pattern its search refuses (2.1.346, live:
// docs/cc-parity/captures/cc-2.1.346/gap-wave-p4/NOTES.md "Grep
// patterns"). Claude Code searches with ripgrep and shows its error; sxh
// searches with Go's regexp and words the refusal the same way
// (grep_rust.go).
const (
	grepRejected  = "Search failed — ripgrep rejected the pattern, glob, or file type without searching:\n"
	grepNoPCRE2   = "\n\nPCRE2 cannot be turned on here: write the pattern without backreferences and look-around."
	grepNoNewline = "\n\nSet multiline: true to match across lines."
	grepNoNUL     = "\n\nGrep takes no pattern that asks for a NUL byte."
	grepNULInText = "Grep pattern cannot contain null bytes (\\0). Remove the null byte and try again."
)

// compileGrepPattern compiles pattern, a pattern of ripgrep's, under
// flags (such as "(?m)"). A refusal comes back as the text of the tool's
// result. Without multiline a pattern that asks for a line break is
// refused, as ripgrep does.
func compileGrepPattern(flags, pattern string, multiline bool) (re *regexp.Regexp, src, refusal string) {
	if strings.ContainsRune(pattern, 0) {
		return nil, "", grepNULInText
	}
	src, bad := rustPattern(pattern)
	if bad != nil {
		return nil, "", grepRejected + bad.text(pattern)
	}
	src = flags + src
	re, err := regexp.Compile(src)
	if err != nil {
		return nil, "", grepRejected + "rg: " + strings.TrimPrefix(err.Error(), "error parsing regexp: ")
	}
	if tree, perr := syntax.Parse(src, syntax.Perl); perr == nil {
		if !multiline && asksFor(tree, '\n') {
			return nil, "", grepRejected + `rg: the literal "\n" is not allowed in a regex` + grepNoNewline
		}
		if asksFor(tree, 0) {
			return nil, "", grepRejected + `rg: pattern contains "\0" but it is impossible to match` + grepNoNUL
		}
	}
	return re, src, ""
}

// asksFor reports whether the pattern has c as a character of its own,
// outside a larger character class.
func asksFor(re *syntax.Regexp, c rune) bool {
	switch re.Op {
	case syntax.OpLiteral:
		for _, r := range re.Rune {
			if r == c {
				return true
			}
		}
	case syntax.OpCharClass:
		return len(re.Rune) == 2 && re.Rune[0] == c && re.Rune[1] == c
	}
	for _, sub := range re.Sub {
		if asksFor(sub, c) {
			return true
		}
	}
	return false
}
