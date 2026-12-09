package extmodule

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// Several skills in one message (EXT-06, CMD-48), as Claude Code 2.1.337
// (peelStackedPromptCommands, bundle jhc): a message that starts with
// "/a /b /c text" expands /a and up to StackLimit more commands; "text"
// is the arguments of every one of them. A name stops the stack when it
// is no command of the session, runs in a fork, or takes slash commands
// as its arguments (/loop): it and what follows are the arguments.
//
// commands.render {stack: true} does the split: the result is the first
// command rendered with the trailing arguments, Arguments holds them,
// and Stacked lists the other commands, rendered the same way. A stacked
// command that fails to render is left out with Claude Code's warning in
// StackWarnings.

// StackLimit is how many commands may follow the first one.
const StackLimit = 5

// FeatureCommandStack advertises commands.render {stack} and turn.submit
// {command: {stacked}}.
const FeatureCommandStack = "command_stack"

// stackLimitText is Claude Code's warning for a longer stack.
var stackLimitText = fmt.Sprintf("Reached the limit of %d commands in one message \u00b7 the rest was passed as arguments", StackLimit)

// stackable reports whether a command may be part of a stack: a prompt
// that runs in the conversation and whose arguments are not commands.
func stackable(e *invocable) bool {
	if e == nil {
		return false
	}
	if e.skill != nil && (e.skill.Fork || e.skill.Name == "loop" && isBundled(*e.skill)) {
		return false
	}
	return true
}

// findInvocable finds a command by its name or alias.
func findInvocable(list []invocable, name string) *invocable {
	for i := range list {
		if list[i].info.Name == name {
			return &list[i]
		}
	}
	for i := range list {
		if slices.Contains(list[i].info.Aliases, name) {
			return &list[i]
		}
	}
	return nil
}

// peelStack splits the arguments of a command into the names stacked at
// their start and the trailing arguments.
func peelStack(list []invocable, first *invocable, arguments string) (names []string, rest string, capped bool) {
	rest = arguments
	if !stackable(first) {
		return nil, rest, false
	}
	for {
		t := strings.TrimLeft(rest, " \t\r\n")
		if !strings.HasPrefix(t, "/") {
			return names, rest, false
		}
		if len(names) >= StackLimit {
			return names, rest, true
		}
		name, args := t[1:], ""
		if i := strings.IndexAny(name, " \t\r\n"); i >= 0 {
			name, args = name[:i], strings.TrimLeft(name[i:], " \t\r\n")
		}
		e := findInvocable(list, name)
		if name == "" || !stackable(e) {
			return names, rest, false
		}
		names, rest = append(names, e.info.Name), args
	}
}

// renderStack is commands.render {stack: true}.
func (m *Module) renderStack(ctx context.Context, sessionID, name, arguments string, o RenderOptions) (dto.CommandRender, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	snap, err := m.view(ctx, sessionID, false)
	if err != nil {
		return dto.CommandRender{}, err
	}
	var names []string
	rest, capped := arguments, false
	if !snap.off {
		list, _ := m.invocables(snap)
		first := findInvocable(list, name)
		if first != nil && first.skill != nil && first.skill.Fork {
			first = nil // skills.run takes the whole line
		}
		names, rest, capped = peelStack(list, first, arguments)
	}
	out, err := m.renderOne(ctx, sessionID, name, rest, o)
	if err != nil {
		return dto.CommandRender{}, err
	}
	if len(names) == 0 {
		return out, nil
	}
	out.Arguments = rest
	for _, n := range names {
		r, err := m.renderOne(ctx, sessionID, n, rest, o)
		if err != nil {
			if ctx.Err() != nil {
				return dto.CommandRender{}, ctx.Err()
			}
			out.StackWarnings = append(out.StackWarnings, "Stacked skill /"+n+" failed to load: "+err.Error())
			continue
		}
		if r.Name == "" {
			r.Name = n
		}
		out.Stacked = append(out.Stacked, r)
	}
	if capped {
		out.StackWarnings = append(out.StackWarnings, stackLimitText)
	}
	return out, nil
}
