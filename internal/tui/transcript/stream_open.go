package transcript

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The end of a stream that is still open (PERF-TUI-16).
//
// The Markdown lexer reads from the start to the end and decides where a
// block ends from whole lines, so every block but the last is final as
// soon as a whole line starts the next one, and so is every item of a list
// but the last. streamCache draws final blocks and items once and keeps
// their rows; each delta reads and draws only what comes after them. A
// code fence is one block to its end: while it is open the rows of its
// whole lines are kept too (a line of code is drawn on its own as long as
// the block has no colours).

// mdWidth is the Markdown width of a stream's text (the bullet column
// taken).
func mdWidth(c RenderCtx) int { return max(c.W-(term.Width(c.O.Glyphs.Bullet)+1), 1) }

// streamRenderer draws the blocks of a stream; live: of its open end,
// whose code blocks are not sent to the highlighting worker.
func streamRenderer(c RenderCtx, live bool) *mdRenderer {
	return newMDRenderer(mdWidth(c), c.O.Theme, c.O.Glyphs, mdOpts{links: c.O.Hyperlinks, noSyntax: c.O.NoSyntax, prose: c.O.MaxProseWidth, live: live, wide: c.wide})
}

// openFence is a code fence at the open end of a stream.
type openFence struct {
	mark, info string
	indent     int
	pos        int      // the end of the whole lines read, in the raw text
	code       []string // those lines
	rows       []sline  // their rows
}

// advance draws what the whole lines of raw have made final.
func (sc *streamCache) advance(raw string, c RenderCtx) {
	for {
		if sc.fence != nil {
			if !sc.advanceFence(raw, c) {
				return
			}
			continue
		}
		end := strings.LastIndexByte(raw, '\n') + 1
		if end <= sc.read {
			return
		}
		sc.read = end
		region := raw[sc.closed:end]
		text := term.Sanitize(region, term.Markdown)
		if strings.Count(text, "\n") != strings.Count(region, "\n") {
			return // an escape sequence or a carriage return moves the lines
		}
		if !sc.lexed && !needsMarkdown(text) {
			return
		}
		sc.lexed = true
		bs := lexBlocks(text, true, 0)
		last := len(bs) - 1
		for last >= 0 && bs[last].kind == mdSpace {
			last--
		}
		if last < 0 {
			return
		}
		r := streamRenderer(c, false)
		done := 0
		for _, b := range bs[:last] {
			sc.number(b)
			sc.keep(sc.top.put(b.kind, unflush(r.block(b, r.top, mdPlace{}))), c)
			done += len(b.raw)
			sc.next = 0
		}
		l := bs[last]
		if l.kind == mdList && len(l.items) > 1 {
			sc.number(l)
			n := len(l.items) - 1
			for i := 0; i < n; i++ {
				sc.keep(sc.top.put(mdList, unflush(r.listItem(l, i, r.top, mdPlace{full: r.top}))), c)
				done += len(l.items[i].raw)
			}
			sc.next = l.start + n
		}
		if done > 0 {
			sc.closed += rawPrefix(region, strings.Count(text[:done], "\n"))
			sc.seen = raw[:sc.closed]
		}
		if l.kind != mdCode || !l.open {
			return
		}
		first := raw[sc.closed:]
		line := term.Sanitize(first[:lineLen(first)], term.Markdown)
		mark, indent, info := fenceLine(line)
		if mark == "" {
			return
		}
		at := sc.closed + lineLen(first) + 1
		sc.fence = &openFence{mark: mark, indent: indent, info: info, pos: at}
	}
}

// number continues the list whose first items are kept.
func (sc *streamCache) number(b *mdBlock) {
	if b.kind == mdList && b.ordered && sc.next > 0 {
		b.start = sc.next
	}
}

// rawPrefix is the length of the first n lines of s.
func rawPrefix(s string, n int) int {
	at := 0
	for ; n > 0; n-- {
		at += strings.IndexByte(s[at:], '\n') + 1
	}
	return at
}

