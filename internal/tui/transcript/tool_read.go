package transcript

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// read_file {path, max_bytes}: "● Read(<path>)" then "  ⎿  Read 23 lines"
// (Claude Code, tui/12: the file content is for the model). ctrl+e in
// transcript mode (show all) adds the content.
func init() {
	RegisterTool("read_file", ToolRenderer{
		Title: "Read",
		Arg:   func(a json.RawMessage) string { return argString(a, "path") },
		Body:  readBody,
	})
}

func readBody(call, result *state.Item, c RenderCtx) []string {
	_, out, _ := result.ToolResult()
	txt := strings.TrimRight(term.Sanitize(out, term.ToolOutput), "\n")
	n := 0
	if txt != "" {
		n = strings.Count(txt, "\n") + 1
	}
	rows := fitLines(resultBlock([]sline{{plainSpan("Read " + plural(n, "line"))}}, c), c.W)
	if c.O.ShowAll && n > 0 {
		return append(rows, OutputPreview(out, false, c)...)
	}
	return rows
}
