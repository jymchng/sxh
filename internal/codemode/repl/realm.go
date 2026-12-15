// Package repl is Code Mode's script engine (Claude Code 2.1.346's
// EvalTool): one persistent goja realm per session, on internal/jsrt's
// event loop, whose scripts call the session's tools through a Host.
//
// A script runs as the body of an async function (top-level await and
// return), its top-level declarations become globals that later scripts
// read, its last expression is its result. eval, the Function
// constructors, import and require are off.
package repl

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/metrics"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"

	"github.com/sxh-io/sxh/internal/codemode"
	"github.com/sxh-io/sxh/internal/jsrt"
)

//go:embed prelude.js
var preludeJS string

// Options are one script's run.
type Options struct {
	Code        string
	Description string
	// TimeoutMs is the script's own running time (inner calls not
	// counted; default 30000, at most 600000).
	TimeoutMs int
	Host      Host
	// WallCap stops the script after this long, not counting time at
	// permission prompts (default 10 minutes; 2 hours in the background
	// lane).
	WallCap time.Duration
	// Async: the background lane. A script still running after
	// DispatchWait returns a receipt; OnSettle gets its output when it
	// ends.
	Async        bool
	DispatchWait time.Duration
	OnSettle     func(codemode.Output)
	// Detach is how long a script waits for the scripts before it to end
	// before it starts beside them (default 5 s).
	Detach time.Duration
}

// Info describes a script still holding work (running()).
type Info struct {
	ID      int    `json:"id"`
	Snippet string `json:"snippet"`
	AgeMs   int64  `json:"ageMs"`
	State   string `json:"state"`
	Self    bool   `json:"self"`
}

// Realm is one session's script VM.
type Realm struct {
	loop   *jsrt.Loop
	vm     *goja.Runtime
	cancel context.CancelFunc
	h      *goja.Object // the prelude's host object

	mu       sync.Mutex
	scripts  map[int]*script
	order    []int
	next     int
	reserved map[string]bool
	tools    []ToolInfo
	host     Host
	timerID  int
	timers   map[int]*rtimer
	broken   string // the realm can't run scripts anymore (reset text)

	// loop goroutine only
	cur *script

	// under mu
	jobGen   uint64
	curID    int    // the script whose job runs now (0: none)
	interrup string // the reason of the interrupt of the running job
}

type rtimer struct {
	t      *time.Timer
	s      *script
	repeat bool
}

type script struct {
	id    int
	code  string
	desc  string
	start time.Time
	async bool

	ctx    context.Context
	cancel context.CancelFunc

	limit time.Duration // own time
	used  time.Duration

	wall *jsrt.Budget

	mu         sync.Mutex
	logs       []string
	notes      []string
	console    int
	calls      int
	pending    int
	toolsUsed  []string
	refused    []string
	refusedAft []string
	innerErrs  []string
	completed  []string
	images     []codemode.Media
	docs       []codemode.Media
	timers     map[int]bool
	ended      bool
	stopped    string // why it was stopped ("" ran to its end)
	cancelled  string
	label      string
	stopErr    string
	userStop   bool
	result     string
	errText    string
	done       chan struct{}
	settled    chan struct{} // closed once the output was handed over
	out        codemode.Output
	onSettle   func(codemode.Output)
	dispatched bool
}

// Errors of New.
var ErrEngine = errors.New(codemode.EngineCheckFailed)

// New makes a realm and starts its loop.
func New() (*Realm, error) {
	vm := goja.New()
	vm.SetFieldNameMapper(goja.TagFieldNameMapper("json", true))
	vm.SetMaxCallStackSize(10000)
	ctx, cancel := context.WithCancel(context.Background())
	r := &Realm{
		vm: vm, cancel: cancel, scripts: map[int]*script{}, timers: map[int]*rtimer{},
		loop: jsrt.NewLoop(ctx, vm, 4096),
	}
	if err := jsrt.Install(vm, jsrt.GlobalOptions{NoCodeGen: true}); err != nil {
		cancel()
		return nil, err
	}
	h := vm.NewObject()
	r.h = h
	r.installHost()
	v, err := jsrt.RunCached(vm, "repl-prelude.js", preludeJS)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("repl prelude: %w", err)
	}
	fn, _ := goja.AssertFunction(v)
	if _, err := fn(goja.Undefined(), h); err != nil {
		cancel()
		return nil, fmt.Errorf("repl prelude: %w", err)
	}
	r.reserved = map[string]bool{}
	if names, err := vm.RunString("Object.getOwnPropertyNames(globalThis)"); err == nil {
		var list []string
		_ = vm.ExportTo(names, &list)
		for _, k := range list {
			r.reserved[k] = true
		}
	}
	for _, k := range []string{"Object", "Array", "Function", "Promise", "Error", "JSON", "Math", "Reflect", "Proxy",
		"Symbol", "String", "Number", "Boolean", "RegExp", "Date", "Map", "Set", "WeakMap", "WeakSet", "globalThis",
		"undefined", "NaN", "Infinity", "eval", "parseInt", "parseFloat", "isNaN", "isFinite", "BigInt",
		"TypeError", "RangeError", "SyntaxError", "ReferenceError", "EvalError", "URIError", "ArrayBuffer",
		"Uint8Array", "DataView", "encodeURIComponent", "decodeURIComponent", "encodeURI", "decodeURI"} {
		r.reserved[k] = true
	}
	// A script may declare its own log, preview or sleep.
	for _, k := range []string{"log", "preview", "sleep"} {
		delete(r.reserved, k)
	}
	go r.loop.Run(0, func(error) {})
	return r, nil
}

