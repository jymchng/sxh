// Package shellline splits a shell command line into its commands as
// Claude Code reads them. The daemon and its clients share it, so it
// imports nothing of either.
package shellline

import "strings"

// Last returns the last command of a command line: what follows
// the last ;, newline, |, ||, && or & outside quotes. A redirection's &
// (2>&1, &>file) and a comment separate nothing: `grep x f 2>&1`,
// `grep 'a;b' f` and `grep x f # note` are one grep, as Claude Code
// reads them.
func Last(command string) string {
	if list := List(command); len(list) > 0 {
		return list[len(list)-1]
	}
	return ""
}

// List lists the commands of a command line, split as
// Last describes.
func List(command string) []string {
	var list []string
	var cur strings.Builder
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			list = append(list, t)
		}
		cur.Reset()
	}
	var quote byte // ' or " while inside quotes
	wordStart := true
	for i := 0; i < len(command); i++ {
		c := command[i]
		if quote != 0 {
			cur.WriteByte(c)
			switch {
			case c == '\\' && quote == '"' && i+1 < len(command):
				i++
				cur.WriteByte(command[i])
			case c == quote:
				quote = 0
			}
			continue
		}
		switch c {
		case '\\':
			cur.WriteByte(c)
			if i+1 < len(command) {
				i++
				cur.WriteByte(command[i])
			}
			wordStart = false
			continue
		case '\'', '"':
			quote = c
		case '#':
			if wordStart {
				// A comment runs to the end of the line.
				for i < len(command) && command[i] != '\n' {
					i++
				}
				i--
				continue
			}
		case ';', '\n':
			flush()
			wordStart = true
			continue
		case '|':
			if i+1 < len(command) && (command[i+1] == '|' || command[i+1] == '&') {
				i++
			}
			flush()
			wordStart = true
			continue
		case '&':
			prev := byte(0)
			if i > 0 {
				prev = command[i-1]
			}
			next := byte(0)
			if i+1 < len(command) {
				next = command[i+1]
			}
			if prev != '>' && prev != '<' && next != '>' {
				if next == '&' {
					i++
				}
				flush()
				wordStart = true
				continue
			}
		}
		cur.WriteByte(c)
		wordStart = c == ' ' || c == '\t'
	}
	flush()
	return list
}

// Count is how many commands a command line holds, split as
// Last describes (`echo a; echo b` and `a | b` are two).
func Count(command string) int { return len(List(command)) }

// silentCommands are the commands Claude Code expects no output from
// (2.1.358, live, parity run oddbash2: mv, cp, rm, mkdir, rmdir, chmod,
// touch, ln, cd, export, unset and wait give noOutputExpected true;
// chown and chgrp are its bundle's list of 2.1.337).
var silentCommands = map[string]bool{
	"mv": true, "cp": true, "rm": true, "mkdir": true, "rmdir": true, "chmod": true, "chown": true, "chgrp": true,
	"touch": true, "ln": true, "cd": true, "export": true, "unset": true, "wait": true,
}

// NoOutputExpected is Claude Code's noOutputExpected of a Bash result
// (2.1.358, live, parity runs oddbash2 and oddbg7): every command of the
// line is one that writes nothing when it works. The first word decides,
// as written: `touch a`, `touch a; rm a`, `mkdir d && cd d`,
// `touch a > log`, `touch a 2>/dev/null`, `rm -f a &` and
// `touch a # note` are such lines; `true`, `:`, `/bin/touch a`,
// `FOO=1 touch a`, `(touch a)`, `touch a | cat`, `mkdir -p d || true`
// and `echo x > f` are not.
func NoOutputExpected(command string) bool {
	list := List(command)
	for _, c := range list {
		words := strings.Fields(c)
		if len(words) == 0 || !silentCommands[words[0]] {
			return false
		}
	}
	return len(list) > 0
}
