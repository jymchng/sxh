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
	// depth is the nesting depth of the list being drawn (1: outermost).
	depth int
}

// mdOpts are the Markdown rendering switches.
type mdOpts struct {
	links    bool // emit OSC 8 hyperlinks (else "text (url)")
	noSyntax bool // no code highlighting
	// live: the text is the open end of a streaming message (its code
	// blocks are not sent to the highlighting worker, hl.go).
	live bool
	// prose (maxProseWidth, 0 = none) caps the width of paragraphs and
	// headings, also inside lists and blockquotes; tables and code
	// blocks keep the full width.
	prose int
	// cols is the terminal's width, which sizes tables (0 = the
	// rendering's width plus the bullet column of a message).
	cols int
	// wide: tables and code blocks keep their lines whole and are cut to
	// the width instead of wrapped (nil: wrapped).
	wide *wideSites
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
	r, doc := parseMarkdown(src, w, th, g, o)
	return trimBlank(r.blocks(doc, w, false))
}

// parseMarkdown parses sanitised Markdown and returns its document and
// a renderer for it at width w.
func parseMarkdown(src string, w int, th *theme.Theme, g *term.GlyphSet, o mdOpts) (*mdRenderer, ast.Node) {
	w = max(w, 1)
	b := []byte(src)
	doc := mdParser.Parse(text.NewReader(b))
	return &mdRenderer{th: th, g: g, src: b, o: o, top: w}, doc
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
	if r.o.noSyntax {
		lang = ""
	}
	var out []sline
	if label, ok := fenceLabel(lang, r.th); ok {
		out = append(out, label)
	}
	if src == "" {
		return append(out, sline{})
	}
	// Highlighting runs on the background worker (hl.go); until it is
	// done the block is drawn plain (lang "" costs nothing).
	rows, ok := [][]span(nil), false
	if codeLexerKnown(lang) {
		rows, ok = codeBlockSpans(src, lang, r.th, r.o.live)
	}
	if !ok {
		rows = highlight(src, "", r.th)
		if strings.TrimSpace(lang) == "" && !r.o.noSyntax {
			// A fence with no language is in the colour of inline
			// code (Claude Code 2.1.358, live: 153 on the dark theme).
			for i := range rows {
				for j := range rows[i] {
					rows[i][j].sp = r.th.Spec(theme.Suggestion)
				}
			}
		}
	}
	if r.o.wide != nil {
		for _, l := range rows {
			out = append(out, sline(l))
		}
		return r.o.wide.clip(out, w, r.g, r.th)
	}
	for _, l := range rows {
		if len(l) == 0 {
			out = append(out, sline{})
			continue
		}
		// A long line breaks at a word, its next rows at the block's
		// left edge (Claude Code 2.1.358, live); a word wider than
		// the block is cut.
		out = append(out, wrapCode(l, w)...)
	}
	return out
}

// fenceLabel is the row above a code block whose language has no
// highlighting: the language's name, dim (Claude Code 2.1.358, live:
// "nosuchlang" above the block's lines).
func fenceLabel(lang string, th *theme.Theme) (sline, bool) {
	lang = strings.TrimSpace(lang)
	if lang == "" || codeLexerKnown(lang) {
		return nil, false
	}
	return sline{tokSpan(th, theme.Subtle, clean(lang))}, true
}

// bareURL finds the URLs written out in a text; a full stop, a comma or
// a bracket that ends one belongs to the sentence.
var bareURL = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)

// wrapCode wraps a line of code at spaces, keeping every character: the
// spaces at a break stay at the end of the row they close.
func wrapCode(l []span, w int) []sline {
	return cutSpans(l, func(p string, _ bool) [][2]int { return codeRanges(p, w) })
}

