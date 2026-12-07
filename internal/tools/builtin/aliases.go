package builtin

import (
	"github.com/sxh-io/sxh/internal/tools"
)

// claudeCodeAliases are the older names Claude Code 2.1.337 still
// accepts for its tools (its legacy-name table): a model that calls
// Task reaches Agent. The registry answers to them as aliases
// (tools.Registry.RegisterAlias): they are not listed to the model, and
// a call by one runs, is gated and is recorded as its tool.
var claudeCodeAliases = map[string]tools.Alias{
	"Task":        {Target: TaskToolName},
	"KillShell":   {Target: "TaskStop"},
	"KillBash":    {Target: "TaskStop"},
	"ListPeers":   {Target: ListAgentsToolName},
	"Brief":       {Target: "SendUserMessage"},
	"ProposeGoal": {Target: ToolSetGoal},
}

// RegisterClaudeCodeAliases registers the legacy names of the tools the
// registry holds (a name taken by a registered tool is left alone).
func RegisterClaudeCodeAliases(reg *tools.Registry) {
	for name, a := range claudeCodeAliases {
		if _, err := reg.Get(a.Target); err != nil {
			continue
		}
		_ = reg.RegisterAlias(name, a)
	}
}

// ClaudeCodeTarget returns the tool a legacy Claude Code name stands for
// ("Task" -> "Agent"), so that ToolSearch "select:KillShell" loads
// TaskStop.
func ClaudeCodeTarget(name string) (string, bool) {
	if a, ok := claudeCodeAliases[name]; ok {
		return a.Target, true
	}
	return "", false
}

// ClaudeCodeNames returns the legacy Claude Code names of a tool.
func ClaudeCodeNames(target string) []string {
	var out []string
	for n, a := range claudeCodeAliases {
		if a.Target == target {
			out = append(out, n)
		}
	}
	return out
}
