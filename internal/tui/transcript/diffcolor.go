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
		scSymbol: literal, scOperator: keyword, scAttribute: green, scStringTail: str, scFuncRest: params,
	}
}

// lightScopes completes the GitHub theme: a variable (self, this, a
// property, a constant, "$name") has the built-ins' colour, which
// Monokai leaves as text, and a class's name has none.
func lightScopes(m map[hlScope]ansi.Color, variable ansi.Color) map[hlScope]ansi.Color {
	m[scVarLang], m[scVariable] = variable, variable
	delete(m, scTitleClass)
	return m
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
		scopes: lightScopes(scopeColors(ix(125), ix(125), ix(25), ix(25), ix(18), ix(61), ix(25), ix(241)), ix(25)),
	}
	// The light daltonized theme's added band takes 24 and 240 where
	// the others have 25 and 241, and 54 for a title.
	diffLightDaltonized = &diffPalette{
		fg:     ix(236),
		scopes: diffLight.scopes,
		added:  lightScopes(scopeColors(ix(125), ix(125), ix(24), ix(24), ix(18), ix(54), ix(24), ix(240)), ix(24)),
	}
	// The text of an ANSI theme's diff is white (black when light).
	diffANSI      = &diffPalette{fg: ansi.White, scopes: ansiScopes, dimRemoved: true}
	diffANSILight = &diffPalette{fg: ansi.Black, scopes: ansiScopes, dimRemoved: true}
	diffPlain     = &diffPalette{}
)

// The same syntax themes on a 24-bit terminal (Claude Code 2.1.358 with
// COLORTERM=truecolor, live: captures/cc-2.1.358/colours). They are not
// the 256-colour tables' RGB values, nor do those tables follow from
// these by the palette rule of the theme tokens: the highlighter keeps
// two tables of its own. A changed word keeps its syntax colour here.
var (
	// Monokai Extended: text rgb(248,248,242), keyword rgb(250,70,135),
	// storage rgb(102,217,239), built-in, type and title
	// rgb(166,226,46), literal and number rgb(190,132,255), string
	// rgb(230,219,116), params rgb(253,151,31), comment
	// rgb(153,149,128); on the added band keyword rgb(255,125,170),
	// number rgb(200,150,255), comment rgb(175,170,145).
	diffDarkRGB = &diffPalette{
		fg:     rgbc(248, 248, 242),
		scopes: scopeColors(rgbc(250, 70, 135), rgbc(102, 217, 239), rgbc(166, 226, 46), rgbc(190, 132, 255), rgbc(230, 219, 116), rgbc(166, 226, 46), rgbc(253, 151, 31), rgbc(153, 149, 128)),
		added:  scopeColors(rgbc(255, 125, 170), rgbc(102, 217, 239), rgbc(166, 226, 46), rgbc(200, 150, 255), rgbc(230, 219, 116), rgbc(166, 226, 46), rgbc(253, 151, 31), rgbc(175, 170, 145)),
	}
	// GitHub: text rgb(51,51,51), keyword and storage rgb(167,29,93),
	// built-in, type, literal, number and params rgb(0,114,158), string
	// rgb(24,45,145), title rgb(114,93,163), comment rgb(101,103,101).
	diffLightRGB = &diffPalette{
		fg:     rgbc(51, 51, 51),
		scopes: lightScopes(scopeColors(rgbc(167, 29, 93), rgbc(167, 29, 93), rgbc(0, 114, 158), rgbc(0, 114, 158), rgbc(24, 45, 145), rgbc(114, 93, 163), rgbc(0, 114, 158), rgbc(101, 103, 101)), rgbc(0, 114, 158)),
	}
	// The light daltonized theme's added band: rgb(0,98,120),
	// rgb(110,40,140) for a title and rgb(90,92,90) for a comment.
	diffLightDaltonizedRGB = &diffPalette{
		fg:     rgbc(51, 51, 51),
		scopes: diffLightRGB.scopes,
		added:  lightScopes(scopeColors(rgbc(167, 29, 93), rgbc(167, 29, 93), rgbc(0, 98, 120), rgbc(0, 98, 120), rgbc(24, 45, 145), rgbc(110, 40, 140), rgbc(0, 98, 120), rgbc(90, 92, 90)), rgbc(0, 98, 120)),
	}
)

func rgbc(r, g, b uint8) ansi.Color {
	return ansi.TrueColor(uint32(r)<<16 | uint32(g)<<8 | uint32(b))
}

