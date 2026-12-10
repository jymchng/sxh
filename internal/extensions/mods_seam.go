package extensions

import "context"

// The mods seam (docs/mods/sxh-plan.md §5, area 2): commands a hooks
// module registers ($.command.register), the command.describe and
// command.run events, and skill.prompt. internal/mods/events sets the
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
	// ModsRunCommand runs a mod's command typed by the person
	// (command.run); handled is false for a name no mod registered. The
	// output is the row the person sees ("<plugin>: <text>"), already
	// recorded with the conversation.
	ModsRunCommand func(ctx context.Context, sessionID, name, args string) (output string, handled bool, err error)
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
