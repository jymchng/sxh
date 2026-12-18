package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/builtincmds"
	"github.com/sxh-io/sxh/internal/extensions"
	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/mods/nouns"
	"github.com/sxh-io/sxh/internal/mods/render"
)

func init() {
	s, _ := host.Spec("command.run")
	s.Pinned = []string{"command", "origin", "presentation"}
	s.Validate = func(r host.Value) error {
		if _, ok := r.(*jsrt.Object); !ok {
			return fmt.Errorf("not an object")
		}
		if t, ok := jsrt.Field(r, "text"); ok && t != nil {
			if _, isStr := t.(string); !isStr {
				return fmt.Errorf("text is not a string")
			}
		}
		return nil
	}
	host.RegisterEvent(s)
	d, _ := host.Spec("command.describe")
	d.Pinned = []string{"command", "immediate", "provider"}
	d.Validate = func(r host.Value) error {
		if _, ok := field(r, "description").(string); !ok {
			return fmt.Errorf("description is not a string")
		}
		return nil
	}
	host.RegisterEvent(d)
}

// extModule is the extensions module of the session's daemon, which
// lists and renders commands.
func extModule(ctx context.Context, sessionID string) *extmodule.Module {
	s := servicesFor(ctx, sessionID)
	if s == nil {
		return nil
	}
	m, _ := s.Module(extmodule.ModuleName).(*extmodule.Module)
	return m
}

