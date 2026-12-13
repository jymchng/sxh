package host

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/dop251/goja"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/modjs"
)

// nounTable is what `$` holds after engine.create: the engine's nouns
// not withheld, and the nouns mods added.
type nounTable struct {
	core     []Noun
	provided map[string]*providedNoun
}

// providedNoun is a namespace a mod added at engine.create.
type providedNoun struct {
	name     string
	provider *Mod
	methods  map[string]*FuncRef
	order    []string
}

func (h *Host) baseTable() *nounTable {
	core := h.cfg.Nouns
	if core == nil {
		core = Nouns()
	}
	return &nounTable{core: core, provided: map[string]*providedNoun{}}
}

func (t *nounTable) providedEvents() []string {
	var out []string
	for _, p := range t.provided {
		for _, m := range p.order {
			out = append(out, p.name+"."+m)
		}
	}
	sort.Strings(out)
	return out
}

func (t *nounTable) has(name string) bool {
	for _, n := range t.core {
		if n.Name() == name {
			return true
		}
	}
	_, ok := t.provided[name]
	return ok
}

// fold runs engine.create over the loaded set and rebuilds every mod's
// `$` from the result.
func (h *Host) fold(ctx context.Context) {
	table := h.baseTable()
	hooks := h.chain("engine.create")
	if len(hooks) > 0 {
		d := &dispatch{h: h, ev: Event{Name: "engine.create"}, origin: EngineOrigin, links: hooks}
		d.spec, _ = Spec("engine.create")
		d.ev.Core = func(context.Context, Value) (Value, error) {
			o := jsrt.NewObject()
			for _, n := range table.core {
				o.Set(n.Name(), jsrt.NewObject("__core", n.Name()))
			}
			return o, nil
		}
		var names []any
		for _, m := range h.Mods() {
			names = append(names, m.info.Name)
		}
		r, err := d.from(ctx, 0, jsrt.NewObject("plugins", names))
		if err == nil {
			table = tableFrom(r, table)
		} else {
			h.debug("engine.create: " + err.Error())
		}
	}
	h.mu.Lock()
	h.table = table
	h.chains = map[string][]*hook{}
	mods := append([]*Mod(nil), h.mods...)
	h.mu.Unlock()
	for _, m := range mods {
		m.do(func() { m.buildDollar(table) })
	}
}

// tableFrom reads an engine.create result: an engine noun kept as it
// came, a withheld one left out, a mod's own noun an object of methods.
func tableFrom(r Value, base *nounTable) *nounTable {
	o, ok := r.(*jsrt.Object)
	if !ok {
		return base
	}
	t := &nounTable{provided: map[string]*providedNoun{}}
	for _, n := range base.core {
		v, ok := o.Get(n.Name())
		if !ok {
			continue
		}
		if jsrt.StringField(v, "__core") == n.Name() {
			t.core = append(t.core, n)
		}
	}
	for _, k := range o.Keys {
		if base.has(k) {
			continue
		}
		mo, ok := o.Values[k].(*jsrt.Object)
		if !ok {
			continue
		}
		p := &providedNoun{name: k, methods: map[string]*FuncRef{}}
		for _, mk := range mo.Keys {
			if f, ok := mo.Values[mk].(*FuncRef); ok {
				p.methods[mk] = f
				p.order = append(p.order, mk)
				p.provider = f.mod
			}
		}
		if len(p.methods) > 0 {
			t.provided[k] = p
		}
	}
	return t
}

// buildDollar makes the mod's `$` from the table; on the loop.
func (m *Mod) buildDollar(t *nounTable) {
	vm := m.vm
	d := vm.NewObject()
	for _, n := range t.core {
		obj := vm.NewObject()
		for _, meth := range n.Methods() {
			m.addMember(obj, n.Name(), meth)
		}
		jsrt.Freeze(vm, obj)
		_ = d.Set(n.Name(), obj)
	}
	names := make([]string, 0, len(t.provided))
	for k := range t.provided {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		p := t.provided[k]
		obj := vm.NewObject()
		for _, mk := range p.order {
			ref := p.methods[mk]
			event := k + "." + mk
			meth := Method{Name: mk, Event: event, Call: func(c *Call) (Value, error) {
				return ref.Invoke(c.Ctx, c.Input)
			}}
			m.addMember(obj, k, meth)
		}
		jsrt.Freeze(vm, obj)
		_ = d.Set(k, obj)
	}
	jsrt.Freeze(vm, d)
	m.dollar = d
}

