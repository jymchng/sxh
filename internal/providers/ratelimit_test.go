package providers

import (
	"net/http"
	"testing"
	"time"
)

// TestParseRateLimits reads Anthropic's unified windows, its per-key
// limits and the OpenAI-compatible x-ratelimit headers.
func TestParseRateLimits(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	h := http.Header{}
	h.Set("anthropic-ratelimit-unified-5h-utilization", "0.82")
	h.Set("anthropic-ratelimit-unified-5h-reset", "1700003600")
	h.Set("anthropic-ratelimit-unified-5h-status", "allowed_warning")
	h.Set("anthropic-ratelimit-unified-5h-surpassed-threshold", "0.75")
	h.Set("anthropic-ratelimit-tokens-limit", "1000")
	h.Set("anthropic-ratelimit-tokens-remaining", "400")
	h.Set("anthropic-ratelimit-tokens-reset", "2023-11-14T23:00:00Z")
	h.Set("x-ratelimit-limit-requests", "100")
	h.Set("x-ratelimit-remaining-requests", "99")
	h.Set("x-ratelimit-reset-requests", "6m0s")
	got := map[string]RateLimit{}
	for _, l := range ParseRateLimits(h, now) {
		got[l.Name] = l
	}
	fh := got["five_hour"]
	if fh.UsedPercentage != 82 || fh.ResetsAt.Unix() != 1700003600 || !fh.Warning() || fh.Label() != "5-hour limit" {
		t.Fatalf("five_hour: %+v", fh)
	}
	tok := got["tokens"]
	if tok.UsedPercentage != 60 || tok.ResetsAt.IsZero() || tok.Warning() {
		t.Fatalf("tokens: %+v", tok)
	}
	rq := got["requests"]
	if rq.UsedPercentage != 1 || !rq.ResetsAt.Equal(now.Add(6*time.Minute)) {
		t.Fatalf("requests: %+v", rq)
	}
}

// TestRateLimitStoreDropsResetWindows: a window whose reset time passed
// is no longer reported.
func TestRateLimitStoreDropsResetWindows(t *testing.T) {
	ResetRateLimits()
	defer ResetRateLimits()
	now := time.Unix(1_700_000_000, 0)
	rateLimitNow = func() time.Time { return now }
	defer func() { rateLimitNow = time.Now }()
	h := http.Header{}
	h.Set("x-ratelimit-limit-tokens", "1000")
	h.Set("x-ratelimit-remaining-tokens", "100")
	h.Set("x-ratelimit-reset-tokens", "30s")
	ObserveRateLimits("p", h)
	ls := RateLimitsFor("p")
	if len(ls) != 1 || ls[0].UsedPercentage != 90 || !ls[0].Warning() {
		t.Fatalf("stored: %+v", ls)
	}
	now = now.Add(time.Minute)
	if ls := RateLimitsFor("p"); len(ls) != 0 {
		t.Fatalf("after reset: %+v", ls)
	}
}