// Close stops the realm: every script is stopped.
func (r *Realm) Close() {
	r.mu.Lock()
	list := r.live()
	r.mu.Unlock()
	for _, s := range list {
		r.stop(s, codemode.StoppedBySxh, "other", codemode.LabelStoppedBySxh)
	}
	r.cancel()
}

func (r *Realm) live() []*script {
	var out []*script
	for _, id := range r.order {
		if s := r.scripts[id]; s != nil && !s.ended {
			out = append(out, s)
		}
	}
	return out
}

// post queues fn as a job of s.
func (r *Realm) post(s *script, fn func()) bool {
	return r.loop.Post(func() { r.runJob(s, fn) })
}

// runJob runs fn on the loop with s as the current script: its own-time
// clock runs, and running past it stops every script.
func (r *Realm) runJob(s *script, fn func()) {
	r.cur = s
	r.mu.Lock()
	r.jobGen++
	gen := r.jobGen
	r.interrup = ""
	r.curID = 0
	if s != nil {
		r.curID = s.id
	}
	r.mu.Unlock()
	started := time.Now()
	var t *time.Timer
	var memStop chan struct{}
	if s != nil && !s.isEnded() {
		left := s.limit - s.used
		if left < time.Millisecond {
			left = time.Millisecond
		}
		t = time.AfterFunc(left, func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.jobGen == gen {
				r.interrup = "time"
				r.loop.Interrupt(jsrt.ErrSyncTimeout)
			}
		})
		memStop = make(chan struct{})
		go r.watchMemory(gen, memStop)
	}
	func() {
		defer func() {
			if x := recover(); x != nil {
				if s != nil {
					r.failScript(s, fmt.Sprint(x))
				}
			}
		}()
		fn()
	}()
	if t != nil {
		t.Stop()
	}
	if memStop != nil {
		close(memStop)
	}
	r.mu.Lock()
	r.jobGen++
	why := r.interrup
	r.curID = 0
	r.mu.Unlock()
	r.vm.ClearInterrupt()
	if s != nil {
		s.used += time.Since(started)
	}
	switch why {
	case "time":
		ms := time.Since(started).Milliseconds()
		r.stopAll(fmt.Sprintf(codemode.SyncTooLong, ms), codemode.LabelTooLong)
	case "memory":
		r.stopAll(fmt.Sprintf(codemode.MemoryStopped, codemode.MemoryLimitGB), codemode.LabelTooLong)
	}
	r.cur = nil
}

var heapSample = []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}

// watchMemory stops a job that grows the heap past the limit without
// awaiting anything (an approximation of Claude Code's per-script
// memory limit: goja has no heap of its own).
func (r *Realm) watchMemory(gen uint64, stop chan struct{}) {
	sample := func() uint64 {
		s := []metrics.Sample{{Name: heapSample[0].Name}}
		metrics.Read(s)
		if s[0].Value.Kind() == metrics.KindUint64 {
			return s[0].Value.Uint64()
		}
		return 0
	}
	base := sample()
	limit := uint64(codemode.MemoryLimitGB) << 30
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			if now := sample(); now > base && now-base > limit {
				r.mu.Lock()
				if r.jobGen == gen {
					r.interrup = "memory"
					r.loop.Interrupt(jsrt.ErrSyncTimeout)
				}
				r.mu.Unlock()
				return
			}
		}
	}
}

func (s *script) isEnded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ended
}

