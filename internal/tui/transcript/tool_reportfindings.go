package transcript

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ReportFindings {level, findings} (Claude Code 2.1.337's code review
// card, renderToolResultMessage Zw/eS at bundle offset 32224772):
//
//	● Code review(high · 5 findings)
//	  ⎿  calc.py
//	       ●   3 [important]    [correctness]  Loop skips xs[0].
//	       ✓ 120                               Fixed thing.
//	     util/other.py
//	       ●   7                               Plain finding.
//
// The findings are grouped by file and, in a review of a stack of
// branches, by the branch each finding names (Claude Code 2.1.353, live:
// docs/cc-parity/captures/cc-2.1.353/code-review/reportfindings-row-
// stack.txt and reportfindings-row-order.txt): one group per (file,
// branch) pair, in the order the pairs first appear, under the heading
// `<file> (branch <name>)`, or `<file>` alone for findings with no
// branch. A heading longer than the row wraps. A row is the verdict's dot (red
// CONFIRMED, yellow PLAUSIBLE) or a green check for a fixed one, the
// line, the severity tag (until the finding is handled), the category
// and the summary with what became of it. When the summary column would
// be narrower than 16 cells the row is one wrapped line. The detailed
// view (ctrl+o) adds each finding's failure scenario under it. A call
// with no findings is its header alone.
func init() {
	RegisterTool("ReportFindings", ToolRenderer{
		Title: "Code review",
		Arg:   reportFindingsArg,
		Body:  reportFindingsBody,
	})
}

type rfFinding struct {
	File            string `json:"file"`
	Branch          string `json:"branch"`
	Line            *int64 `json:"line"`
	Summary         string `json:"summary"`
	FailureScenario string `json:"failure_scenario"`
	Category        string `json:"category"`
	Severity        string `json:"severity"`
	Verdict         string `json:"verdict"`
	Outcome         string `json:"outcome"`
}

type rfInput struct {
	Level    string      `json:"level"`
	Findings []rfFinding `json:"findings"`
}

// reportFindingsArg is "<level> · N findings" ("review" without a
// level).
func reportFindingsArg(a json.RawMessage) string {
	var in struct {
		Level    string            `json:"level"`
		Findings []json.RawMessage `json:"findings"`
	}
	_ = json.Unmarshal(a, &in)
	lv := in.Level
	if lv == "" {
		lv = "review"
	}
	n := len(in.Findings)
	w := "findings"
	if n == 1 {
		w = "finding"
	}
	return lv + " · " + strconv.Itoa(n) + " " + w
}

// rfMinSummary is the narrowest summary column of the table (Yw).
const rfMinSummary = 16

// rfTag is a finding's severity tag (xr): "[pre-existing]" until the
// finding is fixed or found needing no change.
func rfTag(f rfFinding) string {
	if f.Severity == "" || (f.Outcome != "" && f.Outcome != "skipped") {
		return ""
	}
	return "[" + strings.Replace(f.Severity, "_", "-", 1) + "]"
}

func rfLine(f rfFinding) string {
	if f.Line == nil {
		return ""
	}
	return strconv.FormatInt(*f.Line, 10)
}

func reportFindingsBody(call, _ *state.Item, c RenderCtx) []string {
	var in rfInput
	if call == nil {
		return nil
	}
	if _, _, args := toolCall(call); json.Unmarshal(args, &in) != nil || len(in.Findings) == 0 {
		return []string{}
	}
	th := c.O.Theme
	dim := th.Spec(theme.Subtle)
	lineW, tagW, catW := 0, 0, 0
	for _, f := range in.Findings {
		lineW = max(lineW, len(rfLine(f)))
		tagW = max(tagW, term.Width(rfTag(f)))
		if f.Category != "" {
			catW = max(catW, term.Width("["+f.Category+"]"))
		}
	}
	catW = min(24, catW)
	sumW := c.W - 14
	for _, w := range []int{lineW, tagW, catW} {
		if w > 0 {
			sumW -= w + 1
		}
	}
	table := sumW >= rfMinSummary

	glyph := func(f rfFinding) span {
		switch {
		case f.Outcome == "fixed":
			return tokSpan(th, theme.Success, "✓")
		case f.Verdict == "CONFIRMED":
			return tokSpan(th, theme.Error, "●")
		case f.Verdict == "PLAUSIBLE":
			return tokSpan(th, theme.Warning, "●")
		}
		return plainSpan("●")
	}
	tag := func(f rfFinding) span {
		if f.Severity == "important" {
			return tokSpan(th, theme.Error, rfTag(f))
		}
		return span{text: rfTag(f), sp: dim}
	}
	summary := func(f rfFinding) []span {
		out := []span{plainSpan(f.Summary)}
		switch f.Outcome {
		case "skipped":
			out = append(out, span{text: " [skipped]", sp: dim})
		case "no_change_needed":
			out = append(out, span{text: " [no change needed]", sp: dim})
		}
		return out
	}

	// The (file, branch) pairs in the order they first appear.
	type rfGroup struct{ file, branch string }
	var groups []rfGroup
	byGroup := map[rfGroup][]rfFinding{}
	for _, f := range in.Findings {
		k := rfGroup{f.File, f.Branch}
		if _, ok := byGroup[k]; !ok {
			groups = append(groups, k)
		}
		byGroup[k] = append(byGroup[k], f)
	}
	indent := plainSpan("  ")
	var rows []sline
	for _, k := range groups {
		head := term.Sanitize(k.file, term.Inline)
		if k.branch != "" {
			head += " (branch " + term.Sanitize(k.branch, term.Inline) + ")"
		}
		// A long heading is cut, in the middle of a word too, 10 cells
		// short of the terminal's width (live, 140 columns: 130 cells;
		// reportfindings-row-order.txt).
		for _, part := range rfCut(head, max(c.W-2*ResultIndent, 1)) {
			rows = append(rows, sline{tokSpan(th, theme.Suggestion, part)})
		}
		for _, f := range byGroup[k] {
			f.Summary = term.Sanitize(f.Summary, term.Inline)
			f.Category = term.Sanitize(f.Category, term.Inline)
			if table {
				rows = append(rows, rfTableRows(f, glyph(f), tag(f), summary(f), lineW, tagW, catW, sumW, c)...)
			} else {
				sp := []span{glyph(f)}
				if l := rfLine(f); l != "" {
					sp = append(sp, plainSpan(" "), tokSpan(th, theme.Suggestion, l))
				}
				if rfTag(f) != "" {
					sp = append(sp, plainSpan(" "), tag(f))
				}
				if f.Category != "" {
					sp = append(sp, span{text: " [" + f.Category + "]", sp: dim})
				}
				sp = append(sp, plainSpan(" "))
				sp = append(sp, summary(f)...)
				w := max(c.W-12, 1)
				for _, r := range hardBreakWrap(sp, w) {
					rows = append(rows, r.prefixed(indent))
				}
			}
			if c.O.Detailed && f.FailureScenario != "" {
				fs := term.Sanitize(f.FailureScenario, term.Inline)
				for _, r := range hardBreakWrap([]span{{text: fs, sp: dim}}, max(c.W-14, 1)) {
					rows = append(rows, r.prefixed(plainSpan("    ")))
				}
			}
		}
	}
	return fitLines(resultBlock(rows, c), c.W)
}

// rfCut cuts s into pieces of at most w cells.
func rfCut(s string, w int) []string {
	var out []string
	start, cells := 0, 0
	for i, r := range s {
		cw := term.Width(string(r))
		if cells+cw > w && i > start {
			out = append(out, s[start:i])
			start, cells = i, 0
		}
		cells += cw
	}
	return append(out, s[start:])
}

// hardBreakWrap wraps spans at w as Claude Code's <Text wrap="wrap">
// does (wrap-ansi with hard: true): words move to the next line when
// they do not fit, a word longer than a line is broken where that takes
// fewer lines, and the spaces at a break are dropped.
func hardBreakWrap(spans []span, w int) []sline {
	return cutSpans(spans, func(p string, _ bool) [][2]int { return inkWrapRanges(p, max(w, 1)) })
}

// inkWrapRanges is wrap-ansi's line breaking of a paragraph, as byte
// ranges of p without the spaces at the ends of a line.
func inkWrapRanges(p string, cols int) [][2]int {
	starts := []int{0} // start offset of each row
	rowW := 0          // width of the current row
	pos := 0
	newRow := func() { starts = append(starts, pos); rowW = 0 }
	wrapWord := func(word string) {
		visible := rowW
		rs := []rune(word)
		for i, r := range rs {
			cw := term.Width(string(r))
			if visible+cw > cols {
				newRow()
				visible = 0
			}
			pos += len(string(r))
			visible += cw
			rowW = visible
			if visible == cols && i < len(rs)-1 {
				newRow()
				visible = 0
			}
		}
		if visible == 0 && len(starts) > 1 && starts[len(starts)-1] == pos {
			starts = starts[:len(starts)-1] // an empty last row joins the one before
			rowW = term.Width(p[starts[len(starts)-1]:pos])
		}
	}
	for i, word := range strings.Split(p, " ") {
		if i > 0 {
			pos++ // the space, dropped at the start of a line
			if rowW > 0 {
				rowW++
			} else {
				starts[len(starts)-1] = pos
			}
		}
		ww := term.Width(word)
		if ww > cols {
			remaining := cols - rowW
			thisLine := 1 + (ww-remaining-1)/cols
			nextLine := (ww - 1) / cols
			if nextLine < thisLine {
				newRow()
			}
			wrapWord(word)
			continue
		}
		if rowW+ww > cols && rowW > 0 && ww > 0 {
			newRow()
		}
		pos += len(word)
		rowW += ww
	}
	out := make([][2]int, len(starts))
	for i, a := range starts {
		b := len(p)
		if i+1 < len(starts) {
			b = starts[i+1]
		}
		for b > a && p[b-1] == ' ' {
			b--
		}
		for a < b && p[a] == ' ' {
			a++
		}
		out[i] = [2]int{a, b}
	}
	return out
}

// rfTableRows lays out one finding as the table's columns, each wrapped
// in its own width.
func rfTableRows(f rfFinding, g, tag span, sum []span, lineW, tagW, catW, sumW int, c RenderCtx) []sline {
	th := c.O.Theme
	type col struct {
		w    int
		rows []sline
	}
	cols := []col{{w: 1, rows: []sline{{g}}}}
	if lineW > 0 {
		l := rfLine(f)
		cols = append(cols, col{w: lineW, rows: []sline{{plainSpan(strings.Repeat(" ", lineW-len(l))), tokSpan(th, theme.Suggestion, l)}}})
	}
	if tagW > 0 {
		cols = append(cols, col{w: tagW, rows: []sline{{tag}}})
	}
	if catW > 0 {
		var r []sline
		if f.Category != "" {
			r = hardBreakWrap([]span{{text: "[" + f.Category + "]", sp: c.O.Theme.Spec(theme.Subtle)}}, catW)
		}
		cols = append(cols, col{w: catW, rows: r})
	}
	cols = append(cols, col{w: sumW, rows: hardBreakWrap(sum, sumW)})
	n := 0
	for _, cl := range cols {
		n = max(n, len(cl.rows))
	}
	out := make([]sline, n)
	for i := range n {
		row := sline{plainSpan("  ")}
		for k, cl := range cols {
			if k > 0 {
				row = append(row, plainSpan(" "))
			}
			var cell sline
			if i < len(cl.rows) {
				cell = cl.rows[i]
			}
			if k < len(cols)-1 {
				cell = cell.pad(cl.w)
			}
			row = append(row, cell...)
		}
		out[i] = trimRight(row)
	}
	return out
}

// trimRight drops the trailing blanks of a row's last plain spans.
func trimRight(l sline) sline {
	for len(l) > 0 {
		last := l[len(l)-1]
		t := strings.TrimRight(last.text, " ")
		if t != "" || last.raw {
			l[len(l)-1].text = t
			return l
		}
		l = l[:len(l)-1]
	}
	return l
}
