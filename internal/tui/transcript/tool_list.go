package transcript

import "encoding/json"

// list_directory {path}: "● List(<path>)", default output body.
func init() {
	RegisterTool("list_directory", ToolRenderer{
		Title: "List",
		Arg:   func(a json.RawMessage) string { return argString(a, "path") },
	})
}
