package transcript

import (
	"regexp"
	"strings"
)

// Shell commands in activity groups (REND-24). Every execute_shell call
// folds into a group (CC fullscreen mode, which is the only mode sxh has);
// a read-only command counts as a search, a read or a listing instead of a
// shell command, as in Claude Code's classifier (research:
// docs/cc-parity/research/tool-groups.md §2.2).

var (
	shellSearchCmds  = wordSet("find", "grep", "rg", "ag", "ack", "locate", "which", "whereis")
	shellReadCmds    = wordSet("cat", "head", "tail", "less", "more", "wc", "stat", "file", "strings", "jq", "awk", "cut", "sort", "uniq", "tr")
	shellListCmds    = wordSet("ls", "tree", "du")
	shellNeutralCmds = wordSet("echo", "printf", "true", "false", ":")
	// find actions that write or run something.
	findActions = wordSet("-exec", "-execdir", "-ok", "-okdir", "-delete", "-fprint", "-fprint0", "-fprintf", "-fls", "-files0-from")
	sortOutput  = regexp.MustCompile(`^(?:-[a-zA-Z]*o|--output)`)
	catHeredoc  = regexp.MustCompile(`^cat(?:\s+-\S*)*\s*(?:$|[<>])`)
)

func wordSet(ws ...string) map[string]bool {
	m := make(map[string]bool, len(ws))
	for _, w := range ws {
		m[w] = true
	}
	return m
}

func shellKnown(w string) bool {
	return shellSearchCmds[w] || shellReadCmds[w] || shellListCmds[w] || shellNeutralCmds[w]
}

// classifyShell returns the group kind of a shell command: gkList,
// gkSearch or gkRead for read-only commands (tested in that order, so
// "ls | grep x" is a listing and "cat f | grep x" a search), else gkShell.
func classifyShell(cmd string) groupKind {
	if !shellKnown(firstShellWord(cmd)) {
		return gkShell
	}
	if strings.ContainsAny(cmd, "`") || strings.Contains(cmd, "$(") || writesFile(cmd) {
		return gkShell
	}
	var search, read, list, seen bool
	for _, seg := range splitShell(cmd) {
		f := strings.Fields(seg)
		if len(f) == 0 || shellNeutralCmds[f[0]] || strings.HasPrefix(f[0], "#") {
			continue
		}
		w := f[0]
		if !shellKnown(w) || (catHeredoc.MatchString(seg) && strings.Contains(cmd, "<<")) {
			return gkShell
		}
		for i, a := range f[1:] {
			if w == "sort" && sortOutput.MatchString(a) {
				return gkShell
			}
			if w == "find" && findActions[a] {
				// "-exec grep …" stays read-only.
				if next := i + 2; (a == "-exec" || a == "-ok") && next < len(f) && shellKnown(f[next]) {
					continue
				}
				return gkShell
			}
		}
		seen = true
		search = search || shellSearchCmds[w]
		read = read || shellReadCmds[w]
		list = list || shellListCmds[w]
	}
	switch {
	case !seen:
		return gkShell
	case list:
		return gkList
	case search:
		return gkSearch
	case read:
		return gkRead
	}
	return gkShell
}

// firstShellWord is the command's first word, after leading comment lines
// and line continuations.
func firstShellWord(cmd string) string {
	for {
		s := strings.TrimLeft(cmd, " \t\r\n")
		switch {
		case strings.HasPrefix(s, "#"):
			i := strings.IndexByte(s, '\n')
			if i < 0 {
				return ""
			}
			cmd = s[i+1:]
			continue
		case strings.HasPrefix(s, "\\\n"):
			cmd = s[2:]
			continue
		}
		end := strings.IndexAny(s, " \t\r\n|&;<>()")
		if end < 0 {
			return s
		}
		return s[:end]
	}
}

// splitShell splits a command into simple commands at unquoted |, &, ;
// and newlines.
func splitShell(cmd string) []string {
	var out []string
	var b strings.Builder
	var quote byte
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else if c == '\\' && quote == '"' && i+1 < len(cmd) {
				b.WriteByte(c)
				i++
				c = cmd[i]
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '\\' && i+1 < len(cmd):
			b.WriteByte(c)
			i++
			c = cmd[i]
		case c == '&' && (i > 0 && (cmd[i-1] == '>' || cmd[i-1] == '<') || i+1 < len(cmd) && cmd[i+1] == '>'):
			// 2>&1, <&3, &>file: a redirection, not a separator.
		case c == '|' || c == '&' || c == ';' || c == '\n':
			out = append(out, b.String())
			b.Reset()
			continue
		}
		b.WriteByte(c)
	}
	return append(out, b.String())
}

// writesFile reports an unquoted output redirection to anything but
// /dev/null (fd duplications such as 2>&1 are fine).
func writesFile(cmd string) bool {
	var quote byte
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
			continue
		case c == '\'' || c == '"':
			quote = c
			continue
		case c == '\\':
			i++
			continue
		case c != '>':
			continue
		}
		j := i + 1
		if j < len(cmd) && (cmd[j] == '>' || cmd[j] == '|') {
			j++
		}
		if j < len(cmd) && cmd[j] == '&' {
			k := j + 1
			for k < len(cmd) && (cmd[k] >= '0' && cmd[k] <= '9' || cmd[k] == '-') {
				k++
			}
			if k > j+1 {
				i = k - 1
				continue // 2>&1, >&2, >&-
			}
			j++ // ">&file" redirects both streams to a file
		}
		for j < len(cmd) && (cmd[j] == ' ' || cmd[j] == '\t') {
			j++
		}
		k := j
		for k < len(cmd) && !strings.ContainsRune(" \t\r\n|&;<>()", rune(cmd[k])) {
			k++
		}
		if strings.Trim(cmd[j:k], `'"`) != "/dev/null" {
			return true
		}
		i = k - 1
	}
	return false
}

// shellHint is the running group's hint for a shell command: "$ " and the
// command's non-empty lines, at most five ("…" after the fifth) and 300
// characters (CC KXt).
func shellHint(cmd, ellipsis string) []string {
	var lines []string
	for _, l := range strings.Split(cmd, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	lines[0] = "$ " + lines[0]
	if len(lines) > 5 {
		lines = lines[:5]
		lines[4] += ellipsis
	}
	n := 0
	for i, l := range lines {
		if r := []rune(l); n+len(r) > 300 {
			lines[i] = string(r[:max(300-n-1, 0)]) + ellipsis
			return lines[:i+1]
		}
		n += len([]rune(l)) + 1
	}
	return lines
}
