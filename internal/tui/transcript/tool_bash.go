package transcript

import "encoding/json"

// execute_shell {command}: "● Bash(<command>)", default output body.
func init() {
	RegisterTool("execute_shell", ToolRenderer{
		Title: "Bash",
		Arg:   func(a json.RawMessage) string { return argString(a, "command") },
	})
}
