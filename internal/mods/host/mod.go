package host

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dop251/goja"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/modjs"
)

//go:embed mod.js
var modJS string

var errNoFunc = errors.New("the function is no longer held (its mod reloaded or unloaded)")

// ModState is a mod's load state.
type ModState string

// Load states.
const (
	StateLoaded   ModState = "loaded"
	StateFailed   ModState = "failed"
	StateUnloaded ModState = "unloaded"
)

// Mod is one loaded hooks module: its goja runtime on its own goroutine
// and event loop, its `$`, and its hooks.
type Mod struct {
	host *Host
	spec ModSpec
	info ModInfo
	seq  int // load order, for the order within a tier

	ctx    context.Context
	cancel context.CancelFunc
	loop   *jsrt.Loop
	vm     *goja.Runtime
	dollar *goja.Object
	bundle *modjs.Bundle
	// wasm is the mod's WebAssembly environment, made on first use.
	wasm *wasmEnv

	// The fields below are touched on the loop goroutine only.
	cur      *frame
	funcs    map[int64]goja.Value
	report   *modjs.Report      // what the scan read (plugin.register's uses)
	runs     map[int64]*hookRun // live hook runs by id (loop goroutine)
	runSeq   int64
	mkNext   goja.Callable
	funcSeq  int64
	foreign  map[*goja.Object]any // *FuncRef or Native
	natives  map[Native]*goja.Object
	register goja.Callable
	// orderTail closes when the mod's last InOrder call settles.
	orderTail chan struct{}

	// mu guards hooks and the flags read off the loop.
	mu          sync.Mutex
	hooks       []*hook
	registering bool
	startDepth  int32 // a session.start hook of this mod is running
	crashed     atomic.Bool
	outOfMemory atomic.Bool // the memory guard interrupted a job
	done        chan struct{}
}

// hook is one `on` registration.
type hook struct {
	mod      *Mod
	pattern  Pattern
	matcher  *Matcher
	fn       goja.Value
	catch    goja.Value
	index    int
	site     string
	hasCatch bool
}

type hookRef = hook

// frame is one hook invocation: the async context `$` calls belong to.
type frame struct {
	run      *hookRun
	budget   *jsrt.Budget
	callCap  *jsrt.Budget
	inflight int
}

func (f *frame) pause() {
	if f == nil {
		return
	}
	f.inflight++
	if f.inflight == 1 {
		f.budget.Pause()
	}
}

func (f *frame) resume() {
	if f == nil || f.inflight == 0 {
		return
	}
	f.inflight--
	if f.inflight == 0 {
		f.budget.Resume()
	}
}

type tracker struct{ m *Mod }

func (t tracker) Grab() any { return t.m.cur }
func (t tracker) Resumed(o any) {
	f, _ := o.(*frame)
	t.m.cur = f
}
func (t tracker) Exited() { t.m.cur = nil }

// Info describes the mod.
func (m *Mod) Info() ModInfo { return m.info }

// post queues f on the mod's loop.
func (m *Mod) post(f func()) bool {
	if m.loop == nil {
		return false
	}
	select {
	case <-m.ctx.Done():
		return false
	default:
	}
	return m.loop.Post(m.guardJob(f))
}

// do runs f on the loop and waits for it.
func (m *Mod) do(f func()) bool {
	done := make(chan struct{})
	if !m.post(func() { defer close(done); f() }) {
		return false
	}
	select {
	case <-done:
		return true
	case <-m.ctx.Done():
		return false
	}
}

