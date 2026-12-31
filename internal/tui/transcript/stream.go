package transcript

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Streaming text grows by a delta at a time. Rendering it whole on every
// delta re-parses and re-wraps everything streamed so far, which is
// quadratic over a long answer (ARCH-10: "Markdown re-parsing is limited
// to the open block"). streamCache keeps the rows of the blocks that
// later text cannot change any more, and each delta renders only what
// comes after them (stream_open.go). The result is that of rendering the
// whole text, but for escape sequences that run over several lines.
type streamCache struct {
	turnID string
	key    streamKey

	seen   string   // raw[:closed]
	closed int      // where the open end starts
	read   int      // raw[:read] is read for final blocks (whole lines)
	lines  []string // rows of the final blocks, bullet on the first
	top    mdTop    // the state after them
	lexed  bool     // the text holds Markdown (needsMarkdown)
	next   int      // the open list's first item's number, when items before it are final (0: none are)
	fence  *openFence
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
	sc.advance(raw, c)
	open := sc.openRows(raw, c)
	kept := sc.lines
	if m.streamOpen(st) && unfinished(raw) {
		// Hold back the row the newline has not finished.
		if len(open) > 0 {
			open = trimBlankTail(open[:len(open)-1])
		} else if len(kept) > 0 {
			kept = kept[:len(kept)-1]
			for len(kept) > 0 && kept[len(kept)-1] == "" {
				kept = kept[:len(kept)-1]
			}
		}
	}
	rows := bulletLines(open, len(kept) == 0, c)
	out := make([]string, 0, len(kept)+len(rows))
	out = append(append(out, kept...), rows...)
	if len(out) == 0 {
		// Nothing complete yet: the bullet alone.
		return []string{c.O.Theme.Render(theme.TextStrong, c.O.Glyphs.Bullet)}
	}
	return out
}

// unfinished reports a text whose last line has begun and not ended.
func unfinished(raw string) bool {
	return !blankString(raw[strings.LastIndexByte(raw, '\n')+1:])
}

// trimBlankTail drops empty rows at the end.
func trimBlankTail(ls []sline) []sline {
	for len(ls) > 0 && slineBlank(ls[len(ls)-1]) {
		ls = ls[:len(ls)-1]
	}
	return ls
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
