package mods

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/dop251/goja"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// Client surface modules (`<Client module="./x.tsx">`) run here, in the
// TUI, on internal/jsrt: per-key and per-frame code with no `$`, a local
// state, a frame clock (surface.every), key and pointer listeners, and
// surface.post, which reaches the hooks module as ui.message. The daemon
// bundles each module and ships plain JavaScript (mods.client_module):
// a CommonJS body whose default export, or its one PascalCase export,
// is the component (props, surface) => tree.

// ClientBudget is a module call's time limit ("a second per call at
// most").
const ClientBudget = time.Second

// clientRenderLoop is how many setState-only renders in a row unmount an
// instance.
const clientRenderLoop = 3

// Limits of a post (d.ts ClientSurface.post).
const (
	postMaxChars = 100000
)

// ClientEvent is what an instance tells the hooks module: a post
// (ui.message) or a failure (ui.fault).
type ClientEvent struct {
	Plugin    string
	Component string
	RequestID string
	Element   string
	Module    string
	// Kind: "message" or "fault".
	Kind string
	Data json.RawMessage
	Err  string
	// Phase of a fault: "load", "draw" or "run".
	Phase string
}

// ClientHost holds the shipped modules and the running instances.
type ClientHost struct {
	mu        sync.Mutex
	modules   map[string]string // plugin \x00 module → code
	instances map[string]*clientInst
	events    []ClientEvent
	now       func() time.Time
	// Reduced: the person asked for less motion.
	Reduced bool
	// WindowFocused: the terminal has the focus.
	WindowFocused bool
}

// NewClientHost returns an empty host.
func NewClientHost() *ClientHost {
	return &ClientHost{modules: map[string]string{}, instances: map[string]*clientInst{}, now: time.Now, WindowFocused: true}
}

// Load stores a module's code; running instances of it restart.
func (h *ClientHost) Load(plugin, module, code string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	k := plugin + "\x00" + normModule(module)
	h.modules[k] = code
	for id, in := range h.instances {
		if in.plugin == plugin && in.module == normModule(module) {
			in.stop()
			delete(h.instances, id)
		}
	}
}

// Retain drops the modules and instances of plugins no longer loaded.
func (h *ClientHost) Retain(plugins []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	keep := map[string]bool{}
	for _, p := range plugins {
		keep[p] = true
	}
	for k := range h.modules {
		p, _, _ := strings.Cut(k, "\x00")
		if !keep[p] {
			delete(h.modules, k)
		}
	}
	for id, in := range h.instances {
		if !keep[in.plugin] {
			in.stop()
			delete(h.instances, id)
		}
	}
}

func normModule(m string) string { return strings.TrimPrefix(m, "./") }

// Site names where an instance is drawn.
type Site struct {
	Plugin    string
	Component string
	RequestID string
}

func instID(s Site, key string) string {
	return s.Plugin + "\x00" + s.Component + "\x00" + s.RequestID + "\x00" + key
}

// Draw returns an instance's tree at width w: it mounts the instance on
// first sight and calls the module again when its props or room changed
// or it asked to redraw.
func (h *ClientHost) Draw(s Site, n *Node, w int) (*Node, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := n.Str("key")
	if key == "" {
		return nil, errors.New("needs a key")
	}
	module := normModule(n.Str("module"))
	id := instID(s, key)
	in := h.instances[id]
	if in == nil {
		code, ok := h.modules[s.Plugin+"\x00"+module]
		if !ok {
			return nil, nil // not shipped yet: nothing drawn
		}
		in = &clientInst{host: h, site: s, plugin: s.Plugin, module: module, key: key}
		h.instances[id] = in
		if err := in.mount(code); err != nil {
			in.fail("load", err)
		}
	}
	if in.err != nil {
		return nil, in.err
	}
	props := n.Props["props"]
	pj, _ := json.Marshal(props)
	if in.tree == nil || in.dirty || string(pj) != in.propsJSON || w != in.columns {
		causedByState := in.dirty && string(pj) == in.propsJSON && w == in.columns && !in.input
		in.propsJSON, in.columns, in.input = string(pj), w, false
		if causedByState {
			in.loops++
		} else {
			in.loops = 0
		}
		if in.loops >= clientRenderLoop {
			in.fail("run", errors.New("render loop: setState on every render"))
			return nil, in.err
		}
		in.dirty = false
		if err := in.render(props); err != nil {
			in.fail("draw", err)
			return nil, in.err
		}
	}
	return in.tree, nil
}

