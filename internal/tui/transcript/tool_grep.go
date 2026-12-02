package transcript

import "encoding/json"

// search_text {query, glob, regex, max_hits}: "● Grep(<query>)", default
// output body.
func init() {
	RegisterTool("search_text", ToolRenderer{
		Title: "Grep",
		Arg:   func(a json.RawMessage) string { return argString(a, "query") },
	})
}
