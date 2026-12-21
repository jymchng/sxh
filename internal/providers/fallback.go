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

// Trip makes the fallback active before any call (a model the session
// already knows as refused); it reports whether it was not active yet.
func (s *FallbackState) Trip() bool { return s.trip() }

// Reasons a fallback takes over, as Claude Code 2.1.337 names them.
const (
	FallbackOverloaded  = "overloaded"
	FallbackServerError = "server_error"
	FallbackNotFound    = "model_not_found"
	FallbackDenied      = "permission_denied"
	// FallbackLastResort: an error no retry mends (Claude Code
	// 2.1.353's trigger "last_resort", "Switched to X because Y
	// returned an error that could not be retried (400 …)"): a 400 the
	// blind heals did not mend (Error.LastResort) and, for a family
	// alias stepping down to its previous model, any 403.
	FallbackLastResort = "last_resort"
)

// IsModelUnavailable reports whether a failure says the model itself
// cannot be used (unknown model, no access to it): the fallback takes
// over at once instead of after repeated failures.
func IsModelUnavailable(err error) bool {
	return FallbackReason(err) == FallbackNotFound || FallbackReason(err) == FallbackDenied
}

// StepDownReason is FallbackReason for a family alias stepping down to
// its previous model (WithFallback.StepDown): any 403 switches too, as
// a last resort (Claude Code 2.1.353, probes of 2026-12-20: "Switched
// to Opus 5 because Opus 5.5 returned an error that could not be
// retried (403 nope)"; with --fallback-model the same 403 is the turn's
// error).
func StepDownReason(err error) string {
	if r := FallbackReason(err); r != "" {
		return r
	}
	if pe, ok := AsError(err); ok && pe.StatusCode == http.StatusForbidden && !pe.Edge {
		return FallbackLastResort
	}
	return ""
}

// FallbackReason classifies a failure for the fallback model: overloaded
// (HTTP 503/529), server_error (another 5xx), model_not_found (a 404
// whose body names the model, or a body naming the model as unknown: a
// bare "Not Found" 404 is retried without streaming first and switches
// as last_resort, Claude Code 2.1.353, probe ms2/ns404), permission_denied (a body denying
// access to the model); "" when the failure is not one a fallback helps.
func FallbackReason(err error) string {
	pe, ok := AsError(err)
	if !ok {
		return ""
	}
	msg := strings.ToLower(pe.Msg)
	aboutModel := strings.Contains(msg, "model")
	switch {
	case pe.LastResort:
		return FallbackLastResort
	case pe.Kind == ErrOverloaded:
		return FallbackOverloaded
	case pe.Kind == ErrServer && pe.StatusCode >= 500:
		return FallbackServerError
	case pe.StatusCode == http.StatusNotFound && aboutModel,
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
// threshold (high demand: overloaded) or switches at once (a server
// error, WithFallback.unavailable).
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
	// StepDown marks a family alias's step to its previous model: the
	// switch follows StepDownReason (any 403 too).
	StepDown bool
	// NoLastResort: a step down does not switch as a last resort (the
	// primary already answered in this session, so an error that cannot
	// be retried is not about the model; Claude Code 2.1.353, probes of
	// 2026-12-21). A model that is not found still switches.
	NoLastResort bool
}

// unavailable reports a failure that switches at once.
func (w *WithFallback) unavailable(err error) bool {
	if w.StepDown {
		switch StepDownReason(err) {
		case FallbackNotFound, FallbackDenied:
			return true
		case FallbackLastResort:
			return !w.NoLastResort
		}
		return false
	}
	// A server error (HTTP 5xx but 503/529) switches at once too: Claude
	// Code 2.1.353 asks the fallback model right after one HTTP 500
	// (trigger server_error, probe ms4/fb-500 of 2026-12-21), where an
	// overload takes three.
	r := FallbackReason(err)
	return IsModelUnavailable(err) || r == FallbackLastResort || r == FallbackServerError
}

// counts reports a failure that counts toward the switch after repeated
// failures (overloaded, a server error). A step down never switches for
// them: Claude Code 2.1.353 retries an overloaded claude-opus-5-5 three
// times and fails, or goes on without streaming, on the same model
// (probes ms2/http529, ms/ovl-always of 2026-12-21).
func (w *WithFallback) counts(err error) bool {
	return !w.StepDown && countsForFallback(err)
}

// Reason is the reason of a switch caused by err (FallbackReason, or
// StepDownReason for a step down).
func (w *WithFallback) Reason(err error) string {
	if w.StepDown {
		return StepDownReason(err)
	}
	return FallbackReason(err)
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
	from := req.Model
	// The fallback model streams, also when the primary's request went
	// without streaming (Claude Code 2.1.353, probe ms3/fb-api).
	req.NonStreaming = false
	if w.Rewrite != nil {
		w.Rewrite(&req)
	}
	req.MaxTokens = FallbackMaxTokens(from, req.Model, req.MaxTokens)
	return w.Fallback.CreateResponse(ctx, req)
}

// FallbackMaxTokens is the max_tokens of a request moved from model
// from to model to: a call sent with from's default output limit goes
// with to's default (Claude Code 2.1.353 asks claude-opus-5 for 64000
// after claude-opus-5-5 refused a request of 128000, parity run
// errors/invalid.text), and no call asks more than to's upper limit.
func FallbackMaxTokens(from, to string, n int) int {
	if n <= 0 || from == to || ClaudeModelID(to) == "" {
		return n
	}
	src, dst := ModelOutputLimit(from, 0), ModelOutputLimit(to, 0)
	if !src.Assumed && n == src.Default {
		return dst.Default
	}
	return min(n, dst.Upper)
}

// SwitchNow makes the fallback take over at once after cause, an
// overloaded or server error of the request sent again without
// streaming (Claude Code 2.1.353 switches to --fallback-model after
// that one failure, trigger server_error or overloaded; probe
// ms3/fb-api of 2026-12-21). It reports whether it switched; a step
// down never does.
func (w *WithFallback) SwitchNow(cause error) bool {
	if !w.counts(cause) || !w.State.trip() {
		return false
	}
	w.tripped(cause)
	return true
}

// switchKey marks the context of a primary's call with its fallback
// wrapper (SwitchesAt).
type switchKey struct{}

// SwitchesAt reports whether the fallback wrapper of the call of ctx,
// if any, takes over at once on err (a model that is not found or not
// allowed): the adapter then leaves err to it instead of recovering on
// its own (the Anthropic adapter's non-streaming retry of a 404).
func SwitchesAt(ctx context.Context, err error) bool {
	w, _ := ctx.Value(switchKey{}).(*WithFallback)
	return w != nil && !w.State.Active() && w.unavailable(err)
}

// CreateResponse implements Provider.
func (w *WithFallback) CreateResponse(ctx context.Context, req Request) (Stream, error) {
	if w.State.Active() {
		return w.callFallback(ctx, req)
	}
	st, err := w.Primary.CreateResponse(context.WithValue(ctx, switchKey{}, w), req)
	if err != nil {
		if ctx.Err() == nil && ((w.unavailable(err) && w.State.trip()) || (w.counts(err) && w.State.fail(w.after()))) {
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
	case s.w.unavailable(cause):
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
	case s.w.counts(cause):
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
