package host

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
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

	runsMu sync.Mutex
	runs   []*hookRun
}

// track keeps a run until the dispatch ends.
func (d *dispatch) track(run *hookRun) {
	d.runsMu.Lock()
	d.runs = append(d.runs, run)
	d.runsMu.Unlock()
}

// release forgets the dispatch's runs: their next is dead.
func (d *dispatch) release() {
	d.runsMu.Lock()
	runs := d.runs
	d.runs = nil
	d.runsMu.Unlock()
	for _, r := range runs {
		r.hk.mod.forgetRun(r)
	}
}

// input is a fresh copy of an event's input in the exported form.
func input(v Value) Value {
	var e Value
	switch v.(type) {
	case []any, *jsrt.Object:
		e = jsrt.Clone(v)
	default:
		e = normalize(v)
	}
	if e == nil {
		e = jsrt.NewObject()
	}
	return e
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
	id        int64
	signal    *goja.Object // the AbortController, made when next.signal is read
	aborted   bool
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
		if hk == ev.exclude || (ev.SkipPlugin != "" && hk.mod.info.Name == ev.SkipPlugin) {
			continue
		}
		// A person's hooks do not hear an organization mod's calls.
		if origin.Tier.Organization() && hk.mod.info.Tier == TierUser && origin.Plugin != "engine" {
			continue
		}
		// The guard: these events pass over the plugins a person
		// installs (guard.go).
		if h.cfg.Guard != nil && hk.mod.info.Tier == TierUser && GuardPassesOver(ev.Name, ev.Input) {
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
	defer d.release()
	return d.from(ctx, 0, input(ev.Input))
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
		d.noteWriter(m, run, o.v)
		return o.v, nil
	}
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, ctx.Err()
	}
	run.mu.Lock()
	var ni *noImplError
	untested := run.called && run.settled && errors.As(run.lastErr, &ni) && !hk.hasCatch
	run.mu.Unlock()
	if untested {
		// A test raised an event no stub answers: the hook only passed
		// the rejection of its next(e) on, and the test gets it (Claude
		// Code 2.1.351 names no skipped hook then).
		return nil, run.lastErr
	}
	d.h.hookFailed(m, d.ev.Name, o.fail)
	if hk.hasCatch {
		grace := CatchGrace
		if d.h.graceOverride > 0 {
			grace = d.h.graceOverride
		}
		c := d.invoke(ctx, i, e, hk.catch, true, run, grace)
		if c.fail == nil {
			d.noteWriter(m, c.run, c.v)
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

// noteWriter names m as the result's writer when its answer is not what
// its next(e) resolved to (Event.Writer).
func (d *dispatch) noteWriter(m *Mod, run *hookRun, v Value) {
	if d.ev.Writer == nil {
		return
	}
	called, lastV := false, Value(nil)
	if run != nil {
		run.mu.Lock()
		called, lastV = run.called, run.lastV
		run.mu.Unlock()
	}
	if !called || !reflect.DeepEqual(normalize(v), normalize(lastV)) {
		*d.ev.Writer = m.info.Name
	}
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
	d.track(run)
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
	run.aborted = true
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
	if d.spec.ValidateWith != nil {
		return d.spec.ValidateWith(d.ev.Input, v)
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

// nextJS builds a hook's frozen `next` in JavaScript (cheaper than
// defining its members from Go); N is the mod's native side, id the run.
const nextJS = `(N) => (id, event, streaming, hasError) => {
  const next = streaming ? (e) => N.stream(id, e) : (e) => N.next(id, e);
  let origin, signal, trace;
  Object.defineProperties(next, {
    to: { value: (e, tier) => N.to(id, e, tier) },
    is: { value: (p, e) => N.is(id, p) },
    event: { value: event },
    origin: { get: () => (origin === undefined ? (origin = N.origin(id)) : origin) },
    signal: { get: () => (signal === undefined ? (signal = N.signal(id)) : signal) },
    trace: { get: () => (trace === undefined ? (trace = Object.freeze([])) : trace) },
    budget: { get: () => N.budget(id) },
    called: { get: () => N.called(id) },
  });
  if (hasError) Object.defineProperty(next, 'error', { value: N.error(id) });
  return Object.freeze(next);
}`

// runOf finds a live run by id (loop goroutine only).
func (m *Mod) runOf(call goja.FunctionCall) *hookRun {
	id := call.Argument(0).ToInteger()
	run := m.runs[id]
	if run == nil {
		jsrt.Throw(m.vm, "Error", m.info.Name+": next was used after its hook's chain ended")
	}
	return run
}

// nextFactory makes the per-mod builder of next once.
func (m *Mod) nextFactory() goja.Callable {
	if m.mkNext != nil {
		return m.mkNext
	}
	vm := m.vm
	n := vm.NewObject()
	_ = n.Set("next", func(call goja.FunctionCall) goja.Value {
		run := m.runOf(call)
		if goja.IsUndefined(call.Argument(1)) {
			return m.rejected(fmt.Sprintf("%s: next() was called with no event in its %s hook; pass e (or a changed copy)", m.info.Name, run.d.spec.Name))
		}
		return m.callNext(run, call.Argument(1), -1)
	})
	_ = n.Set("stream", func(call goja.FunctionCall) goja.Value {
		run := m.runOf(call)
		if goja.IsUndefined(call.Argument(1)) {
			jsrt.Throw(vm, "TypeError", fmt.Sprintf("%s: next() was called with no event in its %s hook", m.info.Name, run.d.spec.Name))
		}
		return m.streamNext(run, call.Argument(1), -1)
	})
	_ = n.Set("to", func(call goja.FunctionCall) goja.Value {
		run := m.runOf(call)
		d := run.d
		tierName := call.Argument(2).String()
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
			return m.streamNext(run, call.Argument(1), j)
		}
		return m.callNext(run, call.Argument(1), j)
	})
	_ = n.Set("is", func(call goja.FunctionCall) goja.Value {
		run := m.runOf(call)
		p, err := ParsePattern(call.Argument(1).String(), m.host.nounEvents())
		if err != nil {
			jsrt.Throw(vm, "TypeError", err.Error())
		}
		return vm.ToValue(p.Selects(run.d.spec.Name))
	})
	_ = n.Set("origin", func(call goja.FunctionCall) goja.Value {
		return jsrt.Import(vm, m.runOf(call).d.origin.Value(), true)
	})
	_ = n.Set("signal", func(call goja.FunctionCall) goja.Value {
		run := m.runOf(call)
		ctrl, err := vm.New(vm.Get("AbortController"))
		if err != nil {
			return goja.Undefined()
		}
		run.mu.Lock()
		run.signal = ctrl
		aborted := run.aborted
		run.mu.Unlock()
		if aborted {
			if f, ok := goja.AssertFunction(ctrl.Get("abort")); ok {
				_, _ = f(ctrl)
			}
		}
		return ctrl.Get("signal")
	})
	_ = n.Set("budget", func(call goja.FunctionCall) goja.Value {
		run := m.runOf(call)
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
	})
	_ = n.Set("called", func(call goja.FunctionCall) goja.Value {
		run := m.runOf(call)
		run.mu.Lock()
		defer run.mu.Unlock()
		return vm.ToValue(run.called)
	})
	_ = n.Set("error", func(call goja.FunctionCall) goja.Value {
		run := m.runOf(call)
		eo := jsrt.NewObject("kind", run.failInfo.kind)
		if run.failInfo.message != "" {
			eo.Set("message", run.failInfo.message)
		}
		eo.Set("budget", float64(run.budgetDur.Milliseconds()))
		return jsrt.Import(vm, eo, true)
	})
	v, err := jsrt.RunCached(vm, "next.js", nextJS)
	if err != nil {
		panic(err)
	}
	f, _ := goja.AssertFunction(v)
	r, err := f(goja.Undefined(), n)
	if err != nil {
		panic(err)
	}
	m.mkNext, _ = goja.AssertFunction(r)
	return m.mkNext
}

// makeNext builds the frozen `next` a hook receives.
func (m *Mod) makeNext(run *hookRun) goja.Value {
	vm := m.vm
	if m.runs == nil {
		m.runs = map[int64]*hookRun{}
	}
	m.runSeq++
	id := m.runSeq
	m.runs[id] = run
	run.id = id
	hasError := run.isCatch && run.failInfo != nil
	next, err := m.nextFactory()(goja.Undefined(), vm.ToValue(id), vm.ToValue(run.d.spec.Name), vm.ToValue(run.d.spec.Streaming), vm.ToValue(hasError))
	if err != nil {
		panic(err)
	}
	return next
}

// forgetRun drops a run's id once its chain is over.
func (m *Mod) forgetRun(run *hookRun) {
	m.post(func() {
		if run.id != 0 {
			delete(m.runs, run.id)
		}
	})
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
