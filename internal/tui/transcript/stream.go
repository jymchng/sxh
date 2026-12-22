package transcript

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Streaming text grows by a delta at a time. Rendering it whole on every
// delta re-parses and re-wraps everything streamed so far, which is
// quadratic over a long answer (ARCH-10: "Markdown re-parsing is limited
// to the open block"). streamCache keeps the rendered lines of the
// Markdown blocks that later text has closed, and each delta renders only
// the open region after them.
//
// The split points are chosen so the result is exactly the whole render:
// a split is the start of a complete line that follows a blank line, is
// not indented and is not a list item, quote, table row or HTML, outside
// a code fence. Such a line closes every open Markdown container, so the
// document's top-level blocks are the prefix's blocks followed by the
// rest's, and renderMarkdown joins top-level blocks with one blank line.
// Each region is sanitised on its own; sanitised text has no control
// characters, so joining regions cannot form an escape sequence.
type streamCache struct {
	turnID string
	key    streamKey

	seen    string   // raw[:scanned]: the text scanned (and cached) so far
	closed  int      // where the open region starts
	lines   []string // rendered closed region, bullet on the first line
	scanned int      // raw[:scanned] has been scanned (whole lines)
	split   int      // latest split point found (>= closed)
	fence   string   // open code fence marker ("" outside a fence)
	htmlEnd string   // end marker of an open HTML block of types 1-5
	blank   bool     // the last scanned line was blank

	open *openCache // the open region in units (stream_open.go, PERF-TUI-16)
}

// streamKey is everything besides the text that changes the rendering.
type streamKey struct {
	w        int
	gen      uint64
	glyphs   string
	links    bool
	noSyntax bool
	prose    int
	sideways bool
	// hl: the highlighting worker's generation (hl.go): the closed
	// region is rendered again once its code blocks have their colours.
	hl uint64
}

func streamKeyOf(c RenderCtx) streamKey {
	return streamKey{w: c.W, gen: c.O.Theme.Gen(), glyphs: c.O.Glyphs.Name, links: c.O.Hyperlinks, noSyntax: c.O.NoSyntax, prose: c.O.MaxProseWidth, sideways: c.wide != nil, hl: hlGen.Load()}
}

// renderStream renders the active turn's streaming text as assistant
// Markdown. Reasoning streamed on the same turn has its own thought block
// (group.go) placed where it happened.
//
// As Claude Code 2.1.339 (owner decision 2026-12-10, REND-05): the text
// shows a whole row at a time, with no caret. While the text does not
// end with a newline, the last rendered row is held back (a line
// appears once its newline arrives, a wrapped line row by row as each
// row fills; a closing code fence holds back the fence's last line
// until the fence's own newline). Before any row can show, the bullet
// stands alone ("●"). The durable item shows everything at the end.
func (m *Model) renderStream(st *state.Stream, c RenderCtx) []string {
	if st == nil || strings.TrimSpace(st.Text) == "" {
		return nil
	}
	sc := m.stream
	raw := st.Text
	if sc == nil || sc.turnID != st.TurnID || sc.key != streamKeyOf(c) || !strings.HasPrefix(raw, sc.seen) {
		sc = &streamCache{turnID: st.TurnID, key: streamKeyOf(c)}
		m.stream = sc
	}
	sc.scan(raw)
	if sc.split > sc.closed {
		region := raw[sc.closed:sc.split]
		if md := bulletMD(region, c); len(md) > 0 {
			if len(sc.lines) > 0 {
				md = append([]sline{{}}, md...)
			}
			sc.lines = append(sc.lines, bulletLines(md, len(sc.lines) == 0, c)...)
		}
		sc.closed = sc.split
	}
	// Hold back the row the newline has not finished.
	hold := !strings.HasSuffix(raw, "\n") && m.streamOpen(st)
	if sc.open == nil || sc.open.base != sc.closed {
		sc.open = &openCache{base: sc.closed, pos: sc.closed, ustart: sc.closed, first: len(sc.lines) == 0}
	}
	openRows, ok := sc.open.render(raw, c, hold)
	if !ok {
		openRows = wholeOpen(raw[sc.closed:], c, hold, len(sc.lines) == 0)
	}
	out := make([]string, 0, len(sc.lines)+len(openRows))
	out = append(out, sc.lines...)
	out = append(out, openRows...)
	if len(out) == 0 {
		// Nothing complete yet: the bullet alone.
		return []string{c.O.Theme.Render(theme.TextStrong, c.O.Glyphs.Bullet)}
	}
	return out
}

// wholeOpen renders the open region whole (what the units do in parts):
// after a blank row when closed regions come before it (not first).
func wholeOpen(text string, c RenderCtx, hold, first bool) []string {
	lc := c
	lc.live = true
	open := bulletMD(text, lc)
	if hold {
		open = trimBlankTail(open)
		if len(open) > 0 {
			open = trimBlankTail(open[:len(open)-1])
		}
	}
	if !first && len(open) > 0 {
		open = append([]sline{{}}, open...)
	}
	return bulletLines(open, first, c)
}

