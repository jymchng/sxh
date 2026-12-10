// Package nouns holds the `$` namespaces areas 2 to 5 add to the mod
// host. This file is area 4's: $.ui, $.theme and $.audio (theme.go,
// audio.go).
package nouns

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/mods/render"
	"github.com/sxh-io/sxh/internal/protocol/dto"
)

func session(c *host.Call) *render.Session {
	h := c.Host()
	if h == nil {
		return nil
	}
	return render.For(h)
}

func arg(c *host.Call, i int) host.Value { return c.Arg(i) }

func isUndef(v host.Value) bool {
	if v == nil {
		return true
	}
	_, u := v.(jsrt.Undefined)
	return u
}

func field(v host.Value, k string) host.Value {
	x, _ := jsrt.Field(v, k)
	return x
}

// textArg reads a text argument: a string, or undefined (nil).
func textArg(v host.Value, member string) (*string, error) {
	if isUndef(v) {
		return nil, nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("takes a string (or undefined to remove the line)")
	}
	return &s, nil
}

// clientAnswer asks the attached client and answers the call's
// documented "no surface" value when none answers.
func clientAnswer(c *host.Call, kind string, none host.Value) (host.Value, error) {
	s := session(c)
	if s == nil {
		return none, nil
	}
	v, err := s.ClientCall(c.Ctx, c.Mod.Name, kind, c.Input, true)
	if err == render.ErrNoSurface {
		return none, nil
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

func init() {
	host.RegisterNoun(host.NounFunc{N: "ui", M: []host.Method{
		{Name: "notice", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			id, ok := arg(c, 0).(string)
			if !ok || id == "" {
				return nil, fmt.Errorf("takes (tool_use_id, text)")
			}
			e := jsrt.NewObject("tool_use_id", id)
			t, err := textArg(arg(c, 1), "notice")
			if err != nil {
				return nil, err
			}
			if t != nil {
				e.Set("text", *t)
			}
			return e, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			if s := session(c); s != nil {
				_, _ = s.ClientCall(c.Ctx, c.Mod.Name, "ui.notice", c.Input, false)
			}
			return jsrt.Undefined{}, nil
		}},
		{Name: "invalidate", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			ev, ok := arg(c, 0).(string)
			if !ok {
				return nil, fmt.Errorf("takes an event name: %v", render.InvalidatableEvents)
			}
			e := jsrt.NewObject("event", ev)
			if l := arg(c, 1); !isUndef(l) {
				e.Set("loop", l)
			}
			return e, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			if s := session(c); s != nil {
				ev, _ := field(c.Input, "event").(string)
				if err := s.Invalidate(c.Mod.Name, ev, field(c.Input, "loop")); err != nil {
					return nil, err
				}
			}
			return jsrt.Undefined{}, nil
		}},
		{Name: "blit", Event: host.EventSame, Call: func(c *host.Call) (host.Value, error) {
			return clientAnswer(c, "ui.blit", jsrt.NewObject("deny", "no surface has it mounted"))
		}},
		{Name: "resolve", Kind: host.Sync, Call: func(*host.Call) (host.Value, error) { return jsrt.Undefined{}, nil }, Wrap: resolveWrap},
		{Name: "log", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			t, ok := arg(c, 0).(string)
			if !ok {
				return nil, fmt.Errorf("takes a string")
			}
			ticket(c)
			e := jsrt.NewObject("text", t)
			if to, ok := field(arg(c, 1), "to").(string); ok {
				if to != "transcript" && to != "debug" {
					return nil, fmt.Errorf(`to is "transcript" or "debug"`)
				}
				e.Set("to", to)
			}
			return e, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			text, _ := field(c.Input, "text").(string)
			to, _ := field(c.Input, "to").(string)
			if s := session(c); s != nil {
				inOrder(c, func() { s.Log(c.Mod.Name, text, to) })
			}
			return jsrt.Undefined{}, nil
		}},
		{Name: "ask", Input: askInput, Call: ask, InTests: true},
		{Name: "toast", Event: host.EventSame, Input: toastInput, Call: func(c *host.Call) (host.Value, error) {
			s := session(c)
			if s == nil {
				return jsrt.Undefined{}, nil
			}
			t := dto.ModToast{Plugin: c.Mod.Name}
			if x, ok := field(c.Input, "text").(string); ok {
				t.Text = x
			} else {
				t.Remove = true
			}
			if ms, ok := field(c.Input, "timeoutMs").(float64); ok {
				t.TimeoutMS = int(ms)
			}
			t.Place, _ = field(c.Input, "place").(string)
			t.Key, _ = field(c.Input, "key").(string)
			t.Priority, _ = field(c.Input, "priority").(string)
			inOrder(c, func() { s.Toast(t) })
			return jsrt.Undefined{}, nil
		}},
		{Name: "notify", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			t, ok := arg(c, 0).(string)
			if !ok {
				return nil, fmt.Errorf("takes a string")
			}
			e := jsrt.NewObject("text", t)
			if o, ok := arg(c, 1).(*jsrt.Object); ok {
				for _, k := range o.Keys {
					e.Set(k, o.Values[k])
				}
			}
			if _, has := jsrt.Field(e, "title"); !has {
				e.Set("title", c.Mod.Name)
			}
			return e, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			return clientAnswer(c, "ui.notify", jsrt.NewObject("isSent", false, "reason", "no-surface"))
		}},
		{Name: "cancelNotify", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			k, ok := arg(c, 0).(string)
			if !ok {
				return nil, fmt.Errorf("takes the notification's key")
			}
			return jsrt.NewObject("key", k), nil
		}, Call: func(c *host.Call) (host.Value, error) {
			return clientAnswer(c, "ui.cancelNotify", jsrt.NewObject("isSent", false))
		}},
		{Name: "status", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			t, err := textArg(arg(c, 0), "status")
			if err != nil {
				return nil, err
			}
			ticket(c)
			if t == nil {
				return jsrt.NewObject(), nil
			}
			return jsrt.NewObject("text", *t), nil
		}, Call: func(c *host.Call) (host.Value, error) {
			if s := session(c); s != nil {
				var t *string
				if x, ok := field(c.Input, "text").(string); ok {
					t = &x
				}
				inOrder(c, func() { s.Status(c.Mod.Name, t) })
			}
			return jsrt.Undefined{}, nil
		}},
		{Name: "open", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			if _, err := render.ReadPaneArgs(arg(c, 0)); err != nil {
				return nil, err
			}
			return arg(c, 0), nil
		}, Call: func(c *host.Call) (host.Value, error) {
			a, err := render.ReadPaneArgs(c.Input)
			if err != nil {
				return nil, err
			}
			s := session(c)
			if s == nil {
				return jsrt.NewObject("isPlaced", false, "reason", render.PaneNoSurface), nil
			}
			return s.Open(c.Ctx, c.Mod.Name, a, personAct(c), c.Dispatch.Event)
		}},
		{Name: "close", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			id, ok := field(arg(c, 0), "id").(string)
			if !ok {
				return nil, fmt.Errorf("takes { id }")
			}
			e := jsrt.NewObject("id", id, "origin", "plugin")
			if v, has := jsrt.Field(arg(c, 0), "value"); has {
				e.Set("value", v)
			}
			if s := session(c); s != nil {
				if owner := s.PaneOwner(id); owner != "" && owner != c.Mod.Name {
					return nil, &host.Refusal{Reason: fmt.Sprintf("ui.close: the pane %q is held by %s", id, owner)}
				}
			}
			return e, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			if s := session(c); s != nil {
				id, _ := field(c.Input, "id").(string)
				if err := s.ClosePane(id, c.Mod.Name, "plugin", field(c.Input, "value")); err != nil {
					return nil, err
				}
			}
			return jsrt.Undefined{}, nil
		}},
		{Name: "panes", Event: host.EventSame, Input: func(*host.Call) (host.Value, error) { return jsrt.NewObject(), nil },
			Call: func(c *host.Call) (host.Value, error) {
				s := session(c)
				if s == nil {
					return []any{}, nil
				}
				return s.Panes(c.Mod.Name), nil
			}},
		{Name: "place", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			id, ok := field(arg(c, 0), "id").(string)
			if !ok || !render.ValidKey(id) {
				return nil, fmt.Errorf("takes { id }: 1-64 of letters, digits, _ or -")
			}
			return jsrt.NewObject("id", id), nil
		}, Call: func(c *host.Call) (host.Value, error) {
			s := session(c)
			if s == nil {
				return jsrt.NewObject("isPlaced", false, "reason", render.PlacedNoSurface), nil
			}
			id, _ := field(c.Input, "id").(string)
			return s.Place(c.Ctx, c.Mod.Name, id), nil
		}},
		{Name: "render", Call: renderComponent, InTests: true},
		{Name: "scroll", Event: host.EventSame, Call: func(c *host.Call) (host.Value, error) {
			return clientAnswer(c, "ui.scroll", jsrt.NewObject("deny", "no surface draws this session"))
		}},
		{Name: "focus", Event: host.EventSame, Call: func(c *host.Call) (host.Value, error) {
			return clientAnswer(c, "ui.focus", jsrt.NewObject("deny", "no surface draws this session"))
		}},
		{Name: "copy", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			if _, ok := field(arg(c, 0), "text").(string); !ok {
				return nil, fmt.Errorf("takes { text, surface? }")
			}
			return arg(c, 0), nil
		}, Call: func(c *host.Call) (host.Value, error) {
			return clientAnswer(c, "ui.copy", jsrt.NewObject("isCopied", false, "reason", "no-surface"))
		}},
		{Name: "selection", Event: host.EventSame, Input: func(*host.Call) (host.Value, error) { return jsrt.NewObject(), nil },
			Call: func(c *host.Call) (host.Value, error) { return clientAnswer(c, "ui.selection", jsrt.Undefined{}) }},
		{Name: "view", Event: host.EventSame, Call: func(c *host.Call) (host.Value, error) {
			if !personAct(c) {
				return jsrt.NewObject("deny", "only while the call answers the person's own input"), nil
			}
			return clientAnswer(c, "ui.view", jsrt.NewObject("deny", "no surface draws this session"))
		}},
	}})
}

