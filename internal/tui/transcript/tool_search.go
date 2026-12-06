package transcript

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// search_files {pattern, path} (Claude Code's Glob, TOOL-24):
// `● Search(pattern: "<pattern>", path: "<path>")` then "Found N files";
// ctrl+e in transcript mode (show all) adds the list.
func init() {
	RegisterTool("search_files", ToolRenderer{
		Title: "Search",
		Arg:   searchArg,
		Body:  searchFilesBody,
	})
}

// searchArg is Claude Code's Glob and Grep header argument:
// `pattern: "<p>"`, then `, path: "<path>"` when a path is given.
func searchArg(a json.RawMessage) string {
	p := argString(a, "pattern")
	if p == "" {
		return ""
	}
	out := "pattern: " + ccQuote(p)
	if path := argString(a, "path"); path != "" {
		out += ", path: " + ccQuote(path)
	}
	return out
}

// ccQuote quotes s as Claude Code's header does: inner double quotes
// escaped with a backslash.
func ccQuote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }

func searchFilesBody(call, result *state.Item, c RenderCtx) []string {
	_, out, _ := toolResult(result)
	n := 0
	if out != "No files found" {
		for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
			// The truncation note: "(Showing 100 of 250 matching files; …)".
			if l != "" && !strings.HasPrefix(l, "(Showing ") && !strings.HasPrefix(l, "(Results are truncated") {
				n++
			}
		}
	}
	rows := fitLines(resultBlock([]sline{{plainSpan("Found " + plural(n, "file"))}}, c), c.W)
	if c.O.ShowAll && n > 0 {
		return append(rows, OutputPreview(out, false, c)...)
	}
	return rows
}
