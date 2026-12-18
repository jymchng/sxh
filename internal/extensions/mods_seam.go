package extensions

import "context"

// The mods seam (docs/mods/sxh-plan.md §5, area 2): commands a hooks
// module registers ($.command.register), the command.describe and
// command.run events, and skill.prompt. internal/mods/engine sets the
// functions; nil means no mod is loaded.

// ModCommand is a command a mod registered, as the typeahead lists it.
type ModCommand struct {
	Name         string
	Description  string
	ArgumentHint string
	Plugin       string
	Aliases      []string
	Hidden       bool
	Immediate    bool
}

// CommandDescription is what command.describe may change of a listed
// command.
type CommandDescription struct {
	Name         string
	Description  string
	ArgumentHint string
	Hidden       bool
	Immediate    bool
	// Plugin is the command's plugin ("" for the engine's own).
	Plugin string
}

var (
	// ModsCommands lists the session's mod commands.
	ModsCommands func(ctx context.Context, sessionID string) []ModCommand
	// ModsDescribe runs command.describe over listed commands, in place.
	ModsDescribe func(ctx context.Context, sessionID string, list []CommandDescription) []CommandDescription
	// ModsCommandRun raises command.run for a command the person typed
	// (name without the slash). core runs it as sxh would, with the
	// arguments as the hooks passed them on; a command a mod registered
	// is answered by the mod's hooks, core unused. answered is true when
	// the hooks answered in core's place: output is then the row the
	// person sees ("<plugin>: <text>" for a mod's command), recorded
	// with the conversation.
	ModsCommandRun func(ctx context.Context, sessionID, name, args string, core func(ctx context.Context, args string) error) (output string, answered bool, err error)
	// ModsCommandRunHooked reports whether the session's mods hook
	// command.run.
	ModsCommandRunHooked func(ctx context.Context, sessionID string) bool
	// ModsMCPServers lists the in-process MCP servers that serve the
	// tools a session's mods registered ("<mod> MCP" in /plugin).
	ModsMCPServers func(ctx context.Context, sessionID string) []ModServer
	// SessionCommands, when set, replaces the extensions module's list of
	// a session's commands in the mods' $.command.list (tests). The
	// module is not written here: every daemon of a process would race
	// on it.
	SessionCommands func(ctx context.Context, sessionID string) ([]CommandDescription, error)
	// ModsSkillPrompt runs skill.prompt over an expanded skill prompt.
	ModsSkillPrompt func(ctx context.Context, sessionID string, s Skill, args, text string) string
)

// SkillPromptForSession is a skill's expanded prompt after the session's
// skill.prompt hooks.
func SkillPromptForSession(ctx context.Context, sessionID string, s Skill, args, text string) string {
	if f := ModsSkillPrompt; f != nil && sessionID != "" {
		return f(ctx, sessionID, s, args, text)
	}
	return text
}

// ModServer is the in-process MCP server of one mod's tools.
type ModServer struct {
	Plugin string
	Tools  []ModServerTool
}

// ModServerTool is one tool a mod registered: Name as the mod named it,
// ToolName the model's (mcp__<mod>__<name>).
type ModServerTool struct {
	Name, ToolName, Title, Description string
}
