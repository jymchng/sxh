package agent

import (
	"context"
	"crypto/x509"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// failing is a provider without a retry policy of its own: it fails
// with errs in turn, then answers through a fake.
type failing struct {
	errs  []error
	calls atomic.Int32
	ok    *fake.Fake
}

func (f *failing) Name() string     { return "real" }
func (f *failing) Models() []string { return []string{"m"} }
func (f *failing) CreateResponse(ctx context.Context, req providers.Request) (providers.Stream, error) {
	n := int(f.calls.Add(1)) - 1
	if n < len(f.errs) {
		return nil, f.errs[n]
	}
	return f.ok.CreateResponse(ctx, req)
}

func fastPolicy(n int) *providers.RetryPolicy {
	p := providers.DefaultRetryPolicy()
	p.MaxRetries, p.BaseDelay, p.MaxDelay, p.Random = n, time.Millisecond, 4*time.Millisecond, func() float64 { return 0 }
	return &p
}

// NET-RETRY-04: the loop follows the configured policy: exponential
// delays reported in provider.retrying, Retry-After honoured, a wait
// over a minute or a certificate failure fails at once.
func TestLoopRetryPolicy(t *testing.T) {
	env := newP0Env(t)
	rl := &providers.Error{Provider: "real", Kind: providers.ErrRateLimit, Retryable: true, Msg: "429"}
	srv := &providers.Error{Provider: "real", Kind: providers.ErrServer, Retryable: true, Msg: "500"}
	p := &failing{errs: []error{rl, srv, srv}, ok: fake.New("ok", fake.TextStep{Chunks: []string{"done"}})}
	cfg := DefaultConfig()
	cfg.Retry = fastPolicy(5)
	loop := env.loop(p, cfg)
	env.store.addUser(t, "trn_a", "go")
	if final, err := loop.Run(context.Background(), env.turn("trn_a")); err != nil || final != "done" {
		t.Fatalf("run = %q, %v", final, err)
	}
	re := env.store.ephemeralOf(event.ProviderRetrying)
	if len(re) != 3 {
		t.Fatalf("provider.retrying = %v", re)
	}
	for i, want := range []int64{1, 2, 4} {
		if re[i].payload["delay_ms"] != want || re[i].payload["max_attempts"] != 6 {
			t.Errorf("retry %d payload %v", i+1, re[i].payload)
		}
	}

	// Retry-After longer than a minute: no retry.
	long := &providers.Error{Provider: "real", Kind: providers.ErrRateLimit, Retryable: true, Msg: "429", RetryAfter: 5 * time.Minute}
	p2 := &failing{errs: []error{long}, ok: fake.New("ok", fake.TextStep{Chunks: []string{"done"}})}
	loop = env.loop(p2, cfg)
	env.store.addUser(t, "trn_b", "go")
	if _, err := loop.Run(context.Background(), env.turn("trn_b")); err == nil || !strings.Contains(err.Error(), "longer than") || p2.calls.Load() != 1 {
		t.Fatalf("long retry-after: %v after %d calls", err, p2.calls.Load())
	}

	// A certificate failure is classified non-retryable.
	cert := providers.Classify("real", 0, x509.UnknownAuthorityError{})
	p3 := &failing{errs: []error{cert}, ok: fake.New("ok")}
	loop = env.loop(p3, cfg)
	env.store.addUser(t, "trn_c", "go")
	if _, err := loop.Run(context.Background(), env.turn("trn_c")); err == nil || p3.calls.Load() != 1 || !strings.Contains(err.Error(), "NODE_EXTRA_CA_CERTS") {
		t.Fatalf("certificate failure: %v after %d calls", err, p3.calls.Load())
	}

	// The fake provider keeps its own quick schedule (2 retries).
	if pol := env.loop(fake.New("f"), cfg).retryPolicy(fake.New("f")); pol.MaxRetries != 2 {
		t.Errorf("fake policy %+v", pol)
	}
	// Without configuration the loop uses Claude Code's default.
	if pol := env.loop(p, DefaultConfig()).retryPolicy(p); pol.MaxRetries != 10 || pol.MaxDelay != 32*time.Second {
		t.Errorf("default policy %+v", pol)
	}
}