// keep adds final rows, under the bullet.
func (sc *streamCache) keep(ls []sline, c RenderCtx) {
	sc.lines = append(sc.lines, bulletLines(ls, len(sc.lines) == 0, c)...)
}

// advanceFence reads the whole lines of the open fence. It reports true
// when the fence closed: the block is then final.
func (sc *streamCache) advanceFence(raw string, c RenderCtx) bool {
	f := sc.fence
	r := streamRenderer(c, false)
	for {
		nl := strings.IndexByte(raw[f.pos:], '\n')
		if nl < 0 {
			return false
		}
		line := term.Sanitize(raw[f.pos:f.pos+nl], term.Markdown)
		f.pos += nl + 1
		if closesFence(line, f.mark) {
			b := &mdBlock{kind: mdCode, lang: f.info, text: strings.Join(f.code, "\n")}
			sc.keep(sc.top.put(mdCode, unflush(r.block(b, r.top, mdPlace{}))), c)
			sc.fence = nil
			sc.closed, sc.read = f.pos, f.pos
			sc.seen = raw[:sc.closed]
			return true
		}
		f.add(r, line)
	}
}

func (f *openFence) add(r *mdRenderer, line string) {
	line = outdentFence(line, f.indent)
	f.code = append(f.code, line)
	f.rows = append(f.rows, r.codeRows(line, f.info)...)
}

// codeRows are the rows of one line of a code block without colours.
func (r *mdRenderer) codeRows(line, lang string) []sline {
	l := []span{{text: expandTabs(line)}}
	if strings.TrimSpace(lang) == "" && !r.o.noSyntax {
		l[0].sp = r.th.Spec(theme.Suggestion)
	}
	switch {
	case r.o.wide != nil:
		return r.o.wide.clip([]sline{l}, r.top, r.g, r.th)
	case line == "":
		return []sline{{}}
	}
	return wrapCode(l, r.top)
}

// coloured reports a fence whose rows would not be plain: the highlighting
// worker has the exact code (or there is no worker and code is highlighted
// on the spot).
func coloured(code, lang string, c RenderCtx) bool {
	if c.O.NoSyntax || !codeLexerKnown(lang) {
		return false
	}
	hl.mu.Lock()
	defer hl.mu.Unlock()
	if hl.notify == nil {
		return true
	}
	_, ok := hl.done[hlKey{lexer: lang, code: expandTabs(code), th: c.O.Theme, block: true}]
	return ok
}

// openRows draws the open end of raw, without the blank rows at its end.
func (sc *streamCache) openRows(raw string, c RenderCtx) []sline {
	top := sc.top // what is drawn here is drawn again at the next delta
	r := streamRenderer(c, true)
	if f := sc.fence; f != nil {
		part := term.Sanitize(raw[f.pos:], term.Markdown)
		closing := closesFence(part, f.mark)
		code := f.code
		if part != "" && !closing {
			code = append(code[:len(code):len(code)], outdentFence(part, f.indent))
		}
		if !coloured(strings.Join(code, "\n"), f.info, c) {
			var rows []sline
			lang := f.info
			if c.O.NoSyntax {
				lang = ""
			}
			if label, ok := fenceLabel(lang, c.O.Theme); ok {
				rows = append(rows, label)
			}
			rows = append(rows, f.rows...)
			if len(code) > len(f.code) {
				rows = append(rows, r.codeRows(code[len(code)-1], f.info)...)
			}
			return top.put(mdCode, rows)
		}
	}
	text := term.Sanitize(raw[sc.closed:], term.Markdown)
	if !sc.lexed && !needsMarkdown(text) {
		return r.plain(text)
	}
	bs := lexBlocks(text, true, 0)
	for _, b := range bs {
		if b.kind != mdSpace {
			sc.number(b)
			break
		}
	}
	return top.blocks(r, bs)
}
