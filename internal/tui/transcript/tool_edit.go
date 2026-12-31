package transcript

import (
	"encoding/json"
	"math"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Edit {path, old_string, new_string, replace_all}: "● Update(<path>)",
// then "  ⎿  Added X lines, removed Y lines" and a numbered diff with file
// line numbers and three lines of context (tui/16). A rejected edit reads
// "  ⎿  Rejected update to <path>" and keeps its diff (tui/44). An error
// result shows the error instead (the default body).
func init() {
	RegisterTool("Edit", ToolRenderer{
		Title:  "Update",
		Arg:    filePathArg,
		Body:   editBody,
		Denied: editDenied,
		Failed: editFailed,
	})
}

// editFailed: a failed edit reads "Couldn't edit file", or "File not
// found", without the error's text; the detailed view has it (Claude Code
// 2.1.358, live).
func editFailed(_, result *state.Item, c RenderCtx) []string {
	_, out, _ := toolResult(result)
	txt := "Couldn't edit file"
	if strings.Contains(out, "File does not exist.") {
		txt = "File not found"
	}
	return fitLines(resultBlock([]sline{{tokSpan(c.O.Theme, theme.Error, txt)}}, c), c.W)
}

// diffContext is the unchanged lines shown on each side of a change.
const diffContext = 3

// editHunk is a region of the file before and after an edit; the starts
// are 1-based file line numbers (docs/protocol/turns.md, "Edit hunks").
type editHunk struct {
	OldStart int      `json:"old_start"`
	NewStart int      `json:"new_start"`
	OldLines []string `json:"old_lines"`
	NewLines []string `json:"new_lines"`
}

// parseEditHunks reads {"hunks": […]} (the "edit" value of a result or a
// preview).
func parseEditHunks(edit json.RawMessage) []editHunk {
	if len(edit) == 0 {
		return nil
	}
	var e struct {
		Hunks []editHunk `json:"hunks"`
	}
	if json.Unmarshal(edit, &e) != nil {
		return nil
	}
	for i := range e.Hunks {
		e.Hunks[i].OldStart = max(e.Hunks[i].OldStart, 1)
		e.Hunks[i].NewStart = max(e.Hunks[i].NewStart, 1)
	}
	return e.Hunks
}

// editHunksFor finds the hunks of an edit call: the result's (an applied
// or a denied edit), else the live preview's, else one hunk built from
// old_string and new_string with line numbers relative to the snippet (a
// daemon without the edit_hunks feature).
func editHunksFor(call, result *state.Item, c RenderCtx) []editHunk {
	if result != nil {
		if h := parseEditHunks(resultOf(result).Edit); len(h) > 0 {
			return h
		}
	}
	callID, _, args := toolCall(call)
	if c.S != nil && callID != "" {
		if ts := c.S.Tool(callID); ts != nil && len(ts.Preview) > 0 {
			var p struct {
				Edit json.RawMessage `json:"edit"`
			}
			if json.Unmarshal(ts.Preview, &p) == nil {
				if h := parseEditHunks(p.Edit); len(h) > 0 {
					return h
				}
			}
		}
	}
	return []editHunk{{
		OldStart: 1, NewStart: 1,
		OldLines: splitLines(argString(args, "old_string")),
		NewLines: splitLines(argString(args, "new_string")),
	}}
}

// diffGroup is a run of diff lines to show together; groups are separated
// by a "..." row.
type diffGroup struct {
	ops                []diffOp
	oldStart, newStart int // file line numbers of the hunk's first lines
}

// editDiff diffs every hunk and keeps diffContext unchanged lines around
// each change.
func editDiff(hunks []editHunk) (groups []diffGroup, added, removed int) {
	for _, h := range hunks {
		oldL, newL := sanitizeLines(h.OldLines), sanitizeLines(h.NewLines)
		ops := lineDiff(oldL, newL)
		for _, op := range ops {
			switch op.kind {
			case '+':
				added++
			case '-':
				removed++
			}
		}
		for _, g := range contextGroups(ops, diffContext) {
			groups = append(groups, diffGroup{ops: g, oldStart: h.OldStart, newStart: h.NewStart})
		}
	}
	return groups, added, removed
}

func sanitizeLines(ls []string) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = strings.TrimRight(term.Sanitize(LeadingTabs(l), term.Prose), "\n")
	}
	return out
}

