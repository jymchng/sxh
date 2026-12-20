//go:build ekuma

// Package ekumaspike is the OWN-092 spike: it runs representative sxh
// programs (a workflow script with agent()/parallel(), a mod hook,
// exceptions, interrupts, internal/jsrt/globals.js) on
// github.com/hajimehoshi/ekuma and benchmarks it against goja. It is
// built only with the ekuma build tag, so the default build and CI do
// not see it. The study is docs/tui/research/js-engine-goja-to-ekuma.md.
//
// Engine sketches the shape internal/jsrt would take behind an engine
// abstraction: an event loop whose jobs run on one goroutine, a guard
// that bounds a synchronous run with a context deadline, and helpers
// for the goja conveniences ekuma does not offer (ToString, Keys,
// typed errors, bytes of a typed array).
package ekumaspike

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hajimehoshi/ekuma"
)

// ErrSyncTimeout is the cause of a guard's deadline (jsrt.ErrSyncTimeout).
var ErrSyncTimeout = errors.New("timeout")

// Engine is one VM and its job queue.
type Engine struct {
	VM   *ekuma.VM
	ctx  context.Context
	jobs chan func(ctx context.Context) error
	// Cur is the context of the running guard, for host callbacks
	// that must call back into the VM outside a Func's own ctx.
	cur context.Context
}

// New makes an engine whose loop stops with ctx.
func New(ctx context.Context) *Engine {
	return &Engine{VM: new(ekuma.VM), ctx: ctx, jobs: make(chan func(context.Context) error, 256)}
}

// Post queues a job from any goroutine (jsrt.Loop.Post).
func (e *Engine) Post(fn func(ctx context.Context) error) bool {
	select {
	case e.jobs <- fn:
		return true
	case <-e.ctx.Done():
		return false
	}
}

// Guard runs f with a context that ends after d with ErrSyncTimeout
// (jsrt.Loop.Guard). Unlike goja's Interrupt/ClearInterrupt, a stop
// poisons the VM: every later call panics.
func (e *Engine) Guard(d time.Duration, f func(ctx context.Context) error) error {
	ctx, cancel := context.WithTimeoutCause(e.ctx, d, ErrSyncTimeout)
	defer cancel()
	prev := e.cur
	e.cur = ctx
	defer func() { e.cur = prev }()
	return f(ctx)
}

// Await runs jobs until p settles (jsrt.Loop.Await).
func (e *Engine) Await(p ekuma.Value, d time.Duration) (ekuma.PromiseState, ekuma.Value, error) {
	for {
		st, v := p.PromiseState()
		if st != ekuma.PromisePending {
			return st, v, nil
		}
		select {
		case <-e.ctx.Done():
			return st, v, e.ctx.Err()
		case job := <-e.jobs:
			if err := e.Guard(d, job); err != nil {
				return st, v, err
			}
		}
	}
}

// Run parses and evaluates a script under the guard.
func (e *Engine) Run(name, src string, d time.Duration) (ekuma.Value, error) {
	var out ekuma.Value
	err := e.Guard(d, func(ctx context.Context) error {
		s, err := e.VM.ParseScript(ctx, name, src)
		if err != nil {
			return err
		}
		out, err = s.Evaluate(ctx)
		return err
	})
	return out, err
}

// Fn makes a host function (goja's ToValue(func(goja.FunctionCall) goja.Value)).
func (e *Engine) Fn(name string, f ekuma.Func) ekuma.Value { return e.VM.FuncOf(name, f) }

// Throw returns an error that makes a Func throw a new name (TypeError,
// RangeError...) with msg (jsrt.Throw).
func (e *Engine) Throw(ctx context.Context, name, msg string) error {
	ctor, err := e.VM.Global().Get(ctx, name)
	if err != nil || ctor.Type() != ekuma.TypeFunction {
		ctor, _ = e.VM.Global().Get(ctx, "Error")
	}
	v, err := ctor.New(ctx, msg)
	if err != nil {
		return err
	}
	return &ekuma.ScriptError{Value: v}
}

// ToString is String(v) in JavaScript; ekuma's Value.String only
// converts strings (goja's Value.String converts anything).
func (e *Engine) ToString(ctx context.Context, v ekuma.Value) (string, error) {
	if v.Type() == ekuma.TypeString {
		return v.String(), nil
	}
	s, err := e.VM.Global().Call(ctx, "String", v)
	if err != nil {
		return "", err
	}
	return s.String(), nil
}

