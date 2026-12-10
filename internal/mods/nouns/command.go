package nouns

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// $.command: the session's slash commands, running one, declaring one.
func init() {
	host.RegisterNoun(host.NounFunc{N: "command", M: []host.Method{
		{Name: "list", Event: host.EventSame, Input: noArgs, Call: commandList},
		{Name: "run", Call: commandRun},
		{Name: "register", Event: host.EventSame, Input: commandRegisterInput, Call: commandRegister, Wrap: disposeCommandWrap},
	}})
}

const disposeCommandWrap = `(call) => function register(spec) {
  return call(spec).then((r) => {
    const token = r.__token;
    const out = Object.assign({}, r);
    delete out.__token;
    out.dispose = () => call({ __sxhDispose: token }).then(() => undefined, (err) => {
      if (String(err && err.message).endsWith('__sxh_disposed')) return undefined;
      throw err;
    });
    return Object.freeze(out);
  });
}`

// CommandInfoOf is a registered command as CommandInfo.
func CommandInfoOf(rc RegisteredCommand) *jsrt.Object {
	return jsrt.NewObject("name", rc.Name, "description", jsrt.StringField(rc.Spec, "description"), "source", "plugin", "plugin", rc.Plugin)
}

func commandList(c *host.Call) (host.Value, error) {
	out := []any{}
	if e := engineOf(); e != nil {
		list, err := e.Commands(c.Ctx, sessionOf(c))
		if err != nil {
			return nil, err
		}
		for _, x := range list {
			out = append(out, x)
		}
	}
	for _, rc := range ModCommands(c.Host()) {
		if b, _ := rc.Spec.Get("isHidden"); b == true {
			continue
		}
		out = append(out, CommandInfoOf(rc))
	}
	return out, nil
}

// commandRun is $.command.run: the engine event command.run with origin
// { kind: 'plugin', name }.
func commandRun(c *host.Call) (host.Value, error) {
	a := c.Arg(0)
	name := jsrt.StringField(a, "command")
	if len(name) > 0 && name[0] == '/' {
		name = name[1:]
	}
	if name == "" {
		return nil, errors.New("takes { command, args }")
	}
	h := c.Host()
	rc, mine := ModCommand(h, name)
	eng := engineOf()
	if !mine && (eng == nil || !knownCommand(c.Ctx, eng, sessionOf(c), name)) {
		return nil, fmt.Errorf("no command is named /%s in this session", name)
	}
	if mine && rc.Plugin != c.Mod.Name && c.Mod.Tier.Organization() {
		return nil, errors.New("an organization's mod can't run a command a person's mod registered")
	}
	e := CommandRunInput(name, jsrt.StringField(a, "args"), jsrt.NewObject("kind", "plugin", "name", c.Mod.Name), false, 80)
	r, err := c.Raise(host.Event{Name: "command.run", Input: e, Core: func(ctx context.Context, e host.Value) (host.Value, error) {
		return RunCommandCore(ctx, h, sessionOf(c), e)
	}})
	if err != nil {
		return nil, err
	}
	if d, ok := jsrt.Field(r, "deny"); ok {
		return nil, &host.Refusal{Reason: fmt.Sprintf("%s: $.command.run: %v", c.Mod.Name, d)}
	}
	return r, nil
}

// CommandRunInput is command.run's e.
func CommandRunInput(name, args string, origin *jsrt.Object, fullscreen bool, columns int) *jsrt.Object {
	return jsrt.NewObject("command", name, "args", args, "origin", origin,
		"presentation", jsrt.NewObject("isFullscreen", fullscreen, "columns", float64(columns)))
}

func knownCommand(ctx context.Context, eng Engine, sessionID, name string) bool {
	if eng.IsBuiltinCommand(name) {
		return true
	}
	list, err := eng.Commands(ctx, sessionID)
	if err != nil {
		return false
	}
	for _, x := range list {
		if jsrt.StringField(x, "name") == name {
			return true
		}
	}
	return false
}

