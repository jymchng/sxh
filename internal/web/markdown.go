package web

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// HTML to Markdown, as Claude Code's WebFetch converts a page (its
// bundled turndown with the default options and three custom rules):
//
//   - h1/h2 underlined with = and - (setext), h3-h6 with #;
//   - paragraphs and block elements separated by one blank line;
//   - "*   " bullets, "1.  " numbers, nested items indented 4 columns;
//   - _em_, **strong**, `code`, [text](href "title"), ![alt](src "title");
//   - <pre><code> as an indented (4-space) code block;
//   - <br> as two spaces and a newline, <hr> as "* * *";
//   - script, style, noscript and iframe removed;
//   - a table whose rows hold <th> cells (and no rowspan/colspan) as
//     "| a | b |" rows; the cells of any other table are left out, as
//     Claude Code's table rule does;
//   - Markdown characters in text escaped (\*, \_, \[, ...).
//
// Pages longer than MaxHTMLChars are cut before conversion and the
// result ends with TruncatedMarker.

// MaxHTMLChars is the most HTML converted (Claude Code: 1 MiB of text).
const MaxHTMLChars = 1 << 20

// TruncatedMarker ends content cut for length (Claude Code's p0n).
const TruncatedMarker = "\n[Content truncated due to length...]"

var removedTags = map[string]bool{"style": true, "script": true, "noscript": true, "iframe": true}

// blockTags are turndown's block elements.
var blockTags = map[string]bool{}

func init() {
	for _, t := range strings.Fields(`address article aside audio blockquote body canvas center dd dir div dl dt
		fieldset figcaption figure footer form frameset h1 h2 h3 h4 h5 h6 header hgroup hr html isindex li
		main menu nav noframes noscript ol output p pre section table tbody td tfoot th thead tr ul`) {
		blockTags[t] = true
	}
}

// HTMLToMarkdown converts an HTML document to Markdown.
func HTMLToMarkdown(src string) string {
	cut := false
	if len(src) > MaxHTMLChars {
		n := MaxHTMLChars
		for n > 0 && !utf8.RuneStart(src[n]) {
			n--
		}
		src, cut = src[:n], true
	}
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return src // Claude Code falls back to the raw HTML
	}
	c := &converter{}
	out := c.finish(c.node(doc, 0))
	if cut {
		out += TruncatedMarker
	}
	return out
}

type converter struct {
	code []string // indented code blocks, kept out of the whitespace pass
}

// children converts a node's children and joins them as turndown does:
// the newlines where two pieces meet are the larger of the two runs, at
// most two.
func (c *converter) children(n *html.Node, pre int) string {
	out := ""
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		out = joinMD(out, c.node(ch, pre))
	}
	return out
}

func joinMD(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	ta := len(a) - len(strings.TrimRight(a, "\n"))
	lb := len(b) - len(strings.TrimLeft(b, "\n"))
	if ta == 0 && lb == 0 {
		return a + b
	}
	sep := min(2, max(ta, lb))
	return a[:len(a)-ta] + strings.Repeat("\n", sep) + b[lb:]
}

var spaceRun = regexp.MustCompile(`[ \t\r\n\f]+`)

