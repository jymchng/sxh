package providers

import (
	"net/http"
	"strconv"
	"strings"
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

// A 429 that Anthropic's unified headers mark rejected is the plan's
// usage limit: not retried, and in Claude Code 2.1.354's words (capture
// cc-2.1.354/subagent-results/usage-limit.txt).
func TestUsageLimitError(t *testing.T) {
	t.Setenv("TZ", "Europe/Berlin")
	at := time.Now().Add(time.Hour)
	resp := &http.Response{StatusCode: 429, Header: http.Header{}}
	body := []byte(`{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`)
	if pe := ClassifyResponse("p", resp, body); pe.UsageLimit != nil || !pe.Retryable {
		t.Fatalf("a plain 429: %+v", pe)
	}
	resp.Header.Set("anthropic-ratelimit-unified-status", "rejected")
	resp.Header.Set("anthropic-ratelimit-unified-representative-claim", "five_hour")
	resp.Header.Set("anthropic-ratelimit-unified-5h-reset", strconv.FormatInt(at.Unix(), 10))
	pe := ClassifyResponse("p", resp, body)
	if pe.UsageLimit == nil || pe.Retryable {
		t.Fatalf("the usage limit: %+v", pe)
	}
	m, ok := DescribeAPIError(pe)
	if !ok || !strings.HasPrefix(m.Text, "You've hit your 5-hour limit · resets ") || m.APIError != APIErrorUsageLimit || m.ResetsAt.Unix() != at.Unix() {
		t.Errorf("message: %+v", m)
	}
}

func TestResetTime(t *testing.T) {
	loc := time.FixedZone("Test/Zone", 3600)
	now := time.Date(2026, 12, 22, 13, 0, 0, 0, loc)
	for at, want := range map[time.Time]string{
		time.Date(2026, 12, 22, 14, 21, 0, 0, loc): "2:21pm (Test/Zone)",
		time.Date(2026, 12, 22, 15, 0, 0, 0, loc):  "3pm (Test/Zone)",
		time.Date(2026, 12, 25, 9, 0, 0, 0, loc):   "Dec 25, 9am (Test/Zone)",
		time.Date(2027, 1, 2, 9, 30, 0, 0, loc):    "Jan 2, 2027, 9:30am (Test/Zone)",
	} {
		if got := ResetTime(at, now); got != want {
			t.Errorf("%s: %q, want %q", at, got, want)
		}
	}
}