// addMember adds one method of a noun to its object.
func (m *Mod) addMember(obj *goja.Object, noun string, meth Method) {
	vm := m.vm
	event := meth.Event
	if event == EventSame {
		event = noun + "." + meth.Name
	}
	label := noun + "." + meth.Name
	var member goja.Value
	switch meth.Kind {
	case Property:
		c := m.newCall(nil, nil)
		v, err := meth.Call(c)
		if err != nil {
			return
		}
		member = m.value(v)
	case Sync:
		member = vm.ToValue(func(call goja.FunctionCall) goja.Value {
			args := m.exportArgs(call.Arguments, label)
			c := m.newCall(args, m.cur)
			v, err := meth.Call(c)
			if err != nil {
				jsrt.Throw(vm, "Error", m.callErrorText(label, err))
			}
			return m.value(v)
		})
	case StreamMethod:
		member = vm.ToValue(func(call goja.FunctionCall) goja.Value {
			args := m.exportArgs(call.Arguments, label)
			return m.streamCall(label, args, meth)
		})
	default:
		member = vm.ToValue(func(call goja.FunctionCall) goja.Value {
			args, err := m.tryExportArgs(call.Arguments)
			if err != nil {
				return m.rejected(fmt.Sprintf("%s: $.%s: %v", m.info.Name, label, err))
			}
			return m.opCall(event, label, nil, args, meth)
		})
	}
	if meth.native != nil {
		member = meth.native(m, member)
	}
	if meth.Wrap != "" {
		wv, err := jsrt.RunCached(vm, "wrap:"+noun+"."+meth.Name, meth.Wrap)
		if err == nil {
			if wf, ok := goja.AssertFunction(wv); ok {
				if w, err := wf(goja.Undefined(), member, m.dollarOrEmpty(), vm.ToValue(m.info.Name)); err == nil {
					member = w
				}
			}
		}
	}
	_ = obj.Set(meth.Name, member)
}

func (m *Mod) dollarOrEmpty() goja.Value {
	if m.dollar == nil {
		return goja.Undefined()
	}
	return m.dollar
}

func (m *Mod) exportArgs(in []goja.Value, label string) []Value {
	args, err := m.tryExportArgs(in)
	if err != nil {
		jsrt.Throw(m.vm, "TypeError", fmt.Sprintf("%s: $.%s: %v", m.info.Name, label, err))
	}
	return args
}