// start makes the runtime and runs its loop.
func (m *Mod) start() error {
	m.ctx, m.cancel = context.WithCancel(m.host.ctx)
	m.done = make(chan struct{})
	vm := goja.New()
	m.vm = vm
	m.funcs = map[int64]goja.Value{}
	vm.SetMaxCallStackSize(10000)
	vm.SetAsyncContextTracker(tracker{m})
	vm.SetFieldNameMapper(goja.UncapFieldNameMapper())
	m.loop = jsrt.NewLoop(m.ctx, vm, 1024)
	name := m.info.Name
	if err := jsrt.Install(vm, jsrt.GlobalOptions{Console: true, NoCodeGen: true, Log: func(level, text string) {
		m.host.debug(fmt.Sprintf("[%s] console.%s: %s", name, level, text))
	}}); err != nil {
		return err
	}
	v, err := jsrt.RunCached(vm, "mod.js", modJS)
	if err != nil {
		return err
	}
	fn, _ := goja.AssertFunction(v)
	if _, err := fn(goja.Undefined(), m.hostObject()); err != nil {
		return err
	}
	m.installWasm() // the WebAssembly global, for a module that compiles
	for _, p := range registeredPreludes() {
		v, err := jsrt.RunCached(vm, "prelude:"+p.Name, p.Source)
		if err != nil {
			return fmt.Errorf("prelude %s: %w", p.Name, err)
		}
		if f, ok := goja.AssertFunction(v); ok {
			if _, err := f(goja.Undefined(), m.hostObject()); err != nil {
				return fmt.Errorf("prelude %s: %w", p.Name, err)
			}
		}
	}
	go func() {
		defer close(m.done)
		m.loop.Run(m.host.watchdog, m.jobFailed)
	}()
	return nil
}

// jobFailed hears a loop job's uncaught error: the watchdog's interrupt
// of a job that never yielded unloads the mod.
func (m *Mod) jobFailed(err error) {
	if jsrt.IsInterrupt(err) {
		if m.crashed.CompareAndSwap(false, true) {
			m.host.crashed(m)
		}
		return
	}
	m.host.debug(fmt.Sprintf("[%s] hooks worker: a job failed: %v", m.info.Name, err))
}

// stop ends the runtime.
func (m *Mod) stop() {
	if m.cancel != nil {
		m.cancel()
	}
	if m.loop != nil {
		m.loop.Interrupt(errUnloaded)
	}
}

var errUnloaded = errors.New("unloaded")

// hostObject is the `host` argument of preludes.
func (m *Mod) hostObject() *goja.Object {
	o := m.vm.NewObject()
	_ = o.Set("call", func(call goja.FunctionCall) goja.Value {
		name := call.Argument(0).String()
		e, err := m.export(call.Argument(1))
		if err != nil {
			jsrt.Throw(m.vm, "TypeError", fmt.Sprintf("%s: %v", name, err))
		}
		return m.opCall(name, name, e, nil, Method{Name: name, Event: name})
	})
	_ = o.Set("plugin", m.info.Name)
	return o
}

// export converts a value to plain data, keeping functions as handles.
func (m *Mod) export(v goja.Value) (Value, error) {
	return jsrt.ExportWith(m.vm, v, func(fn *goja.Object) any {
		if n, ok := m.foreign[fn].(Native); ok {
			return n
		}
		return m.holdFunc(fn)
	})
}

func (m *Mod) holdFunc(fn goja.Value) *FuncRef {
	if o, ok := fn.(*goja.Object); ok && m.foreign != nil {
		if f, held := m.foreign[o].(*FuncRef); held {
			return f
		}
	}
	m.funcSeq++
	m.funcs[m.funcSeq] = fn
	return &FuncRef{ID: m.funcSeq, mod: m}
}

// value imports plain data into the mod, frozen.
func (m *Mod) value(v Value) goja.Value {
	if f, ok := v.(*FuncRef); ok && f.mod == m {
		if fn, ok := m.funcs[f.ID]; ok {
			return fn
		}
	}
	return jsrt.ImportWith(m.vm, v, true, m.importForeign)
}

// importForeign stands in for another mod's function (a handler in a
// tree next(e) answered): a function here that runs it in its own mod,
// exported again as the same handle, so the drawing keeps its owner.
func (m *Mod) importForeign(v any) (goja.Value, bool) {
	if n, ok := v.(Native); ok {
		return m.importNative(n)
	}
	f, ok := v.(*FuncRef)
	if !ok || f.mod == nil {
		return nil, false
	}
	if f.mod == m {
		// One of this mod's own functions, back from another mod.
		if fn, held := m.funcs[f.ID]; held {
			return fn, true
		}
	}
	fn := m.vm.ToValue(func(call goja.FunctionCall) goja.Value {
		args := make([]Value, len(call.Arguments))
		for i, a := range call.Arguments {
			args[i], _ = m.export(a)
		}
		p, resolve, reject := m.vm.NewPromise()
		go func() {
			r, err := f.Invoke(m.ctx, args...)
			m.post(func() {
				if err != nil {
					m.loop.Settle(reject, m.newError(err.Error()))
					return
				}
				m.loop.Settle(resolve, m.value(r))
			})
		}()
		return m.vm.ToValue(p)
	}).(*goja.Object)
	m.keepForeign(fn, f)
	return fn, true
}

