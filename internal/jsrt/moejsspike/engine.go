// Package moejsspike is the OWN-115 spike: it runs representative sxh
// programs on github.com/MoeForge/moejs and compares it with goja. It is
// a module of its own, so sxh's go.mod, build and CI do not see moejs.
// The study is docs/tui/research/js-engine-goja-to-moejs.md.
package moejsspike

import (
	"errors"
	"strings"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/engine"
)

// ErrSyncTimeout is jsrt.ErrSyncTimeout.
var ErrSyncTimeout = errors.New("timeout")

// Engine is one runtime and its job queue (jsrt.Loop).
type Engine struct {
	RT   *moejs.Runtime
	jobs chan func() error
}

// New makes an engine. sxh's globals.js patches Uint8Array and the
// Function constructors, so builtins must be mutable.
func New() *Engine { return NewWith(moejs.Options{MutableIntrinsics: true}) }

// NewWith makes an engine with other options.
func NewWith(o moejs.Options) *Engine {
	return &Engine{RT: moejs.NewRuntime(o), jobs: make(chan func() error, 256)}
}

// Post queues a job from any goroutine.
func (e *Engine) Post(f func() error) { e.jobs <- f }

// Guard is jsrt.Loop.Guard: past d the runtime is interrupted, and it
// stays usable afterwards.
func (e *Engine) Guard(d time.Duration, f func() error) error {
	fired := make(chan struct{})
	t := time.AfterFunc(d, func() { e.RT.Interrupt(ErrSyncTimeout); close(fired) })
	err := f()
	if !t.Stop() {
		<-fired
	}
	e.RT.ClearInterrupt()
	return err
}

// Run compiles and runs a script under the guard.
func (e *Engine) Run(name, src string, d time.Duration) (moejs.Value, error) {
	var v moejs.Value
	s, err := moejs.CompileScript(name, src)
	if err != nil {
		return v, err
	}
	err = e.Guard(d, func() (err error) { v, err = e.RT.RunScript(s); return })
	return v, err
}

// Await runs jobs until p settles.
func (e *Engine) Await(p moejs.Value, d time.Duration) (moejs.PromiseState, moejs.Value, error) {
	for {
		st, v, ok := moejs.PromiseResult(p)
		if !ok {
			return st, v, errors.New("not a promise")
		}
		if st != engine.PromisePending {
			return st, v, nil
		}
		if err := e.Guard(d, <-e.jobs); err != nil {
			return st, v, err
		}
	}
}

// ErrorText is jsrt.ErrorText.
func (e *Engine) ErrorText(v moejs.Value) string {
	r := e.RT.Realm()
	str := func(k string) string {
		x, err := e.RT.Get(v, k)
		if err != nil || x.IsUndefined() {
			return ""
		}
		s, err := r.ToString(x)
		if err != nil {
			return ""
		}
		return s.GoString()
	}
	if !v.IsObject() {
		return "Error: " + r.DisplayString(v)
	}
	out := str("name")
	if m := str("message"); m != "" {
		out += ": " + m
	}
	n := 0
	for _, l := range strings.Split(str("stack"), "\n") {
		if n < 5 && strings.HasPrefix(strings.TrimLeft(l, " \t"), "at ") {
			out += "\n" + l
			n++
		}
	}
	return out
}

// Text is String(v), or the error's first line.
func (e *Engine) Text(v moejs.Value, err error) string {
	if err != nil {
		return "throws " + strings.SplitN(err.Error(), "\n", 2)[0]
	}
	s, err := e.RT.Realm().ToString(v)
	if err != nil {
		return "throws " + err.Error()
	}
	return s.GoString()
}
