package host

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/dop251/goja"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// doneStream is a stream with no chunks and a result.
type doneStream struct{ v Value }

func (s *doneStream) Next(context.Context) (Value, bool, error) { return s.v, true, nil }
func (s *doneStream) Close()                                    {}

// DoneStream is a Stream of no chunks that ends with v.
func DoneStream(v Value) Stream { return &doneStream{v: v} }

// ChanStream adapts a channel of chunks and a result function.
type ChanStream struct {
	C      <-chan Value
	Result func() (Value, error)
	Stop   func()
}

// Next implements Stream.
func (s *ChanStream) Next(ctx context.Context) (Value, bool, error) {
	select {
	case v, ok := <-s.C:
		if ok {
			return v, false, nil
		}
		r, err := s.Result()
		return r, true, err
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
}

// Close implements Stream.
func (s *ChanStream) Close() {
	if s.Stop != nil {
		s.Stop()
	}
}

// DispatchStream implements Dispatcher.
func (h *Host) DispatchStream(ctx context.Context, ev Event) (Stream, error) {
	d := h.newDispatch(ev)
	st, err := d.streamFrom(ctx, 0, input(ev.Input))
	if err != nil {
		d.release()
		return nil, err
	}
	return &releasing{Stream: st, d: d}, nil
}

// releasing forgets the dispatch's runs when its stream ends.
type releasing struct {
	Stream
	d    *dispatch
	once sync.Once
}

func (r *releasing) Next(ctx context.Context) (Value, bool, error) {
	v, done, err := r.Stream.Next(ctx)
	if done || err != nil {
		r.once.Do(r.d.release)
	}
	return v, done, err
}

func (r *releasing) Close() {
	r.Stream.Close()
	r.once.Do(r.d.release)
}

func (d *dispatch) streamFrom(ctx context.Context, i int, e Value) (Stream, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for ; i < len(d.links); i++ {
		if d.selects(d.links[i], e) {
			return d.streamHook(ctx, i, e)
		}
	}
	if d.ev.CoreStream != nil {
		return d.ev.CoreStream(ctx, e)
	}
	v, err := d.core(ctx, e)
	if err != nil {
		return nil, err
	}
	return &doneStream{v: v}, nil
}

// hookStream pulls a streaming hook's async generator.
type hookStream struct {
	d       *dispatch
	run     *hookRun
	ctx     context.Context
	cancel  context.CancelFunc
	iter    goja.Value
	mu      sync.Mutex
	yielded bool
	fall    Stream // the beneath stream a failed hook gave way to
	ended   bool
}

func (d *dispatch) streamHook(ctx context.Context, i int, e Value) (Stream, error) {
	hk := d.links[i]
	m := hk.mod
	runCtx, cancel := context.WithCancel(ctx)
	run := &hookRun{d: d, i: i, hk: hk, e: e, ctx: runCtx, done: make(chan outcome, 2), budgetDur: d.budgetOf(hk)}
	b := jsrt.NewBudget(0, nil)
	run.frame = &frame{run: run, budget: b}
	ch := make(chan struct {
		it  goja.Value
		err error
	}, 1)
	ok := m.post(func() {
		f, isFn := goja.AssertFunction(hk.fn)
		if !isFn {
			ch <- struct {
				it  goja.Value
				err error
			}{nil, errors.New("the hook is not a function")}
			return
		}
		saved := m.cur
		m.cur = run.frame
		r, err := f(goja.Undefined(), m.dollar, m.value(e), m.makeNext(run))
		m.cur = saved
		if err != nil {
			ch <- struct {
				it  goja.Value
				err error
			}{nil, m.jsErr(err)}
			return
		}
		itf, _ := goja.AssertFunction(m.vm.Get("__sxhIter"))
		it, _ := itf(goja.Undefined(), r)
		if it == nil || goja.IsUndefined(it) {
			ch <- struct {
				it  goja.Value
				err error
			}{nil, fmt.Errorf("is not an async generator: %s streams, so it takes async function* ($, e, next) { ... }", d.spec.Name)}
			return
		}
		ch <- struct {
			it  goja.Value
			err error
		}{it, nil}
	})
	if !ok {
		cancel()
		return d.streamFrom(ctx, i+1, e)
	}
	var got struct {
		it  goja.Value
		err error
	}
	select {
	case got = <-ch:
	case <-ctx.Done():
		cancel()
		return nil, ctx.Err()
	}
	if got.err != nil {
		cancel()
		d.h.hookFailed(m, d.ev.Name, throwFailure(got.err))
		return d.streamFrom(ctx, i+1, e)
	}
	return &hookStream{d: d, run: run, ctx: runCtx, cancel: cancel, iter: got.it}, nil
}

// Next pulls one piece from the hook's generator, under the hook's
// budget for its own time.
func (s *hookStream) Next(ctx context.Context) (Value, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fall != nil {
		return s.fall.Next(ctx)
	}
	if s.ended {
		return nil, true, errors.New("the stream has ended")
	}
	m := s.run.hk.mod
	type piece struct {
		v    Value
		done bool
		err  error
	}
	ch := make(chan piece, 1)
	expired := make(chan struct{})
	var once sync.Once
	b := jsrt.NewBudget(s.run.budgetDur, func() { once.Do(func() { close(expired) }) })
	defer b.Stop()
	s.run.frame.budget = b
	ok := m.post(func() {
		it := s.iter.ToObject(m.vm)
		nf, isFn := goja.AssertFunction(it.Get("next"))
		if !isFn {
			ch <- piece{err: errors.New("the hook's generator has no next()")}
			return
		}
		saved := m.cur
		m.cur = s.run.frame
		r, err := nf(it)
		m.cur = saved
		if err != nil {
			ch <- piece{err: m.jsErr(err)}
			return
		}
		m.observe(r, func(v goja.Value) {
			o, isObj := v.(*goja.Object)
			if !isObj {
				ch <- piece{err: errors.New("the hook's generator answered no iterator result")}
				return
			}
			x, err := m.export(o.Get("value"))
			ch <- piece{v: x, done: o.Get("done").ToBoolean(), err: err}
		}, func(reason goja.Value) {
			ch <- piece{err: &JSError{Text: jsrt.ErrorText(reason), Line: jsrt.ErrorLine(reason)}}
		})
	})
	var p piece
	if !ok {
		p = piece{err: errors.New("the hooks worker ended")}
	} else {
		select {
		case p = <-ch:
		case <-expired:
			p = piece{err: fmt.Errorf("ran past its %s budget", fmtDur(s.run.budgetDur))}
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
	if p.err != nil {
		fail := throwFailure(p.err)
		if !s.yielded {
			// Failed before it yielded: the hooks beneath run in its place.
			s.d.h.hookFailed(m, s.d.ev.Name, fail)
			s.cancel()
			st, err := s.d.streamFrom(context.WithoutCancel(ctx), s.run.i+1, s.run.e)
			if err != nil {
				return nil, false, err
			}
			s.fall = st
			return st.Next(ctx)
		}
		s.d.h.hookFailed(m, s.d.ev.Name, fail)
		s.ended = true
		return nil, false, p.err
	}
	if p.done {
		s.ended = true
		if _, u := p.v.(jsrt.Undefined); u {
			s.run.mu.Lock()
			v, settled := s.run.lastV, s.run.settled
			s.run.mu.Unlock()
			if settled {
				return v, true, nil
			}
		}
		return p.v, true, nil
	}
	s.yielded = true
	return p.v, false, nil
}

// Close abandons the stream.
func (s *hookStream) Close() {
	s.cancel()
	if s.fall != nil {
		s.fall.Close()
	}
	m := s.run.hk.mod
	it := s.iter
	m.post(func() {
		o := it.ToObject(m.vm)
		if f, ok := goja.AssertFunction(o.Get("return")); ok {
			_, _ = f(o)
		}
	})
}

// streamRun is reached when a streaming event's hook is called through
// the plain path (never: streaming events dispatch with DispatchStream).
func (m *Mod) streamRun(run *hookRun, r goja.Value) {
	run.done <- outcome{fail: &failure{kind: "throw", reason: "threw Error: " + run.d.spec.Name + " streams; raise it with DispatchStream"}}
}

// streamNext is next(e) inside a streaming hook: an async iterable over
// the stream beneath, whose return value is the result.
func (m *Mod) streamNext(run *hookRun, arg goja.Value, j int) goja.Value {
	vm := m.vm
	d := run.d
	e2, err := m.export(arg)
	if err != nil {
		jsrt.Throw(vm, "TypeError", fmt.Sprintf("%s: next(e): e %v", m.info.Name, err))
	}
	e2 = applyPins(d.spec.Pinned, run.e, e2)
	run.mu.Lock()
	run.called = true
	bctx, bcancel := context.WithCancel(run.ctx)
	run.cancels = append(run.cancels, bcancel)
	run.mu.Unlock()
	from := run.i + 1
	if j >= 0 {
		from = j
	}
	var mu sync.Mutex
	var st Stream
	var openErr error
	opened := false
	obj := vm.NewObject()
	_ = obj.Set("next", func(goja.FunctionCall) goja.Value {
		p, resolve, reject := vm.NewPromise()
		f := run.frame
		f.pause()
		go func() {
			mu.Lock()
			if !opened {
				st, openErr = d.streamFrom(bctx, from, e2)
				opened = true
			}
			var v Value
			var done bool
			err := openErr
			if err == nil {
				v, done, err = st.Next(bctx)
			}
			mu.Unlock()
			m.post(func() {
				f.resume()
				if err != nil {
					run.mu.Lock()
					run.lastErr = err
					run.mu.Unlock()
					m.loop.Settle(reject, m.errorValue(err))
					return
				}
				if done {
					run.mu.Lock()
					run.settled, run.lastV = true, v
					run.mu.Unlock()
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
		mu.Lock()
		if st != nil {
			st.Close()
		}
		mu.Unlock()
		bcancel()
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
