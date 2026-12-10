package providers

import (
	"context"
	"net/http"
	"strings"
	"sync"
)

// DefaultFallbackAfter is the number of consecutive overloaded failures
// of the primary model after which the fallback model takes over
// (Claude Code 2.1.339: the fallback request follows the third 529,
// parity harness 2026-12-09).
const DefaultFallbackAfter = 3

// FallbackState is the overload bookkeeping shared by the calls of one
// turn: once the fallback is active it stays active for the turn.
type FallbackState struct {
	mu       sync.Mutex
	failures int
	active   bool
}

// Active reports whether the fallback has taken over.
func (s *FallbackState) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

// fail counts one overloaded failure; it returns true exactly once, when
// the threshold is reached and the fallback becomes active.
func (s *FallbackState) fail(after int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active {
		return false
	}
	s.failures++
	if s.failures >= after {
		s.active = true
		return true
	}
	return false
}

// trip makes the fallback active at once (a model that is not
// available); it returns true when it was not active yet.
func (s *FallbackState) trip() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active {
		return false
	}
	s.active = true
	return true
}

// Reasons a fallback takes over, as Claude Code 2.1.337 names them.
const (
	FallbackOverloaded  = "overloaded"
	FallbackServerError = "server_error"
	FallbackNotFound    = "model_not_found"
	FallbackDenied      = "permission_denied"
)

// IsModelUnavailable reports whether a failure says the model itself
// cannot be used (unknown model, no access to it): the fallback takes
// over at once instead of after repeated failures.
func IsModelUnavailable(err error) bool {
	return FallbackReason(err) == FallbackNotFound || FallbackReason(err) == FallbackDenied
}

// FallbackReason classifies a failure for the fallback model: overloaded
// (HTTP 503/529), server_error (another 5xx), model_not_found (404, or a
// body naming the model as unknown), permission_denied (a body denying
// access to the model); "" when the failure is not one a fallback helps.
func FallbackReason(err error) string {
	pe, ok := AsError(err)
	if !ok {
		return ""
	}
	msg := strings.ToLower(pe.Msg)
	aboutModel := strings.Contains(msg, "model")
	switch {
	case pe.Kind == ErrOverloaded:
		return FallbackOverloaded
	case pe.Kind == ErrServer && pe.StatusCode >= 500:
		return FallbackServerError
	case pe.StatusCode == http.StatusNotFound,
		aboutModel && (strings.Contains(msg, "not found") || strings.Contains(msg, "not_found") ||
			strings.Contains(msg, "does not exist") || strings.Contains(msg, "unknown model")):
		return FallbackNotFound
	case aboutModel && (pe.Kind == ErrAuth || pe.Kind == ErrBadRequest) &&
		(strings.Contains(msg, "access") || strings.Contains(msg, "permission") || strings.Contains(msg, "not allowed") || strings.Contains(msg, "not available")):
		return FallbackDenied
	}
	return ""
}

// countsForFallback reports whether a failure counts toward the
// threshold (high demand: overloaded or a server error).
func countsForFallback(err error) bool {
	r := FallbackReason(err)
	return r == FallbackOverloaded || r == FallbackServerError
}

func (s *FallbackState) succeed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active {
		s.failures = 0
	}
}

// WithFallback wraps a primary provider with a fallback used when the
// primary keeps answering "overloaded" (ErrOverloaded). The caller's
// retry loop drives it: each failed attempt is counted, and from the
// attempt that reaches After on, requests go to Fallback (rewritten by
// Rewrite, which typically swaps Request.Model). Non-overload failures
// are passed through untouched.
type WithFallback struct {
	Primary  Provider
	Fallback Provider
	// Rewrite adapts the request for the fallback (model, effort, ...).
	Rewrite func(req *Request)
	// After defaults to DefaultFallbackAfter.
	After int
	// State must be non-nil; share it across the calls of one turn.
	State *FallbackState
	// OnSwitch is called once, synchronously, when the fallback takes
	// over; cause is the overload error that tipped it.
	OnSwitch func(cause error)
}

func (w *WithFallback) after() int {
	if w.After > 0 {
		return w.After
	}
	return DefaultFallbackAfter
}

// Name implements Provider.
func (w *WithFallback) Name() string { return w.Primary.Name() }

// Models implements Provider.
func (w *WithFallback) Models() []string { return w.Primary.Models() }

func (w *WithFallback) tripped(cause error) {
	if w.OnSwitch != nil {
		w.OnSwitch(cause)
	}
}

func (w *WithFallback) callFallback(ctx context.Context, req Request) (Stream, error) {
	if w.Rewrite != nil {
		w.Rewrite(&req)
	}
	return w.Fallback.CreateResponse(ctx, req)
}

// CreateResponse implements Provider.
func (w *WithFallback) CreateResponse(ctx context.Context, req Request) (Stream, error) {
	if w.State.Active() {
		return w.callFallback(ctx, req)
	}
	st, err := w.Primary.CreateResponse(ctx, req)
	if err != nil {
		if ctx.Err() == nil && ((IsModelUnavailable(err) && w.State.trip()) || (countsForFallback(err) && w.State.fail(w.after()))) {
			w.tripped(err)
			return w.callFallback(ctx, req)
		}
		return nil, err
	}
	return &fallbackStream{Stream: st, w: w, ctx: ctx, req: req}, nil
}

// fallbackStream counts mid-stream overload failures of the primary.
type fallbackStream struct {
	Stream
	w       *WithFallback
	settled bool
	// ctx and req are the call's, to hand it to the fallback when the
	// primary fails before streaming anything.
	ctx     context.Context
	req     Request
	emitted bool
}

// handOver continues a call whose primary failed before it streamed
// anything on the fallback, so the switch costs no retry. It reports
// false when the call must fail as it is (output already streamed, or
// the fallback could not start).
func (s *fallbackStream) handOver() bool {
	if s.emitted || s.ctx == nil || s.ctx.Err() != nil {
		return false
	}
	st, err := s.w.callFallback(s.ctx, s.req)
	if err != nil {
		return false
	}
	_ = s.Stream.Close()
	s.Stream = st
	return true
}

func (s *fallbackStream) Next(ctx context.Context) (StreamEvent, error) {
	ev, err := s.Stream.Next(ctx)
	if s.settled {
		return ev, err
	}
	cause := err
	if cause == nil && ev.Kind == EventError {
		cause = ev.Err
	}
	switch {
	case cause == nil:
		s.emitted = true
		if ev.Kind == EventMessageComplete {
			s.settled = true
			s.w.State.succeed()
		}
	case cause == ErrStreamClosed:
		s.settled = true
	case IsModelUnavailable(cause):
		s.settled = true
		if s.w.State.trip() {
			s.w.tripped(cause)
			if s.handOver() {
				return s.Stream.Next(ctx)
			}
			// The next attempt goes to the fallback: let the caller retry.
			if pe, ok := AsError(cause); ok && !pe.Retryable {
				cp := *pe
				cp.Retryable = true
				if err != nil {
					err = &cp
				} else {
					ev.Err = &cp
				}
			}
		}
	case countsForFallback(cause):
		s.settled = true
		if s.w.State.fail(s.w.after()) {
			s.w.tripped(cause)
			if s.handOver() {
				return s.Stream.Next(ctx)
			}
		}
	default:
		s.settled = true
	}
	return ev, err
}