// Run runs one script and returns its output (a receipt in the
// background lane when it is still running after DispatchWait).
func (r *Realm) Run(ctx context.Context, o Options) codemode.Output {
	r.mu.Lock()
	broken := r.broken
	r.next++
	id := r.next
	if o.Host != nil {
		r.host = o.Host
		r.tools = o.Host.Tools()
	}
	reserved := map[string]bool{}
	for k := range r.reserved {
		reserved[k] = true
	}
	for _, t := range r.tools {
		reserved[t.Name] = true
	}
	r.mu.Unlock()
	if broken != "" {
		return codemode.Output{Code: o.Code, Error: broken, Label: codemode.LabelStoppedBySxh, Eval: evalNo(o.Async, id)}
	}
	prog, err := rewrite(o.Code, reserved)
	if err != nil {
		var se *staticError
		out := codemode.Output{Code: o.Code, Error: err.Error(), Eval: evalNo(o.Async, id)}
		if errors.As(err, &se) {
			out.Label = se.label
		}
		return out
	}
	limit := time.Duration(o.TimeoutMs) * time.Millisecond
	if limit <= 0 {
		limit = codemode.DefaultTimeoutMs * time.Millisecond
	}
	if limit > codemode.MaxTimeoutMs*time.Millisecond {
		limit = codemode.MaxTimeoutMs * time.Millisecond
	}
	wallCap := o.WallCap
	if wallCap <= 0 {
		wallCap = codemode.WaitingCapMinutes * time.Minute
	}
	base := context.WithoutCancel(ctx)
	sctx, cancel := context.WithCancel(base)
	s := &script{
		id: id, code: o.Code, desc: o.Description, start: time.Now(), async: o.Async,
		cancel: cancel, limit: limit, timers: map[int]bool{},
		done: make(chan struct{}), settled: make(chan struct{}), onSettle: o.OnSettle,
	}
	s.ctx = context.WithValue(sctx, pauseKey{}, func() func() {
		if s.wall == nil {
			return func() {}
		}
		s.wall.Pause()
		return s.wall.Resume
	})
	s.wall = jsrt.NewBudget(wallCap, func() {
		r.stop(s, fmt.Sprintf(codemode.WallClockStopped, wallCap), "other", codemode.LabelTooLong)
	})
	// Scripts start in call order: this one waits for the ones before it
	// to end, or starts beside them (detached) after a while.
	detach := o.Detach
	if detach <= 0 {
		detach = 5 * time.Second
	}
	r.mu.Lock()
	before := r.live()
	r.scripts[id] = s
	r.order = append(r.order, id)
	r.mu.Unlock()
	if len(before) > 0 {
		t := time.NewTimer(detach)
		for _, b := range before {
			select {
			case <-b.done:
			case <-t.C:
			case <-ctx.Done():
			}
		}
		t.Stop()
	}
	if !r.post(s, func() { r.start(s, prog) }) {
		r.stop(s, codemode.StoppedBySxh, "other", codemode.LabelStoppedBySxh)
	}
	if o.Async {
		wait := o.DispatchWait
		if wait <= 0 {
			wait = 2 * time.Second
		}
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-s.done:
			return r.output(s, true)
		case <-t.C:
		case <-ctx.Done():
			// The call was cut: a background script runs on.
		}
		s.mu.Lock()
		s.dispatched = true
		s.mu.Unlock()
		go func() {
			<-s.done
			out := r.output(s, true)
			if s.onSettle != nil {
				s.onSettle(out)
			}
		}()
		return codemode.Output{Code: o.Code, Receipt: true, Eval: id}
	}
	select {
	case <-s.done:
	case <-ctx.Done():
		r.stop(s, codemode.StoppedByPerson, "person", codemode.LabelInterrupted)
		<-s.done
	}
	return r.output(s, false)
}

func evalNo(async bool, id int) int {
	if async {
		return id
	}
	return 0
}

