package transcript

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Markdown is read by lexBlocks and lexInline (mdlex.go) and drawn straight
// into styled lines, as Claude Code 2.1.358 draws it: a blank row only
// where the source has a blank line, after a heading and around tables and
// top-level quotes; the lines of a paragraph as they were written, their
// indentation included; code, quotes, tables and rules inside a list item
// at the left edge. HTML and entities are text.

// maxLinkLen is the longest URL emitted as an OSC 8 hyperlink.
const maxLinkLen = 2048

type mdRenderer struct {
	th  *theme.Theme
	g   *term.GlyphSet
	o   mdOpts
	top int // the width of the whole rendering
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
// with no leading or trailing blank.
func renderMarkdown(src string, w int, th *theme.Theme, g *term.GlyphSet, o mdOpts) []sline {
	r := newMDRenderer(w, th, g, o)
	if !needsMarkdown(src) {
		return r.plain(src)
	}
	var top mdTop
	return top.blocks(r, lexBlocks(src, true, 0))
}

func newMDRenderer(w int, th *theme.Theme, g *term.GlyphSet, o mdOpts) *mdRenderer {
	return &mdRenderer{th: th, g: g, o: o, top: max(w, 1)}
}

// mdSyntax is what a text must hold for its Markdown to be read. Without
// any of it the text is drawn as written: four spaces in front stay and
// `\.` keeps its backslash (Claude Code 2.1.358, live).
var mdSyntax = regexp.MustCompile("[#*`|\\[>\\-_~<]|\n\n|(?:^|\n) {0,3}(?:\\d{1,9}[.)]|\\+)[ \\t]|\n {0,3}=+ *(?:\n|$)|https?://|www\\.|&nbsp;|&#160;")

func needsMarkdown(s string) bool { return mdSyntax.MatchString(s) }

// plain draws a text without Markdown.
func (r *mdRenderer) plain(s string) []sline {
	pw := r.proseWidth(r.top)
	return trimBlankTail(wrapSpansFill([]span{{text: expandTabs(strings.TrimLeft(s, "\n"))}}, pw, pw))
}

// expandTabs puts spaces for tabs, at stops eight columns apart, as the
// terminal draws the tabs Claude Code leaves in its text.
func expandTabs(s string) string {
	if strings.IndexByte(s, '\t') < 0 {
		return s
	}
	var b strings.Builder
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		col := 0
		for j, part := range strings.Split(line, "\t") {
			if j > 0 {
				n := 8 - col%8
				b.WriteString(strings.Repeat(" ", n))
				col += n
			}
			b.WriteString(part)
			col += term.Width(part)
		}
	}
	return b.String()
}

func trimBlank(ls []sline) []sline {
	for len(ls) > 0 && slineBlank(ls[0]) {
		ls = ls[1:]
	}
	return trimBlankTail(ls)
}

func slineBlank(l sline) bool {
	for _, s := range l {
		if !blankString(s.text) {
			return false
		}
	}
	return true
}

// mdTop puts the rows of top-level blocks one after the other. Tables and
// quotes stand apart, one blank row from what is around them; the rest is
// one text whose blank rows are those of its source.
type mdTop struct {
	any     bool // a row is drawn
	gap     bool // a table or quote came before: one blank row to the next text
	pending int  // blank rows held until a row follows
	list    bool // the last block was a list
}

// blocks draws the blocks after what t has seen.
func (t *mdTop) blocks(r *mdRenderer, bs []*mdBlock) []sline {
	var out []sline
	for _, b := range bs {
		out = append(out, t.put(b.kind, unflush(r.block(b, r.top, mdPlace{})))...)
	}
	return out
}

// put adds the rows of one block and returns what is to be drawn now.
func (t *mdTop) put(kind mdKind, rows []sline) []sline {
	list := t.list
	t.list = kind == mdList
	if kind == mdSpace && list && t.pending > 0 {
		return nil // the list ended in a blank row of its own
	}
	var out []sline
	if kind == mdTable || kind == mdQuote {
		if rows = trimBlank(rows); len(rows) == 0 {
			return nil
		}
		if t.any {
			out = append(out, sline{})
		}
		t.any, t.gap, t.pending = true, true, 0
		return append(out, rows...)
	}
	for _, l := range rows {
		if slineBlank(l) {
			if t.any && !t.gap {
				t.pending++
			}
			continue
		}
		if t.gap {
			t.gap, t.pending = false, 1
		}
		for ; t.pending > 0; t.pending-- {
			out = append(out, sline{})
		}
		t.any = true
		out = append(out, l)
	}
	return out
}

