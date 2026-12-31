package builtin

import (
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	unseenEditHead    = "\n\nYou may not have seen this part of the file. Its first lines and the lines around your edit:"
	unseenEditMark    = "[your edit]"
	unseenEditContext = 3
	unseenEditColumns = 200
	unseenEditMost    = 30
)

// unseenEditNote ends the result of an Edit of a file the session has
// not seen (Claude Code 2.1.354, live, zedit): the file's first three
// lines and three lines before and after each change, with their
// numbers, unseenEditMost of them. The lines the model wrote itself are
// one "[your edit]" line, left out at the end of the file; a line it
// wrote a part of is shown.
func unseenEditNote(content, old, repl string, all bool) string {
	if old == "" || !strings.Contains(content, old) {
		return ""
	}
	split := func(s string) []string { return strings.Split(strings.TrimSuffix(s, "\n"), "\n") }
	n := 1
	if all {
		n = -1
	}
	after := strings.Replace(content, old, repl, n)
	if after == "" {
		// Nothing is left to show (Claude Code 2.1.358, live, parity
		// run oddedit2 step 72: an edit that empties the file).
		return ""
	}
	now := split(after)
	shown := make([]bool, len(now)) // the lines to list
	wrote := make([]bool, len(now)) // the lines that are the model's alone
	mark := func(set []bool, from, to int) {
		for i := max(from, 0); i < min(to, len(set)); i++ {
			set[i] = true
		}
	}
	mark(shown, 0, unseenEditContext)
	from, line := 0, 0 // the text looked at so far, and the lines it became
	for {
		at := strings.Index(content[from:], old)
		if at < 0 {
			break
		}
		at += from
		line += strings.Count(content[from:at], "\n")
		// The lines the change touches, before and after it.
		start := strings.LastIndexByte(content[:at], '\n') + 1
		end := at + len(old)
		if i := strings.IndexByte(content[end:], '\n'); i >= 0 {
			end += i
		} else {
			end = len(content)
		}
		head, tail := content[start:at], content[at+len(old):end]
		was, is := split(content[start:end]), split(head+repl+tail)
		first := 0
		for first < len(was) && first < len(is) && was[first] == is[first] {
			first++
		}
		same := 0
		for same < len(was)-first && same < len(is)-first && was[len(was)-1-same] == is[len(is)-1-same] {
			same++
		}
		after := len(is) - same
		mark(shown, line+first-unseenEditContext, line+after+unseenEditContext)
		for i, pos := 0, 0; i < len(is); i++ {
			if i >= first && i < after && pos >= len(head) && pos+len(is[i]) <= len(head)+len(repl) {
				mark(wrote, line+i, line+i+1)
			}
			pos += len(is[i]) + 1
		}
		line += strings.Count(repl, "\n")
		from = at + len(old)
		if !all {
			break
		}
	}
	var b strings.Builder
	b.WriteString(unseenEditHead)
	last, own, listed := -1, false, 0
	for i, text := range now {
		if !shown[i] {
			continue
		}
		if wrote[i] {
			own, last = true, i
			continue
		}
		if listed == unseenEditMost {
			b.WriteString("\n...")
			break
		}
		listed++
		if own {
			b.WriteString("\n" + unseenEditMark)
			own = false
		} else if i > last+1 {
			b.WriteString("\n...")
		}
		fmt.Fprintf(&b, "\n%d\t%s", i+1, unseenEditLine(text))
		last = i
	}
	if listed == 0 {
		// Every line is the model's own: no note (Claude Code 2.1.358,
		// live, parity run oddctl: an edit of a file's only line).
		return ""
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

// unseenEditAtEnd reports an Edit that only takes whole lines off the
// end of a file and leaves some: Claude Code 2.1.358 lists no lines
// for it (live, parity run oddedit2: "third line\n" taken off a file
// of four lines; nearbyLines is absent from the result).
func unseenEditAtEnd(content, old, repl string) bool {
	if repl != "" || !strings.HasSuffix(old, "\n") || !strings.HasSuffix(content, old) || len(content) == len(old) {
		return false
	}
	return strings.Index(content, old) == len(content)-len(old) && content[len(content)-len(old)-1] == '\n'
}

// maxOriginalBytes bounds the text of the file before a change that a
// result carries (file_change.original); past it clients rebuild it
// from the file and the hunks.
const maxOriginalBytes = 256 << 10

// setFileChange adds what the print stream's originalFile and
// structuredPatch need to a result's file_change: original, the file's
// text before the change as Claude Code 2.1.358 shows it ("\r\n" read
// as "\n", U+FEFF first for a file with a byte-order mark, UTF-8 or
// UTF-16; live, parity runs oddedit and oddedit2), and new_newline,
// whether the text after it ends with a newline. Nothing for a text
// past maxOriginalBytes or one that is not UTF-8.
func setFileChange(data map[string]any, enc textFileEnc, before, after string) {
	if len(before) > maxOriginalBytes || !utf8.ValidString(before) {
		return
	}
	if enc.bom || enc.utf16le {
		before = "\ufeff" + before
	}
	fc, _ := data["file_change"].(map[string]any)
	if fc == nil {
		fc = map[string]any{}
		data["file_change"] = fc
	}
	fc["original"] = before
	fc["new_newline"] = strings.HasSuffix(after, "\n")
}
