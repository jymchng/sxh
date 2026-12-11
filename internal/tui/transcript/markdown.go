package transcript

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Markdown is parsed with goldmark (CommonMark + GFM tables and
// strikethrough) and walked straight into styled lines: no HTML step.
// Raw HTML is printed as literal text.

var mdParser = goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough)).Parser()

// maxLinkLen is the longest URL emitted as an OSC 8 hyperlink.
const maxLinkLen = 2048

type mdRenderer struct {
	th  *theme.Theme
	g   *term.GlyphSet
	src []byte
	o   mdOpts
	top int // the width of the whole rendering
}

// mdOpts are the Markdown rendering switches.
type mdOpts struct {
	links    bool // emit OSC 8 hyperlinks (else "text (url)")
	noSyntax bool // no code highlighting
	// prose (maxProseWidth, 0 = none) caps the width of paragraphs and
	// headings, also inside lists and blockquotes; tables and code
	// blocks keep the full width.
	prose int
}

// proseWidth is the wrap width of prose at w.
func (r *mdRenderer) proseWidth(w int) int {
	if r.o.prose <= 0 {
		return w
	}
	return max(min(w, r.o.prose-(r.top-w)), 1)
}

// renderMarkdown renders sanitised Markdown into lines of at most w cells,
// with one blank line between blocks and no leading or trailing blank.
func renderMarkdown(src string, w int, th *theme.Theme, g *term.GlyphSet, o mdOpts) []sline {
	w = max(w, 1)
	b := []byte(src)
	doc := mdParser.Parse(text.NewReader(b))
	r := &mdRenderer{th: th, g: g, src: b, o: o, top: w}
	return trimBlank(r.blocks(doc, w, false))
}

func trimBlank(ls []sline) []sline {
	for len(ls) > 0 && strings.TrimSpace(ls[0].plain()) == "" {
		ls = ls[1:]
	}
	for len(ls) > 0 && strings.TrimSpace(ls[len(ls)-1].plain()) == "" {
		ls = ls[:len(ls)-1]
	}
	return ls
}

// blocks renders a container's block children; loose containers get a
// blank line between children.
func (r *mdRenderer) blocks(n ast.Node, w int, tight bool) []sline {
	var out []sline
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		ls := r.block(c, w)
		if len(ls) == 0 {
			continue
		}
		if len(out) > 0 && !tight {
			out = append(out, sline{})
		}
		out = append(out, ls...)
	}
	return out
}

func (r *mdRenderer) block(n ast.Node, w int) []sline {
	switch n := n.(type) {
	case *ast.Paragraph, *ast.TextBlock:
		pw := r.proseWidth(w)
		return wrapSpans(r.inlines(n, theme.Spec{}), pw, pw)
	case *ast.Heading:
		tok := theme.Heading
		if n.Level == 1 {
			tok = theme.Heading1
		}
		pw := r.proseWidth(w)
		return wrapSpans(r.inlines(n, r.th.Spec(tok)), pw, pw)
	case *ast.ThematicBreak:
		return []sline{{plainSpan("---")}}
	case *ast.FencedCodeBlock:
		lang := ""
		if n.Info != nil {
			lang = string(n.Language(r.src))
		}
		return r.code(r.lines(n.Lines()), lang, w)
	case *ast.CodeBlock:
		return r.code(r.lines(n.Lines()), "", w)
	case *ast.Blockquote:
		return r.quote(n, w)
	case *ast.List:
		return r.list(n, w)
	case *ast.HTMLBlock:
		raw := r.lines(n.Lines())
		if n.HasClosure() {
			raw += string(n.ClosureLine.Value(r.src))
		}
		return r.literal(raw, w)
	case *east.Table:
		return r.table(n, w)
	}
	if n.HasChildren() {
		return r.blocks(n, w, false)
	}
	return r.literal(r.lines(n.Lines()), w)
}

// lines joins a block's raw source lines.
func (r *mdRenderer) lines(segs *text.Segments) string {
	if segs == nil {
		return ""
	}
	var b bytes.Buffer
	for i := 0; i < segs.Len(); i++ {
		seg := segs.At(i)
		b.Write(seg.Value(r.src))
	}
	return b.String()
}

// literal prints text as is (raw HTML, unknown blocks), hard-wrapped.
func (r *mdRenderer) literal(s string, w int) []sline {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return hardWrapSpans([]span{{text: clean(s)}}, w)
}

// code renders a code block without fences: highlighted, hard-wrapped.
func (r *mdRenderer) code(src, lang string, w int) []sline {
	src = strings.TrimRight(src, "\n")
	if src == "" {
		return []sline{{}}
	}
	var out []sline
	if r.o.noSyntax {
		lang = ""
	}
	for _, l := range highlight(src, lang, r.th) {
		if len(l) == 0 {
			out = append(out, sline{})
			continue
		}
		out = append(out, hardWrapSpans(l, w)...)
	}
	return out
}

