package transcript

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// write_file {path, content}: "● Write(<path>)", then
// "  ⎿  Wrote N lines to <path>" and the first numbered lines of the file
// (all of them in Detailed mode).
func init() {
	RegisterTool("write_file", ToolRenderer{
		Title: "Write",
		Arg:   func(a json.RawMessage) string { return argString(a, "path") },
		Body:  writeBody,
		Denied: func(call, _ *state.Item, note string, c RenderCtx) []string {
			return writeRows(call, "Rejected write to ", note, c)
		},
	})
}

// writePreviewLines is how many written lines show when collapsed.
const writePreviewLines = 10

// numberIndent is the indent before a line number in file previews and
// diffs ("      16 +def mod(a, b):").
const numberIndent = 6

func writeBody(call, _ *state.Item, c RenderCtx) []string { return writeRows(call, "", "", c) }

// writeRows renders a written file ("Wrote N lines to <path>") or, with
// rejected set, a refused write ("Rejected write to <path>", the
// reviewer's comment after it) and the numbered content.
func writeRows(call *state.Item, rejected, note string, c RenderCtx) []string {
	_, _, args := toolCall(call)
	path := term.Sanitize(argString(args, "path"), term.Inline)
	lines := splitLines(term.Sanitize(argString(args, "content"), term.Prose))
	head := plainSpan("Wrote " + plural(len(lines), "line") + " to " + path)
	if rejected != "" {
		txt := rejected + path
		if note != "" {
			txt += " " + c.O.Glyphs.Sep + " " + note
		}
		head = tokSpan(c.O.Theme, theme.Subtle, txt)
	}
	out := fitLines(resultBlock(wrapSpans([]span{head}, c.W-ResultIndent, c.W-ResultIndent), c), c.W)
	shown := lines
	if !c.O.Detailed && len(shown) > writePreviewLines {
		shown = shown[:writePreviewLines]
	}
	digits := len(itoa(len(shown)))
	num := c.O.Theme.Spec(theme.Subtle)
	for i, l := range shown {
		prefix := sline{
			indentSpan(numberIndent),
			{text: term.PadLeft(itoa(i+1), digits), sp: num},
			plainSpan(" "),
		}
		out = append(out, numberedRows(prefix, []span{plainSpan(l)}, theme.Spec{}, c)...)
	}
	if hidden := len(lines) - len(shown); hidden > 0 {
		out = append(out, fitLines([]sline{moreRow(hidden, c).prefixed(plainSpan(strings.Repeat(" ", ResultIndent)))}, c.W)...)
	}
	return out
}

// indentSpan is leading indentation that no band or style applies to.
func indentSpan(n int) span { return span{text: strings.Repeat(" ", n), raw: true} }

// numberedRows lays out one numbered line: the prefix, then the text
// truncated to the row (collapsed) or hard-wrapped under the text column
// (Detailed). The band (a diff background) covers the number and the
// text, not the leading indent.
func numberedRows(prefix sline, text []span, band theme.Spec, c RenderCtx) []string {
	pw := prefix.width()
	avail := max(c.W-pw, 1)
	var rows []sline
	if c.O.Detailed {
		for i, l := range hardWrapSpans(text, avail) {
			if i == 0 {
				rows = append(rows, l.prefixed(prefix...))
			} else {
				rows = append(rows, l.prefixed(indentSpan(pw)))
			}
		}
	} else {
		rows = []sline{truncSpans(sline(text), avail, c.O.Glyphs.Ellipsis).prefixed(prefix...)}
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		r = truncSpans(r, c.W, "")
		if band.IsZero() {
			r = trimRightSpaces(r)
		}
		out[i] = r.render(band)
	}
	return out
}