// LeadingTabs draws the tabs a line of a file starts with as two spaces
// each, as Claude Code 2.1.358 does in the diff of an Edit and the lines
// of a Write (live: a Go file's body is two columns in).
func LeadingTabs(l string) string {
	n := 0
	for n < len(l) && l[n] == '\t' {
		n++
	}
	if n == 0 {
		return l
	}
	return strings.Repeat("  ", n) + l[n:]
}

// contextGroups keeps the changed lines of ops and up to n unchanged lines
// on each side; lines further away are dropped, which splits the ops into
// groups. Ops without a change give no group.
func contextGroups(ops []diffOp, n int) [][]diffOp {
	keep := make([]bool, len(ops))
	any := false
	for i, op := range ops {
		if op.kind == ' ' {
			continue
		}
		any = true
		for j := max(i-n, 0); j <= min(i+n, len(ops)-1); j++ {
			keep[j] = true
		}
	}
	if !any {
		return nil
	}
	var out [][]diffOp
	for i := 0; i < len(ops); {
		if !keep[i] {
			i++
			continue
		}
		j := i
		for j < len(ops) && keep[j] {
			j++
		}
		out = append(out, ops[i:j])
		i = j
	}
	return out
}

func editBody(call, result *state.Item, c RenderCtx) []string {
	groups, added, removed := editDiff(editHunksFor(call, result, c))
	out := fitLines(resultBlock(wrapSpans(diffSummary(added, removed), c.W-ResultIndent, c.W-ResultIndent), c), c.W)
	return append(out, diffGroupRows(groups, editLang(call, c), c)...)
}

// diffSummary is "Added 7 lines, removed 3 lines", the counts in bold
// (Claude Code 2.1.358, live).
func diffSummary(added, removed int) []span {
	bold := theme.Spec{Bold: true}
	lines := func(n int) string {
		if n == 1 {
			return " line"
		}
		return " lines"
	}
	var out []span
	if added > 0 {
		out = append(out, plainSpan("Added "), span{text: itoa(added), sp: bold}, plainSpan(lines(added)))
	}
	if removed > 0 {
		verb := "Removed "
		if len(out) > 0 {
			verb = ", removed "
		}
		out = append(out, plainSpan(verb), span{text: itoa(removed), sp: bold}, plainSpan(lines(removed)))
	}
	if len(out) == 0 {
		return []span{plainSpan("No changes")}
	}
	return out
}

// editLang is the syntax language of an edit's diff rows: the edited
// file's name ("" with highlighting off), which chroma matches to a
// lexer (REND-04).
func editLang(call *state.Item, c RenderCtx) string {
	if c.O.NoSyntax {
		return ""
	}
	_, _, args := toolCall(call)
	return filePathArg(args)
}

// editDenied renders a rejected edit (tui/44): "  ⎿  Rejected update to
// <path>" and the diff that was refused.
func editDenied(call, result *state.Item, c RenderCtx) []string {
	_, _, args := toolCall(call)
	txt := "Rejected update to " + term.Sanitize(relToWorkspace(filePathArg(args), c.S.Info().WorkspacePath), term.Inline)
	sub := c.O.Theme.Spec(theme.Subtle)
	out := fitLines(resultBlock(wrapSpans([]span{{text: txt, sp: sub}}, c.W-ResultIndent, c.W-ResultIndent), c), c.W)
	groups, _, _ := editDiff(editHunksFor(call, result, c))
	return append(out, diffGroupRows(groups, editLang(call, c), c)...)
}

// diffGroupRows renders the groups as numbered rows, with "..." between
// groups: all of them, in the collapsed view too (Claude Code 2.1.358,
// live: an Edit of 700 lines shows its 1400 rows).
func diffGroupRows(groups []diffGroup, lang string, c RenderCtx) []string {
	return diffGroupRowsLimit(groups, lang, math.MaxInt, c)
}