func (g *engine) Commands(ctx context.Context, sessionID string) ([]host.Value, error) {
	f := extensions.SessionCommands
	if f == nil {
		m := extModule(ctx, sessionID)
		if m == nil {
			return nil, nil
		}
		f = m.SessionCommands
	}
	list, err := f(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	h, _ := hostFor(ctx, sessionID)
	var out []host.Value
	for _, c := range list {
		if c.Hidden {
			continue
		}
		if _, mine := nouns.ModCommand(h, c.Name); mine {
			continue // listed by $.command.list itself
		}
		src := "builtin"
		switch {
		case c.Plugin != "":
			src = "plugin"
		case strings.Contains(c.Name, ":") && strings.HasPrefix(c.Name, "mcp__"):
			src = "mcp"
		default:
			src = "custom"
		}
		o := jsrt.NewObject("name", c.Name, "description", c.Description, "source", src)
		if c.Plugin != "" {
			o.Set("plugin", c.Plugin)
		}
		out = append(out, o)
	}
	return out, nil
}

func (g *engine) IsBuiltinCommand(name string) bool { return builtincmds.Is(name) }

// RunCommand is core of a plugin's $.command.run of the engine's own
// command: a custom command or a skill becomes a command turn, as if
// the person typed it; a built-in is the terminal's.
func (g *engine) RunCommand(ctx context.Context, sessionID string, e host.Value) (host.Value, error) {
	name, args := jsrt.StringField(e, "command"), jsrt.StringField(e, "args")
	if g.IsBuiltinCommand(name) {
		// A built-in runs in the attached terminal, as if typed; its
		// answer is the call's.
		refused := &host.Refusal{Reason: fmt.Sprintf("/%s is a built-in the terminal runs, and no terminal is attached", name)}
		h, _ := hostFor(ctx, sessionID)
		if h == nil {
			return nil, refused
		}
		plugin := jsrt.StringField(field(e, "origin"), "name")
		v, err := render.For(h).ClientCall(ctx, plugin, "command.run", jsrt.NewObject("command", name, "args", args), true)
		if errors.Is(err, render.ErrNoSurface) {
			return nil, refused
		}
		if err != nil {
			return nil, err
		}
		if _, ok := v.(*jsrt.Object); !ok {
			return jsrt.NewObject(), nil
		}
		return v, nil
	}
	m := extModule(ctx, sessionID)
	if m == nil {
		return nil, fmt.Errorf("no command is named /%s in this session", name)
	}
	r, err := m.CommandsRender(ctx, sessionID, name, args, extmodule.RenderOptions{Invocation: true, Inner: true})
	if err != nil {
		return nil, err
	}
	if r.Mod {
		return jsrt.NewObject("text", r.Output), nil
	}
	line := "/" + name
	if args != "" {
		line += " " + args
	}
	s, err := g.services(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if _, err := s.TurnSubmitWith(ctx, application.SubmitOptions{SessionID: sessionID, Input: line, Queue: true, Source: "system",
		Command: &application.CommandInvocation{Name: name, Args: args, Prompt: r.Prompt, AllowedTools: r.AllowedTools, Notice: r.Notice}}); err != nil {
		return nil, err
	}
	return jsrt.NewObject(), nil
}

// --- the seams -------------------------------------------------------------

func modsCommands(ctx context.Context, sessionID string) []extensions.ModCommand {
	h, _ := hostFor(ctx, sessionID)
	var out []extensions.ModCommand
	for _, rc := range nouns.ModCommands(h) {
		c := extensions.ModCommand{Name: rc.Name, Description: jsrt.StringField(rc.Spec, "description"),
			ArgumentHint: jsrt.StringField(rc.Spec, "argumentHint"), Plugin: rc.Plugin}
		c.Hidden, _ = field(rc.Spec, "isHidden").(bool)
		c.Immediate, _ = field(rc.Spec, "immediate").(bool)
		if list, ok := field(rc.Spec, "aliases").([]any); ok {
			for _, a := range list {
				if s, ok := a.(string); ok {
					c.Aliases = append(c.Aliases, s)
				}
			}
		}
		out = append(out, c)
	}
	return out
}

// modsDescribe runs command.describe once per listed command.
func modsDescribe(ctx context.Context, sessionID string, list []extensions.CommandDescription) []extensions.CommandDescription {
	h, _ := hooked(ctx, sessionID, "command.describe")
	if h == nil {
		return list
	}
	for i, c := range list {
		prov := host.EngineOrigin.Value()
		if c.Plugin != "" {
			tier := "user"
			if m := h.Mod(c.Plugin); m != nil {
				tier = m.Info().Tier.String()
			}
			prov = jsrt.NewObject("plugin", c.Plugin, "tier", tier)
		}
		e := jsrt.NewObject("command", c.Name, "description", c.Description)
		if c.ArgumentHint != "" {
			e.Set("argumentHint", c.ArgumentHint)
		}
		e.Set("isHidden", c.Hidden)
		e.Set("immediate", c.Immediate)
		e.Set("provider", prov)
		r, err := h.Dispatch(ctx, host.Event{Name: "command.describe", Input: e, Core: func(_ context.Context, e host.Value) (host.Value, error) {
			o := jsrt.NewObject("description", jsrt.StringField(e, "description"))
			if a, ok := jsrt.Field(e, "argumentHint"); ok {
				o.Set("argumentHint", a)
			}
			hidden, _ := field(e, "isHidden").(bool)
			o.Set("isHidden", hidden)
			return o, nil
		}})
		if err != nil {
			continue
		}
		if s, ok := field(r, "description").(string); ok {
			list[i].Description = s
		}
		if s, ok := field(r, "argumentHint").(string); ok {
			list[i].ArgumentHint = s
		}
		if b, ok := field(r, "isHidden").(bool); ok {
			list[i].Hidden = b
		}
	}
	return list
}

func commandRunHooked(ctx context.Context, sessionID string) bool {
	h, _ := hooked(ctx, sessionID, "command.run")
	return h != nil
}

// coreRan is the ref core's own run answers.
const coreRan = 1

// modsCommandRun is extensions.ModsCommandRun: command.run for a command
// the person typed.
func modsCommandRun(ctx context.Context, sessionID, name, args string, core func(ctx context.Context, args string) error) (string, bool, error) {
	h, _ := hostFor(ctx, sessionID)
	if h == nil {
		return "", false, core(ctx, args)
	}
	rc, mine := nouns.ModCommand(h, name)
	if mine {
		name = rc.Name
	}
	if !mine && !h.Hooked("command.run") {
		return "", false, core(ctx, args)
	}
	e := nouns.CommandRunInput(name, args, jsrt.NewObject("kind", "composer"), false, 80)
	var coreErr error
	var writer string
	r, err := h.Dispatch(ctx, host.Event{Name: "command.run", Input: e, Writer: &writer, Core: func(ctx context.Context, e host.Value) (host.Value, error) {
		if mine {
			return nouns.RunCommandCore(ctx, h, sessionID, e)
		}
		coreErr = core(ctx, jsrt.StringField(e, "args"))
		return jsrt.NewObject("ref", float64(coreRan)), nil
	}})
	if coreErr != nil {
		return "", false, coreErr
	}
	if err != nil {
		return "", false, err
	}
	var text string
	var notes []string
	if d, ok := jsrt.Field(r, "deny"); ok {
		text = fmt.Sprint(d)
	} else {
		if ref, _ := field(r, "ref").(float64); ref == coreRan && !mine {
			return "", false, nil // core ran: its render stands
		}
		text = jsrt.StringField(r, "text")
		if list, ok := field(r, "context").([]any); ok {
			for _, c := range list {
				if s, ok := c.(string); ok && s != "" {
					notes = append(notes, s)
				}
			}
		}
	}
	if writer != "" && text != "" {
		text = writer + ": " + text
	}
	if s := servicesFor(ctx, sessionID); s != nil {
		opts := application.LocalCommandOptions{SessionID: sessionID, Command: name, Args: args, Meta: notes}
		if text != "" {
			opts.Stdout = &text
		}
		if only, _ := field(r, "isTextDisplayOnly").(bool); only {
			opts.Display = "displayOnly"
		}
		if _, err := s.SessionRecordLocalCommand(ctx, opts); err != nil {
			return "", false, err
		}
	}
	return text, true, nil
}
