package transcript

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Markdown is read the way Claude Code reads it, not as CommonMark: its
// lexer is the JavaScript library "marked" with a few changes of its own
// (no strikethrough, no link reference definitions, no entities, tables
// left as text when a row has more cells than the header, emphasis next
// to CJK punctuation). The blocks below follow marked's rules one by one,
// oddities included, because they decide what an answer looks like: which
// lines belong to a list item, where a blank row is drawn, what a loose
// list keeps. Checked against 470 snippets drawn by Claude Code 2.1.358
// (testdata/md358.json, scripts/parity/gen-oddmd.py).

type mdKind uint8

const (
	mdSpace mdKind = iota
	mdPara         // a paragraph at the top level
	mdText         // text inside a list item
	mdHeading
	mdCode
	mdRule
	mdQuote
	mdList
	mdHTML
	mdTable
)

type mdAlign uint8

const (
	mdAlignNone mdAlign = iota
	mdAlignLeft
	mdAlignCenter
	mdAlignRight
)

// mdBlock is one block token. raw is the source it covers.
type mdBlock struct {
	kind  mdKind
	raw   string
	text  string // paragraph, text, heading, code, HTML
	level int    // heading
	lang  string // code: the fence's whole info string
	open  bool   // code: the fence is not closed
	kids  []*mdBlock

	ordered bool // list
	start   int
	items   []mdItem

	align []mdAlign // table
	cells [][]string
}

type mdItem struct {
	raw        string
	task, done bool
	kids       []*mdBlock
}

// mdMaxDepth bounds containers in containers (quotes, lists).
const mdMaxDepth = 40

// ---- lines ----

func lineLen(s string) int {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return i
	}
	return len(s)
}

// leadSpaces is the number of spaces s starts with.
func leadSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func runOf(s string, c byte) int {
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

func blankString(s string) bool { return strings.TrimSpace(s) == "" }

// trimIndent3 drops up to three leading spaces; ok is false when there are
// more.
func trimIndent3(s string) (string, bool) {
	n := leadSpaces(s)
	return s[n:], n <= 3
}

// blankRun is the length of the blank lines s starts with.
func blankRun(s string) int {
	n := 0
	for {
		i := n
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i == len(s) {
			return i
		}
		if s[i] != '\n' {
			return n
		}
		n = i + 1
	}
}

func isRule(line string) bool {
	s, ok := trimIndent3(line)
	if !ok || s == "" || (s[0] != '-' && s[0] != '_' && s[0] != '*') {
		return false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case s[0]:
			n++
		case ' ', '\t':
		default:
			return false
		}
	}
	return n >= 3
}

// headingLine reads an ATX heading: its level (0: none) and text.
func headingLine(line string) (int, string) {
	s, ok := trimIndent3(line)
	if !ok {
		return 0, ""
	}
	n := runOf(s, '#')
	if n < 1 || n > 6 || (n < len(s) && s[n] != ' ' && s[n] != '\t') {
		return 0, ""
	}
	text := strings.TrimSpace(s[n:])
	if strings.HasSuffix(text, "#") {
		if t := strings.TrimRight(text, "#"); t == "" || strings.HasSuffix(t, " ") {
			text = strings.TrimSpace(t)
		}
	}
	return n, text
}

func isQuoteLine(line string) bool {
	s, ok := trimIndent3(line)
	return ok && strings.HasPrefix(s, ">")
}

// isCodeIndent reports a line indented as code (four columns).
func isCodeIndent(line string) bool {
	n := leadSpaces(line)
	if n >= 4 {
		return len(line) > 4
	}
	return n < len(line)-1 && line[n] == '\t'
}

// bullet reads a list marker at the start of line (after at most maxIndent
// spaces): the marker's end, its bullet character ('.' or ')' for a
// number) and the number. The marker is followed by a blank or the end.
func bullet(line string, maxIndent int) (end int, kind byte, num int, ok bool) {
	i := leadSpaces(line)
	if i > maxIndent || i >= len(line) {
		return 0, 0, 0, false
	}
	switch c := line[i]; {
	case c == '-' || c == '*' || c == '+':
		kind = c
		i++
	case c >= '0' && c <= '9':
		d := i
		for i < len(line) && i-d < 9 && line[i] >= '0' && line[i] <= '9' {
			num = num*10 + int(line[i]-'0')
			i++
		}
		if i >= len(line) || (line[i] != '.' && line[i] != ')') {
			return 0, 0, 0, false
		}
		kind = line[i]
		i++
	default:
		return 0, 0, 0, false
	}
	if i < len(line) && line[i] != ' ' && line[i] != '\t' {
		return 0, 0, 0, false
	}
	return i, kind, num, true
}

// ---- HTML ----

const mdTags = `address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|fieldset|figcaption|figure|footer|form|frame|frameset|h[1-6]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|meta|nav|noframes|ol|optgroup|option|p|param|search|section|summary|table|tbody|td|tfoot|th|thead|title|tr|track|ul`

const mdAttr = `(?:\s+[a-zA-Z:_][\w.:-]*(?:\s*=\s*"[^"\n]*"|\s*=\s*'[^'\n]*'|\s*=\s*[^\s"'=<>` + "`" + `]+)?)*`

