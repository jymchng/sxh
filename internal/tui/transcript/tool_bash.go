package transcript

import "encoding/json"

// Bash {command}: "● Bash(<command>)", default output body.
func init() {
	RegisterTool("Bash", ToolRenderer{
		Title: "Bash",
		Arg:   func(a json.RawMessage) string { return argString(a, "command") },
	})
}