// personAct: the call answers the person's own input.
var askIDs atomic.Int64

func askSeq() int64 { return askIDs.Add(1) }

// personAct: the call answers the person's own input.
func personAct(c *host.Call) bool {
	switch c.Dispatch.Event {
	case "command.run", "ui.press", "ui.input", "ui.select", "prompt.submit", "ui.key":
		return true
	}
	return false
}

func toastInput(c *host.Call) (host.Value, error) {
	defer ticket(c)
	e := jsrt.NewObject()
	t := arg(c, 0)
	if !isUndef(t) {
		s, ok := t.(string)
		if !ok {
			return nil, fmt.Errorf("takes a string (or undefined to remove the key's line)")
		}
		e.Set("text", s)
	}
	o := arg(c, 1)
	if ms, ok := field(o, "timeoutMs").(float64); ok {
		if ms < 0 {
			return nil, fmt.Errorf("timeoutMs is a number of milliseconds")
		}
		e.Set("timeoutMs", ms)
	}
	place, hasPlace := field(o, "place").(string)
	if hasPlace {
		if place != "bar" {
			return nil, fmt.Errorf(`place is "bar" or left out`)
		}
		e.Set("place", place)
	}
	if k := field(o, "key"); !isUndef(k) {
		ks, ok := k.(string)
		if !ok || !render.ValidKey(ks) {
			return nil, fmt.Errorf("key is 1 to 64 of letters, digits, _ and -")
		}
		if !hasPlace {
			return nil, fmt.Errorf(`key is refused without place: "bar"`)
		}
		e.Set("key", ks)
	}
	if p := field(o, "priority"); !isUndef(p) {
		ps, _ := p.(string)
		if ps != "low" && ps != "medium" {
			return nil, fmt.Errorf(`priority is "low" or "medium"`)
		}
		if !hasPlace {
			return nil, fmt.Errorf(`priority is refused without place: "bar"`)
		}
		e.Set("priority", ps)
	}
	if _, has := e.Get("text"); !has {
		if _, k := e.Get("key"); !k {
			return nil, fmt.Errorf("undefined removes a line by its key: give { place: \"bar\", key }")
		}
	}
	return e, nil
}