var (
	// mdHTMLStops is the HTML that ends a paragraph.
	mdHTMLStops = regexp.MustCompile(`(?i)^(?:</?(?:` + mdTags + `)(?: |/?>|$)|<(?:script|pre|style|textarea|!--))`)
	mdHTMLRaw   = regexp.MustCompile(`(?i)^<(script|pre|style|textarea)(?:\s|>)`)
	mdHTMLTag   = regexp.MustCompile(`(?i)^</?(?:` + mdTags + `)(?: |\n|/?>)`)
	mdHTMLOpen  = regexp.MustCompile(`(?i)^<([a-z][\w-]*)` + mdAttr + ` */?>[ \t]*(?:\n|$)`)
	mdHTMLClose = regexp.MustCompile(`(?i)^</([a-z][\w-]*)\s*>[ \t]*(?:\n|$)`)
	mdHTMLDecl  = regexp.MustCompile(`^<![a-zA-Z]`)
	mdHTMLInl   = regexp.MustCompile(`^(?:</[a-zA-Z][\w:-]*\s*>|<[a-zA-Z][\w-]*` + mdAttr + `\s*/?>|<![a-zA-Z]+\s[^>]*>)`)
)

// htmlBlock is the length of the HTML block s starts with (0: none).
func htmlBlock(s string) int {
	t, ok := trimIndent3(s)
	if !ok || !strings.HasPrefix(t, "<") {
		return 0
	}
	off := len(s) - len(t)
	// until: up to the end marker and the line breaks after it.
	until := func(from int, end string, line bool) int {
		i := strings.Index(t[from:], end)
		if i < 0 {
			return len(s)
		}
		n := from + i + len(end)
		if line {
			n += lineLen(t[n:])
		}
		return off + n + runOf(t[n:], '\n')
	}
	if m := mdHTMLRaw.FindStringSubmatchIndex(t); m != nil {
		end := "</" + t[m[2]:m[3]] + ">"
		if i := strings.Index(t[m[3]:], end); i >= 0 {
			n := m[3] + i + len(end)
			n += lineLen(t[n:])
			if n < len(t) {
				return off + n + runOf(t[n:], '\n')
			}
		}
		return len(s)
	}
	switch {
	case strings.HasPrefix(t, "<!--"):
		if strings.HasPrefix(t, "<!-->") {
			return until(4, ">", true)
		}
		return until(4, "-->", true)
	case strings.HasPrefix(t, "<?"):
		return until(2, "?>", false)
	case strings.HasPrefix(t, "<![CDATA["):
		return until(9, "]]>", false)
	case mdHTMLDecl.MatchString(t):
		return until(3, ">", false)
	}
	raw := func(name string) bool {
		switch strings.ToLower(name) {
		case "script", "pre", "style", "textarea":
			return true
		}
		return false
	}
	if !mdHTMLTag.MatchString(t) {
		m := mdHTMLOpen.FindStringSubmatch(t)
		if m == nil {
			m = mdHTMLClose.FindStringSubmatch(t)
		}
		if m == nil || raw(m[1]) {
			return 0
		}
	}
	// To the next blank line, with all the blank lines there.
	for i := 0; i < len(t); {
		nl := strings.IndexByte(t[i:], '\n')
		if nl < 0 {
			break
		}
		i += nl + 1
		if n := blankRun(t[i:]); n > 0 {
			if i+n < len(t) || t[len(t)-1] == '\n' {
				return off + i + n
			}
			break
		}
	}
	return len(s)
}

// ---- paragraphs and headings ----

// fenceLine reads an opening code fence: its marker ("" when there is
// none), the indentation and the info string.
func fenceLine(line string) (mark string, indent int, info string) {
	s, ok := trimIndent3(line)
	if !ok || s == "" || (s[0] != '`' && s[0] != '~') {
		return "", 0, ""
	}
	n := runOf(s, s[0])
	if n < 3 || (s[0] == '`' && strings.IndexByte(s[n:], '`') >= 0) {
		return "", 0, ""
	}
	return s[:n], len(line) - len(s), strings.TrimSpace(s[n:])
}

// closesFence reports the line that closes a fence opened with mark.
func closesFence(line, mark string) bool {
	s, ok := trimIndent3(line)
	return ok && mark != "" && strings.HasPrefix(s, mark) && strings.TrimRight(strings.TrimLeft(s[len(mark):], "~`"), " ") == ""
}

// stopsParagraph reports a line that ends the paragraph before it. last:
// the line has no line break yet (a fence needs one).
func stopsParagraph(line string, last bool) bool {
	if line == "" || (!last && strings.Trim(line, " ") == "") {
		return true
	}
	s, ok := trimIndent3(line)
	if !ok || s == "" {
		return false
	}
	switch c := s[0]; c {
	case '>':
		return true
	case '#':
		n, _ := headingLine(line)
		return n > 0
	case '`', '~':
		mark, _, _ := fenceLine(line)
		return mark != "" && !last
	case '<':
		return len(s) == len(line) && mdHTMLStops.MatchString(s)
	case '-', '*', '+', '_':
		return isRule(line) || (c != '_' && len(s) > 1 && s[1] == ' ')
	case '1':
		return len(s) > 2 && (s[1] == '.' || s[1] == ')') && s[2] == ' '
	}
	return false
}

// paragraph is the length of the paragraph s starts with (without its last
// line break). tables: a table ends it.
func paragraph(s string, tables bool) int {
	n := lineLen(s)
	if n == 0 {
		return 0
	}
	for n < len(s) {
		rest := s[n+1:]
		l := lineLen(rest)
		if stopsParagraph(rest[:l], l == len(rest)) || (tables && tableStart(rest) > 0) {
			break
		}
		n += 1 + l
	}
	return n
}

