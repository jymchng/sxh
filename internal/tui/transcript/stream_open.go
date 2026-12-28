package transcript

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/yuin/goldmark/ast"
)

// Incremental rendering of the open region of a stream (PERF-TUI-16).
//
// streamCache closes a region at a blank line before a new top-level
// block, so a long list or code fence stays one open region to its end,
// and rendering it whole on every delta made streaming it quadratic. The
// open region is therefore rendered in units, each a run of whole
// top-level blocks: a fenced code block opened at the line start, a list
// whose items start at the line start, and plain text between them. A
// unit that has ended is rendered once and kept as rows. Inside the
// open unit, a fence keeps the rows of its complete lines (a code line
// is drawn on its own while the fence streams: the open end of a stream
// is not highlighted), and a list keeps the rows of its closed items
// (an item is closed once the next item's marker line is complete): each
// delta parses and draws only the open item, or the plain text since the
// last unit.
//
// Every boundary is checked with the Markdown parser on the text around
// it before it is used (the text before a new unit renders alone as it
// does in the whole; an item closes where the parser starts the next
// one), so the rows are those of rendering the whole open region. What
// cannot be checked that way gives up the units for the region, which
// is then rendered whole on each delta as before: link reference
// definitions (they change links before them), escape sequences and
// carriage returns (sanitising is no longer line by line). A list's
// tightness is read from the parser too: a closed item keeps its rows
// for both a tight and a loose list. TestStreamIncrementalMatchesWholeRender
// and TestStreamUnitsMatchWholeRender compare every delta with a whole
// render.

type unitKind uint8

const (
	unitPlain unitKind = iota
	unitFence
	unitList
)

// rowBuf holds drawn rows: bullet or indent, fitted to the width, and
// whether each is blank (trimmed at the end of the region).
type rowBuf struct {
	rows  []string
	blank []bool
}

func (b *rowBuf) truncate(n int) {
	b.rows, b.blank = b.rows[:n], b.blank[:n]
}

// listItemRows are a closed list item's rows in a tight and in a loose
// list.
type listItemRows struct {
	tight, loose []sline
}

// openCache renders the open region raw[base:] of a stream in units.
type openCache struct {
	base  int
	first bool // the region's first row carries the bullet
	pos   int  // raw[:pos]: the complete lines read
	off   bool // units given up: the region renders whole

	rows rowBuf // the rows of the units that ended (and closed list items)

	unit   unitKind
	ustart int // where the open unit starts
	urow0  int // len(rows.rows) when it started

	// fence unit
	fmark  string
	fhl    bool   // a language that is highlighted (the worker may have it)
	flang  string // the fence's language (fhl)
	fplain bool   // the fence names no language: drawn in inline code's colour
	fcode  []byte // the complete content lines (fhl)
	frows  rowBuf // separator and rows of the content lines up to the last non-empty one
	fempty int    // empty content lines after it
	fhas   bool   // a non-empty content line came

	// list unit
	lmarker  byte
	lordered bool
	lstart   int
	litems   []listItemRows
	lloose   bool // a closed item, or a blank line before the open one, makes the list loose
	ltight   bool // the tightness the closed items' rows in rows were drawn for
	lopen    int  // where the open item starts
	loffset  int  // its content column: lines indented as much belong to it
}

// mdWidth is the Markdown width of a stream's text (the bullet column
// taken).
func mdWidth(c RenderCtx) int { return max(c.W-(term.Width(c.O.Glyphs.Bullet)+1), 1) }

func liveOpts(c RenderCtx) mdOpts {
	return mdOpts{links: c.O.Hyperlinks, noSyntax: c.O.NoSyntax, prose: c.O.MaxProseWidth, live: true, wide: c.wide}
}

// parseLive parses sanitised text of the open region.
func parseLive(src string, c RenderCtx) (*mdRenderer, ast.Node) {
	return parseMarkdown(src, mdWidth(c), c.O.Theme, c.O.Glyphs, liveOpts(c))
}

func sanitizeProse(s string) string { return term.Sanitize(s, term.Markdown) }

// lineUnsafe reports a raw line whose sanitising is not line-local (an
// escape sequence may run across lines, a carriage return becomes a
// line break).
func lineUnsafe(s string) bool {
	for i := 0; i < len(s); i++ {
		switch b := s[i]; {
		case b == 0x1b || b == '\r':
			return true
		case b == 0xc2 && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f:
			return true // a C1 control
		}
	}
	return false
}

func slineBlank(l sline) bool { return strings.TrimSpace(l.plain()) == "" }

