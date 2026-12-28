package transcript

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// NotebookEdit {notebook_path|path, cell_id, new_source, cell_type,
// edit_mode} (Claude Code's NotebookEdit, TOOL-25):
// "● Edit Notebook(<path>@<cell_id>)", then "Updated cell <id>:" and the
// new source indented, as Claude Code renders every edit mode.
func init() {
	RegisterTool("NotebookEdit", ToolRenderer{
		Title:       "Edit Notebook",
		Arg:         notebookArg,
		ArgDetailed: notebookArgDetailed,
		Body:        notebookBody,
		// Claude Code 2.1.358 (live): a failed edit reads "Couldn't edit
		// notebook" in the error colour, without the error's text.
		Failed: func(_, _ *state.Item, c RenderCtx) []string {
			return fitLines(resultBlock([]sline{{tokSpan(c.O.Theme, theme.Error, "Couldn't edit notebook")}}, c), c.W)
		},
	})
}

func notebookArg(a json.RawMessage) string {
	p := argString(a, "notebook_path")
	if p == "" {
		p = argString(a, "path")
	}
	if p == "" {
		return ""
	}
	if id := argString(a, "cell_id"); id != "" {
		p += "@" + id
	}
	return p
}

// notebookContentShown is how much of the new source the detailed
// header shows.
const notebookContentShown = 30

// notebookArgDetailed is the detailed view's header (Claude Code
// 2.1.358, live): the path as the call gave it, "@<cell>", then
// "content: " with the first 30 characters of the new source and "…"
// (also after a shorter one), "cell_type: <type>" when the call names
// one, and "edit_mode: <mode>" ("replace" when it names none):
//
//	Edit Notebook(/w/n.ipynb@c1, content: print(1)…, edit_mode: replace)
//
// A line break in the source showed as one unreadable cell there; here
// it is a space.
func notebookArgDetailed(a json.RawMessage) string {
	p := notebookArg(a)
	if p == "" {
		return ""
	}
	src := []rune(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(argString(a, "new_source")))
	if len(src) > notebookContentShown {
		src = src[:notebookContentShown]
	}
	out := p + ", content: " + string(src) + "…"
	if t := argString(a, "cell_type"); t != "" {
		out += ", cell_type: " + t
	}
	mode := argString(a, "edit_mode")
	if mode == "" {
		mode = "replace"
	}
	return out + ", edit_mode: " + mode
}

// notebookPreviewLines is how many source lines show when collapsed.
const notebookPreviewLines = 10

func notebookBody(call, result *state.Item, c RenderCtx) []string {
	var nb struct {
		CellID    string `json:"cell_id"`
		NewSource string `json:"new_source"`
	}
	_ = json.Unmarshal(resultOf(result).Notebook, &nb)
	if nb.CellID == "" {
		_, _, args := toolCall(call)
		nb.CellID = argString(args, "cell_id")
		nb.NewSource = argString(args, "new_source")
	}
	head := []span{plainSpan("Updated cell")}
	if nb.CellID != "" {
		head = append(head, plainSpan(" "), span{text: term.Sanitize(nb.CellID, term.Inline), sp: theme.Spec{Bold: true}})
	}
	head = append(head, plainSpan(":"))
	rows := fitLines(resultBlock([]sline{head}, c), c.W)
	lines := splitLines(term.Sanitize(nb.NewSource, term.Prose))
	if len(lines) == 1 && lines[0] == "" {
		return rows
	}
	shown := lines
	if !c.O.Detailed && len(shown) > notebookPreviewLines {
		shown = shown[:notebookPreviewLines]
	}
	indent := strings.Repeat(" ", ResultIndent+2)
	for _, l := range shown {
		rows = append(rows, numberedRows(sline{indentSpan(ResultIndent + 2)}, []span{plainSpan(l)}, theme.Spec{}, c)...)
	}
	if hidden := len(lines) - len(shown); hidden > 0 {
		rows = append(rows, fitLines([]sline{moreRow(hidden, c).prefixed(plainSpan(indent))}, c.W)...)
	}
	return rows
}