// underlined reads a setext heading: the length it covers, its text and
// level (0: none).
func underlined(s string) (n int, text string, level int) {
	stop := func(line string, more bool) bool {
		if _, _, _, ok := bullet(line, 0); ok && strings.IndexByte(line, ' ') > 0 {
			return true
		}
		t, ok := trimIndent3(line)
		if !ok || isCodeIndent(line) {
			return true
		}
		if t == "" {
			return false
		}
		switch t[0] {
		case '`', '~':
			return runOf(t, t[0]) >= 3
		case '>', '#':
			return true
		case '<':
			i := strings.IndexByte(t, '>')
			return more && i > 1 && i == len(t)-1
		}
		return more && strings.IndexByte(t, '|') >= 0 && strings.Trim(t, "|:- ") == ""
	}
	i := lineLen(s)
	if i == 0 || i == len(s) || stop(s[:i], true) {
		return 0, "", 0
	}
	for i < len(s) {
		rest := s[i+1:]
		l := lineLen(rest)
		line := rest[:l]
		if t, ok := trimIndent3(line); ok && t != "" && (t[0] == '=' || t[0] == '-') && strings.TrimRight(t[runOf(t, t[0]):], " ") == "" {
			level = 1
			if t[0] == '-' {
				level = 2
			}
			end := i + 1 + l
			return end + runOf(s[end:], '\n'), s[:i], level
		}
		if blankString(line) || stop(line, l < len(rest)) {
			break
		}
		i += 1 + l
	}
	return 0, "", 0
}

// ---- tables ----

var mdTableRule = regexp.MustCompile(`^ {0,3}((?:\| *)?:?-+:? *(?:\| *:?-+:? *)*(?:\| *)?)$`)

// tableStart is the length of a table's first two lines at the start of s
// (0: no table).
func tableStart(s string) int {
	h := lineLen(s)
	if h == len(s) || strings.Trim(s[:h], " ") == "" {
		return 0
	}
	rest := s[h+1:]
	d := lineLen(rest)
	if d == 0 || strings.IndexByte(rest[:d], '-') < 0 || !mdTableRule.MatchString(rest[:d]) {
		return 0
	}
	return h + 1 + d
}

// table reads the table s starts with, nil when there is none.
func table(s string) *mdBlock {
	n := tableStart(s)
	if n == 0 {
		return nil
	}
	h := lineLen(s)
	rule := strings.TrimLeft(s[h+1:n], " ")
	if !strings.ContainsAny(rule, "|:") {
		return nil
	}
	rule = strings.TrimSuffix(strings.TrimRight(strings.TrimPrefix(rule, "|"), " "), "|")
	b := &mdBlock{kind: mdTable}
	for _, c := range strings.Split(rule, "|") {
		c = strings.TrimSpace(c)
		l, r := strings.HasPrefix(c, ":"), strings.HasSuffix(c, ":")
		switch {
		case l && r:
			b.align = append(b.align, mdAlignCenter)
		case r:
			b.align = append(b.align, mdAlignRight)
		case l:
			b.align = append(b.align, mdAlignLeft)
		default:
			b.align = append(b.align, mdAlignNone)
		}
	}
	head := tableCells(s[:h])
	if len(head) != len(b.align) {
		return nil
	}
	b.cells = append(b.cells, head)
	extra := false
	for n < len(s) {
		rest := s[n+1:]
		l := lineLen(rest)
		line := rest[:l]
		if strings.Trim(line, " ") == "" || isCodeIndent(line) || stopsParagraph(line, l == len(rest)) {
			break
		}
		row := tableCells(line)
		extra = extra || len(row) > len(head)
		for len(row) < len(head) {
			row = append(row, "")
		}
		b.cells = append(b.cells, row)
		n += 1 + l
	}
	if extra {
		// A row with more cells than the header would lose them: Claude
		// Code draws the lines as they were written.
		return &mdBlock{kind: mdPara, raw: s[:n], text: s[:n]}
	}
	b.raw = s[:n+runOf(s[n:], '\n')]
	return b
}

// tableCells splits a row at its pipes: not at `\|`, nor inside a code
// span.
func tableCells(row string) []string {
	var cells []string
	start := 0
	for i := 0; i < len(row); i++ {
		switch row[i] {
		case '\\':
			i++
		case '`':
			n := runOf(row[i:], '`')
			if end := codeSpanEnd(row[i:], n); end > 0 {
				i += end - 1
			} else {
				i += n - 1
			}
		case '|':
			cells = append(cells, row[start:i])
			start = i + 1
		}
	}
	cells = append(cells, row[start:])
	if blankString(cells[0]) {
		cells = cells[1:]
	}
	if len(cells) > 0 && blankString(cells[len(cells)-1]) {
		cells = cells[:len(cells)-1]
	}
	for i, c := range cells {
		cells[i] = strings.ReplaceAll(strings.TrimSpace(c), `\|`, "|")
	}
	return cells
}

// ---- blocks ----

