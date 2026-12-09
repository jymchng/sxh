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
