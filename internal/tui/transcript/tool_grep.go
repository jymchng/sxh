package transcript

import "encoding/json"

// search_text {pattern, path, glob, type, output_mode, …} (Claude Code's
// Grep; query from sessions before 0.1.7): "● Grep(<pattern>)", default
// output body.
func init() {
	RegisterTool("search_text", ToolRenderer{
		Title: "Grep",
		Arg: func(a json.RawMessage) string {
			if p := argString(a, "pattern"); p != "" {
				return p
			}
			return argString(a, "query")
		},
	})
}
