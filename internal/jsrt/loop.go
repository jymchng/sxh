// Package jsrt is the engine-neutral part of sxh's JavaScript runtimes:
// a goja runtime driven by one goroutine through a job queue (the event
// loop), a watchdog that interrupts code that runs too long without
// yielding, error text, a JSON bridge, a pausable "own time" clock and
// the web globals a sandboxed module gets (AbortController, TextEncoder,
// URL, crypto, structuredClone).
//
// It imports no daemon package: the workflow runtime, the daemon's mod
// host and the TUI's surface modules all build on it.
package jsrt

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dop251/goja"
)

// ErrSyncTimeout interrupts code that ran past its watchdog.
var ErrSyncTimeout = errors.New("timeout")

// Loop is one goja runtime and its event loop. Every touch of VM happens
// on the goroutine that pumps the loop (Await, Run), or inside a job
// posted with Post.
type Loop struct {
	VM *goja.Runtime

	ctx  context.Context
	jobs chan func()

	// busy is set while a job (or a guarded call) runs on the VM.
	busy atomic.Bool
	// mu guards the interrupt so that a watchdog firing late does not
	// interrupt the next job.
	mu  sync.Mutex
	gen uint64

	// jobErr is an uncatchable error a job recorded (Fail).
	jobErr error
}

// NewLoop makes a loop over vm whose Post stops once ctx is done. A queue
// of 0 picks 256.
func NewLoop(ctx context.Context, vm *goja.Runtime, queue int) *Loop {
	if queue <= 0 {
		queue = 256
	}
	return &Loop{VM: vm, ctx: ctx, jobs: make(chan func(), queue)}
}

// Context is the loop's context.
func (l *Loop) Context() context.Context { return l.ctx }

// Post queues fn on the loop, from any goroutine. It reports false when
// the loop's context ended first.
func (l *Loop) Post(fn func()) bool {
	select {
	case l.jobs <- fn:
		return true
	case <-l.ctx.Done():
		return false
	}
}

// Busy reports whether the loop is running code now.
func (l *Loop) Busy() bool { return l.busy.Load() }

// Interrupt stops the code running now, if any, with v (goja's
// InterruptedError carries it). Safe from any goroutine.
func (l *Loop) Interrupt(v any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.busy.Load() {
		l.VM.Interrupt(v)
	}
}

// Guard runs f on the VM; past d (0: no limit) the VM is interrupted with
// ErrSyncTimeout and f returns goja's InterruptedError.
func (l *Loop) Guard(d time.Duration, f func() error) error {
	l.mu.Lock()
	l.gen++
	gen := l.gen
	nested := l.busy.Swap(true)
	l.mu.Unlock()
	var t *time.Timer
	if d > 0 && !nested {
		t = time.AfterFunc(d, func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.gen == gen && l.busy.Load() {
				l.VM.Interrupt(ErrSyncTimeout)
			}
		})
	}
	err := f()
	if t != nil {
		t.Stop()
	}
	if !nested {
		l.mu.Lock()
		l.busy.Store(false)
		l.gen++
		l.VM.ClearInterrupt()
		l.mu.Unlock()
	}
	return err
}

// Fail records an uncatchable error for the loop: Await returns it after
// the job that recorded it. The first one wins.
func (l *Loop) Fail(err error) {
	if err != nil && l.jobErr == nil {
		l.jobErr = err
	}
}

// Settle calls a promise's resolve or reject function, recording an
// uncatchable error (an interrupt) for the loop.
func (l *Loop) Settle(f func(any) error, v any) { l.Fail(f(v)) }

// RunJob runs one job under the watchdog, turning a panic into an error.
func (l *Loop) RunJob(job func(), d time.Duration) (err error) {
	defer func() {
		if x := recover(); x != nil {
			if e, ok := x.(error); ok {
				err = e
			} else {
				err = fmt.Errorf("%v", x)
			}
		}
	}()
	return l.Guard(d, func() error { job(); return nil })
}

// Await pumps the loop until p settles, each job under the watchdog d.
// It returns ctx's error when the context ends first, or the first error
// a job raised (a panic, an interrupt, Fail).
func (l *Loop) Await(p *goja.Promise, d time.Duration) error {
	for p.State() == goja.PromiseStatePending {
		select {
		case <-l.ctx.Done():
			return l.ctx.Err()
		case job := <-l.jobs:
			err := l.RunJob(job, d)
			if err == nil {
				err = l.jobErr
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// Run pumps the loop until ctx ends. onErr receives each job's error (a
// panic or an interrupt) and the loop goes on; jobs that must stop the
// loop cancel its context.
func (l *Loop) Run(d time.Duration, onErr func(error)) {
	for {
		select {
		case <-l.ctx.Done():
			return
		case job := <-l.jobs:
			err := l.RunJob(job, d)
			if err == nil && l.jobErr != nil {
				err, l.jobErr = l.jobErr, nil
			}
			if err != nil && onErr != nil {
				onErr(err)
			}
		}
	}
}

// Drain runs the jobs already queued, without waiting for more.
func (l *Loop) Drain(d time.Duration) {
	for {
		select {
		case job := <-l.jobs:
			_ = l.RunJob(job, d)
		default:
			return
		}
	}
}