// diffGroupRowsLimit is diffGroupRows with its own collapsed row count.
func diffGroupRowsLimit(groups []diffGroup, lang string, preview int, c RenderCtx) []string {
	maxN, total := 1, 0
	for _, g := range groups {
		total += len(g.ops)
		for _, op := range g.ops {
			maxN = max(maxN, g.lineNumber(op))
		}
	}
	digits := len(itoa(maxN))
	limit := total
	if !c.O.Detailed && total > preview {
		limit = preview
	}
	var out []string
	shown := 0
	for gi, g := range groups {
		if shown >= limit {
			break
		}
		if gi > 0 {
			sep := sline{indentSpan(numberIndent), tokSpan(c.O.Theme, theme.Subtle, strings.Repeat(" ", max(digits-3, 0))+"...")}
			out = append(out, fitLines([]sline{sep}, c.W)...)
		}
		// The group's added and context lines are highlighted as one
		// hunk, off the render path (hl.go); plain until ready.
		var code []string
		for _, op := range g.ops {
			if op.kind != '-' {
				code = append(code, op.text)
			}
		}
		var hi [][]span
		if lang != "" && len(code) > 0 {
			hi, _ = hunkSpans(code, lang, c.O.Theme)
		}
		ci := 0
		for _, op := range g.ops {
			if shown >= limit {
				break
			}
			var spans []span
			if op.kind != '-' {
				if ci < len(hi) {
					spans = hi[ci]
				}
				ci++
			}
			out = append(out, diffRows(op, g.lineNumber(op), digits, spans, c)...)
			shown++
		}
	}
	if hidden := total - shown; hidden > 0 {
		out = append(out, fitLines([]sline{moreRow(hidden, c).prefixed(plainSpan(strings.Repeat(" ", ResultIndent)))}, c.W)...)
	}
	return out
}

// lineNumber is the file line number of a diff line: the old file's for a
// removed line, the new file's otherwise.
func (g diffGroup) lineNumber(op diffOp) int {
	if op.kind == '-' {
		return g.oldStart + op.oldN
	}
	return g.newStart + op.newN
}

// diffRows renders one diff line (diffcolor.go).
func diffRows(op diffOp, n, digits int, code []span, c RenderCtx) []string {
	return diffLine(op.kind, n, digits, op.text, code, op.words, c)
}

// diffCodeSpans is one line of code highlighted for a diff row: lang is
// the file's name ("" = plain).
func diffCodeSpans(line, lang string, th *theme.Theme) []span {
	if lang == "" {
		return []span{plainSpan(line)}
	}
	return lineSpans(line, diffLexerName(lang), th)
}

// overlaySpans merges sp into the byte ranges of the spans' text: the
// changed words of a line. With replace the range takes sp's colours
// alone; otherwise it keeps its syntax colour over sp's background.
func overlaySpans(spans []span, ranges [][2]int, sp theme.Spec, replace bool) []span {
	if len(ranges) == 0 {
		return spans
	}
	var out []span
	pos := 0
	for _, s := range spans {
		start, end := pos, pos+len(s.text)
		pos = end
		cur := start
		for _, r := range ranges {
			lo, hi := max(r[0], start), min(r[1], end)
			if lo >= hi {
				continue
			}
			if lo > cur {
				out = append(out, span{text: s.text[cur-start : lo-start], sp: s.sp, link: s.link})
			}
			merged := s.sp.Merge(sp)
			if replace {
				merged = sp
			}
			out = append(out, span{text: s.text[lo-start : hi-start], sp: merged, link: s.link})
			cur = hi
		}
		if cur < end {
			out = append(out, span{text: s.text[cur-start:], sp: s.sp, link: s.link})
		}
	}
	return out
}

// Segment is a piece of a highlighted line.
type Segment struct {
	Text string
	Spec theme.Spec
}

// HighlightLine is one line of code highlighted for a diff row outside
// the transcript (the side diff panel): file is the file's name ("" =
// plain).
func HighlightLine(line, file string, th *theme.Theme) []Segment {
	spans := diffCodeSpans(line, file, th)
	out := make([]Segment, 0, len(spans))
	for _, s := range spans {
		out = append(out, Segment{Text: s.text, Spec: s.sp})
	}
	return out
}