// Keys is Object.keys(v); ekuma has no Go API that lists keys yet.
func (e *Engine) Keys(ctx context.Context, v ekuma.Value) ([]string, error) {
	obj, err := e.VM.Global().Get(ctx, "Object")
	if err != nil {
		return nil, err
	}
	arr, err := obj.Call(ctx, "keys", v)
	if err != nil {
		return nil, err
	}
	n, err := arr.Get(ctx, "length")
	if err != nil {
		return nil, err
	}
	out := make([]string, n.Int())
	for i := range out {
		k, err := arr.Index(ctx, i)
		if err != nil {
			return nil, err
		}
		out[i] = k.String()
	}
	return out, nil
}

// Bytes copies an ArrayBuffer or a view's bytes (jsrt.bytesOf).
// CopyBytesToGo takes only a Uint8Array, so other values are viewed
// through one first.
func (e *Engine) Bytes(ctx context.Context, v ekuma.Value) ([]byte, error) {
	if v.Type() != ekuma.TypeObject {
		return nil, nil
	}
	u8, err := e.VM.Global().Get(ctx, "Uint8Array")
	if err != nil {
		return nil, err
	}
	view := v
	if ok, _ := v.InstanceOf(ctx, u8); !ok {
		buf, err := v.Get(ctx, "buffer")
		if err != nil {
			return nil, err
		}
		if buf.IsUndefined() { // an ArrayBuffer
			view, err = u8.New(ctx, v)
		} else {
			off, _ := v.Get(ctx, "byteOffset")
			n, _ := v.Get(ctx, "byteLength")
			view, err = u8.New(ctx, buf, off, n)
		}
		if err != nil {
			return nil, err
		}
	}
	n, err := view.Get(ctx, "length")
	if err != nil {
		return nil, err
	}
	b := make([]byte, n.Int())
	ekuma.CopyBytesToGo(b, view)
	return b, nil
}

// ErrorText is jsrt.ErrorText: "Name: message" and up to five "at" lines.
func (e *Engine) ErrorText(ctx context.Context, v ekuma.Value) string {
	name, msg, stack := "Error", "", ""
	if v.Type() == ekuma.TypeObject {
		if n, err := v.Get(ctx, "name"); err == nil && !n.IsUndefined() {
			name, _ = e.ToString(ctx, n)
		}
		if m, err := v.Get(ctx, "message"); err == nil && !m.IsUndefined() {
			msg, _ = e.ToString(ctx, m)
		}
		if s, err := v.Get(ctx, "stack"); err == nil && !s.IsUndefined() {
			stack, _ = e.ToString(ctx, s)
		}
	} else {
		msg, _ = e.ToString(ctx, v)
	}
	out := name
	if msg != "" {
		out = name + ": " + msg
	}
	n := 0
	for _, line := range strings.Split(stack, "\n") {
		if n >= 5 {
			break
		}
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "at ") {
			out += "\n" + line
			n++
		}
	}
	return strings.TrimSpace(out)
}

// Stringify is JSON.stringify(v).
func (e *Engine) Stringify(ctx context.Context, v ekuma.Value) (string, error) {
	j, err := e.VM.Global().Get(ctx, "JSON")
	if err != nil {
		return "", err
	}
	s, err := j.Call(ctx, "stringify", v)
	if err != nil {
		return "", err
	}
	if s.IsUndefined() {
		return "", nil
	}
	return s.String(), nil
}

// Parse is JSON.parse(s).
func (e *Engine) Parse(ctx context.Context, s string) (ekuma.Value, error) {
	j, err := e.VM.Global().Get(ctx, "JSON")
	if err != nil {
		return ekuma.Value{}, err
	}
	return j.Call(ctx, "parse", s)
}

// Describe formats an error a run returned, for tests and logs.
func (e *Engine) Describe(ctx context.Context, err error) string {
	var se *ekuma.ScriptError
	if errors.As(err, &se) {
		return e.ErrorText(ctx, se.Value)
	}
	var syn *ekuma.SyntaxError
	if errors.As(err, &syn) {
		return fmt.Sprintf("SyntaxError: %s (%s:%d:%d)", syn.Message, syn.File, syn.Line, syn.Column)
	}
	return err.Error()
}