// start compiles and starts s on the loop.
func (r *Realm) start(s *script, prog *program) {
	if s.isEnded() {
		return
	}
	names := make([]any, 0, len(r.tools))
	for _, t := range r.tools {
		names = append(names, t.Name)
	}
	if def, ok := goja.AssertFunction(r.h.Get("defineTools")); ok {
		if _, err := def(goja.Undefined(), r.vm.ToValue(names)); err != nil {
			r.failScript(s, jsrt.ErrorText(jsrt.ErrValue(r.vm, err)))
			return
		}
	}
	// Names a script declares exist from its start (var-like).
	g := r.vm.GlobalObject()
	for _, n := range prog.declared {
		if g.Get(n) == nil {
			_ = g.Set(n, goja.Undefined())
		}
	}
	v, err := r.vm.RunScript("repl.js", prog.src)
	if err != nil {
		r.jobFailed(s, err)
		return
	}
	fn, ok := goja.AssertFunction(v)
	if !ok {
		r.failScript(s, "REPL: internal error: the script is not a function")
		return
	}
	p, err := fn(goja.Undefined())
	if err != nil {
		r.jobFailed(s, err)
		return
	}
	settle, _ := goja.AssertFunction(r.h.Get("settle"))
	sp, err := settle(goja.Undefined(), p)
	if err != nil {
		r.jobFailed(s, err)
		return
	}
	then, _ := goja.AssertFunction(sp.ToObject(r.vm).Get("then"))
	_, err = then(sp,
		r.vm.ToValue(func(call goja.FunctionCall) goja.Value {
			v := call.Argument(0)
			text := ""
			if v != nil && !goja.IsUndefined(v) {
				text = v.String()
			}
			r.finish(s, text, "")
			return goja.Undefined()
		}),
		r.vm.ToValue(func(call goja.FunctionCall) goja.Value {
			r.finish(s, "", jsrt.ErrorText(call.Argument(0)))
			return goja.Undefined()
		}))
	if err != nil {
		r.jobFailed(s, err)
	}
}

// jobFailed handles an error out of the VM in a job of s.
func (r *Realm) jobFailed(s *script, err error) {
	if jsrt.IsInterrupt(err) {
		return // runJob stops the scripts
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		r.finish(s, "", jsrt.ErrorText(ex.Value()))
		return
	}
	r.failScript(s, err.Error())
}

func (r *Realm) failScript(s *script, msg string) { r.finish(s, "", msg) }

// finish ends s with its result or error (the first end wins).
func (r *Realm) finish(s *script, result, errText string) {
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.ended = true
	s.result, s.errText = result, stripStack(errText)
	if errText != "" && s.label == "" {
		s.label = labelFor(errText)
	}
	s.mu.Unlock()
	r.endScript(s)
}

// stop ends s from outside (Esc, a cap, abort, Close).
func (r *Realm) stop(s *script, why, cancelled, label string) {
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.ended = true
	s.stopped, s.cancelled, s.label = why, cancelled, label
	if cancelled == "person" {
		s.userStop = true
	}
	s.mu.Unlock()
	r.mu.Lock()
	if r.curID == s.id {
		r.loop.Interrupt(errStopped)
	}
	r.mu.Unlock()
	r.endScript(s)
}

var errStopped = errors.New("stopped")

// stopAll stops every running script (a synchronous run that took too
// long, or used too much memory).
func (r *Realm) stopAll(why, label string) {
	r.mu.Lock()
	list := r.live()
	r.mu.Unlock()
	for _, s := range list {
		r.stop(s, why, "other", label)
	}
}

// endScript cancels what s left behind: its timers, its calls.
func (r *Realm) endScript(s *script) {
	s.wall.Stop()
	r.mu.Lock()
	cancelled := 0
	for id := range s.timers {
		if t := r.timers[id]; t != nil {
			t.t.Stop()
			delete(r.timers, id)
			cancelled++
		}
	}
	s.timers = map[int]bool{}
	r.mu.Unlock()
	s.mu.Lock()
	if cancelled > 0 {
		s.notes = append(s.notes, fmt.Sprintf(codemode.TimersCancelled, cancelled))
	}
	if s.pending > 0 {
		s.notes = append(s.notes, fmt.Sprintf(codemode.CallsStillRunning, s.pending))
	}
	stopped := s.stopped != ""
	s.mu.Unlock()
	if stopped {
		s.cancel()
	}
	close(s.done)
}