func (r *mdRenderer) quote(n *ast.Blockquote, w int) []sline {
	bar := r.g.Quote
	bw := term.Width(bar) + 1
	inner := r.blocks(n, w-bw, false)
	qs := r.th.Spec(theme.Quote)
	barSpan := tokSpan(r.th, theme.Subtle, bar)
	out := make([]sline, 0, len(inner))
	for _, l := range inner {
		nl := make(sline, 0, len(l)+2)
		nl = append(nl, barSpan)
		if len(l) > 0 {
			nl = append(nl, plainSpan(" "))
		}
		for _, s := range l {
			s.sp = qs.Merge(s.sp)
			nl = append(nl, s)
		}
		out = append(out, nl)
	}
	return out
}

func (r *mdRenderer) list(n *ast.List, w int) []sline {
	var out []sline
	num := n.Start
	for li := n.FirstChild(); li != nil; li = li.NextSibling() {
		marker := "-"
		if n.IsOrdered() {
			marker = strconv.Itoa(num) + "."
			num++
		}
		mw := term.Width(marker) + 1
		inner := r.blocks(li, w-mw, n.IsTight)
		if len(inner) == 0 {
			inner = []sline{{}}
		}
		if len(out) > 0 && !n.IsTight {
			out = append(out, sline{})
		}
		indent := plainSpan(strings.Repeat(" ", mw))
		for i, l := range inner {
			switch {
			case i == 0:
				out = append(out, l.prefixed(plainSpan(marker+" ")))
			case len(l) == 0:
				out = append(out, l)
			default:
				out = append(out, l.prefixed(indent))
			}
		}
	}
	return out
}

// ---- inlines ----

// inlines flattens a block's inline children into styled spans; soft line
// breaks become spaces and hard line breaks "\n".
func (r *mdRenderer) inlines(n ast.Node, base theme.Spec) []span {
	var out []span
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		r.inline(c, base, "", &out)
	}
	return out
}

func (r *mdRenderer) inline(n ast.Node, sp theme.Spec, link string, out *[]span) {
	add := func(s string, st theme.Spec, l string) {
		if s != "" {
			*out = append(*out, span{text: s, sp: st, link: l})
		}
	}
	switch n := n.(type) {
	case *ast.Text:
		txt := clean(unescape(n.Segment.Value(r.src)))
		if r.o.links && link == "" {
			// owner/repo#123 becomes a link to the issue (REND-21).
			last := 0
			for _, m := range issueRef.FindAllStringSubmatchIndex(txt, -1) {
				add(txt[last:m[0]], sp, "")
				ref := txt[m[0]:m[1]]
				add(ref, sp.Merge(r.th.Spec(theme.Link)), linkTarget("https://github.com/"+txt[m[2]:m[3]]+"/issues/"+txt[m[4]:m[5]]))
				last = m[1]
			}
			txt = txt[last:]
		}
		add(txt, sp, link)
		// A line break in the source stays a line break, soft or hard:
		// Claude Code 2.1.341 (live 2026-12-11) draws an answer's
		// lines as the model wrote them.
		if n.HardLineBreak() || n.SoftLineBreak() {
			add("\n", theme.Spec{}, "")
		}
		return
	case *ast.String:
		add(clean(string(n.Value)), sp, link)
		return
	case *ast.CodeSpan:
		add(clean(r.rawText(n)), sp.Merge(r.th.Spec(theme.Suggestion)), link)
		return
	case *ast.Emphasis:
		if n.Level >= 2 {
			sp = sp.Merge(theme.Spec{Bold: true})
		} else {
			sp = sp.Merge(theme.Spec{Italic: true})
		}
	case *east.Strikethrough:
		sp = sp.Merge(theme.Spec{Strikeout: true})
	case *ast.Link:
		sp = sp.Merge(r.th.Spec(theme.Link))
		target := linkTarget(unescape(n.Destination))
		if r.o.links {
			link = target
			break
		}
		// No OSC 8: "text (url)" so the target stays visible.
		start := len(*out)
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			r.inline(c, sp, "", out)
		}
		var label strings.Builder
		for _, s := range (*out)[start:] {
			label.WriteString(s.text)
		}
		if shown := clean(unescape(n.Destination)); shown != "" && strings.TrimSpace(label.String()) != shown {
			add(" ("+shown+")", r.th.Spec(theme.Subtle), "")
		}
		return
	case *ast.AutoLink:
		url := unescape(n.URL(r.src))
		target := url
		if n.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(strings.ToLower(url), "mailto:") {
			target = "mailto:" + url
		}
		if !r.o.links {
			target = ""
		}
		add(clean(unescape(n.Label(r.src))), sp.Merge(r.th.Spec(theme.Link)), linkTarget(target))
		return
	case *ast.Image:
		alt := strings.TrimSpace(clean(r.plainText(n)))
		add("[image: "+alt+"]", sp.Merge(r.th.Spec(theme.Subtle)), "")
		return
	case *ast.RawHTML:
		var b strings.Builder
		for i := 0; i < n.Segments.Len(); i++ {
			seg := n.Segments.At(i)
			b.Write(seg.Value(r.src))
		}
		add(clean(strings.ReplaceAll(b.String(), "\n", " ")), sp, link)
		return
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		r.inline(c, sp, link, out)
	}
}

