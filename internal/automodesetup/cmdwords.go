package automodesetup

import (
	"regexp"
	"strings"
)

// commandWordRE is a command name worth counting: short, lower-case,
// no path, no secret-looking characters.
var commandWordRE = regexp.MustCompile(`^[a-z][\w.+-]{0,19}$`)

// declarations are the shell declaration commands; their arguments are
// assignments and never command words.
var declarations = map[string]bool{"export": true, "declare": true, "typeset": true, "local": true, "readonly": true}

const (
	maxCommandLine  = 4000
	maxCommandWords = 20
)

// firstCommandWords returns the plain words of the first simple command
// of a shell line: leading variable assignments are skipped, and the
// words stop at the first operator, redirection or expansion. Claude
// Code reads them from a tree-sitter parse of the line; sxh has no such
// parser, so this is a small tokenizer with the same intent.
func firstCommandWords(line string) []string {
	if len(line) == 0 || len(line) > maxCommandLine {
		return nil
	}
	var words []string
	i, n := 0, len(line)
	skipSpace := func() {
		for i < n && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
	}
	started := false
	for len(words) < maxCommandWords {
		skipSpace()
		if i >= n {
			break
		}
		c := line[i]
		if strings.IndexByte("|&;()<>\n#", c) >= 0 {
			if !started && (c == '(' || c == ';' || c == '\n') {
				i++ // a subshell or an empty statement: look inside / after
				continue
			}
			break
		}
		word, plain, end := readWord(line, i)
		i = end
		if !started && isAssignment(word) {
			continue
		}
		if !plain {
			break
		}
		if !started && declarations[word] {
			return []string{word}
		}
		started = true
		words = append(words, word)
	}
	return words
}

var assignmentRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)

func isAssignment(raw string) bool { return assignmentRE.MatchString(raw) }

// readWord reads one shell word starting at i. plain is false when the
// word holds an expansion ($x, `cmd`, $(cmd)): its value is unknown.
func readWord(line string, i int) (word string, plain bool, end int) {
	var b strings.Builder
	plain = true
	n := len(line)
	for i < n {
		c := line[i]
		switch {
		case c == ' ' || c == '\t' || strings.IndexByte("|&;()<>\n", c) >= 0:
			return b.String(), plain, i
		case c == '\\':
			if i+1 < n {
				b.WriteByte(line[i+1])
				i += 2
			} else {
				i++
			}
		case c == '\'':
			j := strings.IndexByte(line[i+1:], '\'')
			if j < 0 {
				b.WriteString(line[i+1:])
				return b.String(), plain, n
			}
			b.WriteString(line[i+1 : i+1+j])
			i += j + 2
		case c == '"':
			i++
			for i < n && line[i] != '"' {
				if line[i] == '\\' && i+1 < n {
					i++
				} else if line[i] == '$' || line[i] == '`' {
					plain = false
				}
				b.WriteByte(line[i])
				i++
			}
			i++
		case c == '$' || c == '`':
			plain = false
			b.WriteByte(c)
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), plain, n
}

// wrappers run another command; the word after them is the tool.
var (
	posixWrappers = map[string]bool{"sudo": true, "doas": true, "env": true}
	psWrappers    = map[string]bool{"sudo": true, "gsudo": true}
)

var psWordsRE = regexp.MustCompile(`^(\S+)(?:\s+(\S+))?`)

// commandWords reduces command lines to one countable command word
// each. format is "posix", "fish" or "psreadline". stop reports that
// the time budget ran out.
func commandWords(lines []string, format string, stop func() bool) (words []string, hitDeadline bool) {
	for _, line := range lines {
		if stop != nil && stop() {
			return words, true
		}
		var first, second string
		wrappers := posixWrappers
		if format == "psreadline" {
			m := psWordsRE.FindStringSubmatch(strings.TrimLeft(line, " \t\r\n"))
			if m != nil {
				first, second = m[1], m[2]
			}
			wrappers = psWrappers
		} else {
			w := firstCommandWords(line)
			if len(w) > 0 {
				first = w[0]
			}
			if len(w) > 1 {
				second = w[1]
			}
		}
		if first != "" && wrappers[first] && second != "" && commandWordRE.MatchString(second) {
			first = second
		}
		if first != "" && commandWordRE.MatchString(first) {
			words = append(words, first)
		}
	}
	return words, false
}
