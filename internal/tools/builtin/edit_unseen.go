package builtin

import (
	"fmt"
	"strings"
	"unicode/utf16"
)

const (
	unseenEditHead    = "\n\nYou may not have seen this part of the file. Its first lines and the lines around your edit:"
	unseenEditMark    = "[your edit]"
	unseenEditContext = 3
	unseenEditColumns = 200
)

// unseenEditNote ends the result of an Edit of a file the session has
// not seen (Claude Code 2.1.354, live, zedit): the file's first three
// lines and three lines before and after the change, with their numbers.
// The lines the model wrote itself are one "[your edit]" line, left out
// at the end of the file; a line it wrote a part of is shown.
func unseenEditNote(content, old, repl string) string {
	at := strings.Index(content, old)
	if at < 0 {
		return ""
	}
	split := func(s string) []string { return strings.Split(strings.TrimSuffix(s, "\n"), "\n") }
	updated := content[:at] + repl + content[at+len(old):]
	was, now := split(content), split(updated)
	first := 0 // the first changed line
	for first < len(was) && first < len(now) && was[first] == now[first] {
		first++
	}
	same := 0 // the unchanged lines at the end
	for same < len(was)-first && same < len(now)-first && was[len(was)-1-same] == now[len(now)-1-same] {
		same++
	}
	after := len(now) - same // the first line after the change
	var b strings.Builder
	b.WriteString(unseenEditHead)
	last, own, pos := -1, false, 0
	for i, line := range now {
		start, end := pos, pos+len(line)
		pos = end + 1
		if i >= unseenEditContext && i < first-unseenEditContext {
			continue
		}
		if i >= after+unseenEditContext && i >= unseenEditContext {
			break
		}
		if i >= first && i < after && start >= at && end <= at+len(repl) {
			own, last = true, i
			continue
		}
		if own {
			b.WriteString("\n" + unseenEditMark)
			own = false
		} else if i > last+1 {
			b.WriteString("\n...")
		}
		fmt.Fprintf(&b, "\n%d\t%s", i+1, unseenEditLine(line))
		last = i
	}
	return b.String()
}

// unseenEditLine cuts a long line.
func unseenEditLine(line string) string {
	u := utf16.Encode([]rune(line))
	if len(u) <= unseenEditColumns {
		return line
	}
	return fmt.Sprintf("%s\u2026 [+%d chars]", string(utf16.Decode(u[:unseenEditColumns])), len(u)-unseenEditColumns)
}
