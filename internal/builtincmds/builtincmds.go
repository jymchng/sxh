// Package builtincmds names sxh's built-in slash commands and their
// aliases: the terminal's command table (internal/tui/commands, held to
// this list by TestBuiltinNamesMatchTheTable in internal/tui/app) and the
// daemon (a mod may not register one, and a plugin's $.command.run of one
// is forwarded to the terminal). Pure data: clients and the daemon both
// import it.
package builtincmds

import "strings"

// Names are the built-in commands' names and aliases, sorted.
var Names = []string{
	"add-dir", "agents", "allowed-tools", "approvals", "artifacts",
	"auto-mode-setup", "autocompact", "autofix-pr", "back", "background",
	"bashes", "bg", "branch", "btw", "bug", "cd", "changelog", "checkpoint", "clear",
	"color", "compact", "config", "context", "continue", "copy", "cost",
	"diff", "effort", "exit", "export", "fast", "feedback", "focus", "fork",
	"goal", "heapdump", "help", "hooks", "hub", "ide", "insights",
	"interrupt", "keybindings", "list-agents", "marketplace", "mcp", "memory",
	"model", "msg", "name", "new", "notifications", "output-style", "peers", "permissions",
	"plan", "plugin", "plugins", "powerup", "profile", "quit", "radio",
	"recap", "release-notes", "reload-plugins", "reload-skills", "remember",
	"remove-dir", "rename", "reset", "resume", "rewind", "sandbox",
	"scroll-speed", "settings", "share", "skill-doctor", "skills", "stats",
	"status", "statusline", "steer", "stickers", "stop", "stop-agents",
	"subtask", "tasks", "team-onboarding", "terminal-setup", "theme", "todos",
	"tui", "undo", "unqueue", "usage", "workflow-launch-exec",
	"workflows",
}

var set = func() map[string]bool {
	m := make(map[string]bool, len(Names))
	for _, n := range Names {
		m[n] = true
	}
	return m
}()

// Is reports whether name (without the slash, any case) is a built-in
// command or one of its aliases.
func Is(name string) bool { return set[strings.ToLower(strings.TrimPrefix(name, "/"))] }