// mdPlace is where a block stands.
type mdPlace struct {
	list  int  // how many lists it is in
	quote bool // in a quote: a table is drawn as Markdown
	full  int  // in a list: the width without the lists' indentation
}

// mdRow is a drawn row; flush rows take no indentation from the lists
// around them.
type mdRow struct {
	l     sline
	flush bool
}

func unflush(rs []mdRow) []sline {
	out := make([]sline, len(rs))
	for i, r := range rs {
		out[i] = r.l
	}
	return out
}

func mdRows(ls []sline, flush bool) []mdRow {
	out := make([]mdRow, len(ls))
	for i, l := range ls {
		out[i] = mdRow{l: l, flush: flush}
	}
	return out
}

// block draws one block, w cells wide.
func (r *mdRenderer) block(b *mdBlock, w int, at mdPlace) []mdRow {
	if at.list == 0 {
		at.full = w
	}
	inList := at.list > 0
	pw := r.proseWidth(w)
	switch b.kind {
	case mdSpace:
		return []mdRow{{}}
	case mdPara, mdText:
		return mdRows(wrapSpansFill(r.inlines(b.text, theme.Spec{}), pw, pw), false)
	case mdHeading:
		tok := theme.Heading
		if b.level == 1 {
			tok = theme.Heading1
		}
		return append(mdRows(wrapSpansFill(r.inlines(b.text, r.th.Spec(tok)), pw, pw), false), mdRow{})
	case mdRule:
		return mdRows([]sline{{plainSpan("---")}}, inList)
	case mdCode:
		return mdRows(r.code(expandTabs(b.text), b.lang, at.full), inList)
	case mdHTML:
		return mdRows(wrapSpansFill([]span{{text: expandTabs(strings.TrimSuffix(b.text, "\n"))}}, w, w), false)
	case mdQuote:
		return mdRows(r.quote(b, at.full, at.quote), inList)
	case mdList:
		var out []mdRow
		for i := range b.items {
			out = append(out, r.listItem(b, i, w, at)...)
		}
		return out
	case mdTable:
		if at.quote {
			return append(mdRows(r.tableText(b, at.full), inList), mdRow{})
		}
		return append(mdRows(r.table(b, at.full), inList), mdRow{})
	}
	return nil
}

