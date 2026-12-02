package transcript

import "encoding/json"

// read_file {path, max_bytes}: "● Read(<path>)", default output body.
func init() {
	RegisterTool("read_file", ToolRenderer{
		Title: "Read",
		Arg:   func(a json.RawMessage) string { return argString(a, "path") },
	})
}