func (m *Mod) tryExportArgs(in []goja.Value) ([]Value, error) {
	out := make([]Value, len(in))
	for i, a := range in {
		v, err := m.export(a)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// newCall makes a Call for the mod from the current frame.
func (m *Mod) newCall(args []Value, f *frame) *Call {
	c := &Call{Ctx: m.ctx, Mod: m.info, Args: args, Session: m.host.Session(), mod: m,
		Origin: Origin{Plugin: m.info.Name, Tier: m.info.Tier, PluginID: m.info.ID}}
	if f != nil && f.run != nil {
		c.Dispatch = DispatchInfo{Event: f.run.d.spec.Name, AgentID: jsrt.StringField(f.run.e, "agentId"), ToolUseID: jsrt.StringField(f.run.e, "tool_use_id")}
		c.Origin.AgentID, c.Origin.ToolUseID = c.Dispatch.AgentID, c.Dispatch.ToolUseID
		c.exclude = f.run.hk
		c.onStateRead = f.run.d.ev.OnStateRead
	}
	return c
}

// Raise dispatches an event on behalf of the call: next.origin is the
// calling plugin and the hook that made the call is skipped (the
// re-entry rule), as for the call's own op event. A noun whose member
// is an engine event ($.tool.call, $.vcs.detect) or that raises events
// beneath its own (fs.copy's reads and writes) uses it.
func (c *Call) Raise(ev Event) (Value, error) {
	h := c.Host()
	if h == nil {
		if ev.Core != nil {
			return ev.Core(c.Ctx, normalize(ev.Input))
		}
		return nil, &ErrNoImplementation{Event: ev.Name}
	}
	if ev.Origin == (Origin{}) {
		ev.Origin = c.Origin
	}
	ev.exclude = c.exclude
	return h.Dispatch(c.Ctx, ev)
}

// RaiseStream is Raise for a streaming event.
func (c *Call) RaiseStream(ev Event) (Stream, error) {
	h := c.Host()
	if h == nil {
		if ev.CoreStream != nil {
			return ev.CoreStream(c.Ctx, normalize(ev.Input))
		}
		return nil, &ErrNoImplementation{Event: ev.Name}
	}
	if ev.Origin == (Origin{}) {
		ev.Origin = c.Origin
	}
	ev.exclude = c.exclude
	return h.DispatchStream(c.Ctx, ev)
}

// Report is what the static scan read of the calling mod (the env
// names it spells, its registered names); nil when unknown.
func (c *Call) Report() *modjs.Report {
	if c.mod == nil {
		return nil
	}
	return c.mod.report
}

// Host returns the host of the mod that made the call.
func (c *Call) Host() *Host {
	if c.mod == nil {
		return nil
	}
	return c.mod.host
}

// ModRef returns the mod that made the call (nil in tests building a
// Call by hand).
func (c *Call) ModRef() *Mod { return c.mod }

// Arg returns argument i (Undefined when absent).
func (c *Call) Arg(i int) Value {
	if i < len(c.Args) {
		return c.Args[i]
	}
	return jsrt.Undefined{}
}

func (m *Mod) callErrorText(label string, err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Reason
	}
	var fl *Failed
	if errors.As(err, &fl) {
		return fl.Text
	}
	var ni *ErrNoImplementation
	if errors.As(err, &ni) {
		return ni.Error()
	}
	return fmt.Sprintf("%s: $.%s: %s", m.info.Name, label, err.Error())
}

// opCall performs an async `$` call: the op event through the other
// mods' hooks, then the method's implementation as core.
func (m *Mod) opCall(event, label string, input Value, args []Value, meth Method) goja.Value {
	vm := m.vm
	f := m.cur
	c := m.newCall(args, f)
	if input == nil {
		if meth.Input != nil {
			v, err := meth.Input(c)
			if err != nil {
				return m.rejected(m.callErrorText(label, err))
			}
			input = v
		} else if len(args) > 0 {
			input = args[0]
		} else {
			input = jsrt.NewObject()
		}
	}
	if !meth.OwnTime {
		f.pause()
		if f != nil && f.callCap != nil {
			f.callCap.Resume()
		}
	}
	var onRead func(StateRef)
	var exclude *hook
	if f != nil && f.run != nil {
		onRead = f.run.d.ev.OnStateRead
		exclude = f.run.hk
	}
	c.onStateRead = onRead
	p, resolve, reject := vm.NewPromise()
	// An InOrder call queues behind the mod's previous one (the chain is
	// extended here, on the loop, so the order is the call order).
	var prev, done chan struct{}
	if meth.InOrder {
		prev, done = m.orderTail, make(chan struct{})
		m.orderTail = done
	}
	go func() {
		var v Value
		var err error
		if done != nil {
			defer close(done)
			if prev != nil {
				select {
				case <-prev:
				case <-m.ctx.Done():
				}
			}
		}
		if event == "" {
			c.Input = input
			v, err = meth.Call(c)
		} else {
			v, err = m.host.dispatchOp(c, event, input, exclude, meth)
		}
		m.post(func() {
			if !meth.OwnTime {
				f.resume()
				if f != nil && f.callCap != nil {
					f.callCap.Pause()
				}
			}
			if err != nil {
				m.loop.Settle(reject, m.newError(m.callErrorText(label, err)))
				return
			}
			m.loop.Settle(resolve, m.value(v))
		})
	}()
	return vm.ToValue(p)
}

func (h *Host) isNounEvent(event string) bool {
	for _, e := range h.nounEvents() {
		if e == event {
			return true
		}
	}
	return false
}

// dispatchOp raises an op event for a call and unwraps { value } or
// { deny }.
func (h *Host) dispatchOp(c *Call, event string, input Value, exclude *hook, meth Method) (Value, error) {
	ev := Event{Name: event, Input: input, Origin: c.Origin, OnStateRead: c.onStateRead, exclude: exclude}
	if meth.Call != nil {
		ev.Core = func(ctx context.Context, e Value) (Value, error) {
			cc := *c
			cc.Ctx, cc.Input = ctx, e
			v, err := meth.Call(&cc)
			if err != nil {
				var r *Refusal
				if errors.As(err, &r) {
					return Deny(r.Reason), nil
				}
				return nil, err
			}
			return Answer(v), nil
		}
	}
	r, err := h.Dispatch(c.Ctx, ev)
	if err != nil {
		return nil, err
	}
	if reason, ok := jsrt.Field(r, "deny"); ok {
		if s, isStr := reason.(string); isStr {
			return nil, &Refusal{Reason: fmt.Sprintf("%s: $.%s: %s", c.Mod.Name, event, s)}
		}
	}
	v, _ := jsrt.Field(r, "value")
	if v == nil {
		if _, has := jsrt.Field(r, "value"); !has {
			v = jsrt.Undefined{}
		}
	}
	return v, nil
}

// streamCall is a StreamMethod: an async iterable over the stream.
func (m *Mod) streamCall(label string, args []Value, meth Method) goja.Value {
	vm := m.vm
	c := m.newCall(args, m.cur)
	if len(args) > 0 {
		c.Input = args[0]
	}
	var st Stream
	var openErr error
	opened := false
	obj := vm.NewObject()
	_ = obj.Set("next", func(goja.FunctionCall) goja.Value {
		p, resolve, reject := vm.NewPromise()
		go func() {
			if !opened {
				opened = true
				if meth.Stream == nil {
					openErr = fmt.Errorf("$.%s does not stream", label)
				} else {
					st, openErr = meth.Stream(c)
				}
			}
			var v Value
			var done bool
			err := openErr
			if err == nil {
				v, done, err = st.Next(c.Ctx)
			}
			m.post(func() {
				if err != nil {
					m.loop.Settle(reject, m.newError(m.callErrorText(label, err)))
					return
				}
				res := vm.NewObject()
				_ = res.Set("value", m.value(v))
				_ = res.Set("done", done)
				m.loop.Settle(resolve, res)
			})
		}()
		return vm.ToValue(p)
	})
	_ = obj.Set("return", func(call goja.FunctionCall) goja.Value {
		if st != nil {
			st.Close()
		}
		p, resolve, _ := vm.NewPromise()
		res := vm.NewObject()
		_ = res.Set("value", call.Argument(0))
		_ = res.Set("done", true)
		m.loop.Settle(resolve, res)
		return vm.ToValue(p)
	})
	mk, _ := goja.AssertFunction(vm.Get("__sxhAsyncIterable"))
	v, _ := mk(goja.Undefined(), obj)
	return v
}

// uses is plugin.register's e.uses for the mod: what its scan read.
func (m *Mod) uses() *jsrt.Object {
	o := jsrt.NewObject()
	r := m.report
	if r == nil {
		return o
	}
	strs := func(list []string) []any {
		out := make([]any, 0, len(list))
		for _, s := range list {
			out = append(out, s)
		}
		return out
	}
	refs := func(list []modjs.StateAddr) []any {
		out := make([]any, 0, len(list))
		for _, a := range list {
			out = append(out, jsrt.NewObject("plugin", a.Plugin, "key", a.Key))
		}
		return out
	}
	var events []string
	seen := map[string]bool{}
	for _, hk := range r.Hooks {
		if !seen[hk.Pattern] {
			seen[hk.Pattern] = true
			events = append(events, hk.Pattern)
		}
	}
	o.Set("events", strs(events))
	o.Set("calls", strs(r.Calls))
	o.Set("env", jsrt.NewObject("reads", strs(r.EnvReads), "writes", strs(r.EnvWrites)))
	o.Set("state", jsrt.NewObject("reads", refs(r.StateReads), "writes", refs(r.StateWrites)))
	o.Set("hosts", jsrt.NewObject("named", strs(r.Hosts), "unread", []any{}))
	o.Set("registers", jsrt.NewObject("command", strs(r.Commands), "tool", strs(r.Tools), "agent", strs(r.Agents), "unread", []any{}))
	return o
}
