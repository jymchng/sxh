package app

import "github.com/sxh-io/sxh/internal/tui/commands"

// Commands registered ahead of their implementation (later TUI phases).
// They are listed dimmed with the capability they need (honest
// unavailable states). To implement one, delete its entry here and add
// cmd_<name>.go with a Run function and the Gate.
func init() {
	planned := []commands.Command{
		{Name: "model", ArgHint: "[name]", Description: "Switch the model for this session", Gate: "model_switch"},
		{Name: "resume", Aliases: []string{"continue"}, ArgHint: "[session]", Description: "Resume another session", Requires: "coming soon"},
		{Name: "rename", ArgHint: "<name>", Description: "Rename this session", Requires: "coming soon"},
		{Name: "compact", ArgHint: "[instructions]", Description: "Free up context by summarising the conversation so far", Gate: "compaction"},
		{Name: "context", Description: "Show context usage", Gate: "context"},
		{Name: "usage", Description: "Show token usage for this session", Gate: "usage"},
		{Name: "permissions", Description: "Manage allow, ask and deny rules", Gate: "permission_grants"},
		{Name: "plan", Description: "Enter plan mode", Gate: "permission_modes"},
		{Name: "rewind", Aliases: []string{"checkpoint"}, Description: "Restore the conversation and files to an earlier point", Gate: "rewind"},
		{Name: "branch", Aliases: []string{"fork"}, Description: "Fork this session into a new one", Gate: "fork"},
		{Name: "export", ArgHint: "[file]", Description: "Export the conversation", Gate: "export"},
		{Name: "copy", Description: "Copy the last reply to the clipboard", Requires: "coming soon"},
		{Name: "tasks", Aliases: []string{"bashes"}, Description: "Show background tasks", Gate: "processes"},
		{Name: "agents", Description: "Show sub-agents", Gate: "subagents"},
		{Name: "todos", Description: "Show the todo list", Gate: "todos"},
		{Name: "diff", Description: "Show uncommitted changes", Gate: "workspace_git"},
		{Name: "memory", Description: "Edit memory files", Gate: "memory"},
		{Name: "mcp", Description: "Manage MCP servers", Gate: "mcp"},
		{Name: "hooks", Description: "Show configured hooks", Gate: "hooks"},
		{Name: "config", Aliases: []string{"settings"}, Description: "Open settings", Requires: "coming soon"},
		{Name: "theme", Description: "Change the colour theme", Requires: "coming soon"},
		{Name: "keybindings", Description: "Open the keybindings file", Requires: "coming soon"},
		{Name: "approvals", Description: "Show pending approvals", Requires: "coming soon"},
	}
	for i := range planned {
		c := planned[i]
		// Gated entries stay unavailable even if a daemon advertises the
		// gate, until a real implementation replaces them.
		c.Planned = true
		if c.Requires == "" {
			c.Requires = "needs sxhd " + c.Gate + " support"
		}
		commands.Register(&c)
	}
}