// RunCommandCore is core of command.run: a mod's command no hook
// answered says so; any other goes to the engine.
func RunCommandCore(ctx context.Context, h *host.Host, sessionID string, e host.Value) (host.Value, error) {
	name := jsrt.StringField(e, "command")
	if rc, ok := ModCommand(h, name); ok {
		return jsrt.NewObject("text", NoCommandAnswerText(h, rc)), nil
	}
	if eng := engineOf(); eng != nil {
		return eng.RunCommand(ctx, sessionID, e)
	}
	return nil, fmt.Errorf("no command is named /%s in this session", name)
}

// NoCommandAnswerText is the output of a mod's command no hook answered:
// when the mod hooks command.run (its hook failed, or the mod crashed)
// "no answer came back", else how to answer it (Claude Code 2.1.339).
func NoCommandAnswerText(h *host.Host, rc RegisteredCommand) string {
	if m := h.Mod(rc.Plugin); m == nil || hooks(m.EventsHooked(), "command.run") {
		return fmt.Sprintf("%s registered /%s but no answer came back. Check that the plugin is turned on, or tell its author.", rc.Plugin, rc.Name)
	}
	return fmt.Sprintf("%s registered /%s but no command.run hook answered it: add on(\"command.run\", { command: \"%s\" }, ($, e) => ({ text: ... })) to the plugin.", rc.Plugin, rc.Name, rc.Name)
}

func hooks(events []string, ev string) bool {
	for _, e := range events {
		if e == ev || e == "*" || e == "command.*" {
			return true
		}
	}
	return false
}

var commandNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_:.-]{0,63}$`)

func commandRegisterInput(c *host.Call) (host.Value, error) {
	a, ok := c.Arg(0).(*jsrt.Object)
	if !ok {
		return nil, errors.New("takes { name, description }")
	}
	if tok := jsrt.StringField(a, "__sxhDispose"); tok != "" {
		disposeCommand(c, tok)
		return nil, errors.New(disposedMark)
	}
	name := jsrt.StringField(a, "name")
	if !commandNameRE.MatchString(name) {
		return nil, fmt.Errorf("%q is no command name", name)
	}
	if _, ok := jsrt.Field(a, "description"); !ok {
		return nil, errors.New("takes a description, what the menu shows")
	}
	return a.Clone(), nil
}

func commandRegister(c *host.Call) (host.Value, error) {
	spec, _ := c.Input.(*jsrt.Object)
	if spec == nil {
		return nil, errors.New("takes { name, description }")
	}
	name := jsrt.StringField(spec, "name")
	if eng := engineOf(); eng != nil && eng.IsBuiltinCommand(name) {
		return nil, &host.Refusal{Reason: fmt.Sprintf("\"/%s\" refused: it is the built-in /%s", name, name)}
	}
	h := c.Host()
	tok := newToken()
	if h != nil {
		r := registryOf(h)
		r.mu.Lock()
		if old, ok := r.commands[name]; ok && old.Plugin != c.Mod.Name && live(h, old.Plugin, old.ModID) {
			r.mu.Unlock()
			return nil, &host.Refusal{Reason: fmt.Sprintf("\"/%s\" refused: %s registered it", name, old.Plugin)}
		}
		s := spec.Clone()
		s.Set("__token", tok)
		r.commands[name] = &RegisteredCommand{Name: name, Plugin: c.Mod.Name, ModID: c.Mod.ID, Spec: s}
		r.mu.Unlock()
		changed(h)
	}
	return jsrt.NewObject("command", name, "__token", tok), nil
}

func disposeCommand(c *host.Call, tok string) {
	h := c.Host()
	if h == nil {
		return
	}
	r := registryOf(h)
	r.mu.Lock()
	gone := false
	for k, rc := range r.commands {
		if jsrt.StringField(rc.Spec, "__token") == tok && rc.ModID == c.Mod.ID {
			delete(r.commands, k)
			gone = true
		}
	}
	r.mu.Unlock()
	if gone {
		changed(h)
	}
}
