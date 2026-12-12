package providers

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RateLimit is one limit a provider reported in its response headers.
// Nothing here is estimated: a field the provider did not report stays
// zero.
type RateLimit struct {
	// Name is the limit: "requests", "tokens", "input_tokens",
	// "output_tokens".
	Name string
	// Limit and Remaining are the provider's figures. HasLimit and
	// HasRemaining tell a reported zero from an absent header.
	Limit        int64
	Remaining    int64
	HasLimit     bool
	HasRemaining bool
	// ResetsAt is when the window resets (zero when not reported).
	ResetsAt time.Time
	// ObservedAt is when the headers were received.
	ObservedAt time.Time
}

// UsedPercent returns the share of the limit that is used, when both the
// limit and the remainder were reported and the limit is positive.
func (l RateLimit) UsedPercent() (float64, bool) {
	if !l.HasLimit || !l.HasRemaining || l.Limit <= 0 {
		return 0, false
	}
	used := float64(l.Limit-l.Remaining) / float64(l.Limit) * 100
	if used < 0 {
		used = 0
	}
	if used > 100 {
		used = 100
	}
	return used, true
}

// LimitTracker keeps the latest rate-limit state each provider reported.
// It is safe for concurrent use; a nil tracker ignores every call.
type LimitTracker struct {
	mu  sync.Mutex
	now func() time.Time
	m   map[string]map[string]RateLimit
}

// NewLimitTracker returns an empty tracker.
func NewLimitTracker() *LimitTracker {
	return &LimitTracker{now: time.Now, m: map[string]map[string]RateLimit{}}
}

// Observe records the rate-limit headers of one response of a provider.
// Responses without such headers change nothing.
func (t *LimitTracker) Observe(provider string, h http.Header) {
	if t == nil || h == nil {
		return
	}
	now := t.now()
	limits := ParseRateLimitHeaders(h, now)
	if len(limits) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	cur := t.m[provider]
	if cur == nil {
		cur = map[string]RateLimit{}
		t.m[provider] = cur
	}
	for _, l := range limits {
		cur[l.Name] = l
	}
}

// Get returns a provider's limits, sorted by name. Limits whose reset
// time has passed are dropped: their figures no longer describe the
// current window.
func (t *LimitTracker) Get(provider string) []RateLimit {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	cur := t.m[provider]
	out := make([]RateLimit, 0, len(cur))
	for name, l := range cur {
		if !l.ResetsAt.IsZero() && !l.ResetsAt.After(now) {
			delete(cur, name)
			continue
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Providers lists the providers with a recorded limit, sorted.
func (t *LimitTracker) Providers() []string {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]string, 0, len(t.m))
	for p, cur := range t.m {
		if len(cur) > 0 {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// rateLimitKinds maps the header token of a limit to its name.
var rateLimitKinds = []string{"requests", "input-tokens", "output-tokens", "tokens"}

// ParseRateLimitHeaders reads the two common header families:
//
//   - OpenAI-compatible: x-ratelimit-{limit,remaining,reset}-{requests,tokens},
//     reset as a duration ("1s", "6m0s", "250ms") or seconds;
//   - Anthropic: anthropic-ratelimit-{requests,tokens,input-tokens,output-tokens}-{limit,remaining,reset},
//     reset as an RFC 3339 time.
//
// A limit is returned when at least its limit or remaining figure is
// present.
func ParseRateLimitHeaders(h http.Header, now time.Time) []RateLimit {
	var out []RateLimit
	for _, kind := range rateLimitKinds {
		l := RateLimit{Name: strings.ReplaceAll(kind, "-", "_"), ObservedAt: now}
		var reset string
		for _, fam := range [][3]string{
			{"x-ratelimit-limit-" + kind, "x-ratelimit-remaining-" + kind, "x-ratelimit-reset-" + kind},
			{"anthropic-ratelimit-" + kind + "-limit", "anthropic-ratelimit-" + kind + "-remaining", "anthropic-ratelimit-" + kind + "-reset"},
		} {
			if v, ok := headerInt(h, fam[0]); ok {
				l.Limit, l.HasLimit = v, true
			}
			if v, ok := headerInt(h, fam[1]); ok {
				l.Remaining, l.HasRemaining = v, true
			}
			if v := strings.TrimSpace(h.Get(fam[2])); v != "" {
				reset = v
			}
		}
		if !l.HasLimit && !l.HasRemaining {
			continue
		}
		l.ResetsAt = parseReset(reset, now)
		out = append(out, l)
	}
	return out
}

func headerInt(h http.Header, name string) (int64, bool) {
	v := strings.TrimSpace(h.Get(name))
	if v == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// parseReset accepts an RFC 3339 time, a Go-style duration or a number
// of seconds from now. Anything else is "not reported".
func parseReset(v string, now time.Time) time.Time {
	if v == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t
	}
	if d, err := time.ParseDuration(v); err == nil && d >= 0 {
		return now.Add(d)
	}
	if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 && f < 1e9 {
		return now.Add(time.Duration(f * float64(time.Second)))
	}
	return time.Time{}
}
