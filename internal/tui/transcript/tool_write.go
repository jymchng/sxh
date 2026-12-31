package transcript

import (
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Write {path, content}: "● Write(<path>)", then
// "  ⎿  Wrote N lines to <path>" and the first numbered lines of the file
// (all of them in Detailed mode).
func init() {
	RegisterTool("Write", ToolRenderer{
		Title: "Write",
		Arg:   filePathArg,
		Body:  writeBody,
		Denied: func(call, _ *state.Item, c RenderCtx) []string {
			return writeRows(call, "Rejected write to ", c)
		},
	})
}

// writePreviewLines is how many written lines show when collapsed.
const writePreviewLines = 10

// numberIndent is the indent before a line number in file previews and
// diffs ("      16 +def mod(a, b):").
const numberIndent = 6

// writeBody: a Write over an existing file is drawn as the Edit it
// amounts to, "Added 2 lines, removed 1 line" and the diff (Claude Code
// 2.1.358, live); the daemon sends the file's lines before and after as
// the result's edit hunks.
func writeBody(call, result *state.Item, c RenderCtx) []string {
	if result != nil {
		if hunks := parseEditHunks(resultOf(result).Edit); len(hunks) > 0 {
			groups, added, removed := editDiff(hunks)
			out := fitLines(resultBlock(wrapSpans(diffSummary(added, removed), c.W-ResultIndent, c.W-ResultIndent), c), c.W)
			return append(out, diffGroupRows(groups, editLang(call, c), c)...)
		}
		if _, out, _ := toolResult(result); strings.HasPrefix(out, "The file ") {
			// Written over with what it held: Claude Code 2.1.358 shows
			// an empty result (live).
			return fitLines(resultBlock([]sline{{}}, c), c.W)
		}
	}
	return writeRows(call, "", c)
}

// writeRows renders a written file ("Wrote N lines to <path>") or, with
// rejected set, a refused write ("Rejected write to <path>") and the
// numbered content.
func writeRows(call *state.Item, rejected string, c RenderCtx) []string {
	_, _, args := toolCall(call)
	path := term.Sanitize(relToWorkspace(filePathArg(args), c.S.Info().WorkspacePath), term.Inline)
	if c.O.Detailed && rejected == "" {
		// The detailed view names the file as the call did, by its
		// whole path (Claude Code 2.1.358, live, ctrl+o).
		path = term.Sanitize(filePathArg(args), term.Inline)
	}
	lines := sanitizeLines(splitLines(argString(args, "content")))
	// "Wrote 3 lines to new.txt": the count and the path in bold.
	bold := theme.Spec{Bold: true}
	noun := " lines to "
	if len(lines) == 1 {
		noun = " line to "
	}
	head := []span{plainSpan("Wrote "), {text: itoa(len(lines)), sp: bold}, plainSpan(noun), {text: path, sp: bold}}
	if rejected != "" {
		// Claude Code's detailed view names the refused file by its
		// absolute path.
		if c.O.Detailed && c.O.Workspace != "" && path != "" && !filepath.IsAbs(path) && !strings.HasPrefix(path, "~") {
			path = filepath.Join(c.O.Workspace, path)
		}
		head = []span{tokSpan(c.O.Theme, theme.Subtle, rejected+path)}
	}
	out := fitLines(resultBlock(wrapSpans(head, c.W-ResultIndent, c.W-ResultIndent), c), c.W)
	shown := lines
	if !c.O.Detailed && len(shown) > writePreviewLines {
		shown = shown[:writePreviewLines]
	}
	// The lines are highlighted by the file's language, as a diff's
	// unchanged lines are (off the render path; plain until ready).
	var hi [][]span
	if lang := editLang(call, c); lang != "" && len(shown) > 0 {
		hi, _ = hunkSpans(shown, lang, c.O.Theme)
	}
	digits := len(itoa(len(shown)))
	if len(lines) == 0 {
		// "1 (No content)" (Claude Code 2.1.358, live).
		out = append(out, diffLine(0, 1, 1, "(No content)", nil, nil, c)...)
	}
	for i, l := range shown {
		var code []span
		if i < len(hi) {
			code = hi[i]
		}
		out = append(out, diffLine(0, i+1, digits, l, code, nil, c)...)
	}
	if hidden := len(lines) - len(shown); hidden > 0 {
		// Without "(ctrl+o to expand)", unlike a command's output (Claude
		// Code 2.1.358, live).
		more := sline{tokSpan(c.O.Theme, theme.Subtle, c.O.Glyphs.Ellipsis+" +"+plural(hidden, "line"))}
		out = append(out, fitLines([]sline{more.prefixed(plainSpan(strings.Repeat(" ", ResultIndent)))}, c.W)...)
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