// rawText is a code span's literal content (line endings become spaces).
func (r *mdRenderer) rawText(n ast.Node) string {
	var b strings.Builder
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch c := c.(type) {
		case *ast.Text:
			v := c.Segment.Value(r.src)
			b.Write(bytes.ReplaceAll(v, []byte("\n"), []byte(" ")))
			if c.SoftLineBreak() || c.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			b.Write(c.Value)
		default:
			b.WriteString(r.rawText(c))
		}
	}
	return b.String()
}

// plainText is the unstyled text of an inline subtree (image alt text).
func (r *mdRenderer) plainText(n ast.Node) string {
	var spans []span
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		r.inline(c, theme.Spec{}, "", &spans)
	}
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(strings.ReplaceAll(s.text, "\n", " "))
	}
	return b.String()
}

// unescape resolves backslash escapes and entity references the way an
// HTML renderer would.
func unescape(b []byte) string {
	b = util.UnescapePunctuations(b)
	b = util.ResolveNumericReferences(b)
	b = util.ResolveEntityNames(b)
	return string(b)
}

// clean re-sanitises text produced after parsing: an entity reference
// such as &#27; or &rlm; can decode to a control or bidi character.
func clean(s string) string { return term.Sanitize(s, term.Prose) }

// issueRef is a GitHub issue or pull request reference: owner/repo#123.
var issueRef = regexp.MustCompile(`\b([A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+)#([0-9]+)\b`)

// linkTarget validates a link destination for OSC 8: http, https, mailto
// and file URLs of at most maxLinkLen bytes with no control, space, bidi
// or zero-width characters. Anything else gets no hyperlink ("").
func linkTarget(u string) string {
	if u == "" || len(u) > maxLinkLen {
		return ""
	}
	low := strings.ToLower(u)
	if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") &&
		!strings.HasPrefix(low, "mailto:") && !strings.HasPrefix(low, "file:") {
		return ""
	}
	for _, r := range u {
		if r <= 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == '�' ||
			term.IsBidiControl(r) || term.IsZeroWidth(r) {
			return ""
		}
	}
	return u
}

// ---- tables ----

func (r *mdRenderer) table(t *east.Table, w int) []sline {
	var rows [][][]span
	for row := t.FirstChild(); row != nil; row = row.NextSibling() {
		var cells [][]span
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			spans := r.inlines(cell, theme.Spec{})
			for i := range spans {
				spans[i].text = strings.ReplaceAll(spans[i].text, "\n", " ")
			}
			cells = append(cells, spans)
		}
		rows = append(rows, cells)
	}
	if len(rows) == 0 {
		return nil
	}
	// The header is bold.
	for i := range rows[0] {
		for j := range rows[0][i] {
			rows[0][i][j].sp = rows[0][i][j].sp.Merge(theme.Spec{Bold: true})
		}
	}
	ncol := 0
	for _, row := range rows {
		ncol = max(ncol, len(row))
	}
	widths := make([]int, ncol)
	for _, row := range rows {
		for i, c := range row {
			widths[i] = max(widths[i], sline(c).width())
		}
	}
	total := 1
	for i := range widths {
		widths[i] = max(widths[i], 1)
		total += widths[i] + 3
	}
	if total > w {
		return r.tableFallback(rows, w)
	}
	g := r.g
	rule := func(left, mid, right string) sline {
		var b strings.Builder
		b.WriteString(left)
		for i, cw := range widths {
			if i > 0 {
				b.WriteString(mid)
			}
			b.WriteString(strings.Repeat(g.BoxH, cw+2))
		}
		b.WriteString(right)
		return sline{plainSpan(b.String())}
	}
	align := func(i int) east.Alignment {
		if i < len(t.Alignments) {
			return t.Alignments[i]
		}
		return east.AlignNone
	}
	out := []sline{rule(g.BoxTL, g.BoxT, g.BoxTR)}
	for ri, row := range rows {
		if ri > 0 {
			out = append(out, rule(g.BoxL, g.BoxX, g.BoxR))
		}
		l := sline{plainSpan(g.BoxV)}
		for i, cw := range widths {
			var cell sline
			if i < len(row) {
				cell = row[i]
			}
			a := align(i)
			if ri == 0 {
				a = east.AlignCenter
			}
			gap := cw - cell.width()
			lpad := 0
			switch a {
			case east.AlignRight:
				lpad = gap
			case east.AlignCenter:
				lpad = gap / 2
			}
			l = append(l, plainSpan(" "+strings.Repeat(" ", lpad)))
			l = append(l, cell...)
			l = append(l, plainSpan(strings.Repeat(" ", gap-lpad)+" "+g.BoxV))
		}
		out = append(out, l)
	}
	return append(out, rule(g.BoxBL, g.BoxB, g.BoxBR))
}

