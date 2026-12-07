package transcript

import "encoding/json"

// Tools removed in sxh 0.1.34 (Claude Code has no git tools), kept so
// that sessions of older versions still render: git_status and git_diff
// take no summary argument; git_commit {message}
// shows the message. All use the default output body.
func init() {
	RegisterTool("git_status", ToolRenderer{Title: "GitStatus"})
	RegisterTool("git_diff", ToolRenderer{Title: "GitDiff"})
	RegisterTool("git_commit", ToolRenderer{
		Title: "GitCommit",
		Arg:   func(a json.RawMessage) string { return argString(a, "message") },
	})
}
