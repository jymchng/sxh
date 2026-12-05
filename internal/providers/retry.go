package providers

import (
	"math"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
)

// RetryPolicy decides how often and how long the agent loop waits before
// it sends a failed model request again. The defaults are Claude Code's:
// 10 retries (CLAUDE_CODE_MAX_RETRIES, at most 15), exponential backoff
// from 500 ms doubling up to 32 s with up to 25% added jitter, a
// server's Retry-After honoured when it asks for longer, and no retry at
// all when the server asks to wait more than a minute.
type RetryPolicy struct {
	// MaxRetries is the number of retries after the first attempt.
	MaxRetries int
	// BaseDelay and MaxDelay bound the exponential backoff:
	// min(MaxDelay, BaseDelay*2^(retry-1)).
	BaseDelay, MaxDelay time.Duration
	// OverloadedBaseDelay and OverloadedMaxDelay replace them for
	// overloaded (529/503) failures when set
	// (CLAUDE_CODE_OVERLOADED_RETRY_BASE_DELAY_MS / _MAX_DELAY_MS).
	OverloadedBaseDelay, OverloadedMaxDelay time.Duration
	// Jitter is the largest fraction added to a delay (0.25).
	Jitter float64
	// MaxRetryAfter is the longest Retry-After the loop waits for; a
	// longer one fails the request at once (60 s).
	MaxRetryAfter time.Duration
	// Random returns a number in [0,1) (tests fix it).
	Random func() float64 `json:"-"`
}

// Retry defaults (Claude Code 2.1.336: pFi=10, U2r=15, base 500 ms,
// cap 32 s, jitter 0.25, R$o=60 s).
const (
	DefaultMaxRetries = 10
	MaxRetriesCap     = 15
)

// DefaultRetryPolicy is Claude Code's retry schedule.
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		MaxRetries: DefaultMaxRetries, BaseDelay: 500 * time.Millisecond, MaxDelay: 32 * time.Second,
		Jitter: 0.25, MaxRetryAfter: 60 * time.Second,
	}
}

// FixedRetryPolicy retries n times after a constant delay (the fake
// provider and unit tests).
func FixedRetryPolicy(n int, delay time.Duration) RetryPolicy {
	return RetryPolicy{MaxRetries: n, BaseDelay: delay, MaxDelay: delay, MaxRetryAfter: time.Hour}
}

// RetryPolicyFromEnv is the default policy adjusted by SXH_MAX_RETRIES
// or CLAUDE_CODE_MAX_RETRIES (else configured, when not nil), and
// SXH_OVERLOADED_RETRY_BASE_DELAY_MS / _MAX_DELAY_MS or
// CLAUDE_CODE_OVERLOADED_RETRY_BASE_DELAY_MS / _MAX_DELAY_MS (the SXH_
// name wins in each pair; envx).
func RetryPolicyFromEnv(lookup func(string) (string, bool), configured *int) RetryPolicy {
	lookup = envx.Aliased(lookup)
	p := DefaultRetryPolicy()
	if configured != nil && *configured >= 0 {
		p.MaxRetries = *configured
	}
	if v, ok := lookup("CLAUDE_CODE_MAX_RETRIES"); ok && strings.TrimSpace(v) != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			p.MaxRetries = n
		}
	}
	if p.MaxRetries > MaxRetriesCap {
		p.MaxRetries = MaxRetriesCap
	}
	ms := func(name string, lo, hi time.Duration) time.Duration {
		v, ok := lookup(name)
		if !ok {
			return 0
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n <= 0 {
			return 0
		}
		d := time.Duration(n) * time.Millisecond
		return min(max(d, lo), hi)
	}
	p.OverloadedBaseDelay = ms("CLAUDE_CODE_OVERLOADED_RETRY_BASE_DELAY_MS", time.Millisecond, 32*time.Second)
	p.OverloadedMaxDelay = ms("CLAUDE_CODE_OVERLOADED_RETRY_MAX_DELAY_MS", time.Millisecond, 300*time.Second)
	return p
}

// Delay is the wait before retry number retry (1 for the first retry)
// after err. ok is false when err must not be retried: the server asked
// to wait longer than MaxRetryAfter.
func (p RetryPolicy) Delay(retry int, err error) (d time.Duration, ok bool) {
	if retry < 1 {
		retry = 1
	}
	random := p.Random
	if random == nil {
		random = rand.Float64
	}
	base, ceiling := p.BaseDelay, p.MaxDelay
	pe, _ := AsError(err)
	if pe != nil && pe.Kind == ErrOverloaded {
		if p.OverloadedBaseDelay > 0 {
			base = p.OverloadedBaseDelay
		}
		if p.OverloadedMaxDelay > 0 {
			ceiling = p.OverloadedMaxDelay
		}
	}
	if ceiling < base {
		ceiling = base
	}
	exp := float64(base) * math.Pow(2, float64(retry-1))
	d = time.Duration(math.Min(float64(ceiling), exp))
	d += time.Duration(random() * p.Jitter * float64(d))
	if pe != nil && pe.RetryAfter > 0 {
		limit := max(p.MaxRetryAfter, time.Duration(float64(ceiling)*(1+p.Jitter)))
		if p.MaxRetryAfter > 0 && pe.RetryAfter > limit {
			return 0, false
		}
		ra := pe.RetryAfter + time.Duration(random()*p.Jitter*float64(pe.RetryAfter))
		d = max(d, ra)
	}
	return d, true
}

// RetryPolicyProvider is implemented by providers that need their own
// schedule (the fake provider retries quickly).
type RetryPolicyProvider interface {
	RetryPolicy() RetryPolicy
}

// ParseRetryAfter reads retry-after-ms, then Retry-After (seconds or an
// HTTP date). It returns 0 when neither gives a positive wait.
func ParseRetryAfter(h http.Header, now time.Time) time.Duration {
	if v := strings.TrimSpace(h.Get("retry-after-ms")); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			return time.Duration(f * float64(time.Millisecond))
		}
	}
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if f, err := strconv.ParseFloat(v, 64); err == nil {
		if f <= 0 {
			return 0
		}
		return time.Duration(f * float64(time.Second))
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

// PolicyOf returns the provider's own retry policy, looking through a
// WithFallback wrapper.
func PolicyOf(p Provider) (RetryPolicy, bool) {
	if w, ok := p.(*WithFallback); ok {
		p = w.Primary
	}
	if rp, ok := p.(RetryPolicyProvider); ok {
		return rp.RetryPolicy(), true
	}
	return RetryPolicy{}, false
}