// keepForeign records what a stand-in exports as (bounded: past 4096
// the records start over, natives included).
func (m *Mod) keepForeign(o *goja.Object, x any) {
	if m.foreign == nil || len(m.foreign) > 4096 {
		m.foreign = map[*goja.Object]any{}
		m.natives = map[Native]*goja.Object{}
	}
	m.foreign[o] = x
}

// importNative builds a Native in this mod, once per Native.
func (m *Mod) importNative(n Native) (goja.Value, bool) {
	if o, ok := m.natives[n]; ok {
		return o, true
	}
	src := n.NativeJS()
	mk, err := jsrt.RunCached(m.vm, "native:"+src, src)
	if err != nil {
		return nil, false
	}
	f, ok := goja.AssertFunction(mk)
	if !ok {
		return nil, false
	}
	bridge := m.vm.ToValue(func(call goja.FunctionCall) goja.Value {
		before := m.funcSeq
		args := make([]Value, len(call.Arguments))
		for i, a := range call.Arguments {
			args[i], _ = m.export(a)
		}
		// The functions held for the arguments are let go once the
		// answer is back in this mod (it holds them again by value).
		release := func() {
			for id := before + 1; id <= m.funcSeq; id++ {
				delete(m.funcs, id)
			}
		}
		ctx, cancel := context.WithTimeout(m.ctx, NativeTimeout)
		r, err := n.NativeCall(ctx, args)
		cancel()
		if err != nil {
			release()
			jsrt.Throw(m.vm, "Error", err.Error())
		}
		v := m.value(r)
		release()
		return v
	})
	v, err := f(goja.Undefined(), bridge)
	if err != nil {
		return nil, false
	}
	o, ok := v.(*goja.Object)
	if !ok {
		return v, true
	}
	m.keepForeign(o, n)
	if m.natives == nil {
		m.natives = map[Native]*goja.Object{}
	}
	m.natives[n] = o
	return o, true
}

func (m *Mod) invokeRef(ctx context.Context, id int64, args []Value) (Value, error) {
	type out struct {
		v   Value
		err error
	}
	ch := make(chan out, 1)
	ok := m.post(func() {
		fn, held := m.funcs[id]
		f, isFn := goja.AssertFunction(fn)
		if !held || !isFn {
			ch <- out{err: errNoFunc}
			return
		}
		jsArgs := make([]goja.Value, len(args))
		for i, a := range args {
			jsArgs[i] = m.value(a)
		}
		saved := m.cur
		m.cur = nil
		r, err := f(goja.Undefined(), jsArgs...)
		m.cur = saved
		if err != nil {
			ch <- out{err: m.jsErr(err)}
			return
		}
		m.observe(r, func(v goja.Value) {
			x, err := m.export(v)
			ch <- out{v: x, err: err}
		}, func(reason goja.Value) {
			ch <- out{err: &JSError{Text: jsrt.ErrorText(reason), Line: jsrt.ErrorLine(reason)}}
		})
	})
	if !ok {
		return nil, errNoFunc
	}
	select {
	case o := <-ch:
		return o.v, o.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-m.ctx.Done():
		return nil, errNoFunc
	}
}

func (m *Mod) releaseRef(id int64) {
	m.post(func() { delete(m.funcs, id) })
}

// JSError is a value a mod threw, as text.
type JSError struct {
	Text string // ErrorText: "Name: message" and stack lines
	Line string // the first line
}

func (e *JSError) Error() string { return e.Line }

func (m *Mod) jsErr(err error) error {
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return &JSError{Text: jsrt.ErrorText(ex.Value()), Line: jsrt.ErrorLine(ex.Value())}
	}
	return err
}

// observe calls ok or fail when v (a value or a thenable) settles; on
// the loop goroutine.
func (m *Mod) observe(v goja.Value, ok func(goja.Value), fail func(goja.Value)) {
	if p, isP := v.Export().(*goja.Promise); isP {
		switch p.State() {
		case goja.PromiseStateFulfilled:
			ok(p.Result())
			return
		case goja.PromiseStateRejected:
			fail(p.Result())
			return
		}
	} else if o, isObj := v.(*goja.Object); !isObj || o.Get("then") == nil || goja.IsUndefined(o.Get("then")) {
		ok(v)
		return
	}
	then, _ := goja.AssertFunction(m.vm.Get("__sxhThen"))
	_, err := then(goja.Undefined(), v, m.vm.ToValue(func(x goja.Value) { ok(x) }), m.vm.ToValue(func(x goja.Value) { fail(x) }))
	if err != nil {
		fail(jsrt.ErrValue(m.vm, err))
	}
}