// add draws rows into b after pre rows of the region: the region's first
// row takes the bullet, a leading blank row is dropped (renderMarkdown
// trims them), others are indented under the bullet.
func (oc *openCache) add(b *rowBuf, pre int, ls []sline, c RenderCtx) {
	for _, l := range ls {
		n := pre + len(b.rows)
		blank := slineBlank(l)
		if n == 0 && blank {
			continue
		}
		x := l
		switch {
		case n == 0 && oc.first:
			x = l.prefixed(tokSpan(c.O.Theme, theme.TextStrong, c.O.Glyphs.Bullet), plainSpan(" "))
		case len(l) > 0:
			x = l.prefixed(plainSpan(strings.Repeat(" ", term.Width(c.O.Glyphs.Bullet)+1)))
		}
		b.rows = append(b.rows, fitLines([]sline{x}, c.W)[0])
		b.blank = append(b.blank, blank)
	}
}

// commitUnit adds the rows of a unit that ended, a blank row apart from
// what came before (top-level blocks are one blank row apart).
func (oc *openCache) commitUnit(ls []sline, c RenderCtx) {
	if len(ls) == 0 {
		return
	}
	if len(oc.rows.rows) > 0 {
		oc.add(&oc.rows, 0, []sline{{}}, c)
	}
	oc.add(&oc.rows, 0, ls, c)
}

// advance reads the complete lines of raw not read yet.
func (oc *openCache) advance(raw string, c RenderCtx) {
	for !oc.off {
		nl := strings.IndexByte(raw[oc.pos:], '\n')
		if nl < 0 {
			return
		}
		ls, le := oc.pos, oc.pos+nl
		oc.pos = le + 1
		if lineUnsafe(raw[ls:le]) {
			oc.off = true
			return
		}
		oc.line(raw, ls, le, c)
	}
}

// line takes the complete line raw[ls:le] (its newline at le).
func (oc *openCache) line(raw string, ls, le int, c RenderCtx) {
	sl := sanitizeProse(raw[ls:le])
	switch oc.unit {
	case unitFence:
		if closesFence(sl, oc.fmark) {
			oc.closeFence(raw, le, c)
			oc.startPlain(le + 1)
			return
		}
		oc.fenceLine(sl, c)
	case unitList:
		if strings.Contains(sl, "]:") {
			oc.off = true // perhaps a link reference definition
			return
		}
		if strings.TrimSpace(sl) == "" || indentOf(sl) >= oc.loffset {
			return // the open item's
		}
		oc.listLine(raw, ls, le, c)
	default:
		if strings.Contains(sl, "]:") {
			oc.off = true
			return
		}
		if fence, list := unitStart(sl); fence || list {
			oc.plainCandidate(raw, ls, le, fence, c)
		}
	}
}

// indentOf is the number of leading spaces (sanitised text has no tabs).
func indentOf(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }

// unitStart reports a line that may start a fence or a list unit: an
// opening fence, or a list item with text, at the line start.
func unitStart(s string) (fence, list bool) {
	if s == "" || s[0] == ' ' {
		return false, false
	}
	if fenceOf(s) != "" {
		return true, false
	}
	i := 0
	switch s[0] {
	case '-', '*', '+':
		i = 1
	default:
		for i < len(s) && i < 9 && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == 0 || i >= len(s) || (s[i] != '.' && s[i] != ')') {
			return false, false
		}
		i++
	}
	if i >= len(s) || s[i] != ' ' || strings.TrimSpace(s[i:]) == "" {
		return false, false
	}
	return false, true
}

// closesFence reports a closing fence for the opening marker mark: at
// most three spaces, the marker's character at least as many times, then
// only spaces or tabs.
func closesFence(s, mark string) bool {
	t := strings.TrimLeft(s, " ")
	if len(s)-len(t) > 3 || mark == "" {
		return false
	}
	n := 0
	for n < len(t) && t[n] == mark[0] {
		n++
	}
	return n >= len(mark) && strings.Trim(t[n:], " \t") == ""
}

func (oc *openCache) startPlain(at int) {
	oc.unit, oc.ustart, oc.urow0 = unitPlain, at, len(oc.rows.rows)
}

