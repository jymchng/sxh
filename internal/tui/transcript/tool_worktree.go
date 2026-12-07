package transcript

import "encoding/json"

// create_worktree {name, branch} and remove_worktree {name} (removed in
// sxh 0.1.34, kept so that older sessions render):
// "● Worktree(<name>)", default output body.
//
// EnterWorktree {name | path} and ExitWorktree {action,
// discard_changes} move the session (Claude Code's EnterWorktree and
// ExitWorktree, whose rows are titled "Creating worktree" / "Entering
// worktree" and "Exiting worktree" / "Cleaning up worktree"):
// "● EnterWorktree(<path or name>)" and "● ExitWorktree(keep|remove)",
// with the tool's result text as the body.
func init() {
	r := ToolRenderer{
		Title: "Worktree",
		Arg:   func(a json.RawMessage) string { return argString(a, "name") },
	}
	RegisterTool("create_worktree", r)
	RegisterTool("remove_worktree", r)
	RegisterTool("EnterWorktree", ToolRenderer{
		Title: "EnterWorktree",
		Arg: func(a json.RawMessage) string {
			if p := argString(a, "path"); p != "" {
				return p
			}
			return argString(a, "name")
		},
	})
	RegisterTool("ExitWorktree", ToolRenderer{
		Title: "ExitWorktree",
		Arg: func(a json.RawMessage) string {
			act := argString(a, "action")
			var in struct {
				Discard bool `json:"discard_changes"`
			}
			if json.Unmarshal(a, &in) == nil && in.Discard && act == "remove" {
				return "remove, discard changes"
			}
			return act
		},
	})
}