// lexBlocks reads the blocks of s. top: paragraphs are paragraphs; inside
// a list item each line is text.
func lexBlocks(s string, top bool, depth int) []*mdBlock {
	var out []*mdBlock
	last := func() *mdBlock {
		if len(out) == 0 {
			return nil
		}
		return out[len(out)-1]
	}
	add := func(b *mdBlock) {
		out = append(out, b)
		s = s[min(len(b.raw), len(s)):]
	}
	for s != "" {
		if n := blankRun(s); n > 0 {
			if l := last(); n == 1 && l != nil {
				l.raw += "\n"
				s = s[1:]
			} else {
				add(&mdBlock{kind: mdSpace, raw: s[:n]})
			}
			continue
		}
		line := s[:lineLen(s)]
		if isCodeIndent(line) {
			b := indentedCode(s)
			if l := last(); l != nil && (l.kind == mdPara || l.kind == mdText) {
				l.raw += b.raw
				l.text += "\n" + b.text
				s = s[len(b.raw):]
			} else {
				add(b)
			}
			continue
		}
		if mark, indent, info := fenceLine(line); mark != "" {
			add(fencedCode(s, mark, indent, info))
			continue
		}
		if n, text := headingLine(line); n > 0 {
			end := len(line) + runOf(s[len(line):], '\n')
			add(&mdBlock{kind: mdHeading, raw: s[:end], level: n, text: text})
			continue
		}
		if isRule(line) {
			add(&mdBlock{kind: mdRule, raw: line})
			continue
		}
		if depth < mdMaxDepth {
			if isQuoteLine(line) {
				add(quoteBlock(s, depth))
				continue
			}
			if _, _, _, ok := bullet(line, 3); ok {
				add(listBlock(s, depth))
				continue
			}
		}
		if n := htmlBlock(s); n > 0 {
			add(&mdBlock{kind: mdHTML, raw: s[:n], text: s[:n]})
			continue
		}
		if b := table(s); b != nil {
			add(b)
			continue
		}
		if n, text, level := underlined(s); level > 0 {
			add(&mdBlock{kind: mdHeading, raw: s[:n], level: level, text: text})
			continue
		}
		if top {
			n := paragraph(s, true)
			add(&mdBlock{kind: mdPara, raw: s[:n], text: s[:n]})
			continue
		}
		if l := last(); l != nil && l.kind == mdText {
			l.raw += line
			l.text += "\n" + line
			s = s[len(line):]
		} else {
			add(&mdBlock{kind: mdText, raw: line, text: line})
		}
	}
	return out
}

func indentedCode(s string) *mdBlock {
	var b strings.Builder
	n := 0
	for n < len(s) {
		l := lineLen(s[n:])
		line := s[n : n+l]
		if !isCodeIndent(line) {
			break
		}
		for {
			b.WriteString(outdentCode(line))
			n += l
			if n == len(s) {
				break
			}
			b.WriteByte('\n')
			n++
			l = lineLen(s[n:])
			line = s[n : n+l]
			if l == 0 && n == len(s) || !blankString(line) {
				break
			}
		}
	}
	return &mdBlock{kind: mdCode, raw: s[:n], text: strings.TrimRight(b.String(), "\n")}
}

// outdentCode takes one level of code indentation off a line.
func outdentCode(line string) string {
	n := leadSpaces(line)
	if n <= 3 && n < len(line) && line[n] == '\t' {
		return line[n+1:]
	}
	return line[min(n, 4):]
}

func fencedCode(s, mark string, indent int, info string) *mdBlock {
	b := &mdBlock{kind: mdCode, lang: info, open: true}
	n := lineLen(s)
	var text strings.Builder
	first := true
	for n < len(s) {
		n++
		l := lineLen(s[n:])
		line := s[n : n+l]
		if closesFence(line, mark) {
			n += l
			b.open = false
			break
		}
		if n == len(s) {
			break // the line break at the end of the source
		}
		if !first {
			text.WriteByte('\n')
		}
		first = false
		text.WriteString(outdentFence(line, indent))
		n += l
	}
	b.raw, b.text = s[:n], text.String()
	return b
}

// outdentFence takes the fence's own indentation off a line that has it.
func outdentFence(line string, indent int) string {
	if leadSpaces(line) >= indent {
		return line[indent:]
	}
	return line
}

// quoteExtent is the length of the quote s starts with: quoted lines and
// the lines that continue their paragraph.
func quoteExtent(s string) int {
	n := 0
	for n < len(s) {
		l := lineLen(s[n:])
		if !isQuoteLine(s[n : n+l]) {
			break
		}
		gt := n + strings.IndexByte(s[n:], '>') + 1
		if gt < len(s) && s[gt] == ' ' {
			gt++
		}
		if p := paragraph(s[gt:], false); p > 0 {
			n = gt + p
		} else {
			n = gt
		}
		if n < len(s) {
			n++ // the line break
		}
	}
	return n
}

