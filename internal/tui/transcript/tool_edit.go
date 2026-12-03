package transcript

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// edit_file {path, old_string, new_string, replace_all}: "● Update(<path>)",
// then "  ⎿  Added X lines, removed Y lines" and a numbered diff with file
// line numbers and three lines of context (tui/16). A rejected edit reads
// "  ⎿  Rejected update to <path>" and keeps its diff (tui/44). An error
// result shows the error instead (the default body).
func init() {
	RegisterTool("edit_file", ToolRenderer{
		Title:  "Update",
		Arg:    func(a json.RawMessage) string { return argString(a, "path") },
		Body:   editBody,
		Denied: editDenied,
	})
}

// editPreviewRows is how many diff rows show when collapsed.
const editPreviewRows = 20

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
		if h := parseEditHunks(resultOf(result).edit); len(h) > 0 {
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
		out[i] = strings.TrimRight(term.Sanitize(l, term.Prose), "\n")
	}
	return out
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
	return append(out, diffGroupRows(groups, c)...)
}

// editDenied renders a rejected edit (tui/44): "  ⎿  Rejected update to
// <path>" (with the reviewer's comment, an sxh addition) and the diff
// that was refused.
func editDenied(call, result *state.Item, note string, c RenderCtx) []string {
	_, _, args := toolCall(call)
	txt := "Rejected update to " + term.Sanitize(argString(args, "path"), term.Inline)
	if note != "" {
		txt += " " + c.O.Glyphs.Sep + " " + note
	}
	sub := c.O.Theme.Spec(theme.Subtle)
	out := fitLines(resultBlock(wrapSpans([]span{{text: txt, sp: sub}}, c.W-ResultIndent, c.W-ResultIndent), c), c.W)
	groups, _, _ := editDiff(editHunksFor(call, result, c))
	return append(out, diffGroupRows(groups, c)...)
}

// diffGroupRows renders the groups as numbered rows, the first
// editPreviewRows of them when collapsed, with "..." between groups.
func diffGroupRows(groups []diffGroup, c RenderCtx) []string {
	maxN, total := 1, 0
	for _, g := range groups {
		total += len(g.ops)
		for _, op := range g.ops {
			maxN = max(maxN, g.lineNumber(op))
		}
	}
	digits := len(itoa(maxN))
	limit := total
	if !c.O.Detailed && total > editPreviewRows {
		limit = editPreviewRows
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
		for _, op := range g.ops {
			if shown >= limit {
				break
			}
			out = append(out, diffRows(op, g.lineNumber(op), digits, c)...)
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

// diffRows renders one diff line: "      16 +text" on the added or removed
// band, changed words emphasised.
func diffRows(op diffOp, n, digits int, c RenderCtx) []string {
	th := c.O.Theme
	var band, mark, word theme.Spec
	switch op.kind {
	case '+':
		band, mark, word = th.Spec(theme.DiffAddedBg), th.Spec(theme.DiffAddedMarker), th.Spec(theme.DiffAddedWord)
	case '-':
		band, mark, word = th.Spec(theme.DiffRemovedBg), th.Spec(theme.DiffRemovedMarker), th.Spec(theme.DiffRemovedWord)
	default:
		mark = th.Spec(theme.DiffContext)
	}
	prefix := sline{
		indentSpan(numberIndent),
		{text: term.PadLeft(itoa(n), digits) + " " + string(op.kind), sp: mark},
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
