package app

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// The markdown pieces /copy offers, as Claude Code 2.1.337 finds them
// with marked's lexer: the top-level code blocks (fenced or indented) and
// block quotes (adjacent quotes merged), and its table normalisation
// (normalizeTablesInMarkdown).

// copyBlock is a code block or a block quote of a reply.
type copyBlock struct {
	quote bool
	lang  string
	text  string
}

var (
	mdFenceOpen  = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})[ \t]*([^ \t`]*)")
	mdQuoteLine  = regexp.MustCompile(`^ {0,3}> ?`)
	mdListItem   = regexp.MustCompile(`^ {0,3}([-*+]|\d{1,9}[.)])([ \t]|$)`)
	mdBlockStart = regexp.MustCompile("^ {0,3}(#{1,6}([ \t]|$)|`{3,}|~{3,}|([-*_][ \t]*){3,}$)")
	mdTableDelim = regexp.MustCompile(`^ {0,3}\|?[ \t]*:?-+:?[ \t]*(\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
)

func mdBlank(s string) bool { return strings.TrimSpace(s) == "" }

func mdIndent(s string) int {
	n := 0
	for _, r := range s {
		switch r {
		case ' ':
			n++
		case '\t':
			n += 4 - n%4
		default:
			return n
		}
	}
	return n
}

// mdFenceClose reports whether line closes a fence opened with fence.
func mdFenceClose(line, fence string) bool {
	t := strings.TrimRight(line, " \t")
	if mdIndent(line) > 3 {
		return false
	}
	t = strings.TrimLeft(t, " ")
	if len(t) < len(fence) || t[0] != fence[0] {
		return false
	}
	return strings.Trim(t, string(fence[0])) == ""
}

// mdSegment is a top-level block: kind "code", "quote", "table" or
// "other", over lines [start, end).
type mdSegment struct {
	kind       string
	start, end int
	lang       string
	fenced     bool
}

// mdSegments splits markdown into its top-level blocks (as far as /copy
// needs them).
func mdSegments(lines []string) []mdSegment {
	var out []mdSegment
	i := 0
	inPara, inList := false, false
	for i < len(lines) {
		ln := lines[i]
		if mdBlank(ln) {
			inPara = false
			i++
			continue
		}
		// Lines indented under a list item stay in the list.
		if inList && mdIndent(ln) > 0 && !mdListItem.MatchString(ln) {
			if m := mdFenceOpen.FindStringSubmatch(strings.TrimLeft(ln, " \t")); m != nil {
				j := i + 1
				for j < len(lines) && !mdFenceClose(strings.TrimLeft(lines[j], " \t"), m[1]) {
					j++
				}
				i = min(j+1, len(lines))
				continue
			}
			i++
			continue
		}
		inList = false
		if m := mdFenceOpen.FindStringSubmatch(ln); m != nil && !(m[1][0] == '`' && strings.Contains(ln[strings.Index(ln, m[1])+len(m[1]):], "`")) {
			j := i + 1
			for j < len(lines) && !mdFenceClose(lines[j], m[1]) {
				j++
			}
			out = append(out, mdSegment{kind: "code", start: i, end: min(j+1, len(lines)), lang: m[2], fenced: true})
			i = min(j+1, len(lines))
			inPara = false
			continue
		}
		if !inPara && mdIndent(ln) >= 4 {
			j := i + 1
			last := i
			for j < len(lines) && (mdBlank(lines[j]) || mdIndent(lines[j]) >= 4) {
				if !mdBlank(lines[j]) {
					last = j
				}
				j++
			}
			out = append(out, mdSegment{kind: "code", start: i, end: last + 1})
			i = last + 1
			continue
		}
		if mdQuoteLine.MatchString(ln) {
			j := i + 1
			for j < len(lines) && !mdBlank(lines[j]) && (mdQuoteLine.MatchString(lines[j]) || !mdBlockStart.MatchString(lines[j])) {
				j++
			}
			out = append(out, mdSegment{kind: "quote", start: i, end: j})
			i = j
			inPara = false
			continue
		}
		if mdListItem.MatchString(ln) {
			inList, inPara = true, false
			out = append(out, mdSegment{kind: "other", start: i, end: i + 1})
			i++
			continue
		}
		if !inPara && strings.Contains(ln, "|") && i+1 < len(lines) && mdTableDelim.MatchString(lines[i+1]) &&
			len(mdCells(ln)) == len(mdCells(lines[i+1])) {
			j := i + 2
			for j < len(lines) && !mdBlank(lines[j]) && !mdBlockStart.MatchString(lines[j]) && !mdQuoteLine.MatchString(lines[j]) {
				j++
			}
			out = append(out, mdSegment{kind: "table", start: i, end: j})
			i = j
			continue
		}
		inPara = !mdBlockStart.MatchString(ln)
		out = append(out, mdSegment{kind: "other", start: i, end: i + 1})
		i++
	}
	return out
}