// askInput builds the tool.call of AskUserQuestion $.ui.ask makes.
func askInput(c *host.Call) (host.Value, error) {
	q, ok := arg(c, 0).(string)
	if !ok || q == "" {
		return nil, fmt.Errorf("takes (question, options)")
	}
	var labels []any
	header := ""
	multi := false
	switch o := arg(c, 1).(type) {
	case []any:
		labels = o
	case *jsrt.Object:
		labels, _ = field(o, "options").([]any)
		header, _ = field(o, "header").(string)
		multi = field(o, "multiSelect") == true
	}
	if len(labels) < 2 || len(labels) > 4 {
		return nil, fmt.Errorf("takes 2-4 option labels")
	}
	var opts []any
	for _, l := range labels {
		s, ok := l.(string)
		if !ok || s == "" {
			return nil, fmt.Errorf("takes 2-4 option labels")
		}
		opts = append(opts, jsrt.NewObject("label", s, "description", ""))
	}
	if header == "" {
		header = "Plugin"
	}
	qo := jsrt.NewObject("question", q, "header", header, "options", opts, "multiSelect", multi)
	return jsrt.NewObject("question", q, "questions", []any{qo}), nil
}

// ask raises tool.call of AskUserQuestion through the hooks that hear it
// and answers the label chosen (comma-joined for several).
func ask(c *host.Call) (host.Value, error) {
	in, err := askInput(c)
	if err != nil {
		return nil, err
	}
	q, _ := field(in, "question").(string)
	s := session(c)
	h := c.Host()
	noTool := &host.Refusal{Reason: c.Mod.Name + `: $.tool.call: no tool named "AskUserQuestion" in this session`}
	if h == nil {
		return nil, noTool
	}
	id := fmt.Sprintf("toolu_mod_ask_%d", askSeq())
	e := jsrt.NewObject("tool", "AskUserQuestion", "tool_use_id", id, "input", jsrt.NewObject("questions", field(in, "questions")))
	r, err := h.Dispatch(c.Ctx, host.Event{Name: "tool.call", Input: e, Origin: c.Origin,
		Core: func(ctx context.Context, e host.Value) (host.Value, error) {
			if s == nil || s.Ask == nil || !c.Session.IsInteractive {
				return nil, noTool
			}
			return s.Ask(ctx, e)
		}})
	if err != nil {
		return nil, err
	}
	if d, ok := field(r, "deny").(string); ok {
		return nil, &host.Refusal{Reason: c.Mod.Name + ": $.ui.ask: " + d}
	}
	res := field(r, "result")
	ans := field(res, "answers")
	if a, ok := field(ans, q).(string); ok {
		return a, nil
	}
	return nil, &host.Refusal{Reason: c.Mod.Name + ": $.ui.ask: the question was dismissed"}
}