// newError makes an Error in the mod.
func (m *Mod) newError(msg string) goja.Value { return jsrt.NewError(m.vm, "Error", msg) }

// rejected is a promise rejected with an Error.
func (m *Mod) rejected(msg string) goja.Value {
	p, _, reject := m.vm.NewPromise()
	m.loop.Settle(reject, m.newError(msg))
	return m.vm.ToValue(p)
}

// evaluate runs the bundle and finds `register`.
func (m *Mod) evaluate() error {
	type out struct{ err error }
	ch := make(chan out, 1)
	ok := m.post(func() {
		v, err := m.vm.RunScript(m.bundle.Entry, m.bundle.Code)
		if err != nil {
			ch <- out{err: m.loadErr(err)}
			return
		}
		m.observe(v, func(exp goja.Value) {
			o, isObj := exp.(*goja.Object)
			if !isObj {
				ch <- out{err: errors.New("exports no register(on, options) function")}
				return
			}
			reg := o.Get("register")
			if reg == nil || goja.IsUndefined(reg) {
				reg = o.Get("default")
			}
			f, isFn := goja.AssertFunction(reg)
			if !isFn {
				ch <- out{err: errors.New("exports no register(on, options) function")}
				return
			}
			m.register = f
			ch <- out{}
		}, func(reason goja.Value) {
			ch <- out{err: errors.New(jsrt.ErrorLine(reason))}
		})
	})
	if !ok {
		return errors.New("the hooks worker ended")
	}
	select {
	case o := <-ch:
		return o.err
	case <-m.ctx.Done():
		return errors.New("the hooks worker ended")
	}
}

func (m *Mod) loadErr(err error) error {
	var ce *goja.CompilerSyntaxError
	if errors.As(err, &ce) {
		return fmt.Errorf("%s does not parse: %s", m.bundle.Entry, ce.Message)
	}
	if jsrt.IsInterrupt(err) {
		return errors.New("the engine ran out of time loading the file")
	}
	var so *goja.StackOverflowError
	if errors.As(err, &so) {
		return fmt.Errorf("the engine ran out of stack loading the file (code nested too deep): %v", err)
	}
	return m.jsErr(err)
}

// errRegisterThrew marks a register() that threw.
type errRegisterThrew struct{ text string }

func (e *errRegisterThrew) Error() string { return "register threw: " + e.text }

// runRegister calls register(on, options) and awaits its promise.
func (m *Mod) runRegister(options Value) error {
	ch := make(chan error, 1)
	ok := m.post(func() {
		m.mu.Lock()
		m.registering = true
		m.mu.Unlock()
		onFn := m.vm.ToValue(m.on)
		r, err := m.register(goja.Undefined(), onFn, m.value(options))
		if err != nil {
			m.endRegistering()
			ch <- &errRegisterThrew{text: m.jsErr(err).Error()}
			return
		}
		m.observe(r, func(goja.Value) {
			m.endRegistering()
			ch <- nil
		}, func(reason goja.Value) {
			m.endRegistering()
			ch <- &errRegisterThrew{text: jsrt.ErrorLine(reason)}
		})
	})
	if !ok {
		return errors.New("the hooks worker ended")
	}
	select {
	case err := <-ch:
		return err
	case <-m.ctx.Done():
		return errors.New("the hooks worker ended")
	}
}

func (m *Mod) endRegistering() {
	m.mu.Lock()
	m.registering = false
	m.mu.Unlock()
}

func (m *Mod) canRegister() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.registering || atomic.LoadInt32(&m.startDepth) > 0
}

