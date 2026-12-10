package render

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// ui.resolve: when the plugins load, once per surface, component and
// plugin, the engine raises ui.resolve; next(e) resolves to the
// surface's element table, and a hook may answer it with an element
// restyled for every other plugin, or with a name left out (drawn as a
// fragment). A plugin's own hooks do not resolve its own table. What the
// chain answered is what $.ui.resolve(e) hands that plugin.
//
// The table crosses mods as host.Natives: a base constructor is built
// in each mod's own runtime; a hook's own constructor runs in its mod,
// called synchronously from the drawing mod (host.NativeTimeout).

// Components are the render sites (RenderComponent).
var Components = []string{"AskUserQuestion", "Ask", "UserMessage", "AssistantMessage", "CodeBlock", "ToolUse",
	"ToolResult", "ToolGroup", "ToolProgress", "CommandOutput", "Spinner", "TurnDuration", "InfoNotice", "Welcome",
	"SessionMode", "PromptHint", "StatusLine", "Placeholder", "AbovePrompt", "AbovePromptList", "BesidePrompt",
	"BesidePromptList", "AgentRow", "CommandRow", "ContextMenu", "Pane", "Placed", "Backdrop", "Underlay", "UnderlayList"}

// ResolveWait bounds a drawing's wait for the tables of a load.
const ResolveWait = 5 * time.Second

func isComponent(c string) bool {
	for _, x := range Components {
		if x == c {
			return true
		}
	}
	return false
}

func init() {
	s, _ := host.Spec("ui.resolve")
	s.Validate = validateTable
	host.RegisterEvent(s)
}

// validateTable checks a ui.resolve hook's answer.
func validateTable(v host.Value) error {
	o, ok := v.(*jsrt.Object)
	if !ok {
		return errors.New("something that is not a table of elements")
	}
	for _, k := range o.Keys {
		switch o.Values[k].(type) {
		case *host.FuncRef, host.Native:
		case jsrt.Undefined, nil:
		default:
			return fmt.Errorf("an entry %q that is not a constructor", k)
		}
	}
	return nil
}

// makeJS is one element constructor: the props (children among them, or
// after them as h passes) to the plain-data element.
const makeJS = `(call) => {
  const type = %q;
  const flat = (list, out) => {
    for (const c of list) {
      if (Array.isArray(c)) flat(c, out);
      else if (c === null || c === undefined || c === false || c === true) continue;
      else out.push(typeof c === 'number' ? String(c) : c);
    }
    return out;
  };
  const ctor = function (props, ...rest) {
    const p = Object.assign({}, props || {});
    const kids = flat([p.children, rest], []);
    delete p.children;
    const el = { type: %s, props: p };
    if (kids.length > 0) el.children = kids;
    return el;
  };
  Object.defineProperty(ctor, 'name', { value: type });
  return Object.freeze(ctor);
}`

// foreignJS calls a constructor of another mod's.
const foreignJS = `(call) => {
  const ctor = function (props, ...rest) {
    const p = Object.assign({}, props || {});
    if (rest.length > 0) p.children = rest.length === 1 ? rest[0] : rest;
    return call(p);
  };
  Object.defineProperty(ctor, 'name', { value: %q });
  return Object.freeze(ctor);
}`

// baseCtor is the engine's constructor of an element.
type baseCtor struct{ name string }

func (b baseCtor) NativeJS() string { return fmt.Sprintf(makeJS, b.name, "type") }
func (b baseCtor) NativeCall(context.Context, []host.Value) (host.Value, error) {
	return nil, errors.New("not callable")
}

// fragmentCtor stands for a name a ui.resolve hook withheld: it draws
// its children in its place.
type fragmentCtor struct{ name string }

func (f fragmentCtor) NativeJS() string { return fmt.Sprintf(makeJS, f.name, "'#fragment'") }
func (f fragmentCtor) NativeCall(context.Context, []host.Value) (host.Value, error) {
	return nil, errors.New("not callable")
}

// foreignCtor is a hook's own constructor, run in its mod.
type foreignCtor struct {
	ref  *host.FuncRef
	name string
}

func (f foreignCtor) NativeJS() string { return fmt.Sprintf(foreignJS, f.name) }
func (f foreignCtor) NativeCall(ctx context.Context, args []host.Value) (host.Value, error) {
	var props host.Value = jsrt.NewObject()
	if len(args) > 0 {
		props = args[0]
	}
	v, err := f.ref.Invoke(ctx, props)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("$.ui.resolve: %s's %s did not answer within %s", f.ref.Plugin(), f.name, host.NativeTimeout)
		}
		return nil, err
	}
	if t, _ := str(field(v, "type")); t == "" {
		return nil, errors.New("the element constructor did not build an element")
	}
	return v, nil
}

// baseTable is the surface's own table.
func baseTable(surface string) *jsrt.Object {
	o := jsrt.NewObject()
	for _, n := range Elements(surface) {
		o.Set(n, baseCtor{n})
	}
	return o
}

func tableKey(plugin, surface, component string) string {
	return plugin + "\x00" + surface + "\x00" + component
}