func quoteBlock(s string, depth int) *mdBlock {
	b := &mdBlock{kind: mdQuote}
	lines := strings.Split(strings.TrimRight(s[:quoteExtent(s)], "\n"), "\n")
	var raw string
	firstPart := true
	for len(lines) > 0 {
		inQuote := false
		i := 0
		for ; i < len(lines); i++ {
			if isQuoteLine(lines[i]) {
				inQuote = true
			} else if inQuote {
				break
			}
		}
		part := lines[:i]
		lines = lines[i:]
		if firstPart {
			raw = strings.Join(part, "\n")
		} else {
			raw += "\n" + strings.Join(part, "\n")
		}
		firstPart = false
		text := make([]string, len(part))
		for k, l := range part {
			switch t, _ := trimIndent3(l); {
			case isQuoteLine(l):
				t = t[1:]
				if t != "" && (t[0] == ' ' || t[0] == '\t') {
					t = t[1:]
				}
				text[k] = t
			case k > 0 && t != "" && (t[0] == '=' || t[0] == '-') && strings.TrimRight(t[runOf(t, t[0]):], " ") == "":
				text[k] = "    " + t // not the underline of a heading
			default:
				text[k] = l
			}
		}
		kids := lexBlocks(strings.Join(text, "\n"), true, depth+1)
		if n := len(b.kids); n > 0 && len(kids) > 0 && b.kids[n-1].kind == mdPara && (kids[0].kind == mdPara || kids[0].kind == mdTable) {
			// Lines that continue the paragraph without the marker.
			l := b.kids[n-1]
			l.text += "\n" + strings.TrimRight(kids[0].raw, "\n")
			l.raw += "\n" + kids[0].raw
			kids = kids[1:]
		}
		b.kids = append(b.kids, kids...)
		if len(lines) == 0 || len(b.kids) == 0 {
			break
		}
		l := b.kids[len(b.kids)-1]
		if l.kind == mdCode {
			break
		}
		if l.kind != mdQuote && l.kind != mdList || depth+1 >= mdMaxDepth {
			continue
		}
		// The rest may continue the container the part ended in.
		more := l.raw + "\n" + strings.Join(lines, "\n")
		raw = raw[:max(len(raw)-len(l.raw), 0)]
		if l.kind == mdQuote {
			nb := quoteBlock(more, depth+1)
			b.kids[len(b.kids)-1] = nb
			raw += nb.raw
			break
		}
		if _, _, _, ok := bullet(more[:lineLen(more)], 3); !ok {
			raw += l.raw
			break
		}
		nb := listBlock(more, depth+1)
		b.kids[len(b.kids)-1] = nb
		raw += nb.raw
		lines = strings.Split(more[min(len(nb.raw), len(more)):], "\n")
		if len(lines) == 1 && lines[0] == "" {
			break
		}
		if len(nb.raw) <= len(l.raw) && lines[0] == "" {
			lines = lines[1:]
			raw += "\n"
		}
	}
	b.raw = s[:min(len(raw), len(s))]
	return b
}

func listBlock(s string, depth int) *mdBlock {
	_, kind, num, _ := bullet(s[:lineLen(s)], 3)
	b := &mdBlock{kind: mdList, ordered: kind == '.' || kind == ')', start: num}
	total := 0
	for total < len(s) {
		src := s[total:]
		ll := lineLen(src)
		first := src[:ll]
		mark, k, _, ok := bullet(first, 3)
		if !ok || k != kind || isRule(first) {
			break
		}
		n := min(ll+1, len(src)) // raw
		line := first[mark:]
		// Tabs after the marker are three columns each.
		rest := line
		tabs := runOf(line, '\t')
		line = strings.Repeat("   ", tabs) + line[tabs:]
		blank := blankString(line)
		var text strings.Builder
		indent := 0
		if blank {
			indent = mark + 1
		} else {
			indent = leadSpaces(rest)
			if indent > 4 {
				indent = 1
			}
			text.WriteString(line[min(indent, len(line)):])
			indent += mark
		}
		next := src[n:]
		next = next[:lineLen(next)]
		if blank && strings.Trim(next, " \t") == "" {
			// An empty item, ended by the blank line after it.
			n = min(n+len(next)+1, len(src))
		} else {
			ind := min(3, indent-1)
			for n < len(src) {
				rawLine := src[n:]
				rawLine = rawLine[:lineLen(rawLine)]
				if itemStops(rawLine, ind) {
					break
				}
				flat := strings.ReplaceAll(rawLine, "\t", "    ")
				if leadSpaces(flat) >= indent && !blankString(flat) || blankString(rawLine) {
					text.WriteString("\n" + flat[min(indent, len(flat)):])
				} else {
					if blank || leadSpaces(strings.ReplaceAll(line, "\t", "    ")) >= 4 || itemLast(line, ind) {
						break
					}
					text.WriteString("\n" + rawLine)
				}
				if !blank && blankString(rawLine) {
					blank = true
				}
				n = min(n+len(rawLine)+1, len(src))
				line = flat[min(indent, len(flat)):]
			}
		}
		it := mdItem{raw: src[:n]}
		body := text.String()
		if len(body) >= 4 && body[0] == '[' && body[2] == ']' && body[3] == ' ' && strings.IndexByte(" xX", body[1]) >= 0 {
			it.task, it.done = true, body[1] != ' '
			body = strings.TrimLeft(body[3:], " ")
		}
		total += n
		if total >= len(s) || !moreItems(s[total:], kind) {
			it.raw = strings.TrimRight(it.raw, " \t\n")
			body = strings.TrimRight(body, " \t\n")
		}
		it.kids = lexBlocks(strings.TrimPrefix(body, "\n"), false, depth+1)
		b.items = append(b.items, it)
	}
	b.raw = strings.TrimRight(s[:total], " \t\n")
	return b
}

// moreItems reports that the list goes on at s.
func moreItems(s string, kind byte) bool {
	line := s[:lineLen(s)]
	_, k, _, ok := bullet(line, 3)
	return ok && k == kind && !isRule(line)
}

// itemStops reports a line that ends a list item: at most ind spaces, then
// a fence, a heading, HTML, a marker or a rule.
func itemStops(line string, ind int) bool {
	n := leadSpaces(line)
	if n > ind || n == len(line) {
		return false
	}
	s := line[n:]
	if itemLast(line, ind) || (s[0] == '<' && itemHTML(s)) {
		return true
	}
	_, _, _, ok := bullet(line, ind)
	return ok
}

// itemLast is the part of itemStops that also keeps the next line from
// continuing this one.
func itemLast(line string, ind int) bool {
	n := leadSpaces(line)
	if n > ind || n == len(line) {
		return false
	}
	s := line[n:]
	return s[0] == '#' || strings.HasPrefix(s, "```") || strings.HasPrefix(s, "~~~") || isRule(s)
}

