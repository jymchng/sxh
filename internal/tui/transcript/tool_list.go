package transcript

import "encoding/json"

// list_directory {path} (removed in sxh 0.1.34, kept so that older
// sessions render): "● List(<path>)", default output body.
func init() {
	RegisterTool("list_directory", ToolRenderer{
		Title: "List",
		Arg:   func(a json.RawMessage) string { return argString(a, "path") },
	})
}