// The ANSI themes: keyword bright magenta, storage, built-in and type
// bright cyan, literal and number bright blue, string bright green,
// title bright yellow, comment bright black.
var (
	ansiScopes = map[hlScope]ansi.Color{
		scKeyword: ansi.BrightMagenta, scStorage: ansi.BrightCyan, scBuiltin: ansi.BrightCyan, scType: ansi.BrightCyan,
		scLiteral: ansi.BrightBlue, scNumber: ansi.BrightBlue, scString: ansi.BrightGreen, scTitle: ansi.BrightYellow,
		scTitleFunc: ansi.BrightYellow, scTitleClass: ansi.BrightYellow, scComment: ansi.BrightBlack, scMeta: ansi.BrightBlack,
	}
)

// diffPaletteFor is the theme's diff palette.
func diffPaletteFor(th *theme.Theme) *diffPalette {
	switch {
	case th == nil || th.NoColor:
		return diffPlain
	case th.ANSI16 && th.Dark:
		return diffANSI
	case th.ANSI16:
		return diffANSILight
	case th.Dark && th.TrueColor:
		return diffDarkRGB
	case th.Dark:
		return diffDark
	case strings.Contains(th.Name, "daltonized") && th.TrueColor:
		return diffLightDaltonizedRGB
	case strings.Contains(th.Name, "daltonized"):
		return diffLightDaltonized
	case th.TrueColor:
		return diffLightRGB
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
	if kind != ' ' || p.dimRemoved {
		return p.fg // the ANSI themes colour unchanged text too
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
	return diffLineAt(c.O.Theme, kind, n, digits, text, code, words, diffIndent, diffWidth(c), true)
}

// diffLineAt is diffLine at an indent, width columns wide after it;
// with pad a changed row's band goes to that width.
func diffLineAt(th *theme.Theme, kind byte, n, digits int, text string, code []span, words [][2]int, indent, width int, pad bool) []string {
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
	codeW := max(width-digits-2-markerW, 1)
	var out []string
	for i, row := range hardWrapSpans(spans, codeW) {
		gutter := strings.Repeat(" ", digits+2)
		if i == 0 {
			gutter = " " + term.PadLeft(itoa(n), digits) + " "
		}
		if markerW > 0 {
			gutter += string(kind)
		}
		line := sline{{text: gutter, sp: deco}}
		line = append(line, row...)
		if changed && pad {
			if fill := codeW - row.width(); fill > 0 {
				line = append(line, span{text: strings.Repeat(" ", fill), sp: theme.Spec{FG: pal.fg}})
			}
		} else if !changed {
			line = trimRightSpaces(line)
		}
		// The band starts at the gutter: the indent is outside it.
		out = append(out, strings.Repeat(" ", indent)+line.render(band))
	}
	return out
}

// DiffRow is one line of a diff for DiffRowLines: Kind is '+', '-' or
// ' ' (0: a line of a new file, which has no marker column), N its line
// number.
type DiffRow struct {
	Kind byte
	N    int
	Text string
}

// DiffRowLines draws the rows of a permission prompt's diff as the
// conversation draws them, each as its screen rows: at indent, width
// columns wide, the bands ending at the text (Claude Code 2.1.358, live:
// the prompt does not pad them). file names the language; the k-th
// removed line of a run and its k-th added line get word emphasis.
func DiffRowLines(th *theme.Theme, file string, rows []DiffRow, digits, indent, width int) [][]string {
	return diffRowLines(th, file, rows, digits, indent, width, false)
}

// DiffRowLinesPadded is DiffRowLines with the bands of the changed rows
// going to width, as in the conversation (the theme picker's preview).
func DiffRowLinesPadded(th *theme.Theme, file string, rows []DiffRow, digits, indent, width int) [][]string {
	return diffRowLines(th, file, rows, digits, indent, width, true)
}

func diffRowLines(th *theme.Theme, file string, rows []DiffRow, digits, indent, width int, pad bool) [][]string {
	var lines []string
	at := make([]int, len(rows))
	for i, r := range rows {
		at[i] = -1
		if r.Kind != '-' {
			at[i] = len(lines)
			lines = append(lines, r.Text)
		}
	}
	var hi [][]span
	if lang := diffLexerName(file); lang != "" && len(lines) > 0 {
		hi, _ = hunkSpans(lines, file, th)
	}
	ops := make([]diffOp, len(rows))
	for i, r := range rows {
		ops[i] = diffOp{kind: r.Kind, text: r.Text}
	}
	markWords(ops)
	out := make([][]string, len(rows))
	for i, r := range rows {
		var code []span
		if at[i] >= 0 && at[i] < len(hi) {
			code = hi[at[i]]
		}
		out[i] = diffLineAt(th, r.Kind, r.N, digits, r.Text, code, ops[i].words, indent, width, pad)
	}
	return out
}