// Table is what $.ui.resolve hands plugin for a surface and component.
func (s *Session) Table(plugin, surface, component string) *jsrt.Object {
	if _, ok := tables[surface]; !ok {
		surface = "terminal"
	}
	if !isComponent(component) {
		component = "Pane" // a plugin's own site reads Pane's
	}
	s.mu.Lock()
	t := s.resolved[tableKey(plugin, surface, component)]
	s.mu.Unlock()
	if t != nil {
		return t
	}
	return baseTable(surface)
}

// resolveTables runs ui.resolve for every loaded plugin and the sites
// its ui.render hooks draw (terminal: the surface sxh draws).
func (s *Session) resolveTables(ctx context.Context) {
	h := s.Host()
	next := map[string]*jsrt.Object{}
	var refs []*host.FuncRef
	if h != nil {
		resolvers := map[string]bool{}
		for _, hk := range h.Hooks("ui.resolve") {
			resolvers[hk.Plugin] = true
		}
		drawn := map[string]map[string]bool{}
		for _, hk := range h.Hooks("ui.render") {
			for _, site := range siteOf(hk) {
				if drawn[hk.Plugin] == nil {
					drawn[hk.Plugin] = map[string]bool{}
				}
				if site.Component == "*" || !isComponent(site.Component) {
					for _, c := range Components {
						drawn[hk.Plugin][c] = true
					}
				} else {
					drawn[hk.Plugin][site.Component] = true
				}
			}
		}
		plugins := make([]string, 0, len(drawn))
		for p := range drawn {
			plugins = append(plugins, p)
		}
		sort.Strings(plugins)
		for _, plugin := range plugins {
			others := false
			for r := range resolvers {
				if r != plugin {
					others = true
				}
			}
			if !others {
				continue
			}
			comps := make([]string, 0, len(drawn[plugin]))
			for c := range drawn[plugin] {
				comps = append(comps, c)
			}
			sort.Strings(comps)
			for _, comp := range comps {
				t, held, err := s.resolveOne(ctx, h, plugin, "terminal", comp)
				refs = append(refs, held...)
				if err != nil {
					s.debug(fmt.Sprintf("%s: its element tables were not resolved (%v); it keeps the ones it had", plugin, err))
					s.mu.Lock()
					if old := s.resolved[tableKey(plugin, "terminal", comp)]; old != nil {
						next[tableKey(plugin, "terminal", comp)] = old
					}
					s.mu.Unlock()
					continue
				}
				next[tableKey(plugin, "terminal", comp)] = t
			}
		}
	}
	s.mu.Lock()
	old := s.resolvedRefs
	s.resolved, s.resolvedRefs = next, refs
	s.mu.Unlock()
	keep := map[*host.FuncRef]bool{}
	for _, r := range refs {
		keep[r] = true
	}
	for _, r := range old {
		if !keep[r] {
			r.Release()
		}
	}
}

func (s *Session) resolveOne(ctx context.Context, h *host.Host, plugin, surface, comp string) (*jsrt.Object, []*host.FuncRef, error) {
	e := jsrt.NewObject("surface", surface, "component", comp)
	v, err := h.Dispatch(ctx, host.Event{Name: "ui.resolve", Input: e, SkipPlugin: plugin,
		Core: func(context.Context, host.Value) (host.Value, error) { return baseTable(surface), nil }})
	if err != nil {
		return nil, nil, err
	}
	o, ok := v.(*jsrt.Object)
	if !ok {
		return nil, nil, errors.New("something that is not a table of elements")
	}
	t := jsrt.NewObject()
	var held []*host.FuncRef
	var withheld []string
	for _, n := range Elements(surface) {
		switch x := o.Values[n].(type) {
		case host.Native:
			t.Set(n, x)
		case *host.FuncRef:
			held = append(held, x)
			t.Set(n, foreignCtor{ref: x, name: n})
		default:
			withheld = append(withheld, n)
			t.Set(n, fragmentCtor{n})
		}
	}
	for _, n := range withheld {
		s.debug(fmt.Sprintf("$.ui.resolve: <%s> was withheld by a ui.resolve hook; it draws a fragment", n))
	}
	return t, held, nil
}

// startResolve resolves the tables of a load in the background; a
// drawing waits for it (waitResolved), a $.ui.resolve call does not.
func (s *Session) startResolve() {
	h := s.Host()
	if h == nil || !h.Hooked("ui.resolve") {
		s.mu.Lock()
		old := s.resolvedRefs
		s.resolved, s.resolvedRefs = nil, nil
		s.mu.Unlock()
		for _, r := range old {
			r.Release()
		}
		return
	}
	done := make(chan struct{})
	s.mu.Lock()
	s.resolving = done
	s.mu.Unlock()
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), ResolveWait)
		defer cancel()
		s.resolveTables(ctx)
	}()
}

// waitResolved waits for the tables of the last load.
func (s *Session) waitResolved(ctx context.Context) {
	s.mu.Lock()
	ch := s.resolving
	s.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-ctx.Done():
	case <-time.After(ResolveWait):
		s.debug(fmt.Sprintf("$.ui.resolve: element tables were not resolved within %dms", ResolveWait.Milliseconds()))
	}
}

// isFragment reports a withheld element's stand-in.
func isFragment(tag string) bool { return strings.HasPrefix(tag, "#fragment") }