// renderComponent is $.ui.render: a plugin component drawn inside the
// drawing a ui.render hook is making.
func renderComponent(c *host.Call) (host.Value, error) {
	if c.Dispatch.Event != "ui.render" {
		return nil, fmt.Errorf("called outside a ui.render hook that is drawing")
	}
	a := arg(c, 0)
	plugin, _ := field(a, "plugin").(string)
	comp, _ := field(a, "component").(string)
	if plugin == "" || comp == "" {
		return nil, fmt.Errorf("takes { plugin, component, props, requestId? }")
	}
	h := c.Host()
	e := jsrt.NewObject("surface", "terminal", "component", comp, "plugin", plugin)
	if r, ok := field(a, "requestId").(string); ok {
		e.Set("requestId", r)
	} else {
		e.Set("requestId", comp)
	}
	props := field(a, "props")
	if isUndef(props) {
		props = jsrt.NewObject()
	}
	e.Set("props", props)
	empty := jsrt.NewObject("type", "Box", "props", jsrt.NewObject())
	v, err := h.Dispatch(c.Ctx, host.Event{Name: "ui.render", Input: e, Origin: c.Origin,
		Core: func(context.Context, host.Value) (host.Value, error) { return empty, nil }})
	if err != nil {
		return nil, err
	}
	if v == nil {
		return empty, nil
	}
	return v, nil
}

// resolveWrap builds $.ui.resolve: the surface's frozen table of element
// constructors (a read, not a dispatch).
const resolveWrap = `(call) => {
  const TABLES = {
    terminal: ['Box','Text','Button','Input','Select','Link','Code','Markdown','Progress','Client','Raster','Image'],
    desktop: ['Box','Text','Button','Input','Select','Svg','Link','Code','Markdown','Progress','Client','Shader','Image'],
    mobile: ['Box','Text','Button','Input','Select','Svg','Link','Code','Markdown','Progress','Shader','Image'],
    vscode: ['Box','Text','Button','Input','Select','Svg','Link','Code','Markdown','Progress','Image'],
  };
  const flat = (list, out) => {
    for (const c of list) {
      if (Array.isArray(c)) flat(c, out);
      else if (c === null || c === undefined || c === false || c === true) continue;
      else out.push(typeof c === 'number' ? String(c) : c);
    }
    return out;
  };
  const make = (type) => {
    const ctor = function (props, ...rest) {
      const p = Object.assign({}, props || {});
      const kids = flat([p.children, rest], []);
      delete p.children;
      const el = { type, props: p };
      if (kids.length > 0) el.children = kids;
      return el;
    };
    Object.defineProperty(ctor, 'name', { value: type });
    return ctor;
  };
  const built = {};
  for (const s of Object.keys(TABLES)) {
    const t = {};
    for (const n of TABLES[s]) t[n] = make(n);
    built[s] = Object.freeze(t);
  }
  return function resolve(e) {
    if (e === null || typeof e !== 'object') throw new TypeError('$.ui.resolve takes the ui.render hook\'s e');
    return built[e.surface] || built.terminal;
  };
}`
