package host

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dop251/goja"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// dispatch is one event's run through the chain.
type dispatch struct {
	h      *Host
	spec   EventSpec
	ev     Event
	links  []*hook
	origin Origin
}

// failure is why a hook failed.
type failure struct {
	kind    string // "throw" or "timeout"
	reason  string // the skipped line's reason: "threw Error: boom"
	message string // next.error.message
}

// outcome is a hook's (or a .catch handler's) end.
type outcome struct {
	v    Value
	fail *failure
}

// hookRun is the state of one hook invocation shared by the loop and the
// dispatching goroutine.
type hookRun struct {
	d    *dispatch
	i    int
	hk   *hook
	e    Value
	ctx  context.Context
	done chan outcome

	mu        sync.Mutex
	called    bool
	settled   bool
	lastV     Value
	lastErr   error
	pending   int
	cancels   []context.CancelFunc
	finished  atomic.Bool
	isCatch   bool
	failInfo  *failure
	budgetDur time.Duration
	frame     *frame
	signal    *goja.Object // the AbortController
}

func (h *Host) newDispatch(ev Event) *dispatch {
	spec, _ := Spec(ev.Name)
	if spec.Name == "" {
		spec.Name = ev.Name
	}
	origin := ev.Origin
	if origin.Plugin == "" {
		origin = EngineOrigin
	}
	d := &dispatch{h: h, spec: spec, ev: ev, origin: origin}
	for _, hk := range h.chain(ev.Name) {
		if hk == ev.exclude {
			continue
		}
		// A person's hooks do not hear an organization mod's calls.
		if origin.Tier.Organization() && hk.mod.info.Tier == TierUser && origin.Plugin != "engine" {
			continue
		}
		d.links = append(d.links, hk)
	}
	return d
}

// Dispatch implements Dispatcher.
func (h *Host) Dispatch(ctx context.Context, ev Event) (Value, error) {
	d := h.newDispatch(ev)
	if d.spec.WallClock > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.spec.WallClock)
		defer cancel()
	}
	e := jsrt.Clone(normalize(ev.Input))
	if e == nil {
		e = jsrt.NewObject()
	}
	return d.from(ctx, 0, e)
}

// Hooked implements Dispatcher.
func (h *Host) Hooked(event string) bool { return len(h.chain(event)) > 0 }

// normalize brings an input to the exported form.
func normalize(v Value) Value {
	switch v.(type) {
	case nil, bool, float64, string, []any, *jsrt.Object, jsrt.Undefined:
		return v
	}
	b, err := jsrt.ToJSON(v)
	if err != nil || b == nil {
		return v
	}
	x, err := jsrt.FromJSON(b)
	if err != nil {
		return v
	}
	return x
}

// selects reports whether link i hears e.
func (d *dispatch) selects(hk *hook, e Value) bool {
	if hk.matcher != nil && !hk.matcher.Match(e) {
		return false
	}
	if d.spec.DefaultPlugin && !hk.matcher.Has("plugin") && !(hk.pattern.IsGlob() && hk.matcher == nil) {
		if p, ok := jsrt.Field(e, "plugin"); ok {
			if s, ok := p.(string); ok && s != hk.mod.info.Name {
				return false
			}
		}
	}
	return true
}

// from runs the chain from link i with e.
func (d *dispatch) from(ctx context.Context, i int, e Value) (Value, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for ; i < len(d.links); i++ {
		if d.selects(d.links[i], e) {
			return d.callHook(ctx, i, e)
		}
	}
	return d.core(ctx, e)
}

// ErrNoImplementation is core's answer to an op event with none.
type ErrNoImplementation struct{ Event string }

func (e *ErrNoImplementation) Error() string { return "no implementation for " + e.Event }

func (d *dispatch) core(ctx context.Context, e Value) (Value, error) {
	if d.ev.Core != nil {
		v, err := d.ev.Core(ctx, e)
		return normalize(v), err
	}
	if d.spec.Default != nil {
		return normalize(d.spec.Default(e)), nil
	}
	if d.spec.Kind == OpEvent || d.spec.Kind == NounEvent {
		return nil, &ErrNoImplementation{Event: d.ev.Name}
	}
	// An engine event nobody implements answers e (observe-only events).
	return e, nil
}

// budgetOf is a hook's own-time budget at this event.
func (d *dispatch) budgetOf(hk *hook) time.Duration {
	b := d.spec.Budget
	if b == 0 {
		b = DefaultBudget
	}
	if b < 0 {
		return 0
	}
	if v := d.h.budgetOverride; v > 0 && b == DefaultBudget {
		return v
	}
	return b
}