// Tick runs the instances' due timers; it reports whether any asked to
// redraw.
func (h *ClientHost) Tick(now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	redraw := false
	for _, in := range h.instances {
		if in.err != nil {
			continue
		}
		for _, t := range in.timers {
			if t.stopped || now.Before(t.next) {
				continue
			}
			t.next = now.Add(t.every)
			in.input = true
			if err := in.call(t.fn); err != nil {
				in.fail("run", err)
				break
			}
		}
		if in.dirty {
			redraw = true
		}
	}
	return redraw
}

// NextTick is when a timer is next due (zero: none).
func (h *ClientHost) NextTick() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	var at time.Time
	for _, in := range h.instances {
		if in.err != nil {
			continue
		}
		for _, t := range in.timers {
			if !t.stopped && (at.IsZero() || t.next.Before(at)) {
				at = t.next
			}
		}
	}
	return at
}

// Key hands a key to an instance listening for keys; false: it has no
// listener.
func (h *ClientHost) Key(s Site, key string, e KeyEvent) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	in := h.instances[instID(s, key)]
	if in == nil || in.err != nil || in.onKey == nil {
		return false
	}
	in.input = true
	ev := map[string]any{"key": e.Key}
	if e.Ctrl {
		ev["ctrl"] = true
	}
	if e.Shift {
		ev["shift"] = true
	}
	if e.Meta {
		ev["meta"] = true
	}
	if err := in.call(in.onKey, in.vm.ToValue(ev)); err != nil {
		in.fail("run", err)
	}
	return true
}

// Press runs a handler of a Button, Input or Select a module drew
// (they keep their handlers on the drawing side).
func (h *ClientHost) Press(s Site, instKey, element, kind, value string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	in := h.instances[instID(s, instKey)]
	if in == nil || in.err != nil {
		return false
	}
	fns := in.handlers[element]
	var fn goja.Callable
	var args []goja.Value
	switch kind {
	case "press":
		fn = fns["onPress"]
	case "input":
		fn = fns["onInput"]
		args = []goja.Value{in.vm.ToValue(value)}
	case "submit":
		fn = fns["onSubmit"]
		args = []goja.Value{in.vm.ToValue(value)}
	case "select":
		fn = fns["onSelect"]
		args = []goja.Value{in.vm.ToValue(value)}
	}
	if fn == nil {
		return false
	}
	in.input = true
	if err := in.call(fn, args...); err != nil {
		in.fail("run", err)
	}
	return true
}

// Listens reports an instance that takes keys (a stop of the ring).
func (h *ClientHost) Listens(s Site, key string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	in := h.instances[instID(s, key)]
	return in != nil && in.err == nil && in.onKey != nil
}

// Events returns and clears the posts and faults waiting to go to the
// hooks module.
func (h *ClientHost) Events() []ClientEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.events
	h.events = nil
	for _, in := range h.instances {
		if in.post != nil {
			out = append(out, ClientEvent{Plugin: in.plugin, Component: in.site.Component, RequestID: in.site.RequestID,
				Element: in.key, Module: in.module, Kind: "message", Data: in.post})
			in.post = nil
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind == "fault" && out[j].Kind != "fault" })
	return out
}

// Unmount drops the instances of a site no longer drawn (except keys).
func (h *ClientHost) Unmount(s Site, keep map[string]bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	prefix := instID(s, "")
	for id, in := range h.instances {
		if strings.HasPrefix(id, prefix) && !keep[in.key] {
			in.stop()
			delete(h.instances, id)
		}
	}
}

type clientTimer struct {
	every   time.Duration
	next    time.Time
	fn      goja.Callable
	stopped bool
}

type clientInst struct {
	host                *ClientHost
	site                Site
	plugin, module, key string
	vm                  *goja.Runtime
	fn                  goja.Callable
	surface             *goja.Object
	state               goja.Value
	tree                *Node
	handlers            map[string]map[string]goja.Callable
	propsJSON           string
	columns, rows       int
	dirty               bool
	input               bool
	loops               int
	timers              []*clientTimer
	onKey               goja.Callable
	onPointer           goja.Callable
	post                json.RawMessage
	err                 error
}

func (in *clientInst) stop() {
	for _, t := range in.timers {
		t.stopped = true
	}
	if in.vm != nil {
		in.vm.Interrupt("unmounted")
	}
}

