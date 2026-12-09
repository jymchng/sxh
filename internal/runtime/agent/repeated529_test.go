package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// Claude Code gives up after three 529s in a row on an Opus, Fable or
// Mythos model without a fallback ("Repeated 529 Overloaded errors");
// other models keep retrying.
func TestLoopRepeated529(t *testing.T) {
	over := func() error {
		return &providers.Error{Provider: "real", Kind: providers.ErrOverloaded, StatusCode: 529, Retryable: true, Msg: "529 Overloaded",
			Body: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`}
	}
	errs := []error{over(), over(), over(), over()}
	for _, tc := range []struct {
		model  string
		giveUp bool
	}{{"claude-opus-5-5", true}, {"gpt-6-luna", false}} {
		t.Run(tc.model, func(t *testing.T) {
			env := newP0Env(t)
			p := &failing{errs: errs, ok: fake.New("ok", fake.TextStep{Chunks: []string{"done"}})}
			cfg := DefaultConfig()
			cfg.Retry = fastPolicy(5)
			loop := env.loop(p, cfg)
			env.store.addUser(t, "trn_a", "go")
			req := env.turn("trn_a")
			req.Model = tc.model
			final, err := loop.Run(context.Background(), req)
			var rep *providers.Repeated529Error
			if !tc.giveUp {
				if err != nil || final != "done" || p.calls.Load() != 5 {
					t.Fatalf("run = %q, %v after %d calls", final, err, p.calls.Load())
				}
				return
			}
			if !errors.As(err, &rep) || p.calls.Load() != 3 {
				t.Fatalf("run = %v after %d calls", err, p.calls.Load())
			}
			m, ok := providers.DescribeAPIError(err)
			if !ok || !strings.HasPrefix(m.Text, "API Error: Repeated 529 Overloaded errors. The API is at capacity — this is usually temporary. Try again in a moment.") || m.Status != 529 {
				t.Errorf("described %+v", m)
			}
		})
	}
}