func (d *dispatch) callHook(ctx context.Context, i int, e Value) (Value, error) {
	hk := d.links[i]
	m := hk.mod
	if d.ev.Name == "session.start" {
		atomic.AddInt32(&m.startDepth, 1)
		defer atomic.AddInt32(&m.startDepth, -1)
	}
	o := d.invoke(ctx, i, e, hk.fn, false, nil, d.budgetOf(hk))
	run := o.run
	if o.fail == nil {
		return o.v, nil
	}
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, ctx.Err()
	}
	d.h.hookFailed(m, d.ev.Name, o.fail)
	if hk.hasCatch {
		grace := CatchGrace
		if d.h.graceOverride > 0 {
			grace = d.h.graceOverride
		}
		c := d.invoke(ctx, i, e, hk.catch, true, run, grace)
		if c.fail == nil {
			return c.v, nil
		}
		d.h.hookFailed(m, d.ev.Name+" .catch", c.fail)
	}
	run.mu.Lock()
	called, settled, lastV, lastErr := run.called, run.settled, run.lastV, run.lastErr
	run.mu.Unlock()
	if called && settled {
		return lastV, lastErr
	}
	return d.from(ctx, i+1, e)
}

type invoked struct {
	outcome
	run *hookRun
}

// invoke runs one hook (or a .catch handler, with prev the failed run)
// and waits for it under its budget.
func (d *dispatch) invoke(ctx context.Context, i int, e Value, fn goja.Value, isCatch bool, prev *hookRun, budget time.Duration) invoked {
	hk := d.links[i]
	m := hk.mod
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	run := &hookRun{d: d, i: i, hk: hk, e: e, ctx: runCtx, done: make(chan outcome, 2), isCatch: isCatch, budgetDur: budget}
	if prev != nil {
		run.failInfo = prev.failInfo
		prev.mu.Lock()
		run.called, run.settled, run.lastV, run.lastErr = prev.called, prev.settled, prev.lastV, prev.lastErr
		prev.mu.Unlock()
	}
	expired := make(chan struct{})
	var once sync.Once
	b := jsrt.NewBudget(budget, func() { once.Do(func() { close(expired) }) })
	defer b.Stop()
	var capExpired chan struct{}
	var capB *jsrt.Budget
	if d.spec.CallCap > 0 {
		capExpired = make(chan struct{})
		var capOnce sync.Once
		capB = jsrt.NewBudget(d.spec.CallCap, func() { capOnce.Do(func() { close(capExpired) }) })
		capB.Pause()
		defer capB.Stop()
	}
	run.frame = &frame{run: run, budget: b, callCap: capB}
	if !m.post(func() { m.startRun(run, fn) }) {
		return invoked{outcome{fail: &failure{kind: "throw", reason: "threw Error: the hooks worker ended", message: "the hooks worker ended"}}, run}
	}
	var o outcome
	select {
	case o = <-run.done:
	case <-expired:
		msg := ""
		run.mu.Lock()
		if run.lastErr != nil {
			msg = run.lastErr.Error()
		}
		run.mu.Unlock()
		o = outcome{fail: &failure{kind: "timeout", reason: fmt.Sprintf("ran past its %s budget", fmtDur(budget)), message: msg}}
	case <-capExpired:
		o = outcome{fail: &failure{kind: "timeout", reason: fmt.Sprintf("its $ calls held it past %s", fmtDur(d.spec.CallCap))}}
	case <-ctx.Done():
		o = outcome{fail: &failure{kind: "throw", reason: "abandoned", message: ctx.Err().Error()}}
	case <-m.ctx.Done():
		o = outcome{fail: &failure{kind: "throw", reason: "threw Error: the hooks worker ended", message: "the hooks worker ended"}}
	}
	run.finished.Store(true)
	run.failInfo = o.fail
	// A hook that settles with next pending aborts what runs beneath;
	// its signal aborts too.
	run.mu.Lock()
	for _, c := range run.cancels {
		c()
	}
	run.mu.Unlock()
	run.mu.Lock()
	sig := run.signal
	run.mu.Unlock()
	if sig != nil {
		m.post(func() {
			if f, ok := goja.AssertFunction(sig.Get("abort")); ok {
				_, _ = f(sig)
			}
		})
	}
	if o.fail == nil {
		if err := d.validate(o.v); err != nil {
			o = outcome{fail: &failure{kind: "throw", reason: "returned the wrong shape (" + err.Error() + ")", message: err.Error()}}
		}
	}
	return invoked{o, run}
}