func (in *clientInst) fail(phase string, err error) {
	in.err = err
	in.stop()
	in.host.events = append(in.host.events, ClientEvent{Plugin: in.plugin, Component: in.site.Component, RequestID: in.site.RequestID,
		Element: in.key, Module: in.module, Kind: "fault", Err: err.Error(), Phase: phase})
}

// guard runs fn with the call budget.
func (in *clientInst) guard(fn func() error) (err error) {
	t := time.AfterFunc(ClientBudget, func() { in.vm.Interrupt("took longer than 1s") })
	defer t.Stop()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	err = fn()
	in.vm.ClearInterrupt()
	return jsErr(err)
}

func jsErr(err error) error {
	if err == nil {
		return nil
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return errors.New(jsrt.ErrorText(ex.Value()))
	}
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		return fmt.Errorf("%v", ie.Value())
	}
	return err
}

func (in *clientInst) call(fn goja.Callable, args ...goja.Value) error {
	return in.guard(func() error {
		_, err := fn(goja.Undefined(), args...)
		return err
	})
}

// elementNames are the surface's elements (ClientElements: the
// terminal's less Client, Raster, Image and Progress).
var elementNames = []string{"Box", "Text", "Button", "Input", "Select", "Link", "Code", "Markdown"}

const clientPrelude = `(function(host){
  function flat(a, out) {
    for (var i = 0; i < a.length; i++) {
      var c = a[i];
      if (Array.isArray(c)) flat(c, out); else if (c !== null && c !== undefined && c !== false && c !== true) out.push(c);
    }
    return out;
  }
  var Fragment = function(props){ return flat([props && props.children], []); };
  var h = function(type, props) {
    var kids = flat(Array.prototype.slice.call(arguments, 2), []);
    var p = Object.assign({}, props || {});
    if (kids.length) p.children = kids.length === 1 ? kids[0] : kids;
    if (typeof type === 'function') return type(p);
    return { type: type, props: p };
  };
  var elements = {};
  host.names.forEach(function(n){ elements[n] = function(props){ return { type: n, props: Object.assign({}, props || {}) }; }; });
  return { h: h, Fragment: Fragment, elements: Object.freeze(elements) };
})`

func (in *clientInst) mount(code string) error {
	vm := goja.New()
	in.vm = vm
	vm.SetFieldNameMapper(goja.UncapFieldNameMapper())
	if err := jsrt.Install(vm, jsrt.GlobalOptions{Console: true, Log: func(string, string) {}, NoCodeGen: true}); err != nil {
		return err
	}
	return in.guard(func() error {
		pre, err := vm.RunString(clientPrelude)
		if err != nil {
			return err
		}
		preFn, _ := goja.AssertFunction(pre)
		hostObj := vm.NewObject()
		_ = hostObj.Set("names", elementNames)
		env, err := preFn(goja.Undefined(), hostObj)
		if err != nil {
			return err
		}
		envObj := env.ToObject(vm)
		wrapped, err := vm.RunString("(function(module, exports, h, Fragment){\n" + code + "\n})")
		if err != nil {
			return err
		}
		wfn, _ := goja.AssertFunction(wrapped)
		module := vm.NewObject()
		exports := vm.NewObject()
		_ = module.Set("exports", exports)
		if _, err := wfn(goja.Undefined(), module, exports, envObj.Get("h"), envObj.Get("Fragment")); err != nil {
			return err
		}
		ex := module.Get("exports")
		fn, ok := goja.AssertFunction(ex)
		if !ok {
			eo := ex.ToObject(vm)
			if d, isFn := goja.AssertFunction(eo.Get("default")); isFn {
				fn, ok = d, true
			} else {
				var pascal []string
				for _, k := range eo.Keys() {
					if r := []rune(k); len(r) > 0 && unicode.IsUpper(r[0]) {
						if _, isFn := goja.AssertFunction(eo.Get(k)); isFn {
							pascal = append(pascal, k)
						}
					}
				}
				if len(pascal) == 1 {
					fn, ok = goja.AssertFunction(eo.Get(pascal[0]))
				}
			}
		}
		if !ok {
			return errors.New("exports no component (a default export, or one PascalCase export)")
		}
		in.fn = fn
		in.surface = in.newSurface(envObj.Get("elements"))
		return nil
	})
}