// plainCandidate checks a line that may start a fence or a list unit in
// the plain text of the open unit: the text before it must render alone
// as it does in the whole, and the line must start the new block.
func (oc *openCache) plainCandidate(raw string, ls, le int, fence bool, c RenderCtx) {
	if ls == oc.ustart {
		src := sanitizeProse(raw[ls : le+1])
		r, doc := parseLive(src, c)
		if n := doc.FirstChild(); n != nil && n.NextSibling() == nil {
			oc.startUnit(r, n, ls, src, fence, c) // src is the line
		}
		return
	}
	psrc := sanitizeProse(raw[oc.ustart:ls])
	wsrc := sanitizeProse(raw[oc.ustart : le+1])
	rp, dp := parseLive(psrc, c)
	rw, dw := parseLive(wsrc, c)
	if dw.ChildCount() != dp.ChildCount()+1 {
		return
	}
	last := dw.LastChild()
	if !newUnitNode(last, fence) {
		return
	}
	w := mdWidth(c)
	prows := rp.blocks(dp, w, false)
	var wrows []sline
	for n := dw.FirstChild(); n != last; n = n.NextSibling() {
		rows := rw.block(n, w)
		if len(rows) == 0 {
			continue
		}
		if len(wrows) > 0 {
			wrows = append(wrows, sline{})
		}
		wrows = append(wrows, rows...)
	}
	if !sameRows(prows, wrows) {
		return
	}
	oc.commitUnit(prows, c)
	oc.startUnit(rw, last, ls, sanitizeProse(raw[ls:le]), fence, c)
}

// newUnitNode reports a block that a line just opened: a fence with no
// content yet, or a list of one item.
func newUnitNode(n ast.Node, fence bool) bool {
	if fence {
		f, ok := n.(*ast.FencedCodeBlock)
		return ok && f.Lines().Len() == 0
	}
	l, ok := n.(*ast.List)
	return ok && l.ChildCount() == 1
}

func sameRows(a, b []sline) bool {
	if len(a) != len(b) {
		return false
	}
	fa, fb := fitLines(a, 1<<20), fitLines(b, 1<<20)
	for i := range fa {
		if fa[i] != fb[i] {
			return false
		}
	}
	return true
}