func itemHTML(s string) bool {
	return strings.HasPrefix(s, "<!--") || (len(s) > 1 && (s[1]|0x20) >= 'a' && (s[1]|0x20) <= 'z' && strings.IndexByte(s, '>') > 0)
}

// ---- inline ----

type mdInlineKind uint8

const (
	inText mdInlineKind = iota
	inCode
	inStrong
	inEm
	inBreak
	inLink
	inImage
	inURL
)

type mdInline struct {
	kind  mdInlineKind
	text  string // text, code; an image's label; a URL as written
	href  string
	title string
	kids  []mdInline
}

// mdFuel bounds the work of one text's inline Markdown: a text made of
// unmatched openers would otherwise be read once for each of them. When it
// is used up, the rest is text.
const mdFuel = 1 << 21

type inlineLexer struct{ fuel int }

func lexInline(s string) []mdInline {
	x := &inlineLexer{fuel: mdFuel}
	return x.lex(s, false, 0)
}

func (x *inlineLexer) spend(n int) bool {
	x.fuel -= n
	return x.fuel > 0
}

var (
	mdMask = regexp.MustCompile(`\[[^\[\]]*\]\((?:\\[\s\S]|[^\\()]|\((?:\\[\s\S]|[^\\()])*\))*\)|` + "`[^`]*`" + `|<[^<>]*>`)
	mdAuto = regexp.MustCompile(`^<([a-zA-Z][a-zA-Z0-9+.-]{1,31}:[^\s\x00-\x1f<>]*|[a-zA-Z0-9.!#$%&'*+/=?^_` + "`" + `{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9.-]*[a-zA-Z0-9])?)>`)
	mdURL  = regexp.MustCompile(`^(?:(?:ftp|https?)://|www\.)(?:[a-zA-Z0-9\-]+\.?)+[^\s<]*`)
)

// nbspEntity: the only entities drawn as what they stand for, in running
// text (not in code, HTML or a link's label); every other one is text
// (Claude Code 2.1.358, live).
var nbspEntity = strings.NewReplacer("&nbsp;", " ", "&#160;", " ")

func isASCIIPunct(c byte) bool {
	return c > ' ' && c < 0x7f && !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z')
}