// copyBlocksOf lists the code blocks and block quotes of md, in order;
// quotes with only blank lines between them are one quote.
func copyBlocksOf(md string) []copyBlock {
	lines := strings.Split(md, "\n")
	var out []copyBlock
	quote := -1 // index in out of the quote that may continue
	for _, s := range mdSegments(lines) {
		switch s.kind {
		case "code":
			quote = -1
			body := lines[s.start:s.end]
			if s.fenced {
				ind := mdIndent(body[0])
				body = body[1:]
				if len(body) > 0 && s.end <= len(lines) && s.end-s.start > 1 && mdFenceClose(lines[s.end-1], mdFenceOpen.FindStringSubmatch(lines[s.start])[1]) {
					body = body[:len(body)-1]
				}
				trimmed := make([]string, len(body))
				for k, b := range body {
					trimmed[k] = mdDedent(b, ind)
				}
				out = append(out, copyBlock{lang: s.lang, text: strings.TrimRight(strings.Join(trimmed, "\n"), "\n")})
			} else {
				trimmed := make([]string, len(body))
				for k, b := range body {
					trimmed[k] = mdDedent(b, 4)
				}
				out = append(out, copyBlock{text: strings.TrimRight(strings.Join(trimmed, "\n"), "\n")})
			}
		case "quote":
			var q []string
			for _, b := range lines[s.start:s.end] {
				q = append(q, mdQuoteLine.ReplaceAllString(b, ""))
			}
			text := strings.TrimRightFunc(regexp.MustCompile(`^\s*\n`).ReplaceAllString(strings.Join(q, "\n"), ""), isSpace)
			if text == "" {
				continue
			}
			if quote >= 0 {
				out[quote].text += "\n\n" + text
				continue
			}
			out = append(out, copyBlock{quote: true, text: text})
			quote = len(out) - 1
		default:
			quote = -1
		}
	}
	return out
}

func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' || r == '\v'
}

// mdDedent removes up to n columns of indentation.
func mdDedent(s string, n int) string {
	for n > 0 && s != "" {
		switch s[0] {
		case ' ':
			s, n = s[1:], n-1
		case '\t':
			s, n = s[1:], n-4
		default:
			return s
		}
	}
	return s
}

// mdCells splits a table row into its cells.
func mdCells(row string) []string {
	row = strings.TrimSpace(row)
	row = strings.TrimPrefix(row, "|")
	if strings.HasSuffix(row, "|") && !strings.HasSuffix(row, `\|`) {
		row = row[:len(row)-1]
	}
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(row); i++ {
		if row[i] == '\\' && i+1 < len(row) && row[i+1] == '|' {
			cur.WriteString(`\|`)
			i++
			continue
		}
		if row[i] == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(row[i])
	}
	return append(cells, strings.TrimSpace(cur.String()))
}

// normalizeTables re-draws every top-level table with padded columns,
// as Claude Code's /copy does (normalizeTablesInMarkdown).
func normalizeTables(md string) string {
	lines := strings.Split(md, "\n")
	segs := mdSegments(lines)
	var out []string
	at := 0
	for _, s := range segs {
		if s.kind != "table" {
			continue
		}
		out = append(out, lines[at:s.start]...)
		out = append(out, mdTable(lines[s.start:s.end])...)
		at = s.end
	}
	if at == 0 {
		return md
	}
	out = append(out, lines[at:]...)
	return strings.Join(out, "\n")
}

// mdTable is Claude Code's tableTokenToMarkdown.
func mdTable(rows []string) []string {
	header := mdCells(rows[0])
	n := len(header)
	var align []string
	for _, d := range mdCells(rows[1]) {
		l, r := strings.HasPrefix(d, ":"), strings.HasSuffix(d, ":")
		switch {
		case l && r:
			align = append(align, "center")
		case r:
			align = append(align, "right")
		case l:
			align = append(align, "left")
		default:
			align = append(align, "")
		}
	}
	grid := [][]string{header}
	for _, r := range rows[2:] {
		c := mdCells(r)
		row := make([]string, n)
		copy(row, c)
		grid = append(grid, row)
	}
	for _, r := range grid {
		for i, c := range r {
			c = strings.ReplaceAll(c, `\|`, "|")
			c = strings.ReplaceAll(c, "|", `\|`)
			r[i] = strings.NewReplacer("\r", " ", "\n", " ").Replace(c)
		}
	}
	w := make([]int, n)
	for i := range w {
		w[i] = 3
		for _, r := range grid {
			if i < len(r) {
				w[i] = max(w[i], ansi.StringWidth(r[i]))
			}
		}
	}
	line := func(r []string) string {
		parts := make([]string, n)
		for i := range parts {
			c := ""
			if i < len(r) {
				c = r[i]
			}
			parts[i] = c + strings.Repeat(" ", max(0, w[i]-ansi.StringWidth(c)))
		}
		return "| " + strings.Join(parts, " | ") + " |"
	}
	delim := make([]string, n)
	for i := range delim {
		a := ""
		if i < len(align) {
			a = align[i]
		}
		switch a {
		case "center":
			delim[i] = ":" + strings.Repeat("-", w[i]-2) + ":"
		case "right":
			delim[i] = strings.Repeat("-", w[i]-1) + ":"
		case "left":
			delim[i] = ":" + strings.Repeat("-", w[i]-1)
		default:
			delim[i] = strings.Repeat("-", w[i])
		}
	}
	out := []string{line(grid[0]), "| " + strings.Join(delim, " | ") + " |"}
	for _, r := range grid[1:] {
		out = append(out, line(r))
	}
	return out
}