// tableFallback renders a table too wide for the width as "Header: value"
// lines per row, one blank line between rows.
func (r *mdRenderer) tableFallback(rows [][][]span, w int) []sline {
	header := rows[0]
	if len(rows) == 1 {
		var spans []span
		for i, c := range header {
			if i > 0 {
				spans = append(spans, plainSpan(" · "))
			}
			spans = append(spans, c...)
		}
		return wrapSpans(spans, w, w)
	}
	var out []sline
	for ri, row := range rows[1:] {
		if ri > 0 {
			out = append(out, sline{})
		}
		for i, c := range row {
			var spans []span
			if i < len(header) && sline(header[i]).width() > 0 {
				spans = append(spans, header[i]...)
				spans = append(spans, span{text: ": ", sp: theme.Spec{Bold: true}})
			}
			spans = append(spans, c...)
			out = append(out, wrapSpans(spans, w, w)...)
		}
	}
	return out
}

// ---- local command output ----

// outputLinePrefix is the part of an output line kept as typed: its
// indentation and a list, heading or quote marker.
var outputLinePrefix = regexp.MustCompile(`^[ \t]*(?:(?:[-*+]|\d{1,9}[.)])[ \t]+|#{1,6}[ \t]+|>[ \t]?)?`)

// CommandOutputLines renders the output of a local command as Claude
// Code 2.1.341 draws it under "⎿": each line as written (indentation,
// "- " rows and blank lines kept), its inline Markdown styled (`code` in
// the suggestion colour, **bold**, *italic*, ~~strike~~, links), "> "
// lines as quotes and "# " lines as headings, wrapped at w cells. Claude Code renders <local-command-stdout> with its
// Markdown component, which keeps the source's line breaks (live
// capture 2026-12-11: "/output-style `x` **b**" draws x as code and b
// bold; "/plugin help" keeps its one-space indentation).
func CommandOutputLines(src string, w int, o Options) []string {
	w = max(w, 1)
	r := &mdRenderer{th: o.Theme, g: o.Glyphs, o: mdOpts{links: o.Hyperlinks}, top: w}
	var out []string
	for _, line := range strings.Split(src, "\n") {
		pre := outputLinePrefix.FindString(line)
		rest := line[len(pre):]
		var spans []span
		switch marker := strings.TrimSpace(pre); {
		case marker == ">":
			// A quote: the dim bar, the text in the quote style ("> To
			// use a different editor, …" under /memory's "Opened …").
			spans = []span{plainSpan(clean(pre[:strings.Index(pre, ">")])), tokSpan(r.th, theme.Subtle, r.g.Quote), plainSpan(" ")}
			qs := r.th.Spec(theme.Quote)
			for _, sp := range r.inlineLine(rest) {
				sp.sp = qs.Merge(sp.sp)
				spans = append(spans, sp)
			}
		case strings.HasPrefix(marker, "#"):
			tok := theme.Heading
			if marker == "#" {
				tok = theme.Heading1
			}
			hs := r.th.Spec(tok)
			for _, sp := range r.inlineLine(rest) {
				sp.sp = hs.Merge(sp.sp)
				spans = append(spans, sp)
			}
		default:
			spans = append([]span{plainSpan(clean(pre))}, r.inlineLine(rest)...)
		}
		for _, l := range wrapSpans(spans, w, w) {
			out = append(out, l.render(theme.Spec{}))
		}
	}
	return out
}

// inlineLine styles the inline Markdown of one line; a line that does
// not parse as one paragraph (a table row, a fence) stays plain.
func (r *mdRenderer) inlineLine(s string) []span {
	if strings.TrimSpace(s) == "" {
		return []span{plainSpan(clean(s))}
	}
	b := []byte(s)
	doc := mdParser.Parse(text.NewReader(b))
	p := doc.FirstChild()
	if p == nil || p.NextSibling() != nil || p.Kind() != ast.KindParagraph {
		return []span{plainSpan(clean(s))}
	}
	r.src = b
	spans := r.inlines(p, theme.Spec{})
	// The paragraph drops trailing blanks; keep them as written.
	if t := strings.TrimRight(s, " \t"); len(t) < len(s) {
		spans = append(spans, plainSpan(s[len(t):]))
	}
	return spans
}