// code renders a code block without fences: highlighted, hard-wrapped.
func (r *mdRenderer) code(src, lang string, w int) []sline {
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
	for n := strings.Count(src, "\n") + 1; len(rows) < n; {
		rows = append(rows, nil) // an empty line at the end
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

// fenceLabel is the row above a code block whose info string is not just
// the name of a language with highlighting: the whole string, dim (Claude
// Code 2.1.358, live: "nosuchlang", and "js title=x", whose code is
// highlighted all the same).
func fenceLabel(lang string, th *theme.Theme) (sline, bool) {
	lang = strings.TrimSpace(lang)
	if lang == "" || (codeLexerKnown(lang) && codeLang(lang) == strings.ToLower(lang)) {
		return nil, false
	}
	return sline{tokSpan(th, theme.Subtle, expandTabs(lang))}, true
}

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

// quote draws a quote with its bar in front of every row. What it holds is
// laid out without a width and wrapped as plain lines, so a wrapped row
// starts at the bar: not under a list's text, nor behind the bar of a quote
// inside (Claude Code 2.1.358, live).
func (r *mdRenderer) quote(b *mdBlock, w int, inside bool) []sline {
	var inner []sline
	for _, k := range b.kids {
		inner = append(inner, unflush(r.block(k, 1<<20, mdPlace{quote: true}))...)
	}
	inner = trimBlank(inner)
	qs := r.th.Spec(theme.Quote)
	// The bar is the text's colour, dim (Claude Code 2.1.358, live in
	// every theme), not the grey of secondary text.
	bar := span{text: r.g.Quote, sp: theme.Spec{Faint: true}}
	iw := max(w-term.Width(r.g.Quote)-1, 1)
	out := make([]sline, 0, len(inner))
	for _, l := range inner {
		if len(l) == 0 {
			out = append(out, sline{bar})
			continue
		}
		for i := range l {
			l[i].sp = qs.Merge(l[i].sp)
		}
		rows := []sline{l}
		if !inside {
			pw := r.proseWidth(iw)
			rows = wrapSpansFill(l, pw, pw)
		}
		for _, row := range rows {
			out = append(out, row.prefixed(bar, plainSpan(" ")))
		}
	}
	return out
}

// orderedMarker is the marker of the item numbered num of a list ("-" for
// a bullet list) at a nesting depth (1: the outer list): Claude Code numbers a list inside a list with letters ("a.", "b."; "aa."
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

// listItem draws item i of list b with its marker. Its text, headings and
// lists are indented under the marker; code, quotes, tables and rules are
// not, and stand under the marker when they come first.
func (r *mdRenderer) listItem(b *mdBlock, i, w int, at mdPlace) []mdRow {
	at.list++
	it := &b.items[i]
	marker := orderedMarker(b.ordered, b.start+i, b.start, b.start+len(b.items)-1, at.list)
	mw := term.Width(marker) + 1
	box := ""
	switch {
	case it.done:
		box = "[x]"
	case it.task:
		box = "[ ]"
	}
	indent := plainSpan(strings.Repeat(" ", mw))
	var out []mdRow
	// bare is the marker on a row of its own.
	bare := func() mdRow { return mdRow{l: sline{plainSpan(strings.TrimRight(marker+" "+box, " "))}} }
	pending, list := 0, false
	for k, kid := range it.kids {
		if kid.kind == mdSpace && list && pending > 0 && !at.quote {
			list = false
			continue // the list ended in a blank row of its own
		}
		list = kid.kind == mdList
		inline := kid.kind == mdText || kid.kind == mdPara || kid.kind == mdHeading || kid.kind == mdHTML
		if k == 0 && box != "" && inline {
			// The box belongs to the text's first line.
			c := *kid
			c.text = box + " " + c.text
			kid, box = &c, ""
		}
		rows := r.block(kid, max(w-mw, 1), at)
		if k == 0 && !inline {
			out = append(out, bare())
		}
		for j, row := range rows {
			switch {
			case k == 0 && j == 0 && inline:
				row.l = row.l.prefixed(plainSpan(marker + " "))
			case !row.flush && len(row.l) > 0:
				row.l = row.l.prefixed(indent)
			}
			if pending++; !slineBlank(row.l) {
				pending = 0
			}
			out = append(out, row)
		}
	}
	if len(it.kids) == 0 {
		out = append(out, bare())
	}
	return out
}

// ---- inlines ----

// inlines reads the inline Markdown of a text into styled spans; its line
// breaks stay ("\n").
func (r *mdRenderer) inlines(s string, base theme.Spec) []span {
	var out []span
	for _, t := range lexInline(expandTabs(s)) {
		r.inline(t, base, "", &out)
	}
	return out
}

func (r *mdRenderer) inline(t mdInline, sp theme.Spec, link string, out *[]span) {
	add := func(s string, st theme.Spec, l string) {
		if s != "" {
			*out = append(*out, span{text: s, sp: st, link: l})
		}
	}
	switch t.kind {
	case inText:
		txt := t.text
		if r.o.links && link == "" {
			// owner/repo#123 becomes a link to the issue (REND-21).
			last := 0
			for _, m := range issueRef.FindAllStringSubmatchIndex(txt, -1) {
				add(txt[last:m[0]], sp, "")
				add(txt[m[0]:m[1]], sp.Merge(r.linkSpec()), linkTarget("https://github.com/"+txt[m[2]:m[3]]+"/issues/"+txt[m[4]:m[5]]))
				last = m[1]
			}
			txt = txt[last:]
		}
		add(txt, sp, link)
	case inBreak:
		add("\n", theme.Spec{}, "")
	case inCode:
		if link == "" && r.o.links {
			if u, _ := bareURL(t.text); u == t.text {
				link = linkTarget(t.text) // a URL in backticks is a link too
			}
		}
		add(t.text, sp.Merge(r.th.Spec(theme.Suggestion)), link)
	case inStrong, inEm:
		if t.kind == inStrong {
			sp = sp.Merge(theme.Spec{Bold: true})
		} else {
			sp = sp.Merge(theme.Spec{Italic: true})
		}
		for _, k := range t.kids {
			r.inline(k, sp, link, out)
		}
	case inURL:
		if !r.o.links {
			// No OSC 8 support known: plain, the whole address, and a
			// link all the same for a terminal that takes it (Claude
			// Code 2.1.358, live under tmux).
			add(strings.TrimPrefix(t.href, "mailto:"), sp, linkTarget(t.href))
			return
		}
		if strings.HasPrefix(t.href, "mailto:") {
			add(t.text, sp, linkTarget(t.href))
			return
		}
		add(t.text, sp.Merge(r.linkSpec()), linkTarget(t.href))
	case inLink:
		r.link(t, sp, out)
	case inImage:
		// The label and the address.
		title := ""
		if t.title != "" {
			title = ` "` + t.title + `"`
		}
		switch {
		case t.text == "":
			add(t.href+title, sp, link)
		default:
			add(t.text+" ("+t.href+title+")", sp, link)
		}
	}
}

// linkSpec is the look of a link in an answer: the link colour, not
// underlined (Claude Code 2.1.358, live with FORCE_HYPERLINK=1).
func (r *mdRenderer) linkSpec() theme.Spec {
	sp := r.th.Spec(theme.Link)
	sp.Underline = false
	return sp
}

// link draws `[label](href "title")`: the label alone, as a link, where
// OSC 8 is known to work; `label (href) ("title")` in the text's own style
// elsewhere, and for a mail address or a link with a title.
func (r *mdRenderer) link(t mdInline, sp theme.Spec, out *[]span) {
	target := linkTarget(t.href)
	if strings.HasPrefix(t.href, "/") {
		target = linkTarget("file://" + t.href)
	}
	shown := strings.TrimPrefix(t.href, "mailto:")
	mail := shown != t.href
	st := sp
	if r.o.links && !mail {
		st = sp.Merge(r.linkSpec())
	}
	inside := "" // where OSC 8 may not work, only the address is a link
	if r.o.links {
		inside = target
	}
	start := len(*out)
	for _, k := range t.kids {
		r.inline(k, st, inside, out)
	}
	var label strings.Builder
	for i := start; i < len(*out); i++ {
		(*out)[i].link = inside
		label.WriteString((*out)[i].text)
	}
	add := func(s string, st theme.Spec, l string) {
		if s != "" {
			*out = append(*out, span{text: s, sp: st, link: l})
		}
	}
	switch {
	case label.Len() == 0:
		add(shown, st, target)
	case !mail && sameAddress(label.String(), t.href):
		// The label is the address: the address alone, whole.
		if !r.o.links {
			*out = append((*out)[:start], span{text: shown, sp: sp, link: target})
		}
	case mail && label.String() == shown || r.o.links && !mail && t.title == "":
	default:
		add(" (", sp, "")
		add(shown, sp, target)
		add(")", sp, "")
	}
	if t.title != "" {
		add(` ("`+t.title+`")`, sp, "")
	}
}

// sameAddress reports a link's label that is its address, with or without
// http:// or https://.
func sameAddress(label, href string) bool {
	return label == href || label == strings.TrimPrefix(href, "http://") || label == strings.TrimPrefix(href, "https://")
}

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

// tableSpans are the cells of a table as styled text.
func (r *mdRenderer) tableSpans(t *mdBlock) [][][]span {
	rows := make([][][]span, len(t.cells))
	for i, row := range t.cells {
		for _, c := range row {
			spans := r.inlines(c, theme.Spec{})
			for k := range spans {
				spans[k].text = strings.ReplaceAll(spans[k].text, "\n", " ")
			}
			rows[i] = append(rows[i], trimCell(spans))
		}
	}
	return rows
}

// tableText draws a table in a quote: as aligned Markdown.
func (r *mdRenderer) tableText(t *mdBlock, w int) []sline {
	rows := r.tableSpans(t)
	widths := make([]int, len(t.align))
	for i := range widths {
		widths[i] = tableMinCol
		for _, row := range rows {
			widths[i] = max(widths[i], sline(row[i]).width())
		}
	}
	var out []sline
	line := func(l sline) { out = append(out, wrapSpans(l, w, w)...) }
	for ri, row := range rows {
		l := sline{plainSpan("|")}
		rule := "|"
		for i, c := range row {
			gap := widths[i] - sline(c).width()
			left := 0
			switch t.align[i] {
			case mdAlignRight:
				left = gap
			case mdAlignCenter:
				left = gap / 2
			}
			l = append(l, plainSpan(" "+strings.Repeat(" ", left)))
			l = append(l, c...)
			l = append(l, plainSpan(strings.Repeat(" ", gap-left)+" |"))
			rule += strings.Repeat("-", widths[i]+2) + "|"
		}
		line(l)
		if ri == 0 {
			line(sline{plainSpan(rule)})
		}
	}
	return out
}

func (r *mdRenderer) table(t *mdBlock, w int) []sline {
	rows := r.tableSpans(t)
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
				a := t.align[i]
				if ri == 0 {
					a = mdAlignCenter
				}
				gap := max(cw-text.width(), 0)
				lpad := 0
				switch a {
				case mdAlignRight:
					lpad = gap
				case mdAlignCenter:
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

// CommandOutputLines draws the output of a local command under "⎿":
// Claude Code renders it with the component it draws answers with.
func CommandOutputLines(src string, w int, o Options) []string {
	return renderLines(renderMarkdown(term.Sanitize(src, term.Markdown), w, o.Theme, o.Glyphs, mdOpts{links: o.Hyperlinks, noSyntax: o.NoSyntax}), theme.Spec{})
}