// output assembles the output record of an ended script.
func (r *Realm) output(s *script, async bool) codemode.Output {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := codemode.Output{
		Code: s.code, Stdout: strings.Join(s.logs, "\n"), ToolsUsed: append([]string(nil), s.toolsUsed...),
		Cancelled: s.cancelled, Label: s.label,
	}
	if async {
		out.Eval = s.id
	}
	if s.console > 0 {
		s.notes = append([]string{fmt.Sprintf(codemode.ConsoleNote, s.console)}, s.notes...)
		s.console = 0
	}
	out.Stderr = strings.Join(s.notes, "\n")
	failed := false
	switch {
	case s.stopped != "":
		failed = true
		out.Error = s.stopped
		out.Notes = append(out.Notes, codemode.StoppedPartway)
	case s.errText != "":
		failed = true
		out.Error = s.errText
		out.Notes = append(out.Notes, codemode.ThrewPartway)
	default:
		out.Result = s.result
	}
	if failed {
		if len(s.innerErrs) > 0 {
			out.Notes = append(out.Notes, codemode.InnerErrorsHead+"\n"+strings.Join(s.innerErrs, "\n"))
		}
		if len(s.completed) > 0 {
			out.Notes = append(out.Notes, codemode.CompletedHead+strings.Join(s.completed, ", "))
		} else if s.calls > 0 {
			out.Notes = append(out.Notes, codemode.NoneCompleted)
		}
	} else {
		out.Images, out.Documents = s.images, s.docs
	}
	var refused []string
	if len(s.refused) > 0 {
		refused = append(refused, codemode.RefusedWhileRan+"\n"+strings.Join(s.refused, "\n"))
	}
	if len(s.refusedAft) > 0 {
		refused = append(refused, codemode.RefusedAfterReturn+"\n"+strings.Join(s.refusedAft, "\n"))
	}
	out.RefusedCalls = strings.Join(refused, "\n")
	return out
}

// labelFor is the one-line label of a script's error.
func labelFor(errText string) string {
	first := errText
	if i := strings.IndexByte(first, '\n'); i >= 0 {
		first = first[:i]
	}
	switch {
	case strings.Contains(errText, "is not a function") && strings.Contains(errText, ".then"):
		return codemode.LabelNoAwait
	case strings.HasPrefix(first, "ReferenceError"):
		return codemode.LabelUnset
	case strings.HasPrefix(first, "ShellError"):
		return codemode.LabelCallFailed
	}
	if utf8.RuneCountInString(first) > 120 {
		first = string([]rune(first)[:120]) + "…"
	}
	return first
}

// Running lists the scripts still holding work.
func (r *Realm) Running() []Info {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Info
	for _, id := range r.order {
		s := r.scripts[id]
		if s == nil || s.isEnded() {
			continue
		}
		state := "running"
		if s.dispatched {
			state = "detached"
		}
		out = append(out, Info{ID: id, Snippet: snippet(s), AgeMs: time.Since(s.start).Milliseconds(), State: state, Self: r.cur == s})
	}
	return out
}

func snippet(s *script) string {
	t := s.desc
	if t == "" {
		t = strings.Join(strings.Fields(s.code), " ")
	}
	if utf8.RuneCountInString(t) > 60 {
		t = string([]rune(t)[:60]) + "…"
	}
	return t
}

// Abort stops one script ("" when done, else why it could not).
func (r *Realm) Abort(id int, why, cancelled string) string {
	r.mu.Lock()
	s := r.scripts[id]
	r.mu.Unlock()
	if s == nil {
		return "no such script"
	}
	if s.isEnded() {
		return "it has already ended"
	}
	r.stop(s, why, cancelled, codemode.LabelStoppedBySxh)
	return ""
}

// Wait waits until a background script ends, ctx ends or d passes; it
// returns the scripts still running.
func (r *Realm) Wait(ctx context.Context, d time.Duration) []int {
	r.mu.Lock()
	var dones []chan struct{}
	for _, s := range r.live() {
		dones = append(dones, s.done)
	}
	r.mu.Unlock()
	if len(dones) > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		cases := make(chan struct{}, len(dones))
		stop := make(chan struct{})
		for _, ch := range dones {
			go func(ch chan struct{}) {
				select {
				case <-ch:
					cases <- struct{}{}
				case <-stop:
				}
			}(ch)
		}
		select {
		case <-cases:
		case <-t.C:
		case <-ctx.Done():
		}
		close(stop)
	}
	var ids []int
	for _, i := range r.Running() {
		ids = append(ids, i.ID)
	}
	sort.Ints(ids)
	return ids
}

// --- host functions (loop goroutine) ---