// codeRanges are the byte ranges of the rows of p, w cells wide.
func codeRanges(p string, w int) [][2]int {
	if w < 1 || term.Width(p) <= w {
		return [][2]int{{0, len(p)}}
	}
	var out [][2]int
	start := 0
	for start < len(p) {
		rest := p[start:]
		if term.Width(rest) <= w {
			out = append(out, [2]int{start, len(p)})
			break
		}
		// The longest prefix that fits, then back to its last space.
		hard := hardRanges(rest, w)[0][1]
		cut := hard
		if i := strings.LastIndexByte(rest[:hard], ' '); i > 0 && strings.TrimSpace(rest[:i]) != "" {
			cut = i + 1
		} else if hard < len(rest) && rest[hard] == ' ' {
			cut = hard
		}
		end := start + cut
		out = append(out, [2]int{start, start + len(strings.TrimRight(rest[:cut], " "))})
		// The next row starts after the spaces of the break.
		for end < len(p) && p[end] == ' ' {
			end++
		}
		start = end
	}
	return out
}

func (r *mdRenderer) quote(n *ast.Blockquote, w int) []sline {
	bar := r.g.Quote
	bw := term.Width(bar) + 1
	inner := r.blocks(n, w-bw, false)
	qs := r.th.Spec(theme.Quote)
	// The bar is the text's colour, dim (Claude Code 2.1.358, live in
	// every theme), not the grey of secondary text.
	barSpan := span{text: bar, sp: theme.Spec{Faint: true}}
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
	last := n.Start + n.ChildCount() - 1
	r.depth++
	defer func() { r.depth-- }()
	for li := n.FirstChild(); li != nil; li = li.NextSibling() {
		if len(out) > 0 && !n.IsTight {
			out = append(out, sline{})
		}
		out = append(out, r.listItem(li, orderedMarker(n.IsOrdered(), num, n.Start, last, r.depth), w, n.IsTight)...)
		num++
	}
	return out
}

// listMarker is the marker drawn for the item numbered num ("-" for a
// bullet list, "num." for an ordered one).
func listMarker(ordered bool, num int) string {
	if ordered {
		return strconv.Itoa(num) + "."
	}
	return "-"
}

// orderedMarker is listMarker at a nesting depth (1: the outer list):
// Claude Code numbers a list inside a list with letters ("a.", "b."; "aa."
// after "z.") and one inside that with roman numerals ("i.", "ii."),
// when the list starts at 1 or more (and, for roman, ends by 3999);
// deeper lists have numbers again (2.1.358: letters live, the rest in
// the bundle's marker function).
func orderedMarker(ordered bool, num, first, last, depth int) string {
	if !ordered {
		return "-"
	}
	switch {
	case depth == 2 && first >= 1:
		s := ""
		for e := num; e > 0; e /= 26 {
			e--
			s = string(rune('a'+e%26)) + s
		}
		return s + "."
	case depth == 3 && first >= 1 && last <= 3999:
		var b strings.Builder
		e := num
		for _, r := range []struct {
			n int
			s string
		}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
			for e >= r.n {
				b.WriteString(r.s)
				e -= r.n
			}
		}
		return b.String() + "."
	}
	return strconv.Itoa(num) + "."
}