// unescapeMD drops the backslash of an escaped punctuation character.
func unescapeMD(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func (x *inlineLexer) lex(s string, inside bool, depth int) []mdInline {
	var out []mdInline
	var plain strings.Builder // text not in out yet
	flush := func() {
		if plain.Len() > 0 {
			out = append(out, mdInline{kind: inText, text: plain.String()})
			plain.Reset()
		}
	}
	text := func(t string) { plain.WriteString(t) }
	emit := func(t mdInline) {
		flush()
		out = append(out, t)
	}
	var runs *delimRuns
	prev := rune(0) // the character before, when it was plain text
	for i := 0; i < len(s); {
		p := prev
		prev = 0
		rest := s[i:]
		if x.fuel <= 0 || depth > mdMaxDepth {
			text(rest)
			break
		}
		switch c := rest[0]; c {
		case '\\':
			if len(rest) > 1 && isASCIIPunct(rest[1]) {
				text(rest[1:2])
				i += 2
				continue
			}
			if len(rest) > 1 && rest[1] == '\n' && !blankString(rest[2:]) {
				emit(mdInline{kind: inBreak})
				i += 2
				continue
			}
		case '<':
			if n := inlineTag(rest); n > 0 {
				x.spend(n)
				text(rest[:n])
				i += n
				continue
			}
			if len(rest) > 1 && (rest[1] == '!' || rest[1] == '?') {
				x.spend(len(rest) / 8) // searched for its end
			}
			if m := mdAuto.FindStringSubmatch(rest); m != nil {
				href := m[1]
				if !strings.Contains(href, ":") {
					href = "mailto:" + href
				}
				emit(mdInline{kind: inURL, text: m[1], href: href})
				i += len(m[0])
				continue
			}
		case '!', '[':
			if n, tok, ok := x.link(rest, depth); ok {
				emit(tok)
				i += n
				continue
			}
		case '*', '_':
			if runs == nil {
				runs = newDelimRuns(s)
			}
			if n, tok, ok := x.emphasis(s, i, p, runs, inside, depth); ok {
				emit(tok)
				i += n
				continue
			}
		case '`':
			n := runOf(rest, '`')
			x.spend(8)
			if end := codeSpanEnd(rest, n); end > 0 {
				t := strings.ReplaceAll(rest[n:end-n], "\n", " ")
				if len(t) > 1 && t[0] == ' ' && t[len(t)-1] == ' ' && strings.Trim(t, " ") != "" {
					t = t[1 : len(t)-1]
				}
				emit(mdInline{kind: inCode, text: t})
				i += end
				continue
			}
			x.spend(len(rest))
		case ' ':
			if n := leadSpaces(rest); n >= 2 && n < len(rest) && rest[n] == '\n' && !blankString(rest[n+1:]) {
				emit(mdInline{kind: inBreak})
				i += n + 1
				continue
			}
		case 'h', 'f', 'w':
			if !inside {
				u, read := bareURL(rest)
				x.spend(8 * (read - len(u))) // read again as text
				if u != "" {
					href := u
					if c == 'w' {
						href = "http://" + u
					}
					emit(mdInline{kind: inURL, text: u, href: href})
					i += len(u)
					continue
				}
			}
		}
		n := textRun(rest)
		if inside {
			text(rest[:n])
		} else {
			text(nbspEntity.Replace(rest[:n]))
		}
		if r, _ := utf8.DecodeLastRuneInString(rest[:n]); r != '_' {
			prev = r
		} else {
			prev = p
		}
		i += n
	}
	flush()
	return out
}

// textRun is the length of the plain text s starts with: at least one
// character (or run of backticks or tildes), up to where something else
// may start.
func textRun(s string) int {
	n := 1
	if s[0] == '`' || s[0] == '~' {
		for n < len(s) && (s[n] == '`' || s[n] == '~') {
			n++
		}
	} else {
		_, n = utf8.DecodeRuneInString(s)
	}
	for n < len(s) {
		switch s[n] {
		case '\\', '<', '!', '[', '`', '*', '~', '_':
			return n
		case 'h':
			if strings.HasPrefix(s[n:], "http://") || strings.HasPrefix(s[n:], "https://") {
				return n
			}
		case 'f':
			if strings.HasPrefix(s[n:], "ftp://") {
				return n
			}
		case 'w':
			if strings.HasPrefix(s[n:], "www.") {
				return n
			}
		case ' ':
			if k := leadSpaces(s[n:]); k >= 2 {
				if n+k < len(s) && s[n+k] == '\n' {
					return n
				}
				n += k
				continue
			}
		}
		n++
	}
	return n
}

// inlineTag is the length of the HTML tag or comment s starts with.
func inlineTag(s string) int {
	if strings.HasPrefix(s, "<!--") {
		if i := strings.Index(s[4:], "-->"); i >= 0 {
			return 4 + i + 3
		}
		return 0
	}
	if strings.HasPrefix(s, "<?") {
		if i := strings.Index(s, "?>"); i > 0 {
			return i + 2
		}
		return 0
	}
	return len(mdHTMLInl.FindString(s))
}

// codeSpanEnd is the end of the code span s starts with, opened by n
// backticks (0: it is not closed).
func codeSpanEnd(s string, n int) int {
	for i := n; i < len(s); {
		j := strings.IndexByte(s[i:], '`')
		if j < 0 {
			return 0
		}
		i += j
		k := runOf(s[i:], '`')
		if k == n && i > n {
			return i + k
		}
		i += k
	}
	return 0
}

// bareURL is the URL written out at the start of s, without the
// punctuation that ends the sentence, and how many bytes were read for it.
func bareURL(s string) (u string, read int) {
	if !strings.HasPrefix(s, "http") && !strings.HasPrefix(s, "ftp://") && !strings.HasPrefix(s, "www.") {
		return "", 0
	}
	u = mdURL.FindString(s)
	read = len(u)
	for u != "" {
		n := urlLen(u)
		if n == len(u) {
			break
		}
		read += len(u)
		u = u[:n]
	}
	return u, read
}

func urlLen(u string) int {
	const punct = `?!.,:;*_'"~)`
	for i := 0; i < len(u); {
		switch c := u[i]; {
		case c == '(':
			end := strings.IndexByte(u[i:], ')')
			if end < 0 {
				return i
			}
			i += end + 1
		case c == '&':
			j := i + 1
			for j < len(u) && (u[j] >= '0' && u[j] <= '9' || (u[j]|0x20) >= 'a' && (u[j]|0x20) <= 'z') {
				j++
			}
			if j > i+1 && j == len(u)-1 && u[j] == ';' {
				return i // an entity at the end
			}
			i++
		case strings.IndexByte(punct, c) >= 0:
			j := i
			for j < len(u) && strings.IndexByte(punct, u[j]) >= 0 {
				j++
			}
			if j == len(u) {
				return i
			}
			i = j
		default:
			i++
		}
	}
	return len(u)
}

// link reads `[label](href "title")` or an image.
func (x *inlineLexer) link(s string, depth int) (_ int, _ mdInline, ok bool) {
	tok := mdInline{kind: inLink}
	i := 0
	defer func() {
		if !ok {
			x.spend(i) // read again as text
		}
	}()
	if s[0] == '!' {
		if len(s) < 2 || s[1] != '[' {
			return 0, tok, false
		}
		tok.kind = inImage
		i = 1
	}
	i++
	start := i
	// The label: brackets nest once, code spans are skipped.
	nest := 0
label:
	for ; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '`':
			j := strings.IndexByte(s[i+1:], '`')
			if j < 0 {
				return 0, tok, false
			}
			i += j + 1
		case '[':
			nest++
			if nest > 1 {
				return 0, tok, false
			}
		case ']':
			if nest == 0 {
				break label
			}
			nest--
		}
	}
	if i+1 >= len(s) || s[i+1] != '(' {
		return 0, tok, false
	}
	label := s[start:i]
	i += 2
	skip := func() {
		for i < len(s) && (s[i] == ' ' || s[i] == '\n' || s[i] == '\t') {
			i++
		}
	}
	skip()
	hs := i
	if i < len(s) && s[i] == '<' {
		j := i + 1
		for j < len(s) && s[j] != '>' && s[j] != '\n' && s[j] != '<' {
			if s[j] == '\\' {
				j++
			}
			j++
		}
		if j >= len(s) || s[j] != '>' {
			i = j
			return 0, tok, false
		}
		i = j + 1
		tok.href = s[hs+1 : j]
	} else {
		open := 0
	href:
		for i < len(s) && s[i] > ' ' {
			switch s[i] {
			case '\\':
				if i+1 < len(s) && s[i+1] > ' ' {
					i++
				}
			case '(':
				open++
			case ')':
				if open == 0 {
					break href
				}
				open--
			}
			i++
		}
		tok.href = s[hs:i]
	}
	he := i
	skip()
	if i < len(s) && i > he && (s[i] == '"' || s[i] == '\'' || s[i] == '(') {
		q := s[i]
		if q == '(' {
			q = ')'
		}
		j := i + 1
		for j < len(s) && s[j] != q {
			if s[j] == '\\' {
				j++
			}
			j++
		}
		if j >= len(s) {
			i = j
			return 0, tok, false
		}
		tok.title = unescapeMD(s[i+1 : j])
		i = j + 1
		skip()
	}
	if i >= len(s) || s[i] != ')' {
		return 0, tok, false
	}
	tok.href = unescapeMD(strings.TrimSpace(tok.href))
	if tok.kind == inImage {
		tok.text = unescapeMD(label)
	} else {
		tok.kids = x.lex(label, true, depth+1)
	}
	return i + 1, tok, true
}

