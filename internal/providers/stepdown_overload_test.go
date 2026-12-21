package providers

import (
	"context"
	"testing"
)

// A step down switches only for the model's refusal (404, 403, a 400
// the repairs did not mend), never for overloads: Claude Code 2.1.353
// retries an overloaded claude-opus-5-5 on the same model, at the
// request (three 529s, then the turn fails) and in the stream (the third
// overload goes on without streaming), probes ms2/http529 and
// ms/ovl-always of 2026-12-21. A fallback model still takes over.
func TestStepDownIgnoresOverloads(t *testing.T) {
	over := Classify("p", 529, nil)
	for _, stepDown := range []bool{true, false} {
		primary := &scripted{name: "p", errs: []error{over, over, over}, stream: []error{nil, nil, nil, over, over, over}}
		fb := &scripted{name: "f"}
		w := &WithFallback{Primary: primary, Fallback: fb, State: &FallbackState{}, StepDown: stepDown,
			Rewrite: func(r *Request) { r.Model = "small" }}
		ctx := context.Background()
		for i := 0; i < 3; i++ {
			if st, err := w.CreateResponse(ctx, Request{Model: "big"}); err == nil {
				_, _ = drain(t, st)
			}
		}
		for i := 0; i < 3; i++ {
			if st, err := w.CreateResponse(ctx, Request{Model: "big"}); err == nil {
				_, _ = drain(t, st)
			}
		}
		if got := len(fb.calls) > 0; got == stepDown || w.State.Active() == stepDown {
			t.Errorf("step down %v: the fallback was called %d times (active %v)", stepDown, len(fb.calls), w.State.Active())
		}
	}
}