func (r *Realm) installHost() {
	vm, h := r.vm, r.h
	set := func(name string, f any) { _ = h.Set(name, f) }
	set("log", func(text string) {
		s := r.cur
		if s == nil {
			s = r.lastScript()
		}
		if s == nil {
			return
		}
		s.mu.Lock()
		s.logs = append(s.logs, text)
		s.mu.Unlock()
	})
	set("console", func(level, text string) {
		if s := r.cur; s != nil {
			s.mu.Lock()
			s.console++
			s.mu.Unlock()
		}
	})
	set("bytes", func(s string) int { return len(s) })
	set("timer", func(fn goja.Callable, ms float64, repeat bool) int {
		s := r.cur
		r.mu.Lock()
		r.timerID++
		id := r.timerID
		r.mu.Unlock()
		if s == nil || s.isEnded() {
			return id
		}
		d := time.Duration(ms * float64(time.Millisecond))
		if d < 0 {
			d = 0
		}
		var fire func()
		fire = func() {
			r.post(s, func() {
				r.mu.Lock()
				t, ok := r.timers[id]
				if ok && !t.repeat {
					delete(r.timers, id)
					s.mu.Lock()
					delete(s.timers, id)
					s.mu.Unlock()
				}
				r.mu.Unlock()
				if !ok || s.isEnded() {
					return
				}
				if _, err := fn(goja.Undefined()); err != nil {
					r.jobFailed(s, err)
					return
				}
				if t.repeat {
					r.mu.Lock()
					if tt, still := r.timers[id]; still {
						tt.t = time.AfterFunc(d, fire)
					}
					r.mu.Unlock()
				}
			})
		}
		r.mu.Lock()
		r.timers[id] = &rtimer{t: time.AfterFunc(d, fire), s: s, repeat: repeat}
		r.mu.Unlock()
		s.mu.Lock()
		s.timers[id] = true
		s.mu.Unlock()
		return id
	})
	set("clear", func(id int) {
		r.mu.Lock()
		if t := r.timers[id]; t != nil {
			t.t.Stop()
			delete(r.timers, id)
			t.s.mu.Lock()
			delete(t.s.timers, id)
			t.s.mu.Unlock()
		}
		r.mu.Unlock()
	})
	set("names", func() []string {
		r.mu.Lock()
		defer r.mu.Unlock()
		out := make([]string, 0, len(r.tools))
		for _, t := range r.tools {
			out = append(out, t.Name)
		}
		return out
	})
	set("has", func(name string) bool { _, ok := r.tool(name); return ok })
	set("search", func(q string, max int) any {
		r.mu.Lock()
		list := append([]ToolInfo(nil), r.tools...)
		r.mu.Unlock()
		return searchTools(list, q, max)
	})
	set("describe", func(name string) any {
		t, ok := r.tool(name)
		if !ok {
			return map[string]any{"error": "describeTool: no such tool"}
		}
		var schema any
		_ = json.Unmarshal(t.InputSchema, &schema)
		return map[string]any{"name": t.Name, "description": t.Description, "inputSchema": schema}
	})
	set("running", func() []map[string]any {
		var out []map[string]any
		for _, i := range r.Running() {
			out = append(out, map[string]any{"id": i.ID, "snippet": i.Snippet, "ageMs": i.AgeMs, "state": i.State, "self": i.Self})
		}
		if out == nil {
			out = []map[string]any{}
		}
		return out
	})
	set("abort", func(id int) string {
		cur := r.cur
		if cur != nil && cur.id == id {
			return "a script can't stop itself"
		}
		r.mu.Lock()
		s := r.scripts[id]
		r.mu.Unlock()
		if s == nil {
			return "no such script"
		}
		if s.isEnded() {
			return "it has already ended"
		}
		// Not from inside the job: the interrupt would hit the caller.
		s.mu.Lock()
		s.ended = true
		s.stopped, s.cancelled, s.label = codemode.StoppedBySxh, "other", codemode.LabelStoppedBySxh
		s.mu.Unlock()
		go r.endScript(s)
		return ""
	})
	set("call", func(call goja.FunctionCall) goja.Value {
		name := call.Argument(0).String()
		return r.innerCall(name, call.Argument(1))
	})
	set("read", func(call goja.FunctionCall) goja.Value {
		path := call.Argument(0).String()
		return r.async(func(s *script, ctx context.Context) any {
			host := r.hostOf()
			if host == nil {
				return map[string]any{"error": "no session"}
			}
			content, missing, err := host.ReadFile(ctx, path)
			switch {
			case missing:
				return map[string]any{"missing": true}
			case err != nil:
				return map[string]any{"error": err.Error()}
			}
			return map[string]any{"content": content}
		})
	})
	set("sh", func(cmd string, ms float64) goja.Value {
		timeout := int(ms)
		if timeout <= 0 {
			timeout = codemode.ShellDefaultTimeoutMs
		}
		if timeout > codemode.ShellMaxTimeoutMs {
			timeout = codemode.ShellMaxTimeoutMs
		}
		input, _ := json.Marshal(map[string]any{"command": cmd, "timeout": timeout})
		return r.callAsync("Bash", input, func(res CallResult) any {
			rec := map[string]any{"stdout": bashStdout(res), "stderr": ""}
			if c, ok := num(res.Data["exit_code"]); ok {
				rec["exitCode"] = c
			} else {
				rec["exitCode"] = nil
			}
			if res.Refused || res.Stop {
				rec["error"] = res.Output
				rec["stdout"] = ""
				rec["exitCode"] = nil
			}
			if b, _ := res.Data["backgrounded"].(bool); b {
				rec["running"] = map[string]any{"taskId": res.Data["process_id"], "outputPath": res.Data["output_file"]}
				rec["exitCode"] = nil
			}
			if s, _ := res.Data["return_code_interpretation"].(string); s != "" {
				rec["note"] = s
			}
			if t, _ := res.Data["truncated"].(bool); t {
				rec["truncated"] = true
				rec["file"] = res.Data["output_file"]
				rec["bytes"] = res.Data["output_bytes"]
			} else {
				rec["whole"] = true
			}
			if res.Stop {
				rec["stop"] = true
			}
			return rec
		})
	})
	_ = vm
}