// ---- emphasis ----

// delimRun is a run of * or _ in a text whose links, code spans, tags and
// escapes are masked, and what it may do.
type delimRun struct {
	pos, n      int
	left, right bool
}

type delimRuns struct{ star, under []delimRun }

// newDelimRuns finds the delimiter runs of s.
func newDelimRuns(s string) *delimRuns {
	m := []byte(s)
	for _, r := range mdMask.FindAllStringIndex(s, -1) {
		m[r[0]], m[r[1]-1] = '[', ']'
		for i := r[0] + 1; i < r[1]-1; i++ {
			m[i] = 'a'
		}
	}
	for i := 0; i+1 < len(m); i++ {
		if m[i] == '\\' && isASCIIPunct(m[i+1]) {
			m[i], m[i+1] = '+', '+'
			i++
		}
	}
	d := &delimRuns{}
	for i := 0; i < len(m); {
		c := m[i]
		if c != '*' && c != '_' {
			i++
			continue
		}
		n := 1
		for i+n < len(m) && m[i+n] == c {
			n++
		}
		p, _ := utf8.DecodeLastRune(m[:i])
		q, _ := utf8.DecodeRune(m[i+n:])
		if i == 0 {
			p = ' '
		}
		if i+n == len(m) {
			q = ' '
		}
		r := delimRun{pos: i, n: n}
		r.left, r.right = flanks(p, q)
		if c == '*' {
			d.star = append(d.star, r)
		} else {
			if r.left && r.right && !isPunct(p) && !isPunct(q) {
				r.left, r.right = false, false // inside a word
			}
			d.under = append(d.under, r)
		}
		i += n
	}
	return d
}

func isPunct(r rune) bool { return r != '~' && (unicode.IsPunct(r) || unicode.IsSymbol(r)) }

// isCJK reports the scripts written without spaces, their punctuation
// included.
func isCJK(r rune) bool {
	return r >= 0x1100 && (unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) ||
		r >= 0x3000 && r <= 0x303f || r >= 0xff00 && r <= 0xffef)
}

// flanks says whether a run between p and q may open or close emphasis:
// CommonMark's rule, with CJK text next to a run counting as a space would
// (**「引用」**を).
func flanks(p, q rune) (left, right bool) {
	sp, sq := unicode.IsSpace(p), unicode.IsSpace(q)
	pp, pq := isPunct(p) && !isCJK(p), isPunct(q) && !isCJK(q)
	left = !sq && (!pq || sp || pp || isCJK(p))
	right = !sp && (!pp || sq || pq || isCJK(q))
	return left, right
}

// emphasis reads the emphasis that starts at s[at:], p before it.
func (x *inlineLexer) emphasis(s string, at int, p rune, runs *delimRuns, inside bool, depth int) (int, mdInline, bool) {
	var tok mdInline
	src := s[at:]
	c := src[0]
	l := runOf(src, c)
	if l == len(src) {
		return 0, tok, false
	}
	q, _ := utf8.DecodeRuneInString(src[l:])
	if unicode.IsSpace(q) {
		return 0, tok, false
	}
	if isPunct(q) && !isCJK(q) {
		if p != 0 && !unicode.IsSpace(p) && !isPunct(p) && !isCJK(p) {
			return 0, tok, false
		}
	} else if c == '_' && (unicode.IsLetter(p) || unicode.IsNumber(p)) {
		return 0, tok, false
	}
	all := runs.star
	if c == '_' {
		all = runs.under
	}
	total, mid := l, 0
	for i := searchRun(all, at+l); i < len(all); i++ {
		if !x.spend(1) {
			return 0, tok, false
		}
		r := all[i]
		switch {
		case r.left && !r.right:
			total += r.n
			continue
		case !r.right:
			continue
		case r.left && l%3 != 0 && (l+r.n)%3 == 0:
			mid += r.n
			continue
		}
		total -= r.n
		if total > 0 {
			continue
		}
		n := min(r.n, r.n+total+mid)
		end := r.pos - at + n
		if min(l, n)%2 != 0 {
			tok.kind, tok.kids = inEm, x.lex(src[1:end-1], inside, depth+1)
		} else {
			tok.kind, tok.kids = inStrong, x.lex(src[2:end-2], inside, depth+1)
		}
		x.spend(end)
		return end, tok, true
	}
	return 0, tok, false
}

// searchRun is the index of the first run at or after pos.
func searchRun(rs []delimRun, pos int) int {
	lo, hi := 0, len(rs)
	for lo < hi {
		m := (lo + hi) / 2
		if rs[m].pos < pos {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo
}