func (c *converter) node(n *html.Node, pre int) string {
	switch n.Type {
	case html.DocumentNode:
		return c.children(n, pre)
	case html.TextNode:
		if pre > 0 {
			return n.Data
		}
		return escapeMarkdown(spaceRun.ReplaceAllString(n.Data, " "))
	case html.ElementNode:
	default:
		return ""
	}
	tag := n.Data
	if removedTags[tag] {
		return ""
	}
	switch tag {
	case "pre":
		if code := n.FirstChild; code != nil && code.Type == html.ElementNode && code.Data == "code" {
			text := strings.ReplaceAll(textOf(code), "\n", "\n    ")
			c.code = append(c.code, "    "+text)
			return "\n\n" + placeholder(len(c.code)-1) + "\n\n"
		}
		return "\n\n" + c.children(n, pre+1) + "\n\n"
	case "code":
		if pre > 0 {
			return c.children(n, pre)
		}
		return inlineCode(textOf(n))
	case "br":
		return "  \n"
	case "hr":
		return "\n\n* * *\n\n"
	case "img":
		src := attr(n, "src")
		if src == "" {
			return ""
		}
		title := attrLines(n, "title")
		if title != "" {
			title = ` "` + title + `"`
		}
		return "![" + attrLines(n, "alt") + "](" + src + title + ")"
	case "td", "th":
		if t := tableOf(n); t != nil && headerTable(t) {
			return strings.TrimSpace(c.children(n, pre))
		}
		return "\n"
	case "tr":
		return c.row(n, pre)
	}
	content := c.children(n, pre)
	switch tag {
	case "p":
		return "\n\n" + trimSpaces(content) + "\n\n"
	case "h1", "h2":
		t := oneLine(trimSpaces(content))
		ch := "="
		if tag == "h2" {
			ch = "-"
		}
		return "\n\n" + t + "\n" + strings.Repeat(ch, utf8.RuneCountInString(t)) + "\n\n"
	case "h3", "h4", "h5", "h6":
		lvl, _ := strconv.Atoi(tag[1:])
		return "\n\n" + strings.Repeat("#", lvl) + " " + oneLine(trimSpaces(content)) + "\n\n"
	case "blockquote":
		t := trimNewlines(trimSpaces(content))
		lines := strings.Split(t, "\n")
		for i, l := range lines {
			lines[i] = "> " + l
		}
		return "\n\n" + strings.Join(lines, "\n") + "\n\n"
	case "ul", "ol":
		if p := n.Parent; p != nil && p.Data == "li" && lastElement(p) == n {
			return "\n" + content
		}
		return "\n\n" + content + "\n\n"
	case "li":
		prefix := "*   "
		if p := n.Parent; p != nil && p.Data == "ol" {
			start := 1
			if s, err := strconv.Atoi(attr(p, "start")); err == nil {
				start = s
			}
			prefix = fmt.Sprintf("%d.  ", start+elementIndex(n))
		}
		t := trimNewlines(trimSpaces(content))
		if t != "" && strings.HasSuffix(content, "\n") {
			t += "\n"
		}
		t = strings.ReplaceAll(t, "\n", "\n    ")
		suffix := ""
		if n.NextSibling != nil {
			suffix = "\n"
		}
		return prefix + t + suffix
	case "em", "i":
		if strings.TrimSpace(content) == "" {
			return ""
		}
		return "_" + content + "_"
	case "strong", "b":
		if strings.TrimSpace(content) == "" {
			return ""
		}
		return "**" + content + "**"
	case "a":
		href := attr(n, "href")
		if href == "" {
			return content
		}
		href = strings.NewReplacer("(", `\(`, ")", `\)`).Replace(href)
		title := strings.ReplaceAll(attrLines(n, "title"), `"`, `\"`)
		if title != "" {
			title = ` "` + title + `"`
		}
		return "[" + content + "](" + href + title + ")"
	}
	if blockTags[tag] {
		return "\n\n" + content + "\n\n"
	}
	return content
}

// row renders a table row of a header table: "| a | b |".
func (c *converter) row(n *html.Node, pre int) string {
	t := tableOf(n)
	if t == nil || !headerTable(t) {
		c.children(n, pre)
		return "\n"
	}
	var cells []string
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if ch.Type != html.ElementNode || (ch.Data != "td" && ch.Data != "th") {
			continue
		}
		v := strings.TrimSpace(c.children(ch, pre))
		v = strings.ReplaceAll(v, "  \n", "<br>")
		if strings.ContainsAny(v, "\r\n") {
			return "\n"
		}
		v = cellEscape.ReplaceAllStringFunc(v, func(s string) string {
			if s == "|" {
				return `\|`
			}
			return s
		})
		cells = append(cells, v)
	}
	if len(cells) == 0 {
		return "\n"
	}
	empty := true
	for _, v := range cells {
		empty = empty && v == ""
	}
	if empty {
		return ""
	}
	return "\n| " + strings.Join(cells, " | ") + " |\n"
}