func (r *Realm) hostOf() Host {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.host
}

func (r *Realm) tool(name string) (ToolInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.tools {
		if t.Name == name {
			return t, true
		}
	}
	return ToolInfo{}, false
}

func (r *Realm) lastScript() *script {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.order) - 1; i >= 0; i-- {
		if s := r.scripts[r.order[i]]; s != nil {
			return s
		}
	}
	return nil
}

// async runs work off the loop for the current script and returns a
// promise of its value.
func (r *Realm) async(work func(s *script, ctx context.Context) any) goja.Value {
	p, resolve, _ := r.vm.NewPromise()
	s := r.cur
	if s == nil || s.isEnded() {
		_ = resolve(r.vm.ToValue(map[string]any{"error": "the script that started this has returned"}))
		return r.vm.ToValue(p)
	}
	go func() {
		v := work(s, s.ctx)
		r.post(s, func() { r.loop.Settle(resolve, r.vm.ToValue(v)) })
	}()
	return r.vm.ToValue(p)
}

// innerCall is a tool global's call: the input is checked and copied,
// the call is made through the host, and the promise resolves to the
// shaped result or {error}.
func (r *Realm) innerCall(name string, arg goja.Value) goja.Value {
	if _, ok := r.tool(name); !ok && name != "Edit" && name != "Write" {
		return r.resolved(map[string]any{"error": "No such tool available: " + name})
	}
	raw, problem := r.exportInput(arg)
	if problem != "" {
		return r.resolved(map[string]any{"error": problem})
	}
	mcp := strings.HasPrefix(name, "mcp__")
	return r.callAsync(name, raw, func(res CallResult) any {
		switch {
		case res.Stop:
			return map[string]any{"stop": true, "error": res.Output}
		case res.IsError || res.Refused:
			out := map[string]any{"error": res.Output, "mcp": mcp}
			if mcp {
				var d any
				if json.Unmarshal([]byte(res.Output), &d) == nil {
					out["detail"] = d
				}
			}
			return out
		}
		return map[string]any{"value": shape(name, res)}
	})
}

func (r *Realm) resolved(v any) goja.Value {
	p, resolve, _ := r.vm.NewPromise()
	_ = resolve(r.vm.ToValue(v))
	return r.vm.ToValue(p)
}

// exportInput copies a call's input out of the VM with Claude Code's
// checks ("Pass only strings, numbers, booleans, null, arrays and plain
// objects").
func (r *Realm) exportInput(v goja.Value) (json.RawMessage, string) {
	if v == nil || goja.IsUndefined(v) {
		return json.RawMessage(`{}`), ""
	}
	x, err := jsrt.Export(r.vm, v)
	if err != nil {
		if strings.Contains(err.Error(), "cycle") || strings.Contains(err.Error(), "circular") {
			return nil, codemode.ArgsCircular
		}
		return nil, codemode.ArgsNotPlain + " (" + err.Error() + ")"
	}
	if why := checkPlain(x, 0); why != "" {
		return nil, why
	}
	b, err := jsrt.ToJSON(x)
	if err != nil {
		return nil, codemode.ArgsNotPlain
	}
	if len(b) > codemode.MaxArgBytes {
		return nil, codemode.ArgsTooLarge
	}
	return b, ""
}

