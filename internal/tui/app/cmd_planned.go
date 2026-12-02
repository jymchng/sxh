package app

import "github.com/sxh-io/sxh/internal/tui/commands"

// Commands registered ahead of their implementation (later TUI phases).
// They are listed dimmed with the capability they need (honest
// unavailable states). To implement one, delete its entry here and add
// cmd_<name>.go with a Run function and the Gate.
func init() {
	planned := []commands.Command{
		{Name: "tasks", Aliases: []string{"bashes"}, Description: "Show background tasks", Gate: "processes"},
		{Name: "agents", Description: "Show sub-agents", Gate: "subagents"},
		{Name: "memory", Description: "Edit memory files", Gate: "memory"},
	}
	for i := range planned {
		c := planned[i]
		// Planned entries stay unavailable even if the daemon advertises
		// the gate, until a real implementation replaces them;
		// commands.Availability words the reason from the live gate.
		c.Planned = true
		commands.Register(&c)
	}
}