// startUnit starts a fence or list unit at ls from the parsed node that
// its first line opened.
func (oc *openCache) startUnit(r *mdRenderer, n ast.Node, ls int, line string, fence bool, c RenderCtx) {
	if !newUnitNode(n, fence) {
		return
	}
	oc.ustart, oc.urow0 = ls, len(oc.rows.rows)
	if fence {
		f := n.(*ast.FencedCodeBlock)
		lang := ""
		if f.Info != nil {
			lang = string(f.Language(r.src))
		}
		oc.fplain = strings.TrimSpace(lang) == "" && !c.O.NoSyntax
		if c.O.NoSyntax {
			lang = ""
		}
		oc.unit = unitFence
		oc.fmark = fenceOf(strings.TrimLeft(firstLine(line), " "))
		oc.fhl = codeLexerKnown(lang)
		oc.flang = lang
		oc.fcode = oc.fcode[:0]
		oc.frows = rowBuf{}
		oc.fempty, oc.fhas = 0, false
		if len(oc.rows.rows) > 0 {
			oc.add(&oc.frows, len(oc.rows.rows), []sline{{}}, c)
		}
		if label, ok := fenceLabel(lang, c.O.Theme); ok {
			oc.add(&oc.frows, len(oc.rows.rows), []sline{label}, c)
		}
		return
	}
	l := n.(*ast.List)
	oc.unit = unitList
	oc.lmarker, oc.lordered, oc.lstart = l.Marker, l.IsOrdered(), l.Start
	oc.litems = oc.litems[:0]
	oc.lloose, oc.ltight = false, true
	oc.lopen = ls
	oc.loffset = l.FirstChild().(*ast.ListItem).Offset
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// ---- fence unit ----

// codeLineRows are the rows of one line of a plain code block
// (mdRenderer.code).
func codeLineRows(line string, nolang bool, c RenderCtx) []sline {
	l := []span{{text: line}}
	if nolang {
		l[0].sp = c.O.Theme.Spec(theme.Suggestion)
	}
	if c.wide != nil {
		return c.wide.clip([]sline{l}, mdWidth(c), c.O.Glyphs, c.O.Theme)
	}
	if line == "" {
		return []sline{{}}
	}
	return wrapCode(l, mdWidth(c))
}

// fenceLine adds a complete content line. Empty lines at the end of a
// code block are not drawn (code trims them), so they wait for a
// non-empty line.
func (oc *openCache) fenceLine(sl string, c RenderCtx) {
	if oc.fhl {
		oc.fcode = append(append(oc.fcode, sl...), '\n')
	}
	if sl == "" {
		oc.fempty++
		return
	}
	pre := len(oc.rows.rows)
	for ; oc.fempty > 0; oc.fempty-- {
		oc.add(&oc.frows, pre, codeLineRows("", oc.fplain, c), c)
	}
	oc.add(&oc.frows, pre, codeLineRows(sl, oc.fplain, c), c)
	oc.fhas = true
}

// fenceHighlighted reports a fence whose rows would not be plain: the
// highlighting worker has the exact code (or there is no worker and code
// is highlighted on the spot).
func (oc *openCache) fenceHighlighted(code string, c RenderCtx) bool {
	if !oc.fhl {
		return false
	}
	hl.mu.Lock()
	defer hl.mu.Unlock()
	if hl.notify == nil {
		return true
	}
	_, ok := hl.done[hlKey{lexer: oc.flang, code: strings.TrimRight(code, "\n"), th: c.O.Theme, block: true}]
	return ok
}

// closeFence ends the fence unit raw[ustart:le+1]: its rows join the
// region's.
func (oc *openCache) closeFence(raw string, le int, c RenderCtx) {
	if oc.fenceHighlighted(string(oc.fcode), c) {
		r, doc := parseLive(sanitizeProse(raw[oc.ustart:le+1]), c)
		oc.commitUnit(r.blocks(doc, mdWidth(c), false), c)
		return
	}
	oc.rows.rows = append(oc.rows.rows, oc.frows.rows...)
	oc.rows.blank = append(oc.rows.blank, oc.frows.blank...)
	if !oc.fhas {
		oc.add(&oc.rows, 0, []sline{{}}, c) // an empty code block draws one row
	}
}

// ---- list unit ----

// itemLoose reports an item with two children a blank line apart
// (goldmark's listParser.Close).
func itemLoose(li ast.Node) bool {
	if li.FirstChild() == nil || li.FirstChild() == li.LastChild() {
		return false
	}
	for n := li.FirstChild().NextSibling(); n != nil; n = n.NextSibling() {
		if n.HasBlankPreviousLines() {
			return true
		}
	}
	return false
}

func (oc *openCache) marker(i int) string { return listMarker(oc.lordered, oc.lstart+i) }

// commitItem adds closed item i's rows for the list's tightness.
func (oc *openCache) commitItem(i int, c RenderCtx) {
	it := oc.litems[i]
	rows := it.loose
	if oc.ltight {
		rows = it.tight
	}
	if len(oc.rows.rows) == oc.urow0 {
		if oc.urow0 > 0 {
			oc.add(&oc.rows, 0, []sline{{}}, c)
		}
	} else if !oc.ltight {
		oc.add(&oc.rows, 0, []sline{{}}, c)
	}
	oc.add(&oc.rows, 0, rows, c)
}

// setTight draws the closed items again when the list's tightness is
// not the one they were drawn for.
func (oc *openCache) setTight(tight bool, c RenderCtx) {
	if tight == oc.ltight {
		return
	}
	oc.ltight = tight
	oc.rows.truncate(oc.urow0)
	for i := range oc.litems {
		oc.commitItem(i, c)
	}
}

// closeItem keeps a closed item's rows and draws them.
func (oc *openCache) closeItem(r *mdRenderer, li ast.Node, c RenderCtx) {
	w := mdWidth(c)
	mk := oc.marker(len(oc.litems))
	r.depth = 1 // the items of the outer list: a list inside is at depth 2
	oc.litems = append(oc.litems, listItemRows{tight: r.listItem(li, mk, w, true), loose: r.listItem(li, mk, w, false)})
	r.depth = 0
	if tight := !oc.lloose; tight != oc.ltight {
		oc.setTight(tight, c) // draws every closed item again
		return
	}
	oc.commitItem(len(oc.litems)-1, c)
}

// listLine checks a line indented less than the open item's content: it
// may start the next item, end the list or continue the item lazily.
func (oc *openCache) listLine(raw string, ls, le int, c RenderCtx) {
	r, doc := parseLive(sanitizeProse(raw[oc.lopen:le+1]), c)
	l, ok := doc.FirstChild().(*ast.List)
	if !ok || l.Marker != oc.lmarker || l.IsOrdered() != oc.lordered {
		oc.off = true
		return
	}
	single := l.NextSibling() == nil
	switch {
	case single && l.ChildCount() == 1:
		// The line continues the item.
	case single && l.ChildCount() == 2:
		li := l.FirstChild()
		next := li.NextSibling()
		oc.lloose = oc.lloose || itemLoose(li) || next.HasBlankPreviousLines()
		oc.closeItem(r, li, c)
		oc.lopen = ls
		oc.loffset = next.(*ast.ListItem).Offset
	case !single && l.ChildCount() == 1 && doc.ChildCount() == 2:
		// The line ends the list, if the item's own text is one item.
		_, before := parseLive(sanitizeProse(raw[oc.lopen:ls]), c)
		if b, ok := before.FirstChild().(*ast.List); !ok || before.ChildCount() != 1 || b.ChildCount() != 1 {
			oc.off = true
			return
		}
		li := l.FirstChild()
		oc.lloose = oc.lloose || itemLoose(li)
		oc.closeItem(r, li, c)
		oc.startPlain(ls)
		oc.line(raw, ls, le, c)
	default:
		oc.off = true
	}
}

// ---- rendering ----

// render returns the open region's rows (after a blank row when closed
// regions come before it), holding back the unfinished last row when
// hold. ok is false when the region must be rendered whole.
func (oc *openCache) render(raw string, c RenderCtx, hold bool) (out []string, ok bool) {
	oc.advance(raw, c)
	partial := raw[oc.pos:]
	if oc.off || lineUnsafe(partial) {
		return nil, false
	}
	sp := sanitizeProse(partial)
	w := mdWidth(c)
	var unit *rowBuf
	var tail []sline
	pre := len(oc.rows.rows)
	sep := func() {
		if pre > 0 {
			tail = append(tail, sline{})
		}
	}
	whole := func(from int) {
		r, doc := parseLive(sanitizeProse(raw[from:]), c)
		if ls := r.blocks(doc, w, false); len(ls) > 0 {
			sep()
			tail = append(tail, ls...)
		}
	}
	switch oc.unit {
	case unitPlain:
		if strings.Contains(sp, "]:") {
			return nil, false
		}
		whole(oc.ustart)
	case unitFence:
		content := sp != "" && !closesFence(sp, oc.fmark)
		code := ""
		if oc.fhl {
			code = string(oc.fcode)
			if content {
				code += sp
			}
		}
		if oc.fenceHighlighted(code, c) {
			whole(oc.ustart)
			break
		}
		unit = &oc.frows
		if content {
			for k := 0; k < oc.fempty; k++ {
				tail = append(tail, codeLineRows("", oc.fplain, c)...)
			}
			tail = append(tail, codeLineRows(sp, oc.fplain, c)...)
		} else if !oc.fhas {
			tail = []sline{{}} // an empty code block draws one row
		}
	case unitList:
		if strings.Contains(sp, "]:") {
			return nil, false
		}
		r, doc := parseLive(sanitizeProse(raw[oc.lopen:]), c)
		l, isList := doc.FirstChild().(*ast.List)
		if !isList || l.Marker != oc.lmarker || l.IsOrdered() != oc.lordered {
			return nil, false
		}
		tight := !oc.lloose && l.IsTight
		oc.setTight(tight, c)
		pre = len(oc.rows.rows)
		j := len(oc.litems)
		for li := l.FirstChild(); li != nil; li = li.NextSibling() {
			if j == 0 {
				if oc.urow0 > 0 {
					tail = append(tail, sline{})
				}
			} else if !tight {
				tail = append(tail, sline{})
			}
			r.depth = 1
			tail = append(tail, r.listItem(li, oc.marker(j), w, tight)...)
			r.depth = 0
			j++
		}
		for n := l.NextSibling(); n != nil; n = n.NextSibling() {
			if ls := r.block(n, w); len(ls) > 0 {
				tail = append(append(tail, sline{}), ls...)
			}
		}
	}
	nu := 0
	if unit != nil {
		nu = len(unit.rows)
	}
	var tb rowBuf
	oc.add(&tb, pre+nu, tail, c)
	blankAt := func(i int) bool {
		switch {
		case i < pre:
			return oc.rows.blank[i]
		case i < pre+nu:
			return unit.blank[i-pre]
		}
		return tb.blank[i-pre-nu]
	}
	end := pre + nu + len(tb.rows)
	for end > 0 && blankAt(end-1) {
		end--
	}
	if hold && end > 0 {
		end--
		for end > 0 && blankAt(end-1) {
			end--
		}
	}
	if end == 0 {
		return nil, true
	}
	out = make([]string, 0, end+1)
	if !oc.first {
		out = append(out, fitLines([]sline{{}}, c.W)[0])
	}
	out = append(out, oc.rows.rows[:min(end, pre)]...)
	if end > pre && unit != nil {
		out = append(out, unit.rows[:min(end-pre, nu)]...)
	}
	if end > pre+nu {
		out = append(out, tb.rows[:end-pre-nu]...)
	}
	return out, true
}