// listItem renders one item of a list (tight or loose) with its marker.
func (r *mdRenderer) listItem(li ast.Node, marker string, w int, tight bool) []sline {
	mw := term.Width(marker) + 1
	inner := r.blocks(li, w-mw, tight)
	if len(inner) == 0 {
		inner = []sline{{}}
	}
	out := make([]sline, 0, len(inner))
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
		if link == "" {
			// A URL written out is a link (Claude Code 2.1.358, live):
			// in the link's style where OSC 8 is known to work, plain
			// inside OSC 8 where it is not.
			last := 0
			for _, m := range bareURL.FindAllStringIndex(txt, -1) {
				end := m[1]
				for end > m[0] && strings.ContainsRune(".,;:!?)]}", rune(txt[end-1])) {
					end--
				}
				add(txt[last:m[0]], sp, "")
				st := sp
				if r.o.links {
					st = sp.Merge(r.th.Spec(theme.Link))
				}
				add(txt[m[0]:end], st, linkTarget(txt[m[0]:end]))
				last = end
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
		base := sp
		sp = sp.Merge(r.th.Spec(theme.Link))
		target := linkTarget(unescape(n.Destination))
		if r.o.links {
			link = target
			break
		}
		// No OSC 8 support known: "text (url)" in the text's own style,
		// the url still a link for a terminal that takes it (Claude
		// Code 2.1.358, live under tmux).
		sp = base
		start := len(*out)
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			r.inline(c, sp, "", out)
		}
		var label strings.Builder
		for _, s := range (*out)[start:] {
			label.WriteString(s.text)
		}
		if shown := clean(unescape(n.Destination)); shown != "" && strings.TrimSpace(label.String()) != shown {
			add(" (", sp, "")
			add(shown, sp, target)
			add(")", sp, "")
		} else if shown != "" {
			for i := start; i < len(*out); i++ {
				(*out)[i].link = target
			}
		}
		return
	case *ast.AutoLink:
		url := unescape(n.URL(r.src))
		target := url
		if n.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(strings.ToLower(url), "mailto:") {
			target = "mailto:" + url
		}
		if !r.o.links {
			// Plain, and a link all the same.
			add(clean(unescape(n.Label(r.src))), sp, linkTarget(target))
			return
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

// Tables are laid out as Claude Code 2.1.341 lays them out (its table
// renderer, read in the 2.1.337 bundle; live captures
// cc-2.1.341/tables at 120, 80 and 40 columns).
const (
	tableMargin   = 4   // columns kept free beside the grid
	tableMinCol   = 3   // narrowest column
	tableMaxLines = 4   // a cell taller than this turns the table into records
	tableMaxRows  = 200 // body rows drawn
	tableRuleMax  = 40  // widest rule between records
)

// tableCols is the terminal width a table at w cells is sized against:
// Claude Code sizes a table by the terminal's columns wherever it stands.
func (r *mdRenderer) tableCols(w int) int {
	cols := r.o.cols
	if cols <= 0 {
		cols = r.top + 2 // the message's bullet column
	}
	return max(min(cols, w+tableMargin), 1)
}

func (r *mdRenderer) table(t *east.Table, w int) []sline {
	var rows [][][]span
	for row := t.FirstChild(); row != nil; row = row.NextSibling() {
		var cells [][]span
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			spans := r.inlines(cell, theme.Spec{})
			for i := range spans {
				spans[i].text = strings.ReplaceAll(spans[i].text, "\n", " ")
			}
			cells = append(cells, trimCell(spans))
		}
		rows = append(rows, cells)
	}
	if len(rows) == 0 {
		return nil
	}
	ncol := len(rows[0])
	if ncol == 0 {
		return nil
	}
	more := max(len(rows)-1-tableMaxRows, 0)
	rows = rows[:len(rows)-more]
	cell := func(row [][]span, i int) sline {
		if i < len(row) {
			return row[i]
		}
		return nil
	}
	// Natural widths, and the widths of the longest words.
	natural := make([]int, ncol)
	words := make([]int, ncol)
	sum := 0
	for i := range natural {
		natural[i], words[i] = tableMinCol, tableMinCol
		for _, row := range rows {
			p := cell(row, i).plain()
			natural[i] = max(natural[i], term.Width(p))
			for _, f := range strings.Fields(p) {
				words[i] = max(words[i], term.Width(f))
			}
		}
		sum += natural[i]
	}
	cols := r.tableCols(w)
	avail := max(cols-(1+3*ncol)-tableMargin, ncol*tableMinCol)
	widths := natural
	hard := false
	if sum > avail && r.o.wide == nil {
		wsum := 0
		for _, x := range words {
			wsum += x
		}
		widths = make([]int, ncol)
		if wsum <= avail {
			// Every column keeps its longest word; the spare width is
			// shared in proportion to what each column still lacks.
			spare, lack := avail-wsum, sum-wsum
			for i := range widths {
				widths[i] = words[i]
				if lack > 0 {
					widths[i] += (natural[i] - words[i]) * spare / lack
				}
			}
		} else {
			// Not even the longest words fit: cells break inside words,
			// under one cap for every column.
			hard = true
			limit := avail - (ncol-1)*tableMinCol
			for {
				total := 0
				for _, x := range words {
					total += min(x, limit)
				}
				if total <= avail || limit <= 1 {
					break
				}
				limit--
			}
			for i := range widths {
				widths[i] = min(words[i], limit)
			}
		}
	}
	// Cells wrap inside their column.
	wrapped := make([][][]sline, len(rows))
	tall := false
	for ri, row := range rows {
		wrapped[ri] = make([][]sline, ncol)
		for i := range widths {
			ls := tableCellLines(cell(row, i), widths[i], hard)
			wrapped[ri][i] = ls
			tall = tall || len(ls) > tableMaxLines
		}
	}
	if tall && r.o.wide == nil {
		return r.tableRecords(rows, cols, w, more)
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
	widest := out[0].width()
	for ri, cells := range wrapped {
		// A row is as tall as its tallest cell; shorter cells sit in
		// the middle of it.
		height := 1
		for _, ls := range cells {
			height = max(height, len(ls))
		}
		for y := 0; y < height; y++ {
			l := sline{plainSpan(g.BoxV)}
			for i, cw := range widths {
				var text sline
				if k := y - (height-len(cells[i]))/2; k >= 0 && k < len(cells[i]) {
					text = cells[i][k]
				}
				a := align(i)
				if ri == 0 {
					a = east.AlignCenter
				}
				gap := max(cw-text.width(), 0)
				lpad := 0
				switch a {
				case east.AlignRight:
					lpad = gap
				case east.AlignCenter:
					lpad = gap / 2
				}
				l = append(l, plainSpan(" "+strings.Repeat(" ", lpad)))
				l = append(l, text...)
				l = append(l, plainSpan(strings.Repeat(" ", gap-lpad)+" "+g.BoxV))
			}
			widest = max(widest, l.width())
			out = append(out, l)
		}
		if ri == 0 || ri < len(wrapped)-1 {
			out = append(out, rule(g.BoxL, g.BoxX, g.BoxR))
		}
	}
	out = append(out, rule(g.BoxBL, g.BoxB, g.BoxBR))
	if r.o.wide != nil {
		out = r.o.wide.clip(out, max(min(cols-tableMargin, w), 1), g, r.th)
	} else if widest > cols-tableMargin || widest > w {
		return r.tableRecords(rows, cols, w, more)
	}
	if more > 0 {
		out = append(out, sline{plainSpan(tableMoreRows(more, g))})
	}
	return out
}

// tableMoreRows is the row under a table cut at tableMaxRows.
func tableMoreRows(n int, g *term.GlyphSet) string {
	noun := "rows"
	if n == 1 {
		noun = "row"
	}
	return g.Ellipsis + " " + commas(n) + " more " + noun + " not shown"
}

// commas writes n with thousands separators (toLocaleString).
func commas(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// trimCell drops the spaces around a cell's text.
func trimCell(spans []span) []span {
	for len(spans) > 0 {
		if t := strings.TrimLeft(spans[0].text, " "); t != "" {
			spans[0].text = t
			break
		}
		spans = spans[1:]
	}
	for len(spans) > 0 {
		n := len(spans) - 1
		if t := strings.TrimRight(spans[n].text, " "); t != "" {
			spans[n].text = t
			break
		}
		spans = spans[:n]
	}
	return spans
}

// tableCellLines wraps a cell at w cells as Claude Code's does (wrap-ansi
// with trim off): a line that does not fit a word ends before it and
// keeps its space; after a line that is exactly full the next one starts
// with the space (` keyword search` in the capture). hard also breaks
// inside a word wider than the column.
func tableCellLines(cell sline, w int, hard bool) []sline {
	if cell.width() <= w {
		return []sline{cell}
	}
	ls := cutSpans(cell, func(p string, _ bool) [][2]int { return cellWrapRanges(p, max(w, 1), hard) })
	if len(ls) == 0 {
		return []sline{{}}
	}
	return ls
}

// cellWrapRanges is wrap-ansi's line breaking of p with trim off, as byte
// ranges; empty lines are left out.
func cellWrapRanges(p string, cols int, hard bool) [][2]int {
	var out [][2]int
	start, rowW, pos := 0, 0, 0
	newRow := func() {
		if pos > start {
			out = append(out, [2]int{start, pos})
		}
		start, rowW = pos, 0
	}
	// wrapWord fills rows with the characters of a word too wide for one.
	wrapWord := func(word string) {
		rest := word
		for rest != "" {
			n := firstCluster(rest)
			cw := term.Width(rest[:n])
			if rowW+cw > cols && rowW > 0 {
				newRow()
			}
			pos += n
			rowW += cw
			rest = rest[n:]
			if rowW >= cols && rest != "" {
				newRow()
			}
		}
	}
	for i, word := range strings.Split(p, " ") {
		wl := term.Width(word)
		if i > 0 {
			if rowW >= cols {
				newRow()
			}
			pos++ // the space before the word
			rowW++
		}
		if hard && wl > cols {
			remaining := cols - rowW
			if (wl-1)/cols < 1+floorDiv(wl-remaining-1, cols) {
				newRow()
			}
			wrapWord(word)
			continue
		}
		if rowW+wl > cols && rowW > 0 && wl > 0 {
			newRow()
		}
		pos += len(word)
		rowW += wl
	}
	newRow()
	return out
}

func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

// tableRecords draws a table that does not fit as records, one per body
// row: `Header: value` for each cell that has text (the header bold),
// continuation lines indented by two, and a rule of at most 40 cells
// between records.
func (r *mdRenderer) tableRecords(rows [][][]span, cols, w, more int) []sline {
	width := max(min(cols-tableMargin, w), 1)
	bold := theme.Spec{Bold: true}
	var headers []string
	body := rows[1:]
	if len(body) == 0 {
		// A table of a header alone: its cells are the record.
		body = rows[:1]
	} else {
		for _, h := range rows[0] {
			headers = append(headers, strings.TrimSpace(sline(h).plain()))
		}
	}
	rule := sline{plainSpan(strings.Repeat(r.g.BoxH, min(width, tableRuleMax)))}
	var out []sline
	for _, row := range body {
		var rec []sline
		for i, c := range row {
			head := ""
			if i < len(headers) {
				head = headers[i]
			}
			value := squeezeSpans(c)
			if head == "" && len(value) == 0 {
				continue
			}
			first := width
			var lead []span
			if head != "" {
				lead = []span{{text: head + ":", sp: bold}, plainSpan(" ")}
				first = width - term.Width(head+": ")
			}
			ls := wrapSpans(value, max(first, 10), max(width-2, 1))
			if len(ls) == 0 {
				ls = []sline{{}}
			}
			rec = append(rec, append(sline(lead), ls[0]...))
			for _, l := range ls[1:] {
				if strings.TrimSpace(l.plain()) != "" {
					rec = append(rec, l.prefixed(plainSpan("  ")))
				}
			}
		}
		if len(rec) == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, rule)
		}
		out = append(out, rec...)
	}
	if more > 0 {
		if len(out) > 0 {
			out = append(out, rule)
		}
		out = append(out, sline{plainSpan(tableMoreRows(more, r.g))})
	}
	// A terminal narrower than a header and ten cells: the rows are cut
	// at the width (Claude Code's own rows are wrapped by its layout).
	var fit []sline
	for _, l := range out {
		if l.width() > w {
			fit = append(fit, hardWrapSpans(l, w)...)
			continue
		}
		fit = append(fit, l)
	}
	return fit
}

// squeezeSpans collapses runs of whitespace in a cell to one space and
// drops the whitespace around it.
func squeezeSpans(spans []span) []span {
	var out []span
	space := true // drop leading whitespace
	for _, s := range spans {
		var b strings.Builder
		for _, f := range s.text {
			if f == ' ' || f == '\t' || f == '\n' {
				if !space {
					b.WriteByte(' ')
				}
				space = true
				continue
			}
			space = false
			b.WriteRune(f)
		}
		if b.Len() > 0 {
			s.text = b.String()
			out = append(out, s)
		}
	}
	return trimCell(out)
}

// MarkdownLines renders Markdown as an assistant message's text is
// rendered, at w cells of a terminal cols wide (a plan under its
// `Approved sxh's plan` row).
func MarkdownLines(src string, w, cols int, o Options) []string {
	md := renderMarkdown(term.Sanitize(strings.TrimRight(src, "\n "), term.Markdown), w, o.Theme, o.Glyphs, mdOpts{links: o.Hyperlinks, noSyntax: o.NoSyntax, prose: o.MaxProseWidth, cols: cols})
	return renderLines(md, theme.Spec{})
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
			spans = []span{plainSpan(clean(pre[:strings.Index(pre, ">")])), {text: r.g.Quote, sp: theme.Spec{Faint: true}}, plainSpan(" ")}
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
