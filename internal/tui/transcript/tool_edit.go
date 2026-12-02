package transcript

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// edit_file {path, old_string, new_string, replace_all}: "● Update(<path>)",
// then "  ⎿  Added X lines, removed Y lines" and a numbered diff of
// old_string against new_string. An error result shows the error instead
// (the default body).
func init() {
	RegisterTool("edit_file", ToolRenderer{
		Title: "Update",
		Arg:   func(a json.RawMessage) string { return argString(a, "path") },
		Body:  editBody,
	})
}

// EditLineStart returns the file line number of the first line of an
// edit's old_string. The daemon does not report it today, so diff line
// numbers are relative to the hunk (start at 1). Replace this seam once
// the edit result carries the real start line.
var EditLineStart = func(call, result *state.Item, c RenderCtx) int { return 1 }

// editPreviewRows is how many diff rows show when collapsed.
const editPreviewRows = 20

func editBody(call, result *state.Item, c RenderCtx) []string {
	_, _, args := call.ToolCall()
	oldL := splitLines(term.Sanitize(argString(args, "old_string"), term.Prose))
	newL := splitLines(term.Sanitize(argString(args, "new_string"), term.Prose))
	ops := lineDiff(oldL, newL)
	added, removed := 0, 0
	for _, op := range ops {
		switch op.kind {
		case '+':
			added++
		case '-':
			removed++
		}
	}
	var parts []string
	if added > 0 {
		parts = append(parts, "Added "+plural(added, "line"))
	}
	if removed > 0 {
		p := "removed " + plural(removed, "line")
		if len(parts) == 0 {
			p = "Removed " + plural(removed, "line")
		}
		parts = append(parts, p)
	}
	head := strings.Join(parts, ", ")
	if head == "" {
		head = "No changes"
	}
	out := fitLines(resultBlock(wrapSpans([]span{plainSpan(head)}, c.W-ResultIndent, c.W-ResultIndent), c), c.W)

	start := max(EditLineStart(call, result, c), 1)
	digits := len(itoa(start + max(len(oldL), len(newL)) - 1))
	shown := ops
	if !c.O.Detailed && len(shown) > editPreviewRows {
		shown = shown[:editPreviewRows]
	}
	for _, op := range shown {
		out = append(out, diffRows(op, start, digits, c)...)
	}
	if hidden := len(ops) - len(shown); hidden > 0 {
		out = append(out, fitLines([]sline{moreRow(hidden, c).prefixed(plainSpan(strings.Repeat(" ", ResultIndent)))}, c.W)...)
	}
	return out
}

// diffRows renders one diff line: "      16 +text" on the added or removed
// band, changed words emphasised.
func diffRows(op diffOp, start, digits int, c RenderCtx) []string {
	th := c.O.Theme
	var band, mark, word theme.Spec
	n := op.newN
	switch op.kind {
	case '+':
		band, mark, word = th.Spec(theme.DiffAddedBg), th.Spec(theme.DiffAddedMarker), th.Spec(theme.DiffAddedWord)
	case '-':
		band, mark, word = th.Spec(theme.DiffRemovedBg), th.Spec(theme.DiffRemovedMarker), th.Spec(theme.DiffRemovedWord)
		n = op.oldN
	default:
		mark = th.Spec(theme.DiffContext)
	}
	prefix := sline{
		indentSpan(numberIndent),
		{text: term.PadLeft(itoa(start+n), digits) + " " + string(op.kind), sp: mark},
	}
	var text []span
	pos := 0
	for _, r := range op.words {
		if r[0] > pos {
			text = append(text, plainSpan(op.text[pos:r[0]]))
		}
		text = append(text, span{text: op.text[r[0]:r[1]], sp: word})
		pos = r[1]
	}
	if pos < len(op.text) {
		text = append(text, plainSpan(op.text[pos:]))
	}
	return numberedRows(prefix, text, band, c)
}
