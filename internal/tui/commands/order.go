package commands

import "sort"

// ccOrder is the order of Claude Code 2.1.337's built-in commands in its
// command table (the bundle's command list), which its "/" menu keeps
// between rows that rank alike. Commands sxh has and Claude Code lacks
// follow, by name.
var ccOrder = []string{
	"add-dir", "cloud-plugins", "advisor", "agents", "auto-mode-setup", "autocompact",
	"fork", "subtask", "branch", "btw", "cd", "chrome", "clear", "color", "compact",
	"config", "output-style", "copy", "desktop", "context", "diff",
	"background", "stop", "effort", "wellbeing", "exit", "fast", "focus", "heapdump",
	"help", "ide", "init", "keybindings", "install-github-app", "install-slack-app",
	"mcp", "memory", "import", "mobile", "pause-memory", "model", "remote-env",
	"use-case", "access", "plugin", "project", "changelog", "release-notes", "reload-plugins",
	"reload-skills", "rename", "resume", "setup-bedrock", "setup-vertex", "session",
	"skills", "status", "statusline", "stickers", "theme", "tui", "feedback", "bug",
	"ultrareview", "ultraplan", "rewind", "security-review", "terminal-setup",
	"scroll-speed", "restart", "upgrade", "usage-credits", "usage", "insights",
	"list-agents", "recap", "workflows", "remote-control", "daemon", "voice",
	"skill-doctor", "permissions", "plan", "powerup", "privacy-settings", "goal",
	"hooks", "export", "sandbox", "login", "logout", "passes", "tasks", "autofix-pr",
	"teleport", "artifacts", "team-onboarding", "radio",
}

var ccIndex = func() map[string]int {
	m := make(map[string]int, len(ccOrder))
	for i, n := range ccOrder {
		m[n] = i
	}
	return m
}()

// MenuOrder sorts commands as Claude Code's command table orders its
// built-ins; sxh's own commands come after them, by name.
func MenuOrder(cs []Entry) {
	rank := func(e Entry) (int, string) {
		if i, ok := ccIndex[e.Name]; ok {
			return i, ""
		}
		return len(ccOrder), e.Name
	}
	sort.SliceStable(cs, func(i, j int) bool {
		ra, na := rank(cs[i])
		rb, nb := rank(cs[j])
		if ra != rb {
			return ra < rb
		}
		return na < nb
	})
}