func (in *clientInst) newSurface(elements goja.Value) *goja.Object {
	vm := in.vm
	s := vm.NewObject()
	_ = s.Set("elements", elements)
	_ = s.DefineAccessorProperty("state", vm.ToValue(func() goja.Value {
		if in.state == nil {
			return goja.Undefined()
		}
		return in.state
	}), nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
	_ = s.DefineAccessorProperty("columns", vm.ToValue(func() int { return in.columns }), nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
	_ = s.DefineAccessorProperty("rows", vm.ToValue(func() int { return in.rows }), nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
	_ = s.DefineAccessorProperty("isWindowFocused", vm.ToValue(func() bool { return in.host.WindowFocused }), nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
	_ = s.DefineAccessorProperty("isMotionReduced", vm.ToValue(func() bool { return in.host.Reduced }), nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
	_ = s.Set("beneath", vm.NewArray())
	_ = s.Set("setState", func(next goja.Value) {
		in.state = next
		in.dirty = true
	})
	_ = s.Set("every", func(ms float64, fn goja.Callable) goja.Value {
		d := time.Duration(max(ms, 16)) * time.Millisecond
		t := &clientTimer{every: d, next: in.host.now().Add(d), fn: fn}
		in.timers = append(in.timers, t)
		return vm.ToValue(func() { t.stopped = true })
	})
	_ = s.Set("onKey", func(fn goja.Callable) goja.Value {
		in.onKey = fn
		return vm.ToValue(func() { in.onKey = nil })
	})
	_ = s.Set("onPointer", func(fn goja.Callable) goja.Value {
		in.onPointer = fn
		return vm.ToValue(func() { in.onPointer = nil })
	})
	_ = s.Set("post", func(data goja.Value) {
		v, err := jsrt.Export(vm, data)
		if err != nil {
			return
		}
		b, err := jsrt.ToJSON(v)
		if err != nil || len(b) > postMaxChars {
			return
		}
		in.post = b // a later post in the frame replaces an undelivered one
	})
	return s
}

// render calls the component and keeps its tree and handlers.
func (in *clientInst) render(props any) error {
	return in.guard(func() error {
		pv := jsrt.Import(in.vm, props, true)
		out, err := in.fn(goja.Undefined(), pv, in.surface)
		if err != nil {
			return err
		}
		handlers := map[string]map[string]goja.Callable{}
		v, err := jsrt.ExportWith(in.vm, out, func(fn *goja.Object) any {
			// Handlers stay here; the tree carries a marker.
			return true
		})
		if err != nil {
			return err
		}
		n, err := FromValue(jsrt.Plain(v))
		if err != nil {
			return err
		}
		if n != nil {
			// Collect the handlers by element key from the live tree.
			collectHandlers(in.vm, out, handlers, 0)
			n.Walk(func(k *Node) {
				if k.Type == "Client" {
					k.Type = "Fragment" // no nested Client
				}
				if k.Props != nil {
					k.Props["__client"] = in.key
				}
			})
		}
		in.tree, in.handlers = n, handlers
		return nil
	})
}

func collectHandlers(vm *goja.Runtime, v goja.Value, out map[string]map[string]goja.Callable, depth int) {
	if depth > 64 || v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return
	}
	o, ok := v.(*goja.Object)
	if !ok {
		return
	}
	if o.ClassName() == "Array" {
		for _, k := range o.Keys() {
			collectHandlers(vm, o.Get(k), out, depth+1)
		}
		return
	}
	props := o.Get("props")
	if props == nil || goja.IsUndefined(props) || goja.IsNull(props) {
		return
	}
	po := props.ToObject(vm)
	key := ""
	if k := po.Get("key"); k != nil && !goja.IsUndefined(k) {
		key = k.String()
	} else if l := po.Get("label"); l != nil && !goja.IsUndefined(l) {
		key = l.String()
	}
	for _, name := range []string{"onPress", "onInput", "onSubmit", "onSelect"} {
		if fn, ok := goja.AssertFunction(po.Get(name)); ok && key != "" {
			if out[key] == nil {
				out[key] = map[string]goja.Callable{}
			}
			out[key][name] = fn
		}
	}
	if c := po.Get("children"); c != nil {
		collectHandlers(vm, c, out, depth+1)
	}
	if c := o.Get("children"); c != nil {
		collectHandlers(vm, c, out, depth+1)
	}
}