// trimBlankTail drops empty rows at the end.
func trimBlankTail(ls []sline) []sline {
	for len(ls) > 0 && strings.TrimSpace(ls[len(ls)-1].plain()) == "" {
		ls = ls[:len(ls)-1]
	}
	return ls
}

// StreamShowsText reports whether the streaming text has a row to show
// at width w (renderStream holds the unfinished last row back): a
// finished line, or an unfinished one longer than a row. Claude Code
// 2.1.339 hides the spinner row while such text streams.
func StreamShowsText(text string, w int) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	nl := strings.LastIndexByte(text, '\n')
	if nl >= 0 && strings.TrimSpace(text[:nl]) != "" {
		return true
	}
	return term.Width(strings.TrimSpace(text[nl+1:])) > w-2
}

// scan reads the whole lines of raw not scanned yet and moves split to
// the latest safe split point.
func (sc *streamCache) scan(raw string) {
	for {
		nl := strings.IndexByte(raw[sc.scanned:], '\n')
		if nl < 0 {
			return
		}
		start := sc.scanned
		line := raw[start : start+nl]
		sc.scanned = start + nl + 1
		sc.seen = raw[:sc.scanned]
		trimmed := strings.TrimLeft(line, " ")
		indent := len(line) - len(trimmed)
		if sc.htmlEnd != "" {
			// HTML blocks of types 1-5 run across blank lines to their
			// end marker.
			if strings.Contains(strings.ToLower(line), sc.htmlEnd) {
				sc.htmlEnd = ""
			}
			sc.blank = false
			continue
		}
		if sc.fence != "" {
			// A closing fence: the same marker (or longer), nothing else.
			if indent < 4 && strings.HasPrefix(trimmed, sc.fence) && strings.Trim(trimmed, sc.fence[:1]+" \t\r") == "" {
				sc.fence = ""
			}
			sc.blank = false
			continue
		}
		if strings.TrimSpace(line) == "" {
			sc.blank = true
			continue
		}
		if sc.blank && indent == 0 && splitSafe(line) {
			sc.split = start
		}
		sc.blank = false
		if indent < 4 {
			if f := fenceOf(trimmed); f != "" {
				sc.fence = f
			} else if e := htmlBlockEnd(trimmed); e != "" && !strings.Contains(strings.ToLower(trimmed[1:]), e) {
				sc.htmlEnd = e
			}
		}
	}
}

// htmlBlockEnd returns the end marker of the CommonMark HTML block (types
// 1-5) a line starts, or "": these blocks may contain blank lines.
func htmlBlockEnd(s string) string {
	l := strings.ToLower(s)
	for _, t := range []string{"script", "pre", "style", "textarea"} {
		if strings.HasPrefix(l, "<"+t) && (len(l) == len(t)+1 || strings.ContainsRune(" \t>", rune(l[len(t)+1]))) {
			return "</" + t + ">"
		}
	}
	switch {
	case strings.HasPrefix(l, "<!--"):
		return "-->"
	case strings.HasPrefix(l, "<?"):
		return "?>"
	case strings.HasPrefix(l, "<![cdata["):
		return "]]>"
	case len(l) > 2 && l[0] == '<' && l[1] == '!' && l[2] >= 'a' && l[2] <= 'z':
		return ">"
	}
	return ""
}

// splitSafe reports whether a non-indented line after a blank line
// starts a new top-level block that cannot belong to what came before:
// not a list item (a loose list continues), quote, table row, HTML or a
// tab-indented line.
func splitSafe(line string) bool {
	switch line[0] {
	case '>', '|', '<', '\t', '-', '*', '+':
		return false
	}
	// An ordered list item: digits then "." or ")".
	i := 0
	for i < len(line) && i < 10 && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	if i > 0 && i < len(line) && (line[i] == '.' || line[i] == ')') {
		return false
	}
	return true
}

// fenceOf returns the fence marker a line opens ("```" or "~~~", or
// longer), or "".
func fenceOf(s string) string {
	for _, ch := range []byte{'`', '~'} {
		n := 0
		for n < len(s) && s[n] == ch {
			n++
		}
		if n >= 3 {
			if ch == '`' && strings.Contains(s[n:], "`") {
				return "" // backtick fences have no backtick in the info string
			}
			return s[:n]
		}
	}
	return ""
}

// streamOpen reports a text block still streaming: no tool call,
// thinking or retry followed the text (a delta clears the phase), and
// its turn runs. Claude Code shows a block's last row once the block
// ends.
func (m *Model) streamOpen(st *state.Stream) bool {
	if st.Phase != "" || st.Retry != nil {
		return false
	}
	if m.s != nil {
		if t := m.s.Turn(st.TurnID); t != nil && t.Status != state.TurnRunning {
			return false
		}
	}
	return true
}
