package transcript

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// NoticeRowGlyph renders `∷ <text>` with the glyph in the colour of
// glyph and the text in dim italics: Claude Code 2.1.339's notice row of
// a command that cannot run ("∷ Unknown command: /x", the glyph in the
// warning colour). Wrapped rows hang under the text.
func NoticeRowGlyph(text string, glyph theme.Token, c RenderCtx) []string {
	it := c.O.Theme.Spec(theme.Subtle).Merge(theme.Spec{Italic: true})
	gsp := c.O.Theme.Spec(glyph)
	g := c.O.Glyphs.Notice
	hang := term.Width(g) + 1
	rows := wrapSpans([]span{{text: term.Sanitize(text, term.Inline), sp: it}}, max(c.W-hang, 1), max(c.W-hang, 1))
	for i, r := range rows {
		if i == 0 {
			rows[i] = r.prefixed(span{text: g, sp: gsp}, plainSpan(" "))
		} else {
			rows[i] = r.prefixed(plainSpan(strings.Repeat(" ", hang)))
		}
	}
	return fitLines(rows, c.W)
}

// WarningNoticeRows renders a warning of the harness that is longer
// than a row as Claude Code 2.1.358 does (live, the notice of a stop
// blocked nine times at 76, 93, 100, 110 and 120 columns): `∷` in the
// warning colour, the text in dim italics, wrapped ten cells short of
// the width, the rows after the first under the text.
//
// The wrapping is the one of Claude Code's text rows, which keeps the
// blank between two words at the end of a row and, when a row is full
// to the last cell, counts it at the start of the next row (where it is
// not drawn): at 93 columns the second row ends at `return` though
// `success` would fill it exactly.
func WarningNoticeRows(text string, c RenderCtx) []string {
	it := c.O.Theme.Spec(theme.Subtle).Merge(theme.Spec{Italic: true})
	g := c.O.Glyphs.Notice
	hang := term.Width(g) + 1
	var out []sline
	for i, l := range wrapKeepingBlanks(term.Sanitize(text, term.Inline), max(c.W-10, 10)) {
		lead := plainSpan(strings.Repeat(" ", hang))
		row := sline{{text: l, sp: it}}
		if i == 0 {
			out = append(out, row.prefixed(span{text: g, sp: c.O.Theme.Spec(theme.Warning)}, plainSpan(" ")))
			continue
		}
		out = append(out, row.prefixed(lead))
	}
	return fitLines(out, c.W)
}

// wrapKeepingBlanks wraps text at cols cells word by word. The blank
// before a word belongs to the row the word would have gone on: at the
// end of the row when the word moves down, at the start of the next
// row, counted but not kept, when the row was already full.
func wrapKeepingBlanks(text string, cols int) []string {
	var rows []string
	row, n := "", 0
	for i, w := range strings.Fields(text) {
		wl := term.Width(w)
		if i > 0 {
			if n >= cols {
				rows = append(rows, row)
				row, n = "", 0
			}
			n++ // the blank
			if n+wl > cols && n > 1 {
				rows = append(rows, row)
				row, n = "", 0
			} else if row != "" {
				row += " "
			}
		}
		row += w
		n += wl
	}
	if row != "" || len(rows) == 0 {
		rows = append(rows, row)
	}
	return rows
}
