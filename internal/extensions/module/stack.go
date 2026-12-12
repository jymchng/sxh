package extmodule

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// Skill stacking (EXT-06): as in Claude Code, a message that starts with
// several skills ("/write-tests /fix-issue 123") applies them together:
// the first one plus up to MaxStacked more, each rendered with the
// trailing text ("123") as its arguments. Stacking stops at the first
// word that is not a stackable command; past the limit the rest is
// passed as arguments with a notice.

// MaxStacked is the number of commands stacked after the first (Claude
// Code's limit of 5).
const MaxStacked = 5

// stackable reports whether an invocable can be stacked: a custom
// command or an inline skill (not a forked skill, not an MCP prompt).
func stackable(e *invocable) bool {
	switch {
	case e.command != nil:
		return true
	case e.skill != nil:
		return !e.skill.Fork
	}
	return false
}

// leadingCommand splits "/name rest" (ok false when s does not start
// with a slash command).
func leadingCommand(s string) (name, rest string, ok bool) {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	if !strings.HasPrefix(s, "/") {
		return "", "", false
	}
	end := strings.IndexFunc(s, unicode.IsSpace)
	if end < 0 {
		end = len(s)
	}
	name = s[1:end]
	if name == "" {
		return "", "", false
	}
	return name, strings.TrimLeftFunc(s[end:], unicode.IsSpace), true
}

// CommandsRenderStack implements commands.render {stack: true}: name
// and the commands that open arguments are rendered with the trailing
// text, and their prompts are joined into one message.
func (m *Module) CommandsRenderStack(ctx context.Context, sessionID, name, arguments string, runShell bool) (dto.CommandRender, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	snap, err := m.view(ctx, sessionID, false)
	if err != nil {
		return dto.CommandRender{}, err
	}
	if snap.off {
		return m.CommandsRender(ctx, sessionID, name, arguments, runShell)
	}
	list, _ := m.invocables(snap)
	find := func(n string) *invocable {
		for i := range list {
			if list[i].info.Name == n {
				return &list[i]
			}
		}
		return nil
	}
	first := find(name)
	if first == nil || !stackable(first) {
		return m.CommandsRender(ctx, sessionID, name, arguments, runShell)
	}
	var stacked []*invocable
	rest, capped := arguments, false
	for i := 0; ; i++ {
		n, after, ok := leadingCommand(rest)
		if !ok {
			break
		}
		if i >= MaxStacked {
			capped = true
			break
		}
		e := find(n)
		if e == nil || !stackable(e) {
			break
		}
		stacked = append(stacked, e)
		rest = after
	}
	out, err := m.renderOne(ctx, sessionID, snap, first, rest, runShell)
	if err != nil || len(stacked) == 0 {
		return out, err
	}
	out.Arguments = rest
	prompts := []string{out.Prompt}
	for _, e := range stacked {
		r, err := m.renderOne(ctx, sessionID, snap, e, rest, runShell)
		if err != nil {
			if ctx.Err() != nil {
				return dto.CommandRender{}, ctx.Err()
			}
			out.Warnings = append(out.Warnings, fmt.Sprintf("Stacked skill /%s failed to load: %v", e.info.Name, err))
			continue
		}
		out.Stacked = append(out.Stacked, dto.StackedCommand{Name: r.Name, Kind: r.Kind, Prompt: r.Prompt})
		prompts = append(prompts, r.Prompt)
		out.AllowedTools = append(out.AllowedTools, r.AllowedTools...)
		if r.Model != "" {
			out.Model = r.Model
		}
		if r.Effort != "" {
			out.Effort = r.Effort
		}
		out.ShellExpansion = out.ShellExpansion || r.ShellExpansion
		out.ShellRan = append(out.ShellRan, r.ShellRan...)
	}
	if capped {
		out.Warnings = append(out.Warnings, fmt.Sprintf("Reached the limit of %d commands in one message \u00b7 the rest was passed as arguments", MaxStacked))
	}
	out.Prompt = strings.Join(prompts, "\n\n")
	return out, nil
}
