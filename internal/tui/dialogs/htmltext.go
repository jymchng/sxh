package dialogs

import (
	"strings"

	"golang.org/x/net/html"
)

// htmlText renders an HTML preview fragment as plain text for the
// terminal: block elements start new lines, list items get "- ", <pre>
// keeps its spacing and other whitespace collapses.
func htmlText(src string) string {
	z := html.NewTokenizer(strings.NewReader(src))
	var b strings.Builder
	pre := 0
	newline := func() {
		if s := b.String(); s != "" && !strings.HasSuffix(s, "\n") {
			b.WriteString("\n")
		}
	}
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return strings.TrimSpace(b.String())
		case html.TextToken:
			t := string(z.Text())
			if pre == 0 {
				t = strings.Join(strings.Fields(t), " ")
				if t == "" {
					continue
				}
				if s := b.String(); s != "" && !strings.HasSuffix(s, "\n") && !strings.HasSuffix(s, " ") {
					b.WriteString(" ")
				}
			}
			b.WriteString(t)
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			name, _ := z.TagName()
			tag := string(name)
			start := tt != html.EndTagToken
			switch tag {
			case "pre":
				newline()
				if start {
					pre++
				} else if pre > 0 {
					pre--
				}
			case "br":
				b.WriteString("\n")
			case "li":
				if start {
					newline()
					b.WriteString("- ")
				}
			case "p", "div", "tr", "ul", "ol", "table", "h1", "h2", "h3", "h4", "h5", "h6", "section", "header", "footer", "blockquote", "hr":
				newline()
			}
		}
	}
}