var cellEscape = regexp.MustCompile(`\\[\s\S]|\|`)

func tableOf(n *html.Node) *html.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && p.Data == "table" {
			return p
		}
	}
	return nil
}

// headerTable reports a table with a <th> cell in a row of its own and
// no cell spanning rows or columns.
func headerTable(t *html.Node) bool {
	hasTH, spans := false, false
	var rows func(n *html.Node)
	rows = func(n *html.Node) {
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type != html.ElementNode {
				continue
			}
			switch ch.Data {
			case "thead", "tbody", "tfoot":
				rows(ch)
			case "tr":
				for cell := ch.FirstChild; cell != nil; cell = cell.NextSibling {
					if cell.Type != html.ElementNode {
						continue
					}
					if cell.Data == "th" {
						hasTH = true
					}
					if v := attr(cell, "rowspan"); v != "" && v != "1" {
						spans = true
					}
					if v := attr(cell, "colspan"); v != "" && v != "1" {
						spans = true
					}
				}
			}
		}
	}
	rows(t)
	return hasTH && !spans
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

var newlineSpaces = regexp.MustCompile(`\n\s*`)

func attrLines(n *html.Node, key string) string {
	return newlineSpaces.ReplaceAllString(attr(n, key), "\n")
}

func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(n)
	return b.String()
}

func lastElement(p *html.Node) *html.Node {
	for ch := p.LastChild; ch != nil; ch = ch.PrevSibling {
		if ch.Type == html.ElementNode {
			return ch
		}
	}
	return nil
}

func elementIndex(n *html.Node) int {
	i := 0
	for s := n.PrevSibling; s != nil; s = s.PrevSibling {
		if s.Type == html.ElementNode && s.Data == "li" {
			i++
		}
	}
	return i
}

// inlineCode wraps text in a backtick fence longer than any run inside.
func inlineCode(t string) string {
	t = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(t)
	if t == "" {
		return ""
	}
	fence := "`"
	for strings.Contains(t, fence) {
		fence += "`"
	}
	if strings.HasPrefix(t, "`") || strings.HasSuffix(t, "`") ||
		(strings.HasPrefix(t, " ") && strings.HasSuffix(t, " ") && strings.Trim(t, " ") != "") {
		return fence + " " + t + " " + fence
	}
	return fence + t + fence
}

var (
	mdSpecial   = regexp.MustCompile("[\\\\*`\\[\\]_]")
	mdLineStart = regexp.MustCompile(`^(?:[-=>]|\+ |#{1,6} |~~~)`)
	mdOrdered   = regexp.MustCompile(`^(\d+)\. `)
)

// escapeMarkdown is turndown's escape of text content.
func escapeMarkdown(s string) string {
	s = mdSpecial.ReplaceAllString(s, `\$0`)
	s = mdLineStart.ReplaceAllString(s, `\$0`)
	return mdOrdered.ReplaceAllString(s, `$1\. `)
}

func trimSpaces(s string) string { return strings.Trim(s, " \t") }

func trimNewlines(s string) string { return strings.Trim(s, "\n") }

func oneLine(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
}

func placeholder(i int) string { return "\x00" + strconv.Itoa(i) + "\x00" }

var (
	blankish  = regexp.MustCompile(`(?m)^[ \t]+$`)
	manyLines = regexp.MustCompile(`\n{3,}`)
	codeRef   = regexp.MustCompile("\x00([0-9]+)\x00")
)

// finish normalises the blank lines between blocks (at most one) and
// puts the code blocks back.
func (c *converter) finish(s string) string {
	s = blankish.ReplaceAllString(s, "")
	s = manyLines.ReplaceAllString(s, "\n\n")
	s = strings.Trim(s, "\n")
	return codeRef.ReplaceAllStringFunc(s, func(m string) string {
		i, _ := strconv.Atoi(strings.Trim(m, "\x00"))
		if i < len(c.code) {
			return c.code[i]
		}
		return ""
	})
}