func fmtDur(d time.Duration) string {
	if d%time.Second == 0 {
		return fmt.Sprintf("%ds", int(d/time.Second))
	}
	return fmt.Sprintf("%dms", d.Milliseconds())
}

// validate checks a hook's result.
func (d *dispatch) validate(v Value) error {
	if _, u := v.(jsrt.Undefined); u {
		return errors.New("undefined; a hook returns its result or next(e)")
	}
	if d.spec.Validate != nil {
		return d.spec.Validate(v)
	}
	if d.spec.Name == "engine.create" {
		return nil
	}
	switch v.(type) {
	case *jsrt.Object, []any:
		return nil
	case nil:
		if d.spec.Name == "vcs.detect" {
			return nil
		}
	}
	return fmt.Errorf("%s; %s answers an object", describe(v), d.spec.Name)
}

func describe(v Value) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return "a string"
	case float64:
		return "a number"
	case bool:
		return fmt.Sprintf("%v", x)
	}
	return fmt.Sprintf("%T", v)
}

// startRun calls the hook on the mod's loop.
func (m *Mod) startRun(run *hookRun, fn goja.Value) {
	vm := m.vm
	f, ok := goja.AssertFunction(fn)
	if !ok {
		run.done <- outcome{fail: &failure{kind: "throw", reason: "threw TypeError: the hook is not a function"}}
		return
	}
	eJS := m.value(run.e)
	next := m.makeNext(run)
	dollar := m.dollar
	if run.d.spec.Name == "engine.create" {
		dollar = vm.NewObject()
		jsrt.Freeze(vm, dollar)
	}
	saved := m.cur
	m.cur = run.frame
	r, err := f(goja.Undefined(), dollar, eJS, next)
	m.cur = saved
	if err != nil {
		if jsrt.IsInterrupt(err) {
			panic(err)
		}
		run.done <- outcome{fail: throwFailure(m.jsErr(err))}
		return
	}
	if run.d.spec.Streaming {
		m.streamRun(run, r)
		return
	}
	m.observe(r, func(v goja.Value) {
		x, err := m.export(v)
		if err != nil {
			run.done <- outcome{fail: &failure{kind: "throw", reason: "returned the wrong shape (" + err.Error() + ")", message: err.Error()}}
			return
		}
		run.done <- outcome{v: x}
	}, func(reason goja.Value) {
		run.done <- outcome{fail: throwFailure(&JSError{Text: jsrt.ErrorText(reason), Line: jsrt.ErrorLine(reason)})}
	})
}

func throwFailure(err error) *failure {
	line := err.Error()
	return &failure{kind: "throw", reason: "threw " + line, message: line}
}

