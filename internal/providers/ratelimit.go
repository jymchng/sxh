package providers

import (
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Provider-reported rate limits (SESS-26). Claude Code 2.1.337 reads
// Anthropic's unified subscription headers
// (anthropic-ratelimit-unified-<5h|7d|7d_oi|overage>-<utilization|reset|
// surpassed-threshold|status>) into its five_hour, seven_day, … windows
// and warns "You've used N% of your <limit> · resets <time>". sxh reads
// the same headers, and also the per-key limits every provider reports:
// Anthropic's anthropic-ratelimit-<requests|tokens|input-tokens|
// output-tokens>-<limit|remaining|reset> and the OpenAI-compatible
// x-ratelimit-<limit|remaining|reset>-<requests|tokens>. The adapters
// hand every response's headers to ObserveRateLimits; the usage module
// reports the windows (runtime.usage, usage.recorded, the status line's
// rate_limits).

// RateLimit is one limit window of a provider as its last response
// reported it.
type RateLimit struct {
	// Name identifies the window: Claude Code's five_hour, seven_day,
	// seven_day_overage_included and overage, or requests, tokens,
	// input_tokens and output_tokens for per-key limits.
	Name string
	// UsedPercentage is the share of the window used, 0-100 (above 100
	// once exceeded).
	UsedPercentage float64
	// Limit and Remaining are the raw figures of a per-key limit (0 for
	// the unified windows, which report a utilization).
	Limit, Remaining int64
	// ResetsAt is when the window resets (zero when not reported).
	ResetsAt time.Time
	// Status is the unified header status (allowed, allowed_warning,
	// rejected); "" for per-key limits.
	Status string
	// SurpassedThreshold is the warning threshold the window passed
	// (0.75 or 0.95), 0 when none.
	SurpassedThreshold float64
	// ObservedAt is when the response carrying it arrived.
	ObservedAt time.Time
}

// RateLimitWarnThresholds are the utilization levels at which a window
// warns (Claude Code's Lg = [0.95, 0.75], highest first).
var RateLimitWarnThresholds = []float64{0.95, 0.75}

// Warning reports whether the window should warn: the provider said so
// (allowed_warning, a surpassed threshold) or a per-key limit passed the
// lowest threshold.
func (l RateLimit) Warning() bool {
	if l.Status == "allowed_warning" || l.Status == "rejected" || l.SurpassedThreshold > 0 {
		return true
	}
	return l.UsedPercentage >= RateLimitWarnThresholds[len(RateLimitWarnThresholds)-1]*100
}

// Label is Claude Code's name of a window in its notices (F6e), and
// sxh's for the per-key limits.
func (l RateLimit) Label() string {
	switch l.Name {
	case "five_hour":
		return "5-hour limit"
	case "seven_day":
		return "weekly limit"
	case "seven_day_opus":
		return "Opus limit"
	case "seven_day_sonnet":
		return "Sonnet limit"
	case "seven_day_overage_included":
		return "Fable limit"
	case "overage":
		return "usage credit limit"
	case "requests":
		return "request limit"
	case "tokens":
		return "token limit"
	case "input_tokens":
		return "input token limit"
	case "output_tokens":
		return "output token limit"
	}
	return strings.ReplaceAll(l.Name, "_", " ") + " limit"
}

// unifiedWindows maps Claude Code's window names to their header infix
// ($6e).
var unifiedWindows = [][2]string{
	{"five_hour", "5h"}, {"seven_day", "7d"}, {"seven_day_overage_included", "7d_oi"}, {"overage", "overage"},
}

var rateLimits = struct {
	sync.Mutex
	by map[string]map[string]RateLimit
}{by: map[string]map[string]RateLimit{}}

// rateLimitNow is the clock of the store (tests replace it).
var rateLimitNow = time.Now

// ObserveRateLimits records the rate-limit headers of one response of
// provider. A response without such headers changes nothing; a window a
// response reports replaces the stored one.
func ObserveRateLimits(provider string, h http.Header) {
	if provider == "" || len(h) == 0 {
		return
	}
	got := ParseRateLimits(h, rateLimitNow())
	if len(got) == 0 {
		return
	}
	rateLimits.Lock()
	defer rateLimits.Unlock()
	m := rateLimits.by[provider]
	if m == nil {
		m = map[string]RateLimit{}
		rateLimits.by[provider] = m
	}
	for _, l := range got {
		m[l.Name] = l
	}
}

// RateLimitsFor returns the provider's windows that have not reset yet,
// by name. A window whose resets_at has passed is dropped (Claude Code
// drops it from the status line then).
func RateLimitsFor(provider string) []RateLimit {
	now := rateLimitNow()
	rateLimits.Lock()
	defer rateLimits.Unlock()
	var out []RateLimit
	for name, l := range rateLimits.by[provider] {
		if !l.ResetsAt.IsZero() && !now.Before(l.ResetsAt) {
			delete(rateLimits.by[provider], name)
			continue
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return rateLimitOrder(out[i].Name) < rateLimitOrder(out[j].Name) })
	return out
}

// RateLimitProviders lists the providers with stored windows.
func RateLimitProviders() []string {
	rateLimits.Lock()
	defer rateLimits.Unlock()
	out := make([]string, 0, len(rateLimits.by))
	for p, m := range rateLimits.by {
		if len(m) > 0 {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// ResetRateLimits forgets every stored window (tests).
func ResetRateLimits() {
	rateLimits.Lock()
	rateLimits.by = map[string]map[string]RateLimit{}
	rateLimits.Unlock()
}

func rateLimitOrder(name string) string {
	for i, n := range []string{"five_hour", "seven_day", "seven_day_opus", "seven_day_sonnet", "seven_day_overage_included", "overage", "requests", "tokens", "input_tokens", "output_tokens"} {
		if n == name {
			return string(rune('a' + i))
		}
	}
	return "z" + name
}

// ParseRateLimits reads the rate-limit headers of a response received
// at now.
func ParseRateLimits(h http.Header, now time.Time) []RateLimit {
	var out []RateLimit
	for _, w := range unifiedWindows {
		pre := "anthropic-ratelimit-unified-" + w[1] + "-"
		util, uok := headerFloat(h, pre+"utilization")
		reset, rok := headerFloat(h, pre+"reset")
		thr, tok := headerFloat(h, pre+"surpassed-threshold")
		status := strings.TrimSpace(h.Get(pre + "status"))
		if !uok && !rok && !tok && status == "" {
			continue
		}
		l := RateLimit{Name: w[0], Status: status, ObservedAt: now}
		if uok {
			l.UsedPercentage = math.Round(util*1000) / 10
		}
		if rok {
			l.ResetsAt = time.Unix(int64(math.Round(reset)), 0)
		}
		if tok {
			l.SurpassedThreshold = thr
		}
		out = append(out, l)
	}
	for _, kind := range []string{"requests", "tokens", "input-tokens", "output-tokens"} {
		pre := "anthropic-ratelimit-" + kind + "-"
		if l, ok := perKeyLimit(h, pre+"limit", pre+"remaining", pre+"reset", kind, now); ok {
			out = append(out, l)
		}
	}
	seen := map[string]bool{}
	for name := range h {
		lower := strings.ToLower(name)
		if !strings.HasPrefix(lower, "x-ratelimit-limit-") {
			continue
		}
		kind := strings.TrimPrefix(lower, "x-ratelimit-limit-")
		if kind == "" || seen[kind] {
			continue
		}
		seen[kind] = true
		if l, ok := perKeyLimit(h, "x-ratelimit-limit-"+kind, "x-ratelimit-remaining-"+kind, "x-ratelimit-reset-"+kind, kind, now); ok {
			out = append(out, l)
		}
	}
	return out
}

// perKeyLimit reads one limit/remaining/reset triple.
func perKeyLimit(h http.Header, limitH, remainingH, resetH, kind string, now time.Time) (RateLimit, bool) {
	limit, lok := headerInt(h, limitH)
	remaining, rok := headerInt(h, remainingH)
	if !lok || !rok || limit <= 0 {
		return RateLimit{}, false
	}
	used := float64(limit-remaining) * 100 / float64(limit)
	l := RateLimit{
		Name:  strings.ReplaceAll(kind, "-", "_"),
		Limit: limit, Remaining: remaining,
		UsedPercentage: math.Round(max(used, 0)*10) / 10,
		ObservedAt:     now,
	}
	if at, ok := parseReset(h.Get(resetH), now); ok {
		l.ResetsAt = at
	}
	return l, true
}

// parseReset reads a reset header: an RFC 3339 time (Anthropic), a
// duration such as "6m0s", "1s" or "20ms" (OpenAI), or seconds.
func parseReset(v string, now time.Time) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, true
	}
	if d, err := time.ParseDuration(v); err == nil && d >= 0 {
		return now.Add(d), true
	}
	if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 {
		if f > 1e9 { // an epoch time
			return time.Unix(int64(f), 0), true
		}
		return now.Add(time.Duration(f * float64(time.Second))), true
	}
	return time.Time{}, false
}

func headerFloat(h http.Header, name string) (float64, bool) {
	v := strings.TrimSpace(h.Get(name))
	if v == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func headerInt(h http.Header, name string) (int64, bool) {
	f, ok := headerFloat(h, name)
	if !ok || f < 0 {
		return 0, false
	}
	return int64(f), true
}

// rejectedUsageLimit is the plan's limit a 429 names in Anthropic's
// unified headers (status rejected), nil when it names none.
func rejectedUsageLimit(resp *http.Response) *RateLimit {
	h := resp.Header
	const pre = "anthropic-ratelimit-unified-"
	if resp.StatusCode != http.StatusTooManyRequests || !strings.EqualFold(strings.TrimSpace(h.Get(pre+"status")), "rejected") {
		return nil
	}
	l := RateLimit{Name: strings.TrimSpace(h.Get(pre + "representative-claim")), Status: "rejected", ObservedAt: rateLimitNow()}
	if l.Name == "" {
		l.Name = "usage"
	}
	for _, w := range unifiedWindows {
		if w[0] != l.Name {
			continue
		}
		if at, ok := headerFloat(h, pre+w[1]+"-reset"); ok {
			l.ResetsAt = time.Unix(int64(math.Round(at)), 0)
		}
	}
	if at, ok := headerFloat(h, pre+"reset"); ok && l.ResetsAt.IsZero() {
		l.ResetsAt = time.Unix(int64(math.Round(at)), 0)
	}
	return &l
}

// ResetTime is Claude Code's wording of a limit's reset: "3pm" or
// "3:30pm" within a day, else "Dec 10, 3pm" (with the year when it
// differs), then the time zone in parentheses.
func ResetTime(at, now time.Time) string {
	at = at.In(now.Location())
	layout := "3:04PM"
	if at.Minute() == 0 {
		layout = "3PM"
	}
	out := strings.ToLower(at.Format(layout))
	if at.Sub(now) > 24*time.Hour {
		day := at.Format("Jan 2")
		if at.Year() != now.Year() {
			day += ", " + at.Format("2006")
		}
		out = day + ", " + out
	}
	zone := now.Location().String()
	if zone == "Local" || zone == "" {
		zone = localZone(at)
	}
	return out + " (" + zone + ")"
}

// localZone is the name of the local time zone, "Europe/Berlin" as
// Node names it, else its abbreviation at that time.
func localZone(at time.Time) string {
	if tz := strings.TrimPrefix(os.Getenv("TZ"), ":"); tz != "" && !strings.HasPrefix(tz, "/") {
		return tz
	}
	if p, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(filepath.ToSlash(p), "/zoneinfo/"); ok {
			return name
		}
	}
	name, _ := at.Zone()
	return name
}