func checkPlain(x any, depth int) string {
	if depth > codemode.MaxArgDepth {
		return fmt.Sprintf("REPL: the call was not made, because its input nests more than %d levels deep.", codemode.MaxArgDepth)
	}
	switch v := x.(type) {
	case []any:
		if len(v) > codemode.MaxListItems {
			return fmt.Sprintf("REPL: the call was not made, because a list in its input has %d items, more than %d. Pass less, or write the data to a file.", len(v), codemode.MaxListItems)
		}
		for _, e := range v {
			if why := checkPlain(e, depth+1); why != "" {
				return why
			}
		}
	case map[string]any:
		for _, e := range v {
			if why := checkPlain(e, depth+1); why != "" {
				return why
			}
		}
	case *jsrt.Object:
		for _, e := range v.Values {
			if why := checkPlain(e, depth+1); why != "" {
				return why
			}
		}
	case jsrt.Undefined:
		return ""
	}
	return ""
}

// callAsync makes an inner call for the current script.
func (r *Realm) callAsync(name string, input json.RawMessage, conv func(CallResult) any) goja.Value {
	s := r.cur
	if s == nil || s.isEnded() {
		if s != nil {
			s.mu.Lock()
			s.refusedAft = append(s.refusedAft, "- "+name+": the script had returned")
			s.mu.Unlock()
		}
		return r.resolved(map[string]any{"error": "Tool calls that came too late and were not made: " + name})
	}
	s.mu.Lock()
	if s.calls >= codemode.CallCap {
		s.mu.Unlock()
		return r.resolved(map[string]any{"error": fmt.Sprintf(codemode.CallCapReached, codemode.CallCap)})
	}
	if s.pending >= codemode.MaxPending {
		s.mu.Unlock()
		return r.resolved(map[string]any{"error": codemode.TooManyAtOnce})
	}
	s.calls++
	s.pending++
	seen := false
	for _, n := range s.toolsUsed {
		if n == name {
			seen = true
		}
	}
	if !seen {
		s.toolsUsed = append(s.toolsUsed, name)
	}
	s.mu.Unlock()
	host := r.hostOf()
	p, resolve, _ := r.vm.NewPromise()
	go func() {
		var res CallResult
		if host == nil {
			res = CallResult{Output: "no session", IsError: true}
		} else {
			res = host.Call(s.ctx, name, input)
		}
		s.mu.Lock()
		s.pending--
		ended := s.ended
		if !ended {
			switch {
			case res.Refused:
				s.refused = append(s.refused, "- "+name+": "+firstLine(res.Output))
			case res.IsError:
				s.innerErrs = append(s.innerErrs, "- "+name+": "+firstLine(res.Output))
			default:
				s.completed = append(s.completed, name)
			}
			for _, m := range res.Images {
				if len(s.images) < codemode.MaxImages {
					s.images = append(s.images, m)
				}
			}
			for _, m := range res.Documents {
				if len(s.docs) < codemode.MaxDocuments {
					s.docs = append(s.docs, m)
				}
			}
		}
		s.mu.Unlock()
		if res.Stop {
			r.stop(s, res.Output, "person", codemode.LabelInterrupted)
			return
		}
		if ended {
			return
		}
		v := conv(res)
		r.post(s, func() { r.loop.Settle(resolve, r.vm.ToValue(v)) })
	}()
	return r.vm.ToValue(p)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if utf8.RuneCountInString(s) > 200 {
		s = string([]rune(s)[:200]) + "…"
	}
	return s
}

// SelfCheck is the engine check run at start: a promise job runs after
// the synchronous run, async functions and await work, eval is off and
// Error is frozen.
func SelfCheck() error {
	r, err := New()
	if err != nil {
		return err
	}
	defer r.Close()
	out := r.Run(context.Background(), Options{Code: `
let after = false
Promise.resolve().then(() => { after = true })
const x = await new Promise((resolve) => setTimeout(() => resolve(41), 1))
let evalOff = false
try { eval('1') } catch (e) { evalOff = true }
;({ ok: after && x === 41 && evalOff && Object.isFrozen(Error) })`, Host: nil, TimeoutMs: 5000})
	if out.Error != "" || !strings.Contains(out.Result, `"ok": true`) {
		return fmt.Errorf("%w (%s%s)", ErrEngine, out.Error, out.Result)
	}
	return nil
}

// stripStack drops the stack lines of the engine's own frames (the
// wrapper and the prelude) from an error text: the model reads the
// message.
func stripStack(text string) string {
	if !strings.Contains(text, "\n") {
		return text
	}
	lines := strings.Split(text, "\n")
	out := lines[:1]
	for _, l := range lines[1:] {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "at ") && (strings.Contains(t, "repl.js") || strings.Contains(t, "repl-prelude.js") || strings.Contains(t, "native")) {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}
