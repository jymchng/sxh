package transcript

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// LevelGlyphError is the level of a system item drawn as Claude Code's
// error notice row: `∷ <text>` with the glyph and the italic text in the
// error colour (2.1.337 subtype agents_killed: `Background agents
// stopped`).
const LevelGlyphError = "glyph_error"

// ErrorNoticeRow renders `∷ <text>` in the error colour, the text in
// italics. Wrapped rows hang under the text.
func ErrorNoticeRow(text string, c RenderCtx) []string {
	gsp := c.O.Theme.Spec(theme.Error)
	it := gsp.Merge(theme.Spec{Italic: true})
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
