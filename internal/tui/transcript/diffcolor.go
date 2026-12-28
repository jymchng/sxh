package transcript

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The diff of an Edit or a Write, as Claude Code 2.1.358 draws it (live,
// docs/cc-parity/captures/cc-2.1.358/composer; the layout and the word
// rule are read in the 2.1.337 bundle, the colours are the 256-colour
// ones of the live screens):
//
//	␣␣␣␣␣ 17 -  if n > limit {␣␣␣␣…      removed: gutter and marker in the
//	␣␣␣␣␣ 17 +  // check the limit       decoration colour on the band, the
//	␣␣␣␣␣ 18    return x                 text light on the band, padded
//
// Five columns of indent, the line number between two blanks, the
// marker, the code. A row is twelve columns narrower than the screen; a
// longer line wraps in the code column, its next rows with no number and
// the marker again. Unchanged lines have a dim gutter and no band. Added
// and unchanged lines are highlighted with the syntax theme (Monokai
// Extended on dark themes, GitHub on light ones, the ANSI colours on the
// ANSI themes); removed lines are not.

// diffIndent is the indent of a diff row; diffMargin what a row leaves
// free of the screen's width, indent included.
const (
	diffIndent = 5
	diffMargin = 12
)

// diffPalette is a theme's syntax colours in a diff.
type diffPalette struct {
	fg     ansi.Color             // the text on a band
	scopes map[hlScope]ansi.Color // on unchanged lines
	added  map[hlScope]ansi.Color // on the added band (nil: scopes)
	// wordPlain: a changed word is drawn in fg, without its syntax colour.
	wordPlain bool
	// dimRemoved: removed rows are dim (the ANSI themes have no band).
	dimRemoved bool
}

func ix(n uint8) ansi.Color { return ansi.IndexedColor(n) }

func scopeColors(keyword, storage, green, literal, str, title, params, comment ansi.Color) map[hlScope]ansi.Color {
	return map[hlScope]ansi.Color{
		scKeyword: keyword, scStorage: storage, scBuiltin: green, scType: green, scLiteral: literal,
		scNumber: literal, scString: str, scTitle: title, scTitleFunc: title, scTitleClass: title,
		scParams: params, scComment: comment, scMeta: comment, scAttr: green,
	}
}

var (
	// Monokai Extended: keyword 204, storage 81, built-in, type and
	// title 148, literal and number 141, string 186, params 208, comment
	// 246; on the added band keyword 218, number 189, params 223,
	// comment 251.
	diffDark = &diffPalette{
		fg:        ix(231),
		scopes:    scopeColors(ix(204), ix(81), ix(148), ix(141), ix(186), ix(148), ix(208), ix(246)),
		added:     scopeColors(ix(218), ix(81), ix(148), ix(189), ix(186), ix(148), ix(223), ix(251)),
		wordPlain: true,
	}
	// GitHub: keyword and storage 125, built-in, type, literal, number
	// and params 25, string 18, title 61, comment 241.
	diffLight = &diffPalette{
		fg:     ix(236),
		scopes: scopeColors(ix(125), ix(125), ix(25), ix(25), ix(18), ix(61), ix(25), ix(241)),
	}
	// The ANSI themes: keyword bright magenta, storage, built-in and
	// type bright cyan, literal and number bright blue, string bright
	// green, title bright yellow, comment bright black.
	diffANSI = &diffPalette{
		scopes: map[hlScope]ansi.Color{
			scKeyword: ansi.BrightMagenta, scStorage: ansi.BrightCyan, scBuiltin: ansi.BrightCyan, scType: ansi.BrightCyan,
			scLiteral: ansi.BrightBlue, scNumber: ansi.BrightBlue, scString: ansi.BrightGreen, scTitle: ansi.BrightYellow,
			scTitleFunc: ansi.BrightYellow, scTitleClass: ansi.BrightYellow, scComment: ansi.BrightBlack, scMeta: ansi.BrightBlack,
		},
		dimRemoved: true,
	}
	diffPlain = &diffPalette{}
)

// diffPaletteFor is the theme's diff palette.
func diffPaletteFor(th *theme.Theme) *diffPalette {
	switch {
	case th == nil || th.NoColor:
		return diffPlain
	case th.ANSI16:
		return diffANSI
	case th.Dark:
		return diffDark
	}
	return diffLight
}

// color is a class's colour on a row of kind ('+', '-', ' ').
func (p *diffPalette) color(sc hlScope, kind byte) ansi.Color {
	if kind == '+' && p.added != nil {
		if c, ok := p.added[sc]; ok {
			return c
		}
	}
	if c, ok := p.scopes[sc]; ok {
		return c
	}
	if kind != ' ' {
		return p.fg
	}
	return nil
}

// diffWidth is the width of a diff row's gutter, marker and code.
func diffWidth(c RenderCtx) int { return max(c.W-diffMargin, 8) }

// diffLine draws one line of a diff or of a written file as rows: kind
// is '+', '-' or ' ' (0: a written file's line, which has no marker), n
// its line number in digits columns, code its text as highlighted spans
// (nil: text, plain) and words the changed byte ranges of text.
func diffLine(kind byte, n, digits int, text string, code []span, words [][2]int, c RenderCtx) []string {
	th := c.O.Theme
	pal := diffPaletteFor(th)
	var band, deco, word theme.Spec
	switch kind {
	case '+':
		band, deco, word = th.Spec(theme.DiffAddedBg), th.Spec(theme.DiffAddedMarker), th.Spec(theme.DiffAddedWord)
	case '-':
		band, deco, word = th.Spec(theme.DiffRemovedBg), th.Spec(theme.DiffRemovedMarker), th.Spec(theme.DiffRemovedWord)
	default:
		deco = th.Spec(theme.DiffContext)
	}
	changed := kind == '+' || kind == '-'
	if code == nil || kind == '-' {
		code = []span{plainSpan(text)}
	}
	// The code in the row's colours: a class's colour, else the band's
	// text colour.
	spans := make([]span, 0, len(code))
	for _, s := range code {
		sp := theme.Spec{FG: pal.color(s.scope, max(kind, ' '))}
		if kind == '-' && pal.dimRemoved {
			sp.Faint = true
		}
		spans = append(spans, span{text: s.text, sp: sp})
	}
	if changed && len(words) > 0 {
		over := word
		if pal.wordPlain {
			over.FG = pal.fg
		}
		spans = overlaySpans(spans, words, over, pal.wordPlain)
	}
	markerW := 1
	if kind == 0 {
		markerW = 0
	}
	codeW := max(diffWidth(c)-digits-2-markerW, 1)
	var out []string
	for i, row := range hardWrapSpans(spans, codeW) {
		gutter := strings.Repeat(" ", digits+2)
		if i == 0 {
			gutter = " " + term.PadLeft(itoa(n), digits) + " "
		}
		if markerW > 0 {
			gutter += string(kind)
		}
		line := sline{indentSpan(diffIndent), {text: gutter, sp: deco}}
		line = append(line, row...)
		if changed {
			if pad := codeW - row.width(); pad > 0 {
				line = append(line, plainSpan(strings.Repeat(" ", pad)))
			}
		} else {
			line = trimRightSpaces(line)
		}
		out = append(out, truncSpans(line, c.W, "").render(band))
	}
	return out
}