// makeNext builds the frozen `next` a hook receives.
func (m *Mod) makeNext(run *hookRun) goja.Value {
	vm := m.vm
	d := run.d
	nextFn := vm.ToValue(func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) == 0 || goja.IsUndefined(call.Argument(0)) {
			return m.rejected(fmt.Sprintf("%s: next() was called with no event in its %s hook; pass e (or a changed copy)", m.info.Name, d.spec.Name))
		}
		return m.callNext(run, call.Argument(0), -1)
	}).ToObject(vm)
	if d.spec.Streaming {
		nextFn = vm.ToValue(func(call goja.FunctionCall) goja.Value {
			if len(call.Arguments) == 0 || goja.IsUndefined(call.Argument(0)) {
				jsrt.Throw(vm, "TypeError", fmt.Sprintf("%s: next() was called with no event in its %s hook", m.info.Name, d.spec.Name))
			}
			return m.streamNext(run, call.Argument(0), -1)
		}).ToObject(vm)
	}
	_ = nextFn.Set("to", func(call goja.FunctionCall) goja.Value {
		tierName := call.Argument(1).String()
		target, ok := ParseTier(tierName)
		own := run.hk.mod.info.Tier
		if !ok || target == TierPrepend || target < own || (own == TierUser && target != TierUser) {
			jsrt.Throw(vm, "TypeError", fmt.Sprintf("next.to(e, %q): a %s hook cannot continue at that tier", tierName, own))
		}
		j := run.i + 1
		for j < len(d.links) && d.links[j].mod.info.Tier < target {
			j++
		}
		if d.spec.Streaming {
			return m.streamNext(run, call.Argument(0), j)
		}
		return m.callNext(run, call.Argument(0), j)
	})
	_ = nextFn.Set("is", func(pattern string, _ goja.Value) bool {
		p, err := ParsePattern(pattern, m.host.nounEvents())
		if err != nil {
			jsrt.Throw(vm, "TypeError", err.Error())
		}
		return p.Selects(d.spec.Name)
	})
	_ = nextFn.Set("event", d.spec.Name)
	_ = nextFn.Set("origin", jsrt.Import(vm, d.origin.Value(), true))
	ctrl, err := vm.New(vm.Get("AbortController"))
	if err == nil {
		run.mu.Lock()
		run.signal = ctrl
		run.mu.Unlock()
		_ = nextFn.Set("signal", ctrl.Get("signal"))
	}
	_ = nextFn.Set("trace", jsrt.Import(vm, []any{}, true))
	_ = nextFn.DefineAccessorProperty("budget", vm.ToValue(func() goja.Value {
		ms := run.budgetDur.Milliseconds()
		o := vm.NewObject()
		_ = o.Set("ms", ms)
		if ms == 0 {
			_ = o.Set("remainingMs", vm.ToValue(math.Inf(1)))
		} else {
			_ = o.Set("remainingMs", run.frame.budget.Remaining().Milliseconds())
		}
		jsrt.Freeze(vm, o)
		return o
	}), nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
	_ = nextFn.DefineAccessorProperty("called", vm.ToValue(func() bool {
		run.mu.Lock()
		defer run.mu.Unlock()
		return run.called
	}), nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
	if run.isCatch && run.failInfo != nil {
		eo := jsrt.NewObject("kind", run.failInfo.kind)
		if run.failInfo.message != "" {
			eo.Set("message", run.failInfo.message)
		}
		eo.Set("budget", float64(run.budgetDur.Milliseconds()))
		_ = nextFn.Set("error", jsrt.Import(vm, eo, true))
	}
	jsrt.Freeze(vm, nextFn)
	return nextFn
}

// callNext runs the chain beneath (from link j, or the next link when j
// is negative) with the hook's e2 and returns its promise.
func (m *Mod) callNext(run *hookRun, arg goja.Value, j int) goja.Value {
	vm := m.vm
	d := run.d
	e2, err := m.export(arg)
	if err != nil {
		return m.rejected(fmt.Sprintf("%s: next(e): e %v", m.info.Name, err))
	}
	e2 = applyPins(d.spec.Pinned, run.e, e2)
	run.mu.Lock()
	// A .catch whose hook already had next answered replays that answer.
	if run.isCatch && run.called && run.settled {
		v, err := run.lastV, run.lastErr
		run.mu.Unlock()
		if err != nil {
			return m.rejected(err.Error())
		}
		p, resolve, _ := vm.NewPromise()
		m.loop.Settle(resolve, m.value(v))
		return vm.ToValue(p)
	}
	run.called = true
	run.pending++
	bctx, bcancel := context.WithCancel(run.ctx)
	run.cancels = append(run.cancels, bcancel)
	run.mu.Unlock()
	f := run.frame
	f.pause()
	p, resolve, reject := vm.NewPromise()
	from := run.i + 1
	if j >= 0 {
		from = j
	}
	go func() {
		v, err := d.from(bctx, from, e2)
		m.post(func() {
			f.resume()
			run.mu.Lock()
			run.pending--
			run.settled = true
			run.lastV, run.lastErr = v, err
			run.mu.Unlock()
			if err != nil {
				m.loop.Settle(reject, m.errorValue(err))
				return
			}
			m.loop.Settle(resolve, m.value(v))
		})
	}()
	return vm.ToValue(p)
}

// errorValue is the Error a rejected call gives the mod.
func (m *Mod) errorValue(err error) goja.Value {
	var js *JSError
	if errors.As(err, &js) {
		return m.newError(js.Line)
	}
	return m.newError(err.Error())
}

// applyPins puts back the pinned fields of e in e2.
func applyPins(pins []string, e, e2 Value) Value {
	if len(pins) == 0 {
		return e2
	}
	o, ok := e2.(*jsrt.Object)
	if !ok {
		return e2
	}
	o = o.Clone()
	for _, k := range pins {
		if v, ok := jsrt.Field(e, k); ok {
			o.Set(k, v)
		} else {
			o.Delete(k)
		}
	}
	return o
}
