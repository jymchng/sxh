package transcript

import "encoding/json"

// search_files {pattern}: "● Search(<pattern>)", default output body.
func init() {
	RegisterTool("search_files", ToolRenderer{
		Title: "Search",
		Arg:   func(a json.RawMessage) string { return argString(a, "pattern") },
	})
}
