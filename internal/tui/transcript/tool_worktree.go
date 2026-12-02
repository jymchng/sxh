package transcript

import "encoding/json"

// create_worktree {name, branch} and remove_worktree {name}:
// "● Worktree(<name>)", default output body.
func init() {
	r := ToolRenderer{
		Title: "Worktree",
		Arg:   func(a json.RawMessage) string { return argString(a, "name") },
	}
	RegisterTool("create_worktree", r)
	RegisterTool("remove_worktree", r)
}