// on is the `on` function a module's register receives.
func (m *Mod) on(call goja.FunctionCall) goja.Value {
	vm := m.vm
	if !m.canRegister() {
		jsrt.Throw(vm, "Error", "on() is for register() and a running session.start hook")
	}
	args := call.Arguments
	var pv, mv, hv goja.Value
	switch len(args) {
	case 2:
		pv, hv = args[0], args[1]
	case 3:
		pv, mv, hv = args[0], args[1], args[2]
	case 1:
		jsrt.Throw(vm, "TypeError", fmt.Sprintf("on(%q) takes (event, hook); got no hook", args[0].String()))
	default:
		jsrt.Throw(vm, "TypeError", fmt.Sprintf("on() takes (event, hook) or (event, matcher, hook); got %d arguments", len(args)))
	}
	if _, isStr := pv.Export().(string); !isStr {
		jsrt.Throw(vm, "TypeError", "the event name passed to on() is not a string literal")
	}
	raw := pv.String()
	pat, err := ParsePattern(raw, m.host.nounEvents())
	if err != nil {
		jsrt.Throw(vm, "TypeError", err.Error())
	}
	if _, isFn := goja.AssertFunction(hv); !isFn {
		jsrt.Throw(vm, "TypeError", fmt.Sprintf("on(%q): the hook is not a function literal or the name of one", raw))
	}
	var matcher *Matcher
	if mv != nil && !goja.IsUndefined(mv) && !goja.IsNull(mv) {
		if pat.Name == "engine.create" {
			jsrt.Throw(vm, "TypeError", `on("engine.create") takes no matcher`)
		}
		x, err := jsrt.Export(vm, mv)
		if err != nil {
			jsrt.Throw(vm, "TypeError", fmt.Sprintf("on(%q): the matcher %v", raw, err))
		}
		matcher, err = CompileMatcher(x)
		if err != nil {
			jsrt.Throw(vm, "TypeError", fmt.Sprintf("on(%q): %v", raw, err))
		}
	}
	site := callSite(vm)
	m.mu.Lock()
	if matcher == nil {
		for _, h := range m.hooks {
			if h.pattern.Raw == raw && h.matcher == nil {
				m.mu.Unlock()
				jsrt.Throw(vm, "Error", fmt.Sprintf("on(%q) is registered twice without a matcher; the first is at %s. If that isn't what you want, change the hook", raw, h.site))
			}
		}
	}
	h := &hook{mod: m, pattern: pat, matcher: matcher, fn: hv, index: len(m.hooks), site: site}
	m.hooks = append(m.hooks, h)
	m.mu.Unlock()
	m.host.hooksChanged()
	reg := vm.NewObject()
	_ = reg.Set("catch", func(c goja.FunctionCall) goja.Value {
		if pat.Name == "engine.create" {
			jsrt.Throw(vm, "TypeError", "an engine.create hook takes no .catch")
		}
		if len(c.Arguments) != 1 {
			jsrt.Throw(vm, "TypeError", fmt.Sprintf(".catch() takes (handler); got %d arguments", len(c.Arguments)))
		}
		if _, isFn := goja.AssertFunction(c.Arguments[0]); !isFn {
			jsrt.Throw(vm, "TypeError", "the .catch handler is not a function literal or the name of one")
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if h.hasCatch {
			jsrt.Throw(vm, "TypeError", ".catch(...) is followed by another member; a registration takes one .catch")
		}
		h.catch, h.hasCatch = c.Arguments[0], true
		return goja.Undefined()
	})
	jsrt.Freeze(vm, reg)
	return reg
}

// callSite is "file:line:column" of the JavaScript caller.
func callSite(vm *goja.Runtime) string {
	frames := vm.CaptureCallStack(3, nil)
	for _, f := range frames {
		p := f.Position()
		if p.Filename == "" || strings.HasPrefix(p.Filename, "<") {
			continue
		}
		return fmt.Sprintf("%s:%d:%d", p.Filename, p.Line, p.Column)
	}
	return "an earlier call"
}

// hookList is a snapshot of the mod's hooks.
func (m *Mod) hookList() []*hook {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*hook(nil), m.hooks...)
}

// EventsHooked lists the patterns the mod hooks, in registration order,
// each once ("session.start,tool.call").
func (m *Mod) EventsHooked() []string {
	var out []string
	seen := map[string]bool{}
	for _, h := range m.hookList() {
		if !seen[h.pattern.Raw] {
			seen[h.pattern.Raw] = true
			out = append(out, h.pattern.Raw)
		}
	}
	return out
}

// wait gives a short time for in-flight work when a mod is replaced.
func (m *Mod) wait(d time.Duration) {
	if m.done == nil {
		return
	}
	select {
	case <-m.done:
	case <-time.After(d):
	}
}
